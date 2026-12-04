package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestStoredJobProfileReachesBothReviews(t *testing.T) {
	setupApplyTest(t)
	if _, err := testDB.Exec("UPDATE jobs SET years_min=6,degree_level='equivalent',seniority_level='staff', skills_required='Go; SQL' WHERE id=7"); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec("DELETE FROM job_requirements WHERE job_id=7"); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec("INSERT INTO job_requirements(job_id,kind,name,required,years,owner_has) VALUES(7,'language','Go',1,5,'partly'),(7,'tool','Kafka',0,2,'no')"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { testDB.Exec("DELETE FROM job_requirements WHERE job_id=7") })
	s, err := loadPipelineSource(context.Background(), testDB, generationInput{JobID: 7}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if s.Brief.Posting["seniority_level"] != "staff" || s.Brief.Posting["degree_level"] != "equivalent" {
		t.Fatal("missing recorded job context")
	}
	want := map[string]int{"Required skill/Go": 5, "Preferred skill/Kafka": 2, "Required skill/SQL": 0, "Experience/Overall professional experience": 6, "Education/Degree or equivalent experience": 0}
	for _, c := range s.Brief.Criteria {
		k := c.Category + "/" + c.Text
		if n, ok := want[k]; !ok || n != c.Years {
			t.Fatalf("unexpected or duplicated criterion %+v", c)
		}
		delete(want, k)
	}
	if len(want) > 0 {
		t.Fatal("missing criteria", want)
	}
	b, _ := json.Marshal(s.Brief)
	if strings.Contains(string(b), "owner_has") || strings.Contains(string(b), `"partly"`) {
		t.Fatal("private fit judgment entered professional evidence")
	}
}

func TestSkillDurationNeedsTheRightScopeAndMinimum(t *testing.T) {
	for _, c := range []struct {
		term, quote string
		want        bool
	}{
		{"Go", "Built Go services.", false},
		{"Go", "Used Java for eight years and Go for one year.", false},
		{"Go", "Worked in Go for 5 years.", true},
		{"Go", "More than five years of professional experience with Golang.", true},
		{"Go", "Less than 7 years of Go.", false},
		{"Go", "1.5 years of Go.", false},
		{"Go", "5.5 years of Go.", true},
		{"Go", "Five years using Google Cloud.", false},
		{"React or Angular", "Angular for six years.", true},
		{"Go and SQL", "Go for six years. SQL for a year.", false},
		{"Go and SQL", "Go for six years. SQL for five years.", true},
	} {
		if got := quotesStateSkillYears([]string{c.quote}, postingCriterion{Text: c.term, Years: 5}); got != c.want {
			t.Errorf("%s, %q: %t", c.term, c.quote, got)
		}
	}
}

func TestHiringEvidenceComesFromTheCurrentArtifact(t *testing.T) {
	items := []pdfEvidenceItem{{ID: "L1", Text: "Built a dispatch interface in React."}, {ID: "L2", Text: "Tested keyboard navigation with designers."}}
	criteria := []postingCriterion{{ID: "R1", Category: "Required skill", Text: "React", Years: 5}, {ID: "R2", Category: "Responsibility", Text: "Test keyboard accessibility"}, {ID: "R3", Category: "Preferred skill", Text: "Rust"}}
	rows := []criterionAssessment{
		{ID: "R2", Status: "shown", EvidenceIDs: []string{"L2"}, Explanation: "The bullet documents keyboard testing."},
		{ID: "R1", Status: "shown", EvidenceIDs: []string{"L1"}, Quotes: []string{"Five years of React."}, Explanation: "Relevant interface work."},
		{ID: "R3", Status: "not_shown", Explanation: "No Rust example."},
	}
	v := blindVerdict{Criteria: rows}
	if err := v.checkCriteria(criteria, items); err != nil {
		t.Fatal(err)
	}
	if v.Criteria[0].Status != "partial" || v.Criteria[0].Quotes[0] != items[0].Text || v.Criteria[1].Criterion.Text != criteria[1].Text {
		t.Fatal("did not resolve, order or calibrate evidence", v.Criteria)
	}
	for _, bad := range []criterionAssessment{
		{ID: "R2", Status: "shown", Explanation: "missing line"},
		{ID: "R2", Status: "shown", EvidenceIDs: []string{"L7"}, Explanation: "unknown line"},
		{ID: "R2", Status: "not_shown", EvidenceIDs: []string{"L1"}, Explanation: "inconsistent status"},
		{ID: "R1", Status: "shown", EvidenceIDs: []string{"L1"}, Explanation: "duplicate criterion"},
	} {
		revised := append([]criterionAssessment(nil), rows...)
		revised[0] = bad
		invalid := blindVerdict{Criteria: revised}
		if err := invalid.checkCriteria(criteria, items); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestCriterionGroupingKeepsAlternativesAndConditionalYears(t *testing.T) {
	job := map[string]string{"skills_required": "React, Vue, or Angular; CI/CD; AWS/Azure; PostgreSQL", "skills_preferred": "Vue"}
	rows := []requirementIn{{Name: "React", Required: true, Years: 3}, {Name: "Vue", Required: true}, {Name: "Angular", Required: true}, {Name: "AWS", Required: true}, {Name: "Azure", Required: true}, {Name: "Postgres", Required: true, Years: 2}}
	s := buildPipelineSource(ProfilePage{}, "", job, nil, rows...)
	want := map[string]bool{"Required skill/React, Vue, or Angular": true, "Required skill/React": true, "Required skill/CI/CD": true, "Required skill/AWS/Azure": true, "Required skill/PostgreSQL": true, "Preferred skill/Vue": true}
	for _, c := range s.Brief.Criteria {
		key := c.Category + "/" + c.Text
		if !want[key] {
			t.Fatal("unexpected independent criterion", c)
		}
		if c.Text == "React" && (c.GroupText != "React, Vue, or Angular" || c.Years != 3) {
			t.Fatal("lost option scope", c)
		}
		if c.Text == "PostgreSQL" && c.Years != 2 {
			t.Fatal("lost duration during alias matching")
		}
		delete(want, key)
	}
	if len(want) != 0 {
		t.Fatal("missing grouped criteria", want)
	}
}

func TestHiringCitationRetryCannotReleaseAnInvalidReference(t *testing.T) {
	source, draft := pipelineFixture()
	for _, repair := range []bool{true, false} {
		writes, hires := 0, 0
		run, err := runWithIdenticalFirstDrafts(context.Background(), source, nil, nil, func(_ context.Context, role string, in, out any) error {
			if role == "opening_editor" {
				*out.(*openingDecision) = openingDecision{Choice: "headline_and_summary", Reason: "The summary connects this candidate’s work across roles."}
				return nil
			}
			if role == "writer" {
				writes++
				*out.(*authoredDraft) = draft
				return nil
			}
			v := blindVerdict{Decision: "approve", Findings: []reviewFinding{}, Gaps: []string{}}
			if role == "hiring_reviewer" {
				hires++
				v.Criteria = fixtureAssessments(source, in)
				if hires == 1 || !repair {
					v.Criteria[0].EvidenceIDs = []string{"L99999"}
				}
				if hires == 2 && in.(map[string]any)["assessment_correction"] == nil {
					t.Fatal("repair missing corrective feedback")
				}
			}
			*out.(*blindVerdict) = v
			return nil
		})
		if writes != 1 || hires != 2 {
			t.Fatal("citation correction reran the wrong stage", writes, hires)
		}
		if repair && (err != nil || len(run.PDF) == 0 || run.Report.Status != "approved") {
			t.Fatal("valid repair was not accepted", err)
		}
		if !repair && (err == nil || len(run.PDF) != 0 || run.Report.Status == "approved") {
			t.Fatal("invalid reference released a résumé")
		}
	}
}

func TestAlternativeDurationMustHoldOnTheQualifyingPath(t *testing.T) {
	option := postingCriterion{ID: "R1", Category: "Required skill", Text: "React", Years: 5, GroupText: "React or Vue"}
	group := postingCriterion{ID: "R2", Category: "Required skill", Text: "React or Vue"}
	for _, tc := range []struct{ line, want string }{
		{"Built a React interface.", "partial"},
		{"Built a Vue interface.", "shown"},
		{"Built an interface using JavaScript.", "partial"},
	} {
		v := blindVerdict{Criteria: []criterionAssessment{
			{ID: "R1", Status: "partial", EvidenceIDs: []string{"L1"}, Explanation: "React project."},
			{ID: "R2", Status: "shown", EvidenceIDs: []string{"L2"}, Explanation: "Interface project."},
		}}
		if err := v.checkCriteria([]postingCriterion{option, group}, []pdfEvidenceItem{{ID: "L1", Text: "Built a React site."}, {ID: "L2", Text: tc.line}}); err != nil {
			t.Fatal(err)
		}
		if v.Criteria[1].Status != tc.want {
			t.Errorf("%s yielded %s", tc.line, v.Criteria[1].Status)
		}
	}
}
