package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestMissedEvidenceBlocksOtherwiseApprovedDraft(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		name := "incorporated"
		if ignore {
			name = "ignored"
		}
		t.Run(name, func(t *testing.T) {
			s, draft := pipelineFixture()
			s.Brief.Criteria = []postingCriterion{{ID: "R1", Category: "Responsibility", Text: "Write integration tests for warehouse APIs"}}
			var missing resumeFact
			for _, f := range s.Brief.Facts {
				if strings.Contains(f.Text, "Added integration tests") {
					missing = f
				}
			}
			if missing.ID == "" {
				t.Fatal("missing fixture evidence")
			}
			counts := map[string]int{}
			draft.Lines = slices.DeleteFunc(draft.Lines, func(l authoredLine) bool { return l.Group == "summary" })
			run, err := runResumePipeline(context.Background(), s, nil, nil, func(_ context.Context, role string, in, out any) error {
				counts[role]++
				req := in.(map[string]any)
				switch role {
				case "writer", "challenger_writer":
					if role == "writer" && counts[role] > 1 {
						feedback := req["feedback"].(pipelineRound).OmissionReview
						if feedback == nil || feedback.Criterion.ID != "R1" || *feedback.Fact != missing || !strings.Contains(feedback.Heading, "Pine Works") {
							t.Fatal("lost the source or employer requirement", feedback)
						}
						if !ignore {
							draft.Lines = append(draft.Lines, authoredLine{missing.Group, missing.Text, []string{missing.ID}})
						}
					}
					*out.(*authoredDraft) = draft
				case "fact_reviewer", "hiring_reviewer":
					v := blindVerdict{Decision: "approve", Findings: []reviewFinding{}, Gaps: []string{}}
					if role == "fact_reviewer" {
						v.ClaimEvidence = fixtureClaimEvidence(draft, in)
					} else {
						v.Criteria = []criterionAssessment{{ID: "R1", Status: "not_shown", Explanation: "This fixture tests approval despite an omission."}}
						for _, item := range req["pdf_items"].([]pdfEvidenceItem) {
							if item.Text == missing.Text {
								v.Criteria = []criterionAssessment{{ID: "R1", Status: "shown", EvidenceIDs: []string{item.ID}, Explanation: "Direct testing example."}}
							}
						}
					}
					*out.(*blindVerdict) = v
				case "first_reader":
					return fixtureFirstRead(in, out)
				case "omission_reviewer":
					body := req["pdf_body"].(string)
					payload, _ := json.Marshal(req)
					for _, private := range []string{"Sam Example", "sam@example", "excluded-marker", "previous_draft", "blind_review", "hiring_review", "initial_draft_comparison", "claim_evidence"} {
						if strings.Contains(string(payload), private) {
							t.Fatalf("examiner received %s", private)
						}
					}
					examples := req["examples"].([]resumeFact)
					if slices.ContainsFunc(examples, func(f resumeFact) bool { return f.Text == "Built Go services for warehouse teams." }) {
						t.Fatal("an exact work bullet was treated as missing")
					}
					if strings.Contains(body, missing.Text) {
						if slices.Contains(examples, missing) {
							t.Fatal("still offering the printed example")
						}
						*out.(*omissionVote) = omissionVote{Decision: "keep", Reason: "The integration testing example now appears under its employer."}
					} else {
						if !slices.Contains(examples, missing) {
							t.Fatal("missing source did not reach the reviewer")
						}
						*out.(*omissionVote) = omissionVote{Decision: "revise", CriterionID: "R1", FactID: missing.ID, Reason: "Use the integration testing example under the warehouse role."}
					}
				default:
					t.Fatal(role)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if ignore {
				if counts["omission_reviewer"] != 1 || run.Report.Rounds[2].OmissionReview.FromRound != 1 {
					t.Fatal("asked for a different verdict on the same challenged résumé")
				}
				if len(run.Report.Rounds) != 3 || run.Report.Status != "needs_revision" || len(run.PDF)+len(run.DOCX)+len(run.Text) != 0 {
					t.Fatal("published unresolved omission")
				}
				return
			}
			if counts["hiring_reviewer"] != 2 || counts["fact_reviewer"] != 2 || counts["omission_reviewer"] != 2 || len(run.Report.Rounds) != 2 || run.Report.Status != "approved" || !strings.Contains(run.Text, missing.Text) {
				t.Fatal(counts, run.Report.Status)
			}
			final := &run.Report.Rounds[1]
			if final.PDFSHA == run.Report.Rounds[0].PDFSHA || validatedApproval(run.Report, final.PDFSHA) != nil {
				t.Fatal("approval did not follow the revised export")
			}
			final.OmissionReview = nil
			if validatedApproval(run.Report, final.PDFSHA) == nil {
				t.Fatal("approved new report with missing review")
			}
			run.Report.ChecksMissedEvidence = false
			if err := validatedApproval(run.Report, final.PDFSHA); err != nil {
				t.Fatal("older approved report became unavailable", err)
			}
		})
	}
}

func TestMissedEvidenceRejectsUngroundedDecisions(t *testing.T) {
	s, d := pipelineFixture()
	for _, vote := range []omissionVote{{"revise", "R1", "F999", "Use this unlisted source."}, {"revise", "R999", "F3", "Unlisted job requirement."}, {"keep", "R1", "", "Contradictory citation."}, {"keep", "", "", ""}} {
		calls := 0
		r, err := checkMissedEvidence(context.Background(), func(_ context.Context, role string, in, out any) error {
			calls++
			if calls == 2 && in.(map[string]any)["correction"] == nil {
				t.Fatal("invalid response received no correction")
			}
			*out.(*omissionVote) = vote
			return nil
		}, s, d, "Professional body")
		if err == nil || r != nil || calls != 2 {
			t.Fatal("unexpected review", r, err, calls)
		}
	}
	s.Brief.Facts = nil
	r, err := checkMissedEvidence(context.Background(), nil, s, d, "Professional body")
	if err != nil || r == nil || !r.cleared() || r.Examples != 0 {
		t.Fatal("empty source pool needs no model call", r, err)
	}
}
