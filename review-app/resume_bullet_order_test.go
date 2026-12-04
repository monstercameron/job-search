package main

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestWorkBulletPermutation(t *testing.T) {
	roles := []resumeGroup{{"experience1", "EXPERIENCE", "First role"}, {"project1", "PROJECTS", "First project"}}
	d := authoredDraft{Lines: []authoredLine{
		{"headline", "Engineer", []string{"F0"}},
		{"experience1", "Wrote the guide.", []string{"F1"}},
		{"project1", "Built the index.", []string{"F3"}},
		{"experience1", "Tested event replay.", []string{"F2"}},
		{"project1", "Tested the catalog.", []string{"F4", "F5"}},
	}}
	printed := []pdfEvidenceItem{{ID: "L2", Text: "Wrote the guide."}, {ID: "L3", Text: "Tested event replay."}, {ID: "L5", Text: "Built the index."}, {ID: "L6", Text: "Tested the catalog."}}
	g := reviewableBulletGroups(roles, d, printed)
	good := []bulletOrderProposal{{"experience1", []string{"L3", "L2"}}, {"project1", []string{"L6", "L5"}}}
	out, changes := reorderReviewedBullets(d, g, good)
	want := []authoredLine{d.Lines[0], d.Lines[3], d.Lines[4], d.Lines[1], d.Lines[2]}
	if !reflect.DeepEqual(out.Lines, want) || len(changes) != 2 || changes[0].Before[0] != d.Lines[1].Text || changes[0].After[0] != d.Lines[3].Text {
		t.Fatal(out, changes)
	}
	original := slices.Clone(d.Lines)
	for _, bad := range [][]bulletOrderProposal{
		{{"experience1", []string{"L5", "L3"}}}, {{"experience1", []string{"L3", "L3"}}},
		{{"experience1", []string{"L3"}}}, {{"absent", []string{"L3", "L2"}}},
		{good[0], good[0]}, {good[0], {"project1", []string{"L6", "L3"}}},
		{{"experience1", []string{"L2", "L3"}}},
	} {
		revised, edits := reorderReviewedBullets(d, g, bad)
		if len(edits) != 0 || !reflect.DeepEqual(revised.Lines, original) {
			t.Fatal("partial or invalid edit", bad)
		}
	}
	decomposed := authoredDraft{Lines: slices.Clone(d.Lines)}
	decomposed.Lines[1].Text = "Re\u0301vise\u0301."
	accented := slices.Clone(printed)
	accented[0].Text = "Révisé."
	if gs := reviewableBulletGroups(roles, decomposed, accented); len(gs) != 2 {
		t.Fatal("composed PDF text lost its source group", gs)
	}
	ambiguous := append(slices.Clone(printed), pdfEvidenceItem{ID: "L9", Text: "Tested event replay."})
	if gs := reviewableBulletGroups(roles, d, ambiguous); len(gs) != 1 || gs[0].Group != "project1" {
		t.Fatal("ambiguous printed line", gs)
	}
	if gs := reviewableBulletGroups(roles, d, printed[:3]); len(gs) != 1 || gs[0].Group != "experience1" {
		t.Fatal("missing printed line", gs)
	}
}

