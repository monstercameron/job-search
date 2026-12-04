package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

const skillContextFixture = `Taylor Rust
Data Engineer
java@example.test | Go, Oklahoma | portfolio.example.test/kubernetes
EXPERIENCE
Data Analyst
Oracle
Jan 2020 - Dec 2023
- Reconciled depot records with SQL.
PROJECTS
Redis Monitor
- Built a command-line tool to flag duplicate records.
EDUCATION
Kafka University
Bachelor of Arts in History
May 2019
SKILLS
Languages: C#, Go`

func TestResumeSkillsRequireProfessionalWording(t *testing.T) {
	p := ProfilePage{Projects: []ProfileEntry{{Title: "Redis Monitor", OnResume: true}}}
	report := analyzeResume(skillContextFixture, "Rust; Oracle; Redis; Kubernetes; Kafka; Java; SQL; C#; Go", "", p)
	if report.RequiredFound != 3 {
		t.Errorf("got %d matches; only SQL, C# and Go appear in the work or skills", report.RequiredFound)
	}
	for _, x := range report.Requirements {
		if x.Requirement == "Go" && (len(x.Lines) == 0 || x.Lines[0].Line != "Languages: C#, Go") {
			t.Fatal("used contact location as proof", x)
		}
		if x.Requirement == "Redis" && x.Status != "missing" {
			t.Fatal("project name alone is not product experience", x)
		}
	}
	b, _ := json.Marshal(report)
	for _, personal := range []string{"Taylor Rust", "java@example.test", "portfolio.example.test"} {
		if strings.Contains(string(b), personal) {
			t.Errorf("returned private contact text: %s", personal)
		}
	}
}

func TestOnlyProfessionalSkillInOpeningMustSurvive(t *testing.T) {
	s, draft := pipelineFixture()
	for i := range s.Brief.Groups {
		if s.Brief.Groups[i].Section == "PROJECTS" {
			s.Brief.Groups[i].Heading = "SQLite Catalog"
		}
	}
	s.Brief.Criteria = []postingCriterion{{ID: "R1", Category: "Required skill", Text: "SQLite"}}
	for i := range draft.Lines {
		switch draft.Lines[i].Group {
		case "summary":
			draft.Lines[i].Text = "Built a catalog in SQLite."
		case "projects1":
			draft.Lines[i].Text = "Indexed catalog entries."
		}
	}
	body, _ := composeDraft(s, draft)
	result, err := compareOpenings(t.Context(), nil, s, draft, body, true)
	if err != nil || !slices.Equal(result.SummaryOnlySkills, []string{"SQLite"}) {
		t.Fatal(result, err)
	}
}

func TestSkillContextLabelsAndProfessionalCitations(t *testing.T) {
	p := ProfilePage{Skills: []ProfileEntry{{Title: "Platforms", Bullets: "Redis", OnResume: true}}}
	check := analyzeResume(skillContextFixture, "Rust; Oracle; Redis; Kubernetes; Kafka; Java; SQL and Redis", "", p)
	for i, want := range []string{"candidate name", "employer", "project name", "contact details", "school", "contact details", "project name"} {
		item := check.Requirements[i]
		if !slices.Equal(item.ContextFields, []string{want}) {
			t.Fatalf("%s: context %v", item.Requirement, item.ContextFields)
		}
		if item.Requirement == "Redis" && (item.Status != "profile" || len(item.ProfileLines) != 1) {
			t.Fatal(item)
		}
		if item.Requirement == "SQL and Redis" && (item.Status != "partial" || len(item.Lines) != 1 || len(item.ProfileLines) != 1) {
			t.Fatal(item)
		}
	}
	positive := strings.Replace(skillContextFixture, "- Reconciled depot records with SQL.", "- Queried Oracle with SQL and archived duplicate records in Redis.", 1)
	check = analyzeResume(positive, "Oracle; Redis; SQL", "", p)
	for _, item := range check.Requirements {
		if !item.Found() || len(item.ContextFields) != 0 || !strings.HasPrefix(item.Lines[0].Line, "Queried Oracle") {
			t.Fatal(item)
		}
	}
}

func TestProfessionalWordingInExcerptsLinksAndCaveats(t *testing.T) {
	for _, tc := range []struct{ body, term, want string }{
		{"Used SQL; no experience with Rust or Redis.", "SQL", "exact"},
		{"Used SQL; no experience with Rust or Redis.", "Redis", "missing"},
		{"No prior experience with Rust. Shipped C# services.", "C#", "exact"},
		{"Built Go services, but not Rust libraries.", "Rust", "missing"},
		{"Built Go services, but not Rust libraries.", "Go", "exact"},
		{"Deployed to Amazon Web Services; never used Oracle.", "AWS", "alias"},
		{"Built tools in ASP.NET/C# and Node.js/Express.", "C#", "exact"},
		{"Built tools in ASP.NET/C# and Node.js/Express.", "Node.js", "exact"},
		{"Built dashboards with Socket.IO.", "Socket.IO", "exact"},
		{"Reviewed the query in portfolio.example.test/kubernetes and fixed the SQL join.", "Kubernetes", "missing"},
		{"Reviewed the query in portfolio.example.test/kubernetes and fixed the SQL join.", "SQL", "exact"},
		{"Read rust.example.test and created SQL fixtures.", "Rust", "missing"},
		{"Hands-on Rust development.", "Rust", "exact"},
	} {
		item := analyzeResume(tc.body, tc.term, "", ProfilePage{}).Requirements[0]
		if item.Status != tc.want {
			t.Errorf("%q in %q: %s, want %s", tc.term, tc.body, item.Status, tc.want)
		}
	}
}

