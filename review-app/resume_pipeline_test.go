package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func pipelineFixture() (pipelineSource, authoredDraft) {
	p := ProfilePage{F: map[string]string{"name": "Sam Example", "email": "sam@example.test", "phone": "555-010-1000", "salary_floor": "secret-compensation"},
		Notes:      []string{"Current pay is a private-test-value.", "Use precise job titles."},
		Experience: []ProfileEntry{{Title: "Engineer", Org: "Pine Works", Start: "2021-03", OnResume: true, Bullets: "Built Go services for warehouse teams.\nAdded integration tests to the API."}, {Title: "Private role", Bullets: "excluded-marker", OnResume: false}},
		Projects:   []ProfileEntry{{Title: "Shelf Index", Bullets: "Built a catalog in SQLite.", OnResume: true}},
		Skills:     []ProfileEntry{{Title: "Tools", Bullets: "Go, SQL", OnResume: true}, {Title: "Private answers", Bullets: "private-answer", OnResume: false}}}
	base := "Sam Example\nEngineer | Cloud\nsam@example.test | 555-010-1000\nSUMMARY\nBuilds inventory systems.\nEXPERIENCE\nEngineer, Pine Works | Mar 2021 – Present\n- Designed a replay tool for operators.\nSKILLS\nGo, SQL"
	s := buildPipelineSource(p, base, map[string]string{"title": "API Engineer", "company": "Birch", "skills_required": "Go; SQL", "notes": "private-employer-note"}, nil)
	find := func(text string) resumeFact {
		for _, f := range s.Brief.Facts {
			if strings.Contains(f.Text, text) {
				return f
			}
		}
		panic("missing fixture fact " + text)
	}
	role, project, skills := find("Built Go services"), find("catalog in SQLite"), find("Tools:")
	d := authoredDraft{[]authoredLine{{"headline", "Software Engineer", []string{role.ID}}, {"summary", "Builds warehouse services in Go.", []string{role.ID}}, {role.Group, "Built Go services for warehouse teams.", []string{role.ID}}, {project.Group, "Built a catalog in SQLite.", []string{project.ID}}, {"skills", "Tools: Go, SQL", []string{skills.ID}}}}
	return s, d
}

func TestPipelineSourcesAndGrounding(t *testing.T) {
	s, d := pipelineFixture()
	b, _ := json.Marshal(s.Brief)
	body := string(b)
	for _, private := range []string{"sam@example", "555-010", "excluded-marker", "private-answer", "private-employer-note", "secret-compensation", "private-test-value"} {
		if strings.Contains(body, private) {
			t.Errorf("leaked %s", private)
		}
	}
	if !strings.Contains(body, "replay tool") || len(s.Header) != 2 || s.Header[0] != "Sam Example" {
		t.Fatalf("saved base evidence/contact selection: %#v", s.Header)
	}
	if _, problems := composeDraft(s, d); len(problems) != 0 {
		t.Fatal(problems)
	}
	d.Lines[2].Sources = d.Lines[3].Sources
	if _, problems := composeDraft(s, d); len(problems) == 0 {
		t.Fatal("accepted project evidence for employment claim")
	}
	d.Lines[2] = authoredLine{d.Lines[2].Group, "Reduced latency by 90%.", d.Lines[0].Sources}
	if _, problems := composeDraft(s, d); !strings.Contains(strings.Join(problems, "\n"), "numeric claim 90%") {
		t.Fatal("accepted unsupported number")
	}
}

