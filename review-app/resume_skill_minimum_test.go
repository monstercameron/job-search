package main

import (
	"slices"
	"strings"
	"testing"
)

func TestMinimumSkillWording(t *testing.T) {
	const languages = "Knowledge of at least two of the following: Go, Golang, C#, Java, Rust."
	for _, tc := range []struct {
		group, body, status string
		count               int
	}{
		{languages, "Built a C# tool.\nSkills: Golang.", "alias", 2},
		{languages, "Go, Golang, Go.", "partial", 1},
		{languages, "Skills: C#, Go.\nNo experience with Rust or Java.", "exact", 2},
		{languages, "Used JavaScript.", "missing", 0},
		{"At least 2 of Go/Golang, Java, or Rust", "Built a Java service in a Go environment.", "exact", 2},
		{"Both of the following: Node.js, C++.", "Used Node.js and C#.", "partial", 1},
		{"All of Go, C# and SQL", "Used Go and SQL.", "partial", 2},
		{"More than two of Go, Java, Rust.", "Used Go and Java.", "partial", 2},
		{"No fewer than two of Go, Java, Rust.", "Used Go and Java.", "exact", 2},
		{"Two or more of these languages: C/C++, Java, Go.", "Built C++ code and C libraries.", "partial", 1},
		{"Two of the following languages: C/C++, Java, Go.", "Built C++ and Go tools.", "exact", 2},
		{"Two of the following: C++, Go (Golang), Rust.", "Used Golang and C++.", "alias", 2},
		{"At least two of the following: AWS, Amazon Web Services, Go.", "Used AWS and Amazon Web Services.", "partial", 1},
	} {
		ev := matchRequirement(evidenceLines(tc.body), tc.group)
		if ev.Count == nil || ev.Status != tc.status || ev.Count.Minimum < 2 || len(ev.Count.Matched) != tc.count || len(ev.Lines) != tc.count {
			t.Errorf("%q in %q: %+v", tc.group, tc.body, ev)
		}
	}
	for _, text := range []string{
		"Up to two of these languages: Go, Java, Rust.",
		"Not more than two of the following: Go, Java, Rust.",
		"One or two of the following: Go, Java, Rust.",
		"2–3 of these languages: Go, Java, Rust.",
		"Two of the following: two years of Go, three years of Java.",
		"At least two of: Go, Java, or equivalent.",
		"Knowledge of two of: Go, C/C++, C++.",
		"At least two of: Rust, C#, or another language.",
	} {
		if got := matchRequirement(evidenceLines("Built Go, C++ and Java applications."), text); got.Count != nil || got.Found() {
			t.Errorf("wording check should defer on %q: %+v", text, got)
		}
	}
}

func TestCountedSkillGroupSourcesAndOpening(t *testing.T) {
	const head = "Experience with at least two of the following languages:"
	rows, err := employerCriteria(postingPassages("Qualifications\n- "+head+"\n  - Go\n  - C#\n  - Rust\n- Experience using SQL."), nil)
	if err != nil || len(rows) != 2 || rows[0].FirstLine != 2 || rows[0].LastLine != 5 {
		t.Fatal(rows, err)
	}
	g := rows[0]
	if got := summaryOnlySkills(rows, evidenceLines("Used Go."), "Built a C# tool."); !slices.Equal(got, []string{g.Text}) {
		t.Fatal(got)
	}
	saved := map[string]string{"skills_required": head + "\n- Go\n- C#\n- Rust\nSQL"}
	appendResumeTerms(saved, []requirementIn{{Name: "Golang", Required: true}, {Name: "Rust", Required: true}})
	req := recordedSkillPhrases(saved["skills_required"])
	report := analyzeResume("Built Go and C# tools.", saved["skills_required"], "", ProfilePage{})
	if len(req) != 2 || report.RequiredTotal != 2 || report.RequiredFound != 1 {
		t.Fatal(req, report)
	}
	partial := analyzeResume(skillContextFixture, "Two of Go, Kubernetes, Kafka, Rust", "", ProfilePage{})
	item := partial.Requirements[0]
	if item.Count == nil || !slices.Equal(item.Count.Matched, []string{"Go"}) || item.Status != "partial" || !slices.Contains(item.ContextFields, "candidate name") {
		t.Fatal(item)
	}
}

func TestCountedQualificationUsesDistinctCitedProfessionalOptions(t *testing.T) {
	group := postingCriterion{ID: "R1", Category: "Published qualification", Text: "Knowledge of at least two of: Go, Golang, Oracle, Redis."}
	blocks := []pdfEvidenceItem{{ID: "L1", Text: "Oracle", ContextField: "employer"}, {ID: "L2", Text: "Built Go services in Golang."}, {ID: "L3", Text: "Cached reports in Redis."}}
	for _, tc := range []struct {
		status  string
		ids     []string
		valid   bool
		matched int
	}{
		{"shown", []string{"L1", "L2"}, false, 0}, {"shown", []string{"L2"}, false, 0}, {"partial", []string{"L2"}, true, 1},
		{"shown", []string{"L2", "L3"}, true, 2}, {"partial", []string{"L2", "L3"}, true, 2}, {"not_shown", nil, true, 0},
	} {
		v := blindVerdict{Criteria: []criterionAssessment{{ID: group.ID, Status: tc.status, EvidenceIDs: tc.ids, Explanation: "Assessment."}}}
		err := v.checkCriteria([]postingCriterion{group}, blocks)
		if (err == nil) != tc.valid {
			t.Fatal(tc, v, err)
		}
		if tc.valid && (v.Criteria[0].Status != tc.status || len(v.Criteria[0].Count.Matched) != tc.matched) {
			t.Fatal(tc, v)
		}
	}
}

func TestCountedAlternativesKeepYearsAndOriginalPriority(t *testing.T) {
	const group = "At least two of: Go, Java, Rust"
	job := map[string]string{"skills_preferred": group}
	s := buildPipelineSource(ProfilePage{}, "", job, nil, requirementIn{Name: "Golang", Years: 5}, requirementIn{Name: "Rust"})
	if len(s.Brief.Criteria) != 2 {
		t.Fatal(s.Brief.Criteria)
	}
	rows := []criterionAssessment{}
	for i := range s.Brief.Criteria {
		c := &s.Brief.Criteria[i]
		if c.Category != "Preferred skill" {
			t.Fatal(c)
		}
		if c.GroupText != "" {
			if c.GroupText != group || c.Years != 5 {
				t.Fatal(c)
			}
			rows = append(rows, criterionAssessment{Criterion: c, Status: "partial"})
		} else {
			rows = append(rows, criterionAssessment{Criterion: c, Status: "shown", Count: &skillCountEvidence{Minimum: 2, Matched: []string{"Go", "Java"}}})
		}
	}
	checkGroupedDurations(rows)
	for _, row := range rows {
		if row.Criterion.GroupText == "" && (row.Status != "partial" || !strings.Contains(row.Explanation, "minimum")) {
			t.Fatal(rows)
		}
	}
}
