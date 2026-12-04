package main

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestOptionalSummaryInReviewedFiles(t *testing.T) {
	for _, name := range []string{"Sam Example", "Zoë Černá", "李明"} {
		t.Run(name, func(t *testing.T) {
			source, draft := pipelineFixture()
			source.Header[0], source.Profile.F["name"] = name, name
			draft.Lines = slices.DeleteFunc(draft.Lines, func(line authoredLine) bool { return line.Group == "summary" })
			reads := 0
			run, err := runWithIdenticalFirstDrafts(context.Background(), source, nil, nil, func(_ context.Context, role string, in, out any) error {
				if role == "writer" {
					*out.(*authoredDraft) = draft
					return nil
				}
				input := in.(map[string]any)
				body := input["pdf_body"].(string)
				if !strings.Contains(body, "EXPERIENCE\n") || strings.Count(body, "Software Engineer") != 1 || strings.Contains(body, name) || strings.Contains(body, "sam@example") || strings.Contains(body, "555-010") {
					t.Fatalf("incorrect public body for %s: %q", role, body)
				}
				reads++
				verdict := blindVerdict{Decision: "approve", Findings: []reviewFinding{}, Gaps: []string{}}
				if role == "hiring_reviewer" {
					verdict.Criteria = fixtureAssessments(source, in)
				}
				*out.(*blindVerdict) = verdict
				return nil
			})
			if err != nil || run.Report.Status != "approved" || reads != 2 {
				t.Fatalf("status %s, reviewers %d, error %v", run.Report.Status, reads, err)
			}
			if strings.Contains(run.Text, "\nSUMMARY\n") == plainName.MatchString(name) {
				t.Fatalf("unexpected opening in %s", run.Text)
			}
			if strings.Count(run.Text, "Software Engineer") != 1 || strings.Contains(run.Text, "Builds warehouse services in Go.") {
				t.Fatalf("unexpected opening wording: %s", run.Text)
			}
		})
	}
}

func TestOpeningRejectsCopiedWorkSentence(t *testing.T) {
	source, draft := pipelineFixture()
	for i := range draft.Lines {
		if draft.Lines[i].Group == "summary" {
			draft.Lines[i].Text = "Builds warehouse services in Go. Built a catalog in SQLite."
		}
	}
	_, issues := composeDraft(source, draft)
	if !strings.Contains(strings.Join(issues, " "), "repeats the full work bullet") {
		t.Fatalf("copied sentence passed: %v", issues)
	}
	for i := range draft.Lines {
		if draft.Lines[i].Group == "summary" {
			draft.Lines[i].Text = "Builds warehouse services in Go and maintains a personal catalog in SQLite."
		}
	}
	if _, issues = composeDraft(source, draft); len(issues) > 0 {
		t.Fatalf("related wording rejected: %v", issues)
	}
	draft.Lines = append(draft.Lines, authoredLine{"summary", "A second opening.", draft.Lines[0].Sources})
	if _, issues = composeDraft(source, draft); len(issues) == 0 {
		t.Fatal("accepted two summary paragraphs")
	}
}

func TestOpeningChoiceControlsReviewedArtifact(t *testing.T) {
	for _, choice := range []string{"headline_only", "headline_and_summary", "unoffered"} {
		t.Run(choice, func(t *testing.T) {
			s, d := pipelineFixture()
			const summary = "Builds warehouse services in Go."
			editors, readers := 0, 0
			result, err := runWithIdenticalFirstDrafts(context.Background(), s, nil, nil, func(_ context.Context, role string, in, out any) error {
				switch role {
				case "writer":
					*out.(*authoredDraft) = d
				case "opening_editor":
					editors++
					options := in.(map[string]any)
					if options["headline_only"] != "Software Engineer" || options["headline_and_summary"] != "Software Engineer\n"+summary {
						t.Fatal("wrong opening options")
					}
					rest := options["following_sections"].(string)
					if !strings.HasPrefix(rest, "EXPERIENCE\n") || !strings.Contains(rest, "Pine Works") || strings.Contains(rest, "sam@example") || strings.Contains(rest, "Sam Example") || strings.Contains(rest, summary) {
						t.Fatalf("bad comparison text %q", rest)
					}
					*out.(*openingDecision) = openingDecision{Choice: choice, Reason: "A decision for this job."}
				default:
					readers++
					req := in.(map[string]any)
					body := req["pdf_body"].(string)
					if strings.Contains(body, summary) != (choice == "headline_and_summary") || strings.Contains(body, "A decision for this job.") || req["opening_comparison"] != nil {
						t.Fatalf("reviewer did not see just the selected version: %s", body)
					}
					v := blindVerdict{Decision: "approve", Findings: []reviewFinding{}, Gaps: []string{}}
					if role == "hiring_reviewer" {
						v.Criteria = fixtureAssessments(s, in)
					}
					*out.(*blindVerdict) = v
				}
				return nil
			})
			if choice == "unoffered" {
				if err == nil || readers != 0 || len(result.PDF) > 0 {
					t.Fatal("published an unoffered opening")
				}
				return
			}
			if err != nil || result.Report.Status != "approved" || editors != 1 || readers != 2 {
				t.Fatalf("editor=%d reviewers=%d err=%v", editors, readers, err)
			}
			want := choice == "headline_and_summary"
			if strings.Contains(result.Text, summary) != want || slices.ContainsFunc(result.Report.SourceMap, func(l authoredLine) bool { return l.Group == "summary" }) != want {
				t.Fatal("artifact or citations retained an unselected line")
			}
			if got := result.Report.Rounds[0].Opening; got == nil || got.Choice != choice {
				t.Fatal("missing opening decision")
			}
		})
	}
}