func TestOrderOnlyRevisionReviewsTheExactNewExports(t *testing.T) {
	s, initial := pipelineFixture()
	var support resumeFact
	for _, f := range s.Brief.Facts {
		if strings.Contains(f.Text, "Added integration tests") {
			support = f
			break
		}
	}
	initial.Lines = append(initial.Lines, authoredLine{Group: support.Group, Text: support.Text, Sources: []string{support.ID}})
	for _, tc := range []struct {
		name                               string
		factIssue, wrongItem, contentIssue bool
		wantWriters                        int
	}{
		{"order only", false, false, false, 1}, {"factual change needed", true, false, false, 2}, {"invalid printed reference", false, true, false, 2}, {"hiring wording change needed", false, false, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writers, editors, facts, hires := 0, 0, 0, 0
			var orderedRounds, hiringRounds []int
			progress := func(n int, phase string) {
				if phase == "bullet_order" {
					orderedRounds = append(orderedRounds, n)
				}
				if phase == "hiring_reviewer" {
					hiringRounds = append(hiringRounds, n)
				}
			}
			done, err := runWithIdenticalFirstDrafts(context.Background(), s, nil, progress, func(_ context.Context, role string, in, out any) error {
				switch role {
				case "writer":
					writers++
					revision := authoredDraft{Lines: slices.Clone(initial.Lines)}
					if writers > 1 {
						revision.Lines[0].Text = "Warehouse Software Engineer"
					}
					*out.(*authoredDraft) = revision
				case "opening_editor":
					editors++
					*out.(*openingDecision) = openingDecision{Choice: "headline_only", Reason: "The experience provides the example."}
				case "fact_reviewer", "hiring_reviewer":
					req := in.(map[string]any)
					v := blindVerdict{Decision: "approve", Findings: []reviewFinding{}, Gaps: []string{}}
					if role == "fact_reviewer" {
						facts++
						if _, ok := req["work_bullet_groups"]; ok {
							t.Fatal("fact reviewer unexpectedly received hiring instructions")
						}
						if tc.factIssue && facts == 1 {
							v.Decision = "revise"
							v.Findings = []reviewFinding{{"revise", support.Text, "Check attribution.", "Check the original role."}}
						}
					} else {
						hires++
						v.Criteria = fixtureAssessments(s, in)
						groups := req["work_bullet_groups"].([]workBulletGroup)
						if len(groups) != 1 {
							t.Fatal(groups)
						}
						if hires == 1 {
							v.Decision = "revise"
							v.OrderReason = "Lead with the existing API test example because it shows the core work."
							if tc.contentIssue {
								v.Findings = []reviewFinding{{"revise", support.Text, "The headline also needs a factual qualification.", "Use the verified title."}}
							}
							ids := slices.Clone(groups[0].Items)
							slices.Reverse(ids)
							if tc.wrongItem {
								ids[0] = "L999"
							}
							v.OrderOnly = []bulletOrderProposal{{groups[0].Group, ids}}
						}
					}
					*out.(*blindVerdict) = v
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if writers != tc.wantWriters || facts != 2 || hires != 2 || done.Report.Status != "approved" {
				t.Fatalf("writers=%d fact=%d hiring=%d status=%s", writers, facts, hires, done.Report.Status)
			}
			if !slices.Equal(hiringRounds, []int{1, 2}) {
				t.Fatal("incorrect review round numbers", hiringRounds)
			}
			r1, r2 := done.Report.Rounds[0], done.Report.Rounds[1]
			if tc.wantWriters == 2 {
				if len(r2.Reordered) != 0 || len(orderedRounds) != 0 {
					t.Fatal("misreported reorder")
				}
				return
			}
			if !slices.Equal(orderedRounds, []int{2}) || editors != 1 || len(r2.Reordered) != 1 || r1.PDFSHA == r2.PDFSHA || r2.Reordered[0].After[0] != support.Text {
				t.Fatal("new version not reviewed", r2.Reordered)
			}
			wordText, err := extractResumeWord(done.DOCX)
			if err != nil {
				t.Fatal(err)
			}
			for _, str := range []string{done.Text, wordText} {
				first, second := strings.Index(str, support.Text), strings.Index(str, "Built Go services for warehouse teams.")
				if first < 0 || second <= first {
					t.Fatal("export order incorrect", first, second)
				}
			}
		})
	}
}

func TestHiringReviewerCanCorrectConflictingOrderDecision(t *testing.T) {
	calls := 0
	review, err := reviewDraft(context.Background(), func(_ context.Context, _ string, in, out any) error {
		calls++
		v := blindVerdict{Decision: "approve", Findings: []reviewFinding{}, Gaps: []string{}}
		if calls == 1 {
			v.OrderOnly = []bulletOrderProposal{{"experience1", []string{"L4", "L3"}}}
			v.OrderReason = "Move the evidence earlier."
		}
		if calls == 2 && in.(map[string]any)["assessment_correction"] == nil {
			t.Fatal("missing correction")
		}
		*out.(*blindVerdict) = v
		return nil
	}, "hiring_reviewer", map[string]any{}, nil, nil)
	if err != nil || calls != 2 || review.Decision != "approve" || len(review.OrderOnly) != 0 {
		t.Fatal(calls, review, err)
	}
}
