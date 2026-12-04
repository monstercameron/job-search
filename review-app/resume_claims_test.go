package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestApprovedLineUsesIndependentlySelectedNote(t *testing.T) {
	s, d := pipelineFixture()
	s.fact("experience1", "Changed the picking queue. In a pilot, median dispatch wait time dropped by 20%.")
	right := s.Brief.Facts[len(s.Brief.Facts)-1]
	s.fact("experience1", "Improved address validation and reduced manual corrections by 20%.")
	wrong := s.Brief.Facts[len(s.Brief.Facts)-1]
	d.Lines[2] = authoredLine{"experience1", "Changed the picking queue. Pilot median dispatch wait time fell by 20%.", []string{wrong.ID}}
	run, err := runWithIdenticalFirstDrafts(context.Background(), s, nil, nil, func(_ context.Context, role string, in, out any) error {
		req := in.(map[string]any)
		switch role {
		case "writer":
			*out.(*authoredDraft) = d
		case "opening_editor":
			*out.(*openingDecision) = openingDecision{Choice: "headline_only", Reason: "The work is clear."}
		case "fact_reviewer":
			v := blindVerdict{Decision: "approve", Findings: []reviewFinding{}, Gaps: []string{}, ClaimEvidence: fixtureClaimEvidence(d, in)}
			claims := req["printed_claims"].([]printedClaim)
			b, _ := json.Marshal(claims)
			if strings.Contains(string(b), "sources") || strings.Contains(string(b), wrong.ID) || strings.Contains(string(b), d.Lines[1].Text) {
				t.Fatal("fact review received writer citations or a removed summary")
			}
			for i, c := range claims {
				if c.Text == d.Lines[2].Text {
					v.ClaimEvidence[i].FactIDs = []string{right.ID}
				}
			}
			// Verdict order is independent of the authored order.
			slices.Reverse(v.ClaimEvidence)
			*out.(*blindVerdict) = v
		case "hiring_reviewer":
			if _, ok := req["printed_claims"]; ok {
				t.Fatal("hiring reviewer saw the factual review assignment")
			}
			*out.(*blindVerdict) = blindVerdict{Decision: "approve", Findings: []reviewFinding{}, Gaps: []string{}, Criteria: fixtureAssessments(s, in)}
		}
		return nil
	})
	if err != nil || run.Report.Status != "approved" || len(run.Report.Rounds) != 1 || !run.Report.IndependentSources {
		t.Fatal(err, run.Report)
	}
	index := run.Report.FactIndex()
	if index[wrong.ID].ID != "" || index[right.ID].Text != right.Text || run.Report.SourceGroups[right.Group] == "" {
		t.Fatal("incorrect notes saved", index)
	}
	var cited []string
	for _, line := range run.Report.SourceMap {
		if line.Text == d.Lines[2].Text {
			cited = line.Sources
		}
	}
	if !slices.Equal(cited, []string{right.ID}) || !strings.Contains(run.Text, d.Lines[2].Text) {
		t.Fatal("correct wording or source was lost", cited)
	}
	last := run.Report.Rounds[0]
	if err := validatedApproval(run.Report, last.PDFSHA); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"note", "text", "group", "missing_decision"} {
		bad := run.Report
		bad.SourceMap = slices.Clone(bad.SourceMap)
		switch part {
		case "note":
			bad.SourceMap[0].Sources = []string{wrong.ID}
		case "text":
			bad.SourceMap[0].Text = "Different printed headline"
		case "group":
			bad.SourceMap[0].Group = "summary"
		case "missing_decision":
			bad.Rounds = slices.Clone(bad.Rounds)
			v := *bad.Rounds[0].Review
			v.ClaimEvidence = nil
			bad.Rounds[0].Review = &v
		}
		if err := validatedApproval(bad, last.PDFSHA); err == nil {
			t.Fatal("accepted altered source record", part)
		}
	}
}

func TestIncompleteOrMismatchedClaimSupportCannotApprove(t *testing.T) {
	claims := []printedClaim{{"C1", "experience1", "Reduced wait time by 20%."}, {"C2", "skills", "Tools: Go and SQL"}}
	facts := []resumeFact{{"F1", "experience1", "A pilot reduced wait time by 20%."}, {"F2", "experience2", "Reduced wait time by 20%."}, {"F3", "experience1", "Built a Go service."}, {"F4", "skills", "SQL"}}
	for _, kind := range []string{"missing", "duplicate", "wrong_id", "wrong_group", "unknown_fact", "no_facts", "duplicate_fact", "number_missing", "unsupported_approval", "wrong_status", "valid"} {
		t.Run(kind, func(t *testing.T) {
			v := blindVerdict{Decision: "approve", ClaimEvidence: []claimEvidence{{ID: "C1", Status: "supported", FactIDs: []string{"F1"}}, {ID: "C2", Status: "supported", FactIDs: []string{"F3", "F4"}}}}
			row := &v.ClaimEvidence[0]
			switch kind {
			case "missing":
				v.ClaimEvidence = v.ClaimEvidence[:1]
			case "duplicate":
				row.ID = "C2"
			case "wrong_id":
				row.ID = "C99"
			case "wrong_group":
				row.FactIDs = []string{"F2"}
			case "unknown_fact":
				row.FactIDs = []string{"F99"}
			case "no_facts":
				row.FactIDs = []string{}
			case "duplicate_fact":
				row.FactIDs = []string{"F1", "F1"}
			case "number_missing":
				row.FactIDs = []string{"F3"}
			case "unsupported_approval":
				row.Status = "needs_revision"
			case "wrong_status":
				row.Status = "maybe"
			}
			lines, err := v.resolveClaimEvidence(claims, facts, missingSourcedQuantity)
			if kind == "valid" {
				if err != nil || len(lines) != 2 || !slices.Equal(lines[1].Sources, []string{"F3", "F4"}) {
					t.Fatal(err, lines)
				}
			} else if err == nil {
				t.Fatal("invalid evidence passed")
			}
		})
	}
}

func TestClaimSourceCorrectionIsBoundedAndBlind(t *testing.T) {
	claims := []printedClaim{{"C1", "experience1", "Built a Go service."}}
	facts := []resumeFact{{"F1", "experience1", "Built a Go service."}}
	for _, recoverable := range []bool{true, false} {
		calls := 0
		req := map[string]any{"pdf_body": claims[0].Text}
		_, lines, err := reviewClaimSources(context.Background(), func(_ context.Context, role string, in, out any) error {
			calls++
			request := in.(map[string]any)
			if calls == 2 && request["assessment_correction"] == nil {
				t.Fatal("missing correction request")
			}
			v := blindVerdict{Decision: "approve", Findings: []reviewFinding{}, Gaps: []string{}}
			if recoverable && calls == 2 {
				v.ClaimEvidence = []claimEvidence{{ID: "C1", Status: "supported", FactIDs: []string{"F1"}}}
			}
			*out.(*blindVerdict) = v
			return nil
		}, req, claims, facts)
		if calls != 2 || (err == nil) != recoverable || (len(lines) == 1) != recoverable || req["printed_claims"] != nil {
			t.Fatal(calls, lines, err, req)
		}
	}
}