func TestProjectURLIsRenderedLocally(t *testing.T) {
	s, d := pipelineFixture()
	p := s.Profile
	const link = "https://portfolio.test/shelf-index"
	p.Projects[0].URL = link
	p.F["website"] = "https://portfolio.test"
	for _, tc := range []struct {
		base     string
		wantLink bool
	}{{"", true}, {"PROJECTS\nShelf Index\n- Built a catalog in SQLite.", false}, {"PROJECTS\nShelf Index | " + link + "\n- Built a catalog in SQLite.", true}} {
		base := tc.base
		if base != "" {
			base = p.F["name"] + "\n" + p.F["email"] + "\n" + base
		}
		source := buildPipelineSource(p, base, s.Brief.Posting, nil)
		model, _ := json.Marshal(source.Brief)
		if strings.Contains(string(model), link) || strings.Contains(string(model), "shelf-index") {
			t.Fatal("project URL reached the writer")
		}
		output, issues := composeDraft(source, d)
		if len(issues) > 0 {
			t.Fatal(issues)
		}
		if strings.Contains(output, link) != tc.wantLink || strings.Contains(output, "[private]") || strings.Contains(output, "[project link]") {
			t.Fatal("link or redaction marker rendered incorrectly")
		}
		reviewBody := source.reviewerText("Shelf Index\n2024 | " + link + "\n" + link + "\nBuilt a catalog in SQLite.")
		if strings.Contains(reviewBody, link) || strings.Contains(reviewBody, "[project link]") || !strings.Contains(reviewBody, "2024\n") || !strings.Contains(reviewBody, "Built a catalog in SQLite.") {
			t.Fatal("review text must retain the project dates and description without link placeholders")
		}
	}
}

func TestWriterCanLeadWithTheProjectMostRelevantToTheJob(t *testing.T) {
	s, d := pipelineFixture()
	s.Brief.Groups = append(s.Brief.Groups, resumeGroup{"projects2", "PROJECTS", "Delivery Monitor"})
	s.fact("projects2", "Tracked deliveries with Go.")
	monitor := s.Brief.Facts[len(s.Brief.Facts)-1]
	d.Lines = append([]authoredLine{{monitor.Group, monitor.Text, []string{monitor.ID}}}, d.Lines...)
	text, issues := composeDraft(s, d)
	first, second := strings.Index(text, "\nDelivery Monitor\n"), strings.Index(text, "\nShelf Index\n")
	if len(issues) != 0 || first < 0 || second <= first {
		t.Fatal("rendered project order did not follow the tailored draft", issues)
	}
}

func fixtureAssessments(s pipelineSource, in any) []criterionAssessment {
	items := in.(map[string]any)["pdf_items"].([]pdfEvidenceItem)
	var skillID string
	for _, item := range items {
		if item.Text == "Tools: Go, SQL" {
			skillID = item.ID
		}
	}
	var out []criterionAssessment
	for _, c := range s.Brief.Criteria {
		out = append(out, criterionAssessment{ID: c.ID, Status: "shown", EvidenceIDs: []string{skillID}, Explanation: "The skills line names this technology."})
	}
	return out
}

