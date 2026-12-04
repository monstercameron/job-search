package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

func fixtureFirstRead(in, out any) error {
	items := in.(map[string]any)["examples"].([]pdfEvidenceItem)
	*out.(*firstReadVote) = firstReadVote{Focus: "The candidate demonstrates hands-on work in the lead example.", ExampleIDs: []string{items[0].ID}}
	return nil
}

// In fixtures focused on other stages, the simulated reviewer agrees with the writer's references.
func fixtureClaimEvidence(draft authoredDraft, in any) []claimEvidence {
	var rows []claimEvidence
	for _, claim := range in.(map[string]any)["printed_claims"].([]printedClaim) {
		for _, line := range draft.Lines {
			if normalizeWording(line.Text) == normalizeWording(claim.Text) {
				rows = append(rows, claimEvidence{ID: claim.ID, Status: "supported", FactIDs: line.Sources})
				break
			}
		}
	}
	return rows
}

// In tests of later review stages both writers return the same first draft.
func runWithIdenticalFirstDrafts(ctx context.Context, s pipelineSource, paginate wordPaginator, progress func(int, string), model modelPass) (reviewedResume, error) {
	var first authoredDraft
	return runResumePipeline(ctx, s, paginate, progress, func(ctx context.Context, role string, in, out any) error {
		if role == "first_reader" {
			return fixtureFirstRead(in, out)
		}
		if role == "omission_reviewer" {
			*out.(*omissionVote) = omissionVote{Decision: "keep", Reason: "No additional example materially improves this fixture."}
			return nil
		}
		if role == "challenger_writer" {
			*out.(*authoredDraft) = first
			return nil
		}
		err := model(ctx, role, in, out)
		if role == "writer" && err == nil {
			first = *out.(*authoredDraft)
		}
		if role == "fact_reviewer" && err == nil && out.(*blindVerdict).ClaimEvidence == nil {
			out.(*blindVerdict).ClaimEvidence = fixtureClaimEvidence(first, in)
		}
		return err
	})
}