func TestSkillReviewRequestsRealEvidenceOnTheExactExport(t *testing.T) {
	blocks := criterionQuoteBlocks(skillContextFixture, skillContextFixture)
	var employer, work, school string
	for _, b := range blocks {
		switch b.Text {
		case "Oracle":
			employer = b.ID
			if b.ContextField != "employer" {
				t.Fatal(b)
			}
		case "Kafka University":
			school = b.ID
			if b.ContextField != "school" {
				t.Fatal(b)
			}
		case "Reconciled depot records with SQL.":
			work = b.ID
			if b.ContextField != "" {
				t.Fatal(b)
			}
		}
	}
	if employer == "" || work == "" || school == "" {
		t.Fatal(blocks)
	}
	req := []postingCriterion{{ID: "R1", Category: "Required skill", Text: "Oracle"}, {ID: "R2", Category: "Required skill", Text: "SQL"}}
	for _, citations := range [][]string{{employer}, {employer, work}} {
		calls := 0
		verdict, err := reviewDraft(t.Context(), func(_ context.Context, _ string, in, out any) error {
			calls++
			row := criterionAssessment{ID: "R1", Status: "shown", EvidenceIDs: citations, Explanation: "Cited the employer."}
			if calls == 2 {
				if in.(map[string]any)["assessment_correction"] == nil {
					t.Fatal("no correction")
				}
				row = criterionAssessment{ID: "R1", Status: "not_shown", Explanation: "No evidence of using the database."}
			}
			*out.(*blindVerdict) = blindVerdict{Decision: "approve", Gaps: []string{}, Findings: []reviewFinding{}, Criteria: []criterionAssessment{row, {ID: "R2", Status: "shown", Explanation: "The work example demonstrates SQL.", EvidenceIDs: []string{work, employer}}}}
			return nil
		}, "hiring_reviewer", map[string]any{}, req, blocks)
		if err != nil || calls != 2 || verdict.Criteria[0].Status != "not_shown" || !slices.Equal(verdict.Criteria[1].EvidenceIDs, []string{work}) {
			t.Fatal(verdict, err, calls)
		}
	}
	education := blindVerdict{Criteria: []criterionAssessment{{ID: "R1", Status: "shown", EvidenceIDs: []string{school}, Explanation: "This school is explicitly named."}}}
	if err := education.checkCriteria([]postingCriterion{{ID: "R1", Category: "Education", Text: "Attendance at Kafka University"}}, blocks); err != nil || len(education.Criteria[0].Quotes) != 1 {
		t.Fatal(education, err)
	}
}
func TestReviewerDistinguishesSkillUseFromEmploymentContext(t *testing.T) {
	items := []pdfEvidenceItem{
		{ID: "L1", Text: "Oracle", ContextField: "employer"},
		{ID: "L2", Text: "Reconciled duplicate depot scans with SQL."},
	}
	for _, category := range []string{"Published qualification", "Published preference"} {
		criterion := postingCriterion{ID: "R1", Category: category, Text: "Experience using Oracle databases."}
		assessment := blindVerdict{Criteria: []criterionAssessment{{ID: "R1", Status: "shown", EvidenceIDs: []string{"L1"}, Explanation: "The name appears."}}}
		if err := assessment.checkCriteria([]postingCriterion{criterion}, items); err == nil {
			t.Errorf("accepted an employer name as the only evidence for a %s involving hands-on work", category)
		}
	}
	responsibility := postingCriterion{ID: "D1", Category: "Responsibility", Text: "Trace duplicate depot scans."}
	assessment := blindVerdict{Criteria: []criterionAssessment{{ID: "D1", Status: "shown", EvidenceIDs: []string{"L2", "L1"}, Explanation: "The work example identifies the task and the employer."}}}
	if err := assessment.checkCriteria([]postingCriterion{responsibility}, items); err != nil || !slices.Equal(assessment.Criteria[0].EvidenceIDs, []string{"L2", "L1"}) {
		t.Fatal(assessment, err)
	}
}

func TestSkillDurationUsesTheClauseContainingTheSkill(t *testing.T) {
	criterion := postingCriterion{Text: "Go", Years: 5}
	for _, tc := range []struct {
		quote string
		want  bool
	}{
		{"Used Go for six years; no experience with Rust.", true},
		{"Used Rust for six years; no experience with Go.", false},
		{"Used Rust; not Go for six years.", false},
	} {
		if got := quotesStateSkillYears([]string{tc.quote}, criterion); got != tc.want {
			t.Errorf("duration in %q: got %v, want %v", tc.quote, got, tc.want)
		}
	}
}