func TestAdversarialRevisionAndExactArtifacts(t *testing.T) {
	s, d := pipelineFixture()
	var roles []string
	round := 0
	run, err := runWithIdenticalFirstDrafts(context.Background(), s, nil, nil, func(_ context.Context, role string, in, out any) error {
		roles = append(roles, role)
		encoded, _ := json.Marshal(in)
		payload := string(encoded)
		switch role {
		case "writer":
			round++
			if round == 2 {
				if !strings.Contains(payload, "Explain the API") {
					t.Fatal("writer did not get revision feedback")
				}
				d.Lines[2].Text = "Built warehouse services in Go."
			}
			*out.(*authoredDraft) = d
		case "opening_editor":
			*out.(*openingDecision) = openingDecision{Choice: "headline_and_summary", Reason: "The opening explains the warehouse context."}
		case "fact_reviewer", "hiring_reviewer":
			for _, forbidden := range []string{"sam@example", "555-010", "previous_draft", "Explain the API", "claim_sources"} {
				if strings.Contains(payload, forbidden) {
					t.Fatalf("%s got nonblind input: %s", role, forbidden)
				}
			}
			if !strings.Contains(payload, "pdf_body") || !strings.Contains(payload, "verified_exports") || !strings.Contains(payload, "docx_bytes") || !strings.Contains(payload, "txt_bytes") {
				t.Fatal("reviewer missing the shared reviewed text or confirmed export formats")
			}
			v := blindVerdict{Decision: "approve", Findings: []reviewFinding{}, Gaps: []string{"No evidence of Kafka"}}
			if round == 1 && role == "hiring_reviewer" {
				v = blindVerdict{Decision: "revise", Findings: []reviewFinding{{"revise", "Built Go services", "Explain the API", "Use the supported warehouse example."}}, Gaps: []string{}}
			}
			if role == "hiring_reviewer" {
				v.Criteria = fixtureAssessments(s, in)
			}
			*out.(*blindVerdict) = v
		}
		return nil
	})
	if err != nil || run.Report.Status != "approved" || len(run.Report.Rounds) != 2 {
		t.Fatalf("run: %+v %v", run.Report, err)
	}
	if !reflect.DeepEqual(roles, []string{"writer", "opening_editor", "fact_reviewer", "hiring_reviewer", "writer", "opening_editor", "fact_reviewer", "hiring_reviewer"}) {
		t.Fatal(roles)
	}
	firstPDF := run.Report.Rounds[0].PDFSHA
	second := fmt.Sprintf("%x", sha256.Sum256(run.PDF))
	if !strings.Contains(string(run.PDF), "11.5 Tf") {
		t.Fatal("short résumé did not use the more legible type setting")
	}
	if firstPDF == second || run.Report.Rounds[1].PDFSHA != second || len(run.Report.Facts) == 0 {
		t.Fatal("unbound approval")
	}
	dir := t.TempDir()
	r := pipelineRecord{ID: "20261203T120000Z-0123456789abcdef", JobID: 1, Report: run.Report}
	if err := storePipelineRecord(dir, &r, run, s.Header[0]); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{"pdf", "docx", "txt"} {
		if _, b, err := pipelineFile(dir, 1, r.ID, ext); err != nil || len(b) == 0 {
			t.Fatalf("download %s: %v", ext, err)
		}
	}
	verifyReviewedUploadSelection(t, dir, r)
	altered := run
	altered.Text += "\nUnreviewed claim"
	badText := r
	badText.ID = "20261203T125900Z-0123456789abcdef"
	if err := storePipelineRecord(dir, &badText, altered, s.Header[0]); err == nil {
		t.Fatal("published plain text that differs from the reviewed content")
	}
	partial := r
	partial.ID = "20261203T130000Z-0123456789abcdef"
	partial.Report.Rounds = append([]pipelineRound(nil), r.Report.Rounds...)
	partial.Report.Rounds[len(partial.Report.Rounds)-1].HiringReview = nil
	if err := storePipelineRecord(dir, &partial, run, s.Header[0]); err == nil {
		t.Fatal("published an artifact without two approvals")
	}
	if _, _, err := pipelineFile(dir, 2, r.ID, "pdf"); err == nil {
		t.Fatal("returned another job's file")
	}
	if _, _, err := pipelineFile(dir, 1, "../"+r.ID, "pdf"); err == nil {
		t.Fatal("invalid path accepted")
	}
	if err := os.WriteFile(filepath.Join(pipelineDirectory(dir, 1), r.ID, r.Files["pdf"]), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := pipelineFile(dir, 1, r.ID, "pdf"); err == nil {
		t.Fatal("served modified PDF")
	}
	if _, err := chooseResumeUpload(dir, r, uploadInput{Accept: ".pdf"}); err == nil {
		t.Fatal("recommended a modified file")
	}
}

func TestPipelineWithholdsFailedDrafts(t *testing.T) {
	for _, kind := range []string{"rejected", "failed", "contradictory", "uncited"} {
		t.Run(kind, func(t *testing.T) {
			s, d := pipelineFixture()
			writes := 0
			r, err := runWithIdenticalFirstDrafts(context.Background(), s, nil, nil, func(_ context.Context, role string, in any, out any) error {
				if role == "writer" {
					writes++
					if kind == "uncited" {
						d.Lines[1].Sources = nil
					}
					*out.(*authoredDraft) = d
					return nil
				}
				if role == "opening_editor" {
					*out.(*openingDecision) = openingDecision{Choice: "headline_and_summary", Reason: "The summary connects this candidate’s work across roles."}
					return nil
				}
				if kind == "failed" {
					return errors.New("review unavailable")
				}
				if kind == "uncited" {
					t.Fatal("unvalidated draft reached reviewer")
				}
				v := blindVerdict{Decision: "revise", Findings: []reviewFinding{{"blocker", "quote", "unsupported", "remove it"}}, Gaps: []string{}}
				if kind == "contradictory" {
					v.Decision = "approve"
				}
				if role == "hiring_reviewer" {
					v.Criteria = fixtureAssessments(s, in)
				}
				*out.(*blindVerdict) = v
				return nil
			})
			if r.Text != "" || len(r.PDF) > 0 || r.Report.Status == "approved" {
				t.Fatal("released an unapproved draft")
			}
			if kind == "rejected" && (len(r.Report.Rounds) != 3 || r.Report.Rounds[2].UnchangedFrom != 1 || r.Report.Rounds[1].Review.Decision != "revise") {
				t.Fatal("unresolved objections were lost on an unchanged résumé")
			}
			if kind == "failed" || kind == "contradictory" {
				if err == nil {
					t.Fatal("missing error")
				}
			} else if err != nil || writes != 3 {
				t.Fatalf("bounded retry %d: %v", writes, err)
			}
		})
	}
}

func TestPDFReviewTextKeepsPunctuationAndOrder(t *testing.T) {
	txt := "River Example\nEngineer\nriver@example.test\nSUMMARY\nBuilds Go tools.\nEXPERIENCE\nEngineer, Lab | Jan 2021 – Present\n- Checked C# (SDK) and C++ paths with a backslash \\ and curly “quotes”.\nSKILLS\nLanguages: Go, C#"
	pdf, err := resumePDF(txt, "Test", "River")
	if err != nil {
		t.Fatal(err)
	}
	got, err := extractResumePDF(pdf, true, expectedResumeLinks(txt))
	if err != nil {
		t.Fatal(err)
	}
	if comparableResume(got) != expectedResumeText(txt) {
		t.Fatal(got)
	}
}

func TestTimedOutHiringReviewKeepsCompletedPasses(t *testing.T) {
	for _, mode := range []string{"recovers", "times out twice", "parent canceled", "other error"} {
		t.Run(mode, func(t *testing.T) {
			s, d := pipelineFixture()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := map[string]int{}
			retries := 0
			var firstPDF string
			run, err := runWithIdenticalFirstDrafts(ctx, s, nil, func(_ int, role string) {
				if role == "hiring_reviewer_retry" {
					retries++
				}
			}, func(_ context.Context, role string, in, out any) error {
				calls[role]++
				switch role {
				case "writer":
					*out.(*authoredDraft) = d
				case "opening_editor":
					*out.(*openingDecision) = openingDecision{Choice: "headline_and_summary", Reason: "The summary describes relevant warehouse experience."}
				case "fact_reviewer":
					*out.(*blindVerdict) = blindVerdict{Decision: "approve", Gaps: []string{}, Findings: []reviewFinding{}}
				case "hiring_reviewer":
					body := in.(map[string]any)["pdf_body"].(string)
					if calls[role] == 1 {
						firstPDF = body
					} else if body != firstPDF {
						t.Fatal("review retry received a different artifact")
					}
					if mode == "other error" {
						return errors.New("invalid structured response")
					}
					if mode == "parent canceled" {
						cancel()
					}
					if mode != "recovers" || calls[role] == 1 {
						return fmt.Errorf("model: %w", context.DeadlineExceeded)
					}
					*out.(*blindVerdict) = blindVerdict{Decision: "approve", Gaps: []string{}, Findings: []reviewFinding{}, Criteria: fixtureAssessments(s, in)}
				}
				return nil
			})
			want := 1
			if mode == "recovers" || mode == "times out twice" {
				want = 2
			}
			if calls["writer"] != 1 || calls["fact_reviewer"] != 1 || calls["hiring_reviewer"] != want || retries != want-1 {
				t.Fatal(calls, retries)
			}
			if mode == "recovers" {
				if err != nil || run.Report.Status != "approved" || len(run.PDF) == 0 {
					t.Fatal(err, run.Report.Status)
				}
			} else if err == nil || run.Report.Status == "approved" || len(run.PDF) != 0 {
				t.Fatal("published without a hiring verdict", err)
			}
		})
	}
}