func TestBlindComparisonSelectsByJobAndReviewsOnlyWinner(t *testing.T) {
	for _, focus := range []string{"warehouse", "integration tests"} {
		t.Run(focus, func(t *testing.T) {
			s, d := pipelineFixture()
			s.Header = append(s.Header, "Private local header field")
			criterion := postingCriterion{ID: "R1", Category: "Responsibility", Text: "Build " + focus + " systems"}
			s.Brief.Criteria = []postingCriterion{criterion}
			alt := authoredDraft{Lines: slices.Clone(d.Lines)}
			var testID string
			for _, f := range s.Brief.Facts {
				if strings.Contains(f.Text, "Added integration tests") {
					testID = f.ID
				}
			}
			alt.Lines[2] = authoredLine{"experience1", "Added integration tests to the API.", []string{testID}}
			var winner authoredDraft
			var chosenLine, otherLine string
			var phases []string
			run, err := runResumePipeline(context.Background(), s, nil, nil, func(_ context.Context, role string, in, out any) error {
				phases = append(phases, role)
				req := in.(map[string]any)
				switch role {
				case "writer", "challenger_writer":
					if len(req) != 1 || req["brief"] == nil {
						t.Fatal("writer saw its competitor")
					}
					*out.(*authoredDraft) = d
					if role == "challenger_writer" {
						*out.(*authoredDraft) = alt
					}
				case "draft_editor":
					b, _ := json.Marshal(req)
					for _, secret := range []string{"Private local header", "sam@example", "Sam Example", "555-010", "challenger_writer", "previous_draft"} {
						if strings.Contains(string(b), secret) {
							t.Fatalf("comparison exposed %s", secret)
						}
					}
					v := draftVote{CriterionID: "R1", Reason: "The lead work bullet directly addresses the employer’s main responsibility."}
					for _, key := range []string{"A", "B"} {
						for _, item := range req[key].([]pdfEvidenceItem) {
							line := strings.TrimPrefix(item.Text, "- ")
							if line != d.Lines[2].Text && line != alt.Lines[2].Text {
								continue
							}
							if strings.Contains(line, focus) {
								v.Choice = key
								v.SelectedID = item.ID
								chosenLine = line
							} else {
								v.OtherID = item.ID
								otherLine = line
							}
						}
					}
					winner = d
					if focus == "integration tests" {
						winner = alt
					}
					*out.(*draftVote) = v
				case "omission_reviewer":
					*out.(*omissionVote) = omissionVote{Decision: "keep", Reason: "The selected example directly shows the main responsibility."}
				case "first_reader":
					if len(req) != 2 || !strings.Contains(req["pdf_body"].(string), chosenLine) {
						t.Fatal("first read was given the posting or the wrong draft")
					}
					return fixtureFirstRead(in, out)
				case "opening_editor":
					*out.(*openingDecision) = openingDecision{Choice: "headline_only", Reason: "The first work bullet gives the evidence."}
				case "fact_reviewer", "hiring_reviewer":
					body := req["pdf_body"].(string)
					if strings.Contains(body, "Private local header") || !strings.Contains(body, chosenLine) || strings.Contains(body, otherLine) || req["review_date"] == "" {
						t.Fatal("incorrect review artifact or date", body)
					}
					if _, ok := req["initial_draft_comparison"]; ok {
						t.Fatal("comparison bias reached a final reviewer")
					}
					v := blindVerdict{Decision: "approve", Findings: []reviewFinding{}, Gaps: []string{}}
					if role == "fact_reviewer" {
						if req["first_read"] != nil {
							t.Fatal("fact review saw another reader's opinion")
						}
						v.ClaimEvidence = fixtureClaimEvidence(winner, in)
					}
					if role == "hiring_reviewer" {
						first, _ := req["first_read"].(*firstImpression)
						if first == nil || first.Quotes[0] != chosenLine {
							t.Fatal("hiring review did not see the blind reader's printed work example")
						}
						for _, item := range req["pdf_items"].([]pdfEvidenceItem) {
							if item.Text == chosenLine {
								v.Criteria = []criterionAssessment{{ID: "R1", Status: "shown", EvidenceIDs: []string{item.ID}, Explanation: "The work bullet shows the responsibility."}}
							}
						}
					}
					*out.(*blindVerdict) = v
				default:
					t.Fatalf("unexpected pass %s", role)
				}
				return nil
			})
			if err != nil || run.Report.Status != "approved" || len(run.Report.Rounds) != 1 {
				t.Fatalf("run: %v %+v", err, run.Report)
			}
			c := run.Report.Rounds[0].Comparison
			if c == nil || c.Method != "blind_comparison" || c.Criterion.ID != "R1" || c.AlternativeVersion() == "" || c.SelectedVersion == c.AlternativeVersion() || c.SelectedLine != chosenLine || c.OtherLine != otherLine || chosenLine != winner.Lines[2].Text {
				t.Fatalf("incorrect report %+v", c)
			}
			if !slices.Equal(phases, []string{"writer", "challenger_writer", "draft_editor", "opening_editor", "fact_reviewer", "first_reader", "hiring_reviewer", "omission_reviewer"}) {
				t.Fatal(phases)
			}
			if len(run.PDF) == 0 || len(run.DOCX) == 0 || !strings.Contains(run.Text, chosenLine) || strings.Contains(run.Text, otherLine) {
				t.Fatal("incorrect published draft")
			}
		})
	}
}

