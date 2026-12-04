package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestReviewedWordUsesMeasuredFile(t *testing.T) {
	var measured []byte
	paginate := func(_ context.Context, files [][]byte) ([]int, error) {
		if len(files) != len(wordLayouts) {
			t.Fatalf("received %d layouts", len(files))
		}
		measured = files[1]
		return []int{2, 1}, nil
	}
	file, layout, err := reviewedWord(context.Background(), parseFixture, "Résumé", "", paginate)
	if err != nil || !bytes.Equal(file, measured) || layout.Pages != 1 || layout.BodyPoints != 10.5 {
		t.Fatalf("released the wrong Word rendering: %+v %v", layout, err)
	}
	if _, err = verifyResumeFile(parseFixture, "docx", file, true); err != nil {
		t.Fatal(err)
	}
	overflow := func(context.Context, [][]byte) ([]int, error) { return []int{2, 2, 2, 2}, nil }
	if _, _, err = reviewedWord(context.Background(), parseFixture, "Résumé", "", overflow); !errors.Is(err, errWordSpill) {
		t.Fatalf("accepted a measured spill: %v", err)
	}
}

func TestWordEstimateAndParagraphs(t *testing.T) {
	unavailable := func(context.Context, [][]byte) ([]int, error) { return nil, errors.New("no renderer") }
	_, layout, err := reviewedWord(context.Background(), parseFixture, "Résumé", "", unavailable)
	if err != nil || layout.Pages != 0 || layout.BodyPoints != 11 {
		t.Fatalf("unmeasured layout: %+v %v", layout, err)
	}
	long := parseFixture + strings.Repeat("\n- Verified the accuracy of the measurements at the workshop.", 90)
	if _, _, err = reviewedWord(context.Background(), long, "Résumé", "", nil); !errors.Is(err, errWordSpill) {
		t.Fatalf("accepted a projected spill: %v", err)
	}
	l := wordLayouts[0]
	for _, field := range []struct {
		kind, next string
		keep       bool
	}{
		{"roleTitle", "roleEmployer", true}, {"roleEmployer", "roleDates", true}, {"roleDates", "bullet", true},
		{"projectTitle", "projectDetails", true}, {"projectDetails", "bullet", true}, {"roleDates", "heading", false}, {"bullet", "bullet", false},
	} {
		p := l.paragraph(resumeLine{Kind: field.kind, Text: "Example"}, field.next)
		var xml strings.Builder
		p.writeXML(&xml)
		if strings.Contains(xml.String(), "<w:keepNext/>") != field.keep || !strings.Contains(xml.String(), "<w:keepLines/>") {
			t.Fatalf("bad page break rules for %s: %s", field.kind, xml.String())
		}
	}
}

func TestWordOverflowReturnsToWriter(t *testing.T) {
	source, draft := pipelineFixture()
	paginate := func(context.Context, [][]byte) ([]int, error) { return []int{2, 2, 2, 2}, nil }
	writes := 0
	run, err := runWithIdenticalFirstDrafts(context.Background(), source, paginate, nil, func(_ context.Context, role string, in, out any) error {
		if role == "opening_editor" {
			*out.(*openingDecision) = openingDecision{Choice: "headline_and_summary", Reason: "The summary connects this candidate’s work across roles."}
			return nil
		}
		if role != "writer" {
			t.Fatalf("sent an oversize résumé to %s", role)
		}
		if writes > 0 {
			feedback := in.(map[string]any)["feedback"].(pipelineRound)
			if !strings.Contains(strings.Join(feedback.LocalFindings, " "), "Microsoft Word rendered 2 pages") {
				t.Fatalf("missing revision feedback: %+v", feedback.LocalFindings)
			}
		}
		writes++
		*out.(*authoredDraft) = draft
		return nil
	})
	if err != nil || writes != 3 || run.Report.Status == "approved" || len(run.DOCX) > 0 {
		t.Fatalf("oversize release: writes=%d status=%s err=%v", writes, run.Report.Status, err)
	}
}
