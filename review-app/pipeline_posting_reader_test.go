package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestEmployerCriteriaOverrideConflictingTrackerData(t *testing.T) {
	job := map[string]string{"company": "Example", "title": "Engineer", "description": "Requirements\n- Strong proficiency in at least one backend language: Go, Python, or Node.js/TypeScript.\nNice to have\n- Building frontends in React.", "skills_required": "Go; TypeScript; unrelated tool", "degree_level": "phd", "years_min": "20"}
	reqs := []requirementIn{{Name: "Go", Required: true, Years: 10}, {Name: "React", Required: true}}
	s := buildPipelineSource(ProfilePage{}, "", job, nil, reqs...)
	if len(s.Brief.Criteria) != 2 || s.Brief.Criteria[0].FirstLine != 2 || s.Brief.Criteria[1].Category != "Published preference" {
		t.Fatal(s.Brief.Criteria)
	}
	if len(s.Brief.Posting) != 3 {
		t.Fatal(s.Brief.Posting)
	}
	b, _ := json.Marshal(s.Brief)
	for _, old := range []string{"unrelated tool", "phd", "minimum_years", "20"} {
		if strings.Contains(string(b), old) {
			t.Fatal("tracker-only criterion entered model brief", old)
		}
	}
	delete(job, "description")
	fallback := buildPipelineSource(ProfilePage{}, "", job, nil, reqs...)
	if fallback.Brief.Posting["years_min"] != "20" || !slices.ContainsFunc(fallback.Brief.Criteria, func(c postingCriterion) bool { return c.Text == "Go" && c.Years == 10 }) {
		t.Fatal("lost tracker fallback", fallback.Brief)
	}
}

func TestEmployerPassageReferencesAndAlternatives(t *testing.T) {
	const description = "## Requirements\n- A degree in computing\n- Or equivalent professional experience\n\n## Nice to have\n- Working with React.\n## Role overview\nHelp improve keyboard navigation in our forms.\nYou will collaborate with designers.\n## Benefits\nDental and vision coverage."
	passages := postingPassages(description)
	rows, err := employerCriteria(passages, []passageSelection{{8, 9, "Responsibility"}})
	if err != nil || len(rows) != 4 || rows[0].Text != "A degree in computing\nOr equivalent professional experience" || rows[0].FirstLine != 2 || rows[0].LastLine != 3 || rows[1].Category != "Published preference" || rows[2].FirstLine != 8 || rows[2].LastLine != 8 || rows[3].FirstLine != 9 {
		t.Fatal(rows, err)
	}
	for _, bad := range [][]passageSelection{{{10, 10, "Responsibility"}}, {{11, 11, "Responsibility"}}, {{6, 6, "Responsibility"}}, {{8, 9, "Responsibility"}, {9, 9, "Published preference"}}, {{9, 8, "Responsibility"}}, {{4, 4, "Responsibility"}}, {{8, 8, "Required skill"}}} {
		if _, err := employerCriteria(passages, bad); err == nil {
			t.Fatal("accepted an invalid source reference", bad)
		}
	}
}

func TestPostingReaderRepairsOnlyFromSource(t *testing.T) {
	calls := 0
	rows, err := reviewPostingProse(context.Background(), func(_ context.Context, role string, in, out any) error {
		if role != "posting_reader" {
			t.Fatal(role)
		}
		calls++
		request := in.(map[string]any)
		if _, ok := request["brief"]; ok {
			t.Fatal("candidate brief reached posting reader")
		}
		id := 99
		if calls == 2 {
			if request["correction"] == nil {
				t.Fatal("missing feedback")
			}
			id = 1
		}
		*out.(*postingReading) = postingReading{[]passageSelection{{id, id, "Responsibility"}}}
		return nil
	}, "Work with designers on keyboard controls.")
	if err != nil || calls != 2 || len(rows) != 1 || rows[0].Text != "Work with designers on keyboard controls." {
		t.Fatal(rows, err)
	}
}

