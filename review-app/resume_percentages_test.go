package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestGroundedPercentageClaims(t *testing.T) {
	for _, tc := range []struct {
		claim, source string
		supported     bool
	}{
		{"Cut wait time by 20%.", "Cut wait time by up to 20%.", false},
		{"Cut wait time by at most 20%.", "Cut wait time by up to 20 percent.", true},
		{"Cut wait time by 20 percentage points.", "Cut wait time by 20 percent.", false},
		{"Cut error rate by 20 percent.", "Cut error rate by 20 percentage points.", false},
		{"Cut error rate by five percentage points.", "Cut error rate by 5 percentage points.", true},
		{"Cut error rate by five percentage points.", "Cut error rate by 5 percent.", false},
		{"Cut wait time by 20%.", "Cut wait time by 10–20%.", false},
		{"Cut wait time by 10–20%.", "Cut wait time by between 10 and 20 percent.", true},
		{"Cut wait time by 10–20%.", "Cut wait time by 10%. Another pilot cut wait time by 20%.", false},
		{"Cut wait time by at least 20%.", "Cut wait time by more than 20%.", true},
		{"Cut wait time by over 20%.", "Cut wait time by at least 20%.", false},
		{"Cut wait time by 20 percent.", "Cut wait time by approximately 20%.", false},
		{"Cut wait time by roughly 20%.", "Cut wait time by about 20 percent.", true},
		{"Raised reliability by 20%.", "Raised reliability from 10% to 20%.", false},
		{"Raised reliability to 20%.", "Raised reliability from 10% to 20%.", true},
		{"Raised reliability from 10% to 20%.", "Raised reliability from 10 percent to 20 percent.", true},
		{"Recorded a 20% improvement.", "Raised scan reliability to 20%.", false},
		{"Improved by 20 basis points.", "Improved by 20 percentage points.", false},
		{"Improved by 20 basis points.", "Improved by twenty basis points.", true},
		{"Improved by 5%.", "Improved by one hundred and five percent.", false},
		{"Improved by 5%.", "Improved by point five percent.", false},
		{"Improved by 2%.", "Improved by 1/2%.", false},
		{"Improved by half a percent.", "Improved by 20 percent.", false},
		{"Improved by 5%.", "Improved by one point five percent.", false},
		{"Cut wait time by 10–20%.", "Cut wait time by 10 -20 percent.", true},
		{"Cut wait time by 10–20%.", "Cut wait time by 10\nand 20 percent.", false},
		{"Reported +10% growth.", "Reported -10% growth.", false},
		{"Improved by 20 bps.", "Improved by 20 percent.", false},
		{"Improved by 20bps.", "Improved by twenty basis points.", true},
		{"Improved by 5 pp.", "Improved by five percentage points.", true},
		{"Improved by 5 percentage points.", "Improved by 5%.", false},
		{"Observed 20%.", "Observed negative 20 percent.", false},
		{"Observed -20%.", "Observed negative 20 percent.", true},
		{"Observed 20%.", "Observed as high as 20 percent.", false},
		{"Used OAuth 2 and C++20.", "Used C++20 and OAuth 2.", true},
		{"Processed 20 deliveries.", "Raised delivery speed by 20 percent.", false},
		{"Cut wait time by 20%.", "Cut wait time by 20 percent.", true},
	} {
		s, d := pipelineFixture()
		s.fact("experience1", tc.source)
		f := s.Brief.Facts[len(s.Brief.Facts)-1]
		d.Lines[2] = authoredLine{Group: "experience1", Text: tc.claim, Sources: []string{f.ID}}
		_, problems := composeDraft(s, d)
		got := !strings.Contains(strings.Join(problems, " "), "numeric claim")
		if got != tc.supported {
			t.Errorf("claim %q, evidence %q: supported=%v, want %v", tc.claim, tc.source, got, tc.supported)
		}
	}
}

