package main

import (
	"bytes"
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestOnePageSectionSpacing(t *testing.T) {
	b, err := os.ReadFile("testdata/dispatch-resume.txt")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if len(layoutPDFWithType(text, 10, 11.6)) != 2 {
		t.Fatal("the regular section layout must spill for this fixture")
	}
	pages := layoutPDF(text)
	if len(pages) != 1 {
		t.Fatalf("compact section spacing produced %d pages", len(pages))
	}
	for _, d := range pages[0] {
		if d.ruleEnd != 0 || d.y < 54 || d.x < 54 || d.y > 738 || d.x+textWidth(d.text, d.size, d.bold) > 558.1 {
			t.Fatalf("unexpected divider or text beyond the margins at %.1f, %.1f", d.x, d.y)
		}
		if d.size < 10 && !d.linkField {
			t.Fatalf("body text shrank to %.1f pt", d.size)
		}
	}
	files, err := buildResumeFiles("Alex Example", text)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := verifyResumeExports(text, files[".pdf"], files[".docx"], files[".txt"], true); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(layoutPDF(parseFixture), layoutPDFWithType(parseFixture, 10, 12.6)) {
		t.Fatal("the shorter résumé lost its ordinary section spacing")
	}

	long := text + strings.Repeat("\n- One more skill group to set on its own line.", 60)
	ordinary := layoutPDFWithType(long, 10, 12.6)
	if closer := layoutPDFWithType(long, 10, 11.6); len(closer) < len(ordinary) {
		ordinary = closer
	}
	if len(ordinary) <= 1 || !reflect.DeepEqual(layoutPDF(long), ordinary) {
		t.Fatal("a multipage résumé lost its section dividers without fitting on one page")
	}
}

func TestMeasuredCompactWordSectionSpacing(t *testing.T) {
	var selected []byte
	paginate := func(_ context.Context, files [][]byte) ([]int, error) {
		if len(files) != 4 {
			t.Fatalf("received %d Word layouts", len(files))
		}
		selected = files[3]
		return []int{2, 2, 2, 1}, nil
	}
	got, report, err := reviewedWord(context.Background(), parseFixture, "Résumé", "", paginate)
	if err != nil || !report.CompactHeadings || report.BodyPoints != 10 || report.Pages != 1 || !bytes.Equal(selected, got) {
		t.Fatalf("failed to return the measured compact Word layout: %+v, %v", report, err)
	}
	if _, err := verifyResumeFile(parseFixture, "docx", got, true); err != nil {
		t.Fatal(err)
	}
	for _, layout := range wordLayouts {
		p := layout.paragraph(resumeLine{Kind: "heading", Text: "SKILLS"}, "skillGroup")
		var out strings.Builder
		p.writeXML(&out)
		xml := out.String()
		if !strings.Contains(xml, `w:pStyle w:val="Heading1"`) || !strings.Contains(xml, "<w:b/>") || strings.Contains(xml, "<w:pBdr>") == layout.compactHeadings {
			t.Fatalf("heading semantics diverged at %.1f pt (compact %v)", float64(layout.body)/2, layout.compactHeadings)
		}
	}
}

func TestWordLayoutInReview(t *testing.T) {
	for _, tc := range []struct {
		layout reviewedWordLayout
		want   string
	}{
		{reviewedWordLayout{BodyPoints: 10, Pages: 1, CompactHeadings: true}, "Microsoft Word rendered one page with 10 pt body text and compact section spacing."},
		{reviewedWordLayout{BodyPoints: 11}, "The local layout estimate fits one Word page with 11 pt body text."},
	} {
		round := pipelineRound{Number: 1, Exports: &exportParseCheck{WordLayout: &tc.layout}}
		run := pipelineRecord{Report: pipelineReport{Rounds: []pipelineRound{round}}}
		var output bytes.Buffer
		if err := pages.ExecuteTemplate(&output, "resumeStudio", resumeStudioPage{Current: &run}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(output.String(), tc.want) {
			t.Errorf("missing Word measurement in review: %q", tc.want)
		}
	}
}