func TestPublishedSkillDurationNeedsEvidenceForOneAcceptedOption(t *testing.T) {
	for _, tc := range []struct {
		text, skill string
		years       int
	}{
		{"At least 5 years of experience with Go or Rust.", "Go or Rust", 5}, {"3+ years using PostgreSQL.", "PostgreSQL", 3},
		{"3 years with Go, or equivalent technical experience.", "", 0}, {"Up to 5 years in Go.", "", 0}, {"5 years with Go preferred but not required.", "", 0},
	} {
		rows, err := employerCriteria(postingPassages("Qualifications\n"+tc.text), nil)
		if err != nil || len(rows) != 1 || rows[0].DurationSkill != tc.skill || rows[0].Years != tc.years {
			t.Fatal(tc, rows, err)
		}
		if tc.years != 5 {
			continue
		}
		for _, test := range []struct{ quote, want string }{{"Built a Go service.", "partial"}, {"Used Rust for five years.", "shown"}} {
			v := blindVerdict{Criteria: []criterionAssessment{{ID: "R1", Status: "shown", EvidenceIDs: []string{"L1"}, Explanation: "The line documents this work."}}}
			if err := v.checkCriteria(rows, []pdfEvidenceItem{{ID: "L1", Text: test.quote}}); err != nil || v.Criteria[0].Status != test.want {
				t.Fatal(test, v, err)
			}
		}
	}
}

func TestBenefitsAloneCannotReleaseGenericResume(t *testing.T) {
	s, _ := pipelineFixture()
	s.Brief.Posting = map[string]string{"description": "Benefits\nDental coverage."}
	out, err := runResumePipeline(context.Background(), s, nil, nil, func(context.Context, string, any, any) error {
		t.Fatal("launched a writer for benefits alone")
		return nil
	})
	if err == nil || len(out.PDF) != 0 || !strings.Contains(err.Error(), "no identifiable job duties") {
		t.Fatal(out.Report, err)
	}
}

func TestEndOfEmployerListStopsAtNarrativeAndNewSection(t *testing.T) {
	const description = "### Bonus points for:\n- TypeScript and React.\n### What you can expect:\n- Mentor engineers.\nUSA-based roles only: The annual base salary is shown below.\nOur culture\nWe value persistence.\nWhat we're looking for\n- Five years of professional experience."
	p := postingPassages(description)
	if p[1].Kind != "Published preference" || p[3].Kind != "unclassified" || p[4].Kind != "unclassified" || p[6].Kind != "context only" || p[8].Kind != "Published qualification" {
		t.Fatal(p)
	}
	rows, err := employerCriteria(p, []passageSelection{{4, 4, "Responsibility"}})
	if err != nil || len(rows) != 3 || rows[1].Text != "Mentor engineers." || rows[1].Category != "Responsibility" {
		t.Fatal(rows, err)
	}
}

func TestNumberedPassagesKeepLanguageChoicesAndSeparateDuties(t *testing.T) {
	html := "<h2>Qualifications</h2><ul><li>Proficiency in one of the following languages:<ul><li>Go</li><li>Python</li><li>TypeScript</li></ul></li><li>Experience with SQL.</li></ul>"
	rows, err := employerCriteria(postingPassages(postingHTML(html)), nil)
	if err != nil || len(rows) != 2 || rows[0].Text != "Proficiency in one of the following languages:\nGo\nPython\nTypeScript" || rows[1].Text != "Experience with SQL." {
		t.Fatal(rows, err)
	}
	body := "## The work ahead\n- Build services.\n- Mentor engineers.\n- Design permissions."
	rows, err = employerCriteria(postingPassages(body), []passageSelection{{2, 4, "Responsibility"}})
	if err != nil || len(rows) != 3 {
		t.Fatal(rows, err)
	}
	for i, c := range rows {
		if c.FirstLine != i+2 || c.LastLine != c.FirstLine {
			t.Fatal(c)
		}
	}
}

func TestPostingParagraphSeparatesIndependentCriteriaOnTheOriginalLine(t *testing.T) {
	const text = "## Role overview\nBuild tools in C#. Add repeatable tests for duplicate records. Test Redis invalidation. Experience developing tools in C# is required.\n\nNice to have\n- Familiarity with SQL."
	passages := reviewPassages(text)
	got, err := employerCriteria(passages, []passageSelection{{2, 4, "Responsibility"}, {5, 5, "Published qualification"}})
	if err != nil || len(got) != 5 {
		t.Fatal(got, err)
	}
	for i, want := range []string{"Build tools in C#.", "Add repeatable tests for duplicate records.", "Test Redis invalidation.", "Experience developing tools in C# is required.", "Familiarity with SQL."} {
		line := 2
		if i == 4 {
			line = 5
		}
		if got[i].Text != want || got[i].FirstLine != line || got[i].LastLine != line {
			t.Fatalf("criterion %d: %+v", i, got[i])
		}
	}
	if got[3].Category != "Published qualification" || got[4].Category != "Published preference" {
		t.Fatal(got)
	}
	if physical := (postingSnapshot{Text: text}).SourceLines(); len(physical) != 4 || physical[1].Text != strings.Split(text, "\n")[1] {
		t.Fatal("the source display must retain the pasted paragraph", physical)
	}
}