func TestCompetitionHandlesIneligibleDraftsAndInvalidVotes(t *testing.T) {
	s, d := pipelineFixture()
	for _, tc := range []struct {
		mode, method string
		fail         bool
	}{
		{"same", "same_text", false}, {"bad_source", "one_eligible", false}, {"both_bad", "revision_needed", false}, {"unavailable", "one_response", false}, {"both_unavailable", "", true}, {"misquoted", "", true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			calls := 0
			got, report, err := compareFirstDrafts(context.Background(), func(_ context.Context, role string, in, out any) error {
				if role == "draft_editor" {
					calls++
					req := in.(map[string]any)
					if calls == 2 && req["correction"] == nil {
						t.Fatal("missing correction")
					}
					*out.(*draftVote) = draftVote{"B", "R1", "A1", "B1", "Wrong sides"}
					return nil
				}
				opt := authoredDraft{Lines: slices.Clone(d.Lines)}
				switch tc.mode {
				case "bad_source", "both_bad":
					if role == "writer" || tc.mode == "both_bad" {
						opt.Lines[2].Sources = nil
					}
				case "both_unavailable":
					return errors.New("unavailable")
				case "unavailable":
					if role == "writer" {
						return errors.New("unavailable")
					}
				case "misquoted":
					if role == "challenger_writer" {
						opt.Lines[0].Text = "Warehouse Engineer"
					}
				}
				*out.(*authoredDraft) = opt
				return nil
			}, s)
			if (err != nil) != tc.fail {
				t.Fatal(err, report)
			}
			if tc.fail {
				if report != nil || len(got.Lines) != 0 {
					t.Fatal("released an unselected draft")
				}
			} else if report.Method != tc.method {
				t.Fatal(report)
			}
			if tc.mode == "misquoted" && calls != 2 {
				t.Fatal("unbounded or missing retry", calls)
			}
			if tc.mode == "bad_source" && len(got.Lines[2].Sources) == 0 {
				t.Fatal("selected ineligible draft")
			}
		})
	}
}

func TestDraftComparisonDetectsRelativeOrderAndAttribution(t *testing.T) {
	// Adding an unrelated paragraph changes the printed line number of every
	// bullet. Only changes to the relative order of shared evidence count.
	one := competingDraft{authored: map[string]draftPosition{"opening": {"headline", 0}, "scans": {"work1", 1}, "routes": {"work1", 2}}}
	two := competingDraft{authored: map[string]draftPosition{"opening": {"headline", 0}, "about": {"summary", 1}, "scans": {"work1", 2}, "routes": {"work1", 3}}}
	if one.differsAt("routes", two) || two.differsAt("scans", one) || !two.differsAt("about", one) {
		t.Fatal("inserting a summary should only flag the new wording")
	}
	two.authored["scans"], two.authored["routes"] = two.authored["routes"], two.authored["scans"]
	if !one.differsAt("routes", two) || !two.differsAt("scans", one) || two.differsAt("opening", one) {
		t.Fatal("the two reordered bullets should each qualify")
	}
	two.authored["scans"] = draftPosition{"project1", 2}
	if !two.differsAt("scans", one) {
		t.Fatal("moving an example to another role or project affects its attribution")
	}
}

func TestDraftEditorMustCiteADifference(t *testing.T) {
	s, direct := pipelineFixture()
	challenger := authoredDraft{Lines: slices.Clone(direct.Lines)}
	challenger.Lines[0].Text = "Warehouse Engineer"
	for _, recover := range []bool{false, true} {
		calls := 0
		_, report, err := compareFirstDrafts(context.Background(), func(_ context.Context, role string, in, out any) error {
			switch role {
			case "writer":
				*out.(*authoredDraft) = direct
			case "challenger_writer":
				*out.(*authoredDraft) = challenger
			case "draft_editor":
				calls++
				req := in.(map[string]any)
				first := req["A"].([]pdfEvidenceItem)
				second := req["B"].([]pdfEvidenceItem)
				v := draftVote{Choice: "A", CriterionID: s.Brief.Criteria[0].ID, Reason: "The opening shows the relevant work."}
				// Two real authored citations in opposite versions can still
				// be unrelated to the difference between those versions.
				for _, p := range first {
					if p.Text == "- "+direct.Lines[2].Text {
						v.SelectedID = p.ID
					}
				}
				for _, p := range second {
					if p.Text == "- "+direct.Lines[3].Text {
						v.OtherID = p.ID
					}
				}
				if calls == 2 && recover {
					if req["correction"] == nil {
						t.Fatal("missing retry feedback")
					}
					v.SelectedID, v.OtherID = first[0].ID, second[0].ID
				}
				*out.(*draftVote) = v
			}
			return nil
		}, s)
		if calls != 2 || (err == nil) != recover {
			t.Fatalf("recover=%t calls=%d report=%+v err=%v", recover, calls, report, err)
		}
		if recover && (report.SelectedLine == report.OtherLine || report.Method != "blind_comparison") {
			t.Fatal(report)
		}
	}
}