func TestPercentageEvidenceAtPublication(t *testing.T) {
	claim := printedClaim{"C1", "experience1", "Cut pilot wait time by 20%."}
	facts := []resumeFact{
		{"F1", claim.Group, "Cut pilot wait time by 20 percent."},
		{"F2", claim.Group, "Cut pilot wait time by up to 20%."},
	}
	v := blindVerdict{Decision: "approve", ClaimEvidence: []claimEvidence{
		{ID: claim.ID, Claim: &claim, Status: "supported", FactIDs: []string{"F2"}},
	}}
	r := pipelineReport{ChecksPercentages: true, IndependentSources: true, Facts: facts,
		SourceMap: []authoredLine{{claim.Group, claim.Text, []string{"F2"}}}}
	if err := r.checkApprovedSources(v); err == nil {
		t.Fatal("accepted the reviewer's weaker note despite a more precise note being available elsewhere")
	}
	r.ChecksPercentages = false
	if err := r.checkApprovedSources(v); err != nil {
		t.Fatal("a historical download lost its original validation", err)
	}
	r.ChecksPercentages = true
	v.ClaimEvidence[0].FactIDs, r.SourceMap[0].Sources = []string{"F1"}, []string{"F1"}
	if err := r.checkApprovedSources(v); err != nil {
		t.Fatal("rejected the independently selected exact result", err)
	}
}

func TestPercentageWarningUsesSavedSources(t *testing.T) {
	p := ProfilePage{F: map[string]string{"summary": "Cut pilot wait by up to 20 percent."}}
	for _, tc := range []struct {
		text string
		note string
		warn bool
	}{
		{"Cut pilot wait by up to 20%.", "", false},
		{"Cut pilot wait by 20%.", "", true},
		{"Raised scan completion by 5 percentage points.", "Raised scan completion by five percentage points.", false},
		{"Raised scan completion by 5%.", "Raised scan completion by five percentage points.", true},
	} {
		check := checkResume(tc.text, p, "", "", resumeFact{Text: tc.note})
		if got := strings.Contains(strings.Join(check.Warnings, "\n"), "figure"); got != tc.warn {
			t.Errorf("%q: unexpected warnings %v", tc.text, check.Warnings)
		}
	}
}

func TestInflatedMetricMustBeRevisedBeforeExport(t *testing.T) {
	for _, repair := range []bool{false, true} {
		s, draft := pipelineFixture()
		s.fact("experience1", "Cut pilot wait by up to 20 percent.")
		fact := s.Brief.Facts[len(s.Brief.Facts)-1]
		draft.Lines[2] = authoredLine{fact.Group, "Cut pilot wait by 20%.", []string{fact.ID}}
		writes := 0
		run, err := runWithIdenticalFirstDrafts(context.Background(), s, nil, nil, func(_ context.Context, role string, in, out any) error {
			switch role {
			case "writer":
				writes++
				if writes > 1 {
					feedback, _ := json.Marshal(in.(map[string]any)["feedback"])
					if !strings.Contains(string(feedback), "numeric claim 20%") {
						t.Fatal("writer did not receive the specific metric to repair")
					}
					if repair {
						draft.Lines[2].Text = "Cut pilot wait by up to 20%."
					}
				}
				*out.(*authoredDraft) = draft
			case "opening_editor":
				*out.(*openingDecision) = openingDecision{Choice: "headline_only", Reason: "The experience section gives the relevant evidence."}
			case "fact_reviewer", "hiring_reviewer":
				v := blindVerdict{Decision: "approve", Findings: []reviewFinding{}, Gaps: []string{}}
				if role == "hiring_reviewer" {
					v.Criteria = fixtureAssessments(s, in)
				}
				*out.(*blindVerdict) = v
			}
			return nil
		})
		if err != nil || !run.Report.ChecksPercentages || len(run.Report.Rounds[0].LocalFindings) == 0 || run.Report.Rounds[0].PDFSHA != "" {
			t.Fatalf("inflated first round reached export or failed to report the issue: %v", err)
		}
		if repair {
			if writes != 2 || run.Report.Status != "approved" || !strings.Contains(run.Text, "up to 20%") || len(run.PDF) == 0 || len(run.DOCX) == 0 {
				t.Fatal("a repaired draft did not reach both downloads", run.Report.Status)
			}
		} else if writes != 3 || run.Report.Status == "approved" || len(run.PDF)+len(run.DOCX)+len(run.Text) != 0 {
			t.Fatal("an uncorrected draft released files")
		}
	}
}