func TestPostingParagraphPreservesAnAlternativeAndContext(t *testing.T) {
	const text = "Candidates must have a computing degree. Experience building production tools may substitute for the degree. You will maintain Node.js services."
	got := reviewPassages(text)
	if len(got) != 2 || got[0].Text != "Candidates must have a computing degree. Experience building production tools may substitute for the degree." || got[1].Text != "You will maintain Node.js services." {
		t.Fatal(got)
	}
	for _, text := range []string{"Help Acme Inc. Build and Test teams compare reports.", "Benefits\nBuild community. Support local charities."} {
		if got := reviewPassages(text); len(got) != len(postingPassages(text)) {
			t.Fatal(got)
		}
	}
}

func TestEquivalentQualificationAcrossPostingLines(t *testing.T) {
	const degree = "A bachelor's degree in computer science."
	for _, alternative := range []string{
		"Documented work tuning Oracle Database queries can substitute for the degree.",
		"We accept relevant industry experience in lieu of a degree.",
		"Documented industry experience can substitute for a degree in computer science.",
		"Relevant technical experience may be accepted instead.",
	} {
		for _, marker := range []string{"", "- "} {
			for _, section := range []string{"Qualifications", "Nice to have"} {
				body := section + "\n- " + degree + "\n" + marker + alternative + "\n- Experience building Kubernetes operators."
				rows, err := employerCriteria(postingPassages(body), nil)
				if err != nil || len(rows) != 2 || rows[0].FirstLine != 2 || rows[0].LastLine != 3 || rows[0].Text != degree+"\n"+alternative || rows[1].FirstLine != 4 || rows[1].Text != "Experience building Kubernetes operators." {
					t.Errorf("%q: %+v, %v", body, rows, err)
				}
			}
		}
	}
}

func TestExamplesBelongToTheirParentQualification(t *testing.T) {
	const tools = "Experience investigating duplicate records using data stores such as:"
	cases := []string{
		"Qualifications\n- " + tools + "\n  - Oracle Database\n  - Redis\n  - PostgreSQL\n- Production Kubernetes experience is required.",
		"Qualifications\n- " + tools + "\n- Oracle Database\n- Redis\n- PostgreSQL\n- Production Kubernetes experience is required.",
		"Qualifications\n" + tools + "\n- Oracle Database\n- Redis\n- PostgreSQL\n- Production Kubernetes experience is required.",
		postingHTML("<h2>Qualifications</h2><ul><li>" + tools + "<ul><li>Oracle Database</li><li>Redis</li><li>PostgreSQL</li></ul></li><li>Production Kubernetes experience is required.</li></ul>"),
	}
	for _, body := range cases {
		rows, err := employerCriteria(postingPassages(body), nil)
		if err != nil || len(rows) != 2 || rows[0].Text != tools+"\nOracle Database\nRedis\nPostgreSQL" || rows[0].FirstLine != 2 || rows[0].LastLine != 5 || rows[1].FirstLine != 6 {
			t.Errorf("%q: %+v, %v", body, rows, err)
		}
	}
}

func TestIndependentQualificationsRemainSeparate(t *testing.T) {
	for _, continuation := range []string{
		"Experience tuning Oracle databases is also required.",
		"Experience implementing replacement equipment is required.",
		"An industry certification can substitute for a security clearance.",
		"A professional license can substitute for a degree in electrical engineering.",
		"Experience replacing a database instead of upgrading it.",
	} {
		rows, err := employerCriteria(postingPassages("Qualifications\n- A bachelor's degree in computer science.\n- "+continuation), nil)
		if err != nil || len(rows) != 2 || rows[1].Text != continuation {
			t.Fatal(rows, err)
		}
	}
}