func TestOpeningKeepsOnlyRequiredSkillEvidence(t *testing.T) {
	criteria := []postingCriterion{
		{Category: "Required skill", Text: "C++ and Go"},
		{Category: "Required skill", Text: "React", GroupText: "React, Vue, or Angular"},
		{Category: "Required skill", Text: "AWS"}, {Category: "Preferred skill", Text: "Terraform"},
	}
	got := summaryOnlySkills(criteria, evidenceLines("Used Golang, Vue and Amazon Web Services."), "Built C++ tools and React interfaces on AWS using Terraform.")
	if !slices.Equal(got, []string{"C++ and Go"}) {
		t.Fatal(got)
	}
	s, d := pipelineFixture()
	s.Brief.Criteria = []postingCriterion{{ID: "R1", Category: "Required skill", Text: "SQLite"}}
	for i := range d.Lines {
		switch d.Lines[i].Group {
		case "summary":
			d.Lines[i].Text = "Built a personal catalog in SQLite."
		case "projects1":
			d.Lines[i].Text = "Built a personal catalog."
		}
	}
	writes := 0
	result, err := runWithIdenticalFirstDrafts(context.Background(), s, nil, nil, func(_ context.Context, role string, in, out any) error {
		switch role {
		case "writer":
			writes++
			if writes > 1 {
				previous := in.(map[string]any)["feedback"].(pipelineRound)
				if !strings.Contains(strings.Join(previous.LocalFindings, " "), "only coverage of SQLite") {
					t.Fatal("missing specific term in feedback")
				}
			}
			*out.(*authoredDraft) = d
		case "opening_editor":
			*out.(*openingDecision) = openingDecision{Choice: "headline_only", Reason: "Lead with the catalog example."}
		default:
			t.Fatalf("reviewed a version that had silently lost the only evidence: %s", role)
		}
		return nil
	})
	if err != nil || writes != 3 || result.Report.Status == "approved" || len(result.PDF) > 0 {
		t.Fatalf("writes %d status %s: %v", writes, result.Report.Status, err)
	}
}

func TestHiringRevisionCanRemoveAnOptionalSummary(t *testing.T) {
	s, d := pipelineFixture()
	writes, edits, reviews := 0, 0, 0
	run, err := runWithIdenticalFirstDrafts(context.Background(), s, nil, nil, func(_ context.Context, role string, in, out any) error {
		switch role {
		case "writer":
			writes++
			*out.(*authoredDraft) = d // Writer offers the same opening on its second attempt.
		case "opening_editor":
			edits++
			*out.(*openingDecision) = openingDecision{Choice: "headline_and_summary", Reason: "Introduces the team."}
		case "fact_reviewer", "hiring_reviewer":
			if writes == 2 && strings.Contains(in.(map[string]any)["pdf_body"].(string), d.Lines[1].Text) {
				t.Fatal("rejected summary returned to the reviewer")
			}
			reviews++
			v := blindVerdict{Decision: "approve", Findings: []reviewFinding{}, Gaps: []string{}}
			if role == "hiring_reviewer" {
				v.Criteria = fixtureAssessments(s, in)
				if writes == 1 {
					v.Decision = "revise"
					v.RemoveOptionalSummary = true
					v.Findings = []reviewFinding{{"revise", d.Lines[1].Text, "It repeats the lead bullet.", "Remove the optional summary."}}
				}
			}
			*out.(*blindVerdict) = v
		}
		return nil
	})
	if err != nil || run.Report.Status != "approved" || writes != 2 || edits != 1 || reviews != 4 || strings.Contains(run.Text, d.Lines[1].Text) || run.Report.Rounds[1].Opening.Choice != "headline_only" {
		t.Fatalf("writes %d, edits %d, reviews %d, %s, %v", writes, edits, reviews, run.Report.Status, err)
	}
}
