package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestOptimizerEvidence(t *testing.T) {
	p := ProfilePage{F: map[string]string{"target_roles": "Scala developer", "accuracy_notes": "Do not claim Rust"},
		Skills: []ProfileEntry{{Title: "Redis", OnResume: true}, {Title: "Fortran", OnResume: false}, {Title: "No experience with Scala", OnResume: true}}}
	body := "Shipped services on Amazon Web Services.\nDeveloped in JavaScript and C++.\nManaged CI/CD.\nUsed Python.\nhttps://example.test/fortran\nrust@example.test"
	r := analyzeResume(body, "AWS;Java;C;CI;CI/CD;JavaScript and SQL;Python or Go;Redis;Fortran;Rust;Scala;AWS", "C++;C#", p)
	if r.RequiredTotal != 11 || r.RequiredFound != 4 || r.PreferredTotal != 2 || r.PreferredFound != 1 {
		t.Fatalf("counts %+v", r)
	}
	want := []string{"alias", "missing", "missing", "exact", "exact", "partial", "exact", "profile", "missing", "missing", "missing", "exact", "missing"}
	for i, item := range r.Requirements {
		if item.Status != want[i] {
			t.Errorf("%s = %s, want %s", item.Requirement, item.Status, want[i])
		}
	}
	if r.Requirements[0].Lines[0].Line != "Shipped services on Amazon Web Services." || r.Requirements[5].Unmatched[0] != "SQL" || r.Requirements[7].ProfileLines[0].Line != "Redis" {
		t.Fatal("missing source evidence")
	}
	for _, example := range []struct{ term, text, status string }{
		{"Azure and Python", "Deployed to Azure.\nUsed Python.", "exact"},
		{"CI/CD", "Implemented CI alone.", "missing"},
		{"AWS or SQL", "Amazon Web Services.\nUsed SQL.", "exact"},
		{"AWS", "AWS engineering.\nAmazon Web Services.", "exact"},
		{"Java", "JavaScript", "missing"}, {"C", "C++ and C#", "missing"},
		{"AWS", "I have no experience with AWS.", "missing"},
	} {
		if got := matchRequirement(evidenceLines(example.text), example.term); got.Status != example.status {
			t.Errorf("%s in %q: %+v", example.term, example.text, got)
		}
	}
}

func TestOptimizerPreviewAndMCP(t *testing.T) {
	cs := setupApplyTest(t)
	if _, err := testDB.Exec("DELETE FROM job_requirements WHERE job_id=7"); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec("INSERT INTO job_requirements(job_id,kind,name,required) VALUES(7,'platform','Kubernetes',0),(7,'tool','Salesforce',1)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { testDB.Exec("DELETE FROM job_requirements WHERE job_id=7") })
	body := "Used Python on Amazon Web Services.\nRan clusters with K8s."
	form := url.Values{"job_id": {"7"}, "content": {body}}
	r := httptest.NewRequest("POST", "http://127.0.0.1:8080/resume-preview", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "http://127.0.0.1:8080")
	w := httptest.NewRecorder()
	http.DefaultServeMux.ServeHTTP(w, r)
	for _, v := range []string{"Draft résumé review", "Required 2 of 4", "Preferred 1 of 1", "Equivalent wording found", "Ran clusters with K8s.", "Found in your profile only"} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), v) {
			t.Fatalf("preview %d missing %v", w.Code, v)
		}
	}
	m := callTool(t, cs, "compare_resume", map[string]any{"job_id": 7, "resume": body})
	e := m["evidence"].(map[string]any)
	if e["required_found"] != float64(2) || e["preferred_found"] != float64(1) {
		t.Fatalf("MCP evidence: %+v", e)
	}
	var n int
	if err := testDB.QueryRow("SELECT count(*) FROM application_documents WHERE content=?", body).Scan(&n); err != nil || n != 0 {
		t.Fatal("preview wrote a document", n, err)
	}
}

func TestResumeHeadingCaseAndContact(t *testing.T) {
	draft := strings.NewReplacer("Alex Rivera", "ALEX RIVERA", "EXPERIENCE", "Experience:", "SKILLS", "Technical Skills").Replace(goodResume)
	c := checkResume(draft, ProfilePage{}, "", "")
	if !c.OK {
		t.Fatal(c.Errors)
	}
	if tips := resumeTips(draft); len(tips) != 1 || !strings.Contains(tips[0], "passed") {
		t.Fatal(tips)
	}
}

func TestSerialAlternativesCountAsOneSkillRequirement(t *testing.T) {
	report := analyzeResume("Built interfaces with Vue.", "React, Vue, or Angular; C++", "", ProfilePage{})
	if report.RequiredTotal != 2 || report.RequiredFound != 1 || report.Requirements[0].Status != "exact" {
		t.Fatalf("incorrect alternatives: %+v", report)
	}
}
