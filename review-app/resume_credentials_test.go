package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestCertificationCoverage(t *testing.T) {
	const term = "AWS Certified Solutions Architect – Associate"
	day, _ := time.Parse(time.DateOnly, "2026-12-03")
	for _, tc := range []struct {
		wording       string
		held, current bool
	}{
		{"Preparing for the " + term + " exam.", false, false},
		{"Professional development: " + term + " exam scheduled.", false, false},
		{"Trained colleagues for the " + term + " exam.", false, false},
		{"Our instructor holds the " + term + " certification.", false, false},
		{"Organizational credentials: " + term, false, false},
		{term + " (expired).", false, false},
		{term + "; expired in August.", false, false},
		{term + ". It expired last August.", false, false},
		{"Certifications: " + term + " (in progress)", false, false},
		{"No " + term + " credential.", false, false},
		{"Earned the " + term + " credential.", true, false},
		{"Certifications: " + term, true, false},
		{"Certifications: " + term + ", Certified Kubernetes Administrator", true, false},
		{"Certifications: " + term + ", pending renewal", false, false},
		{"I currently hold an active " + term + " credential.", true, true},
		{term + " | active", true, true},
		{"Certifications: AWS Certified Solutions Architect - Associate (valid through 2026-12-03)", true, true},
		{term + "; expires on December 4, 2026", true, true},
		{term + " (expires on 2026-12-02)", false, false},
		{term + " (expires December 2027)", true, true},
		{term + " (expires 2026)", false, false},
		{term + " (valid through an undisclosed date)", false, false},
		{"Earned an industry certificate. Studying for " + term + ".", false, false},
	} {
		for _, current := range []bool{false, true} {
			phrase, want := term, tc.held
			if current {
				phrase, want = "Must hold a current "+term+" certification.", tc.current
			}
			review := matchRecordedRequirement(evidenceLines(tc.wording), phrase, nil, day)
			if review.Found() != want || len(review.Lines) != 1 || review.Lines[0].Line != tc.wording || (!want && review.Note == "") {
				t.Errorf("%q/current=%t: %+v (want %t)", tc.wording, current, review, want)
			}
		}
	}
	for _, phrase := range []string{"AWS certification or equivalent cloud experience", "Willing to obtain AWS Certified Solutions Architect within six months", "Experience coaching AWS Certified Solutions Architect candidates", "Industry certification preferred", "Experience with AWS Certificate Manager", "Work with an AWS Certified Solutions Architect"} {
		if c, ok := namedResumeCredential(phrase, nil); ok {
			t.Errorf("routed broader criterion %q to single credential %q", phrase, c.Name)
		}
	}
}

func TestCertificationCitations(t *testing.T) {
	const req = "Must hold a current CKA certification."
	c := []postingCriterion{{ID: "R1", Text: req, Category: "Published qualification"}}
	identifyRecordedCredentials(c, []string{"CKA"})
	if c[0].CredentialName != "CKA" {
		t.Fatal(c)
	}
	day, _ := time.Parse(time.DateOnly, "2026-12-03")
	s, d := pipelineFixture()
	s.Brief.Criteria = c
	const validCredential = "Certifications: CKA (valid through 2028-04-03)"
	s.fact("skills", "Preparing for the CKA exam.")
	study := s.Brief.Facts[len(s.Brief.Facts)-1]
	s.fact("skills", validCredential)
	active := s.Brief.Facts[len(s.Brief.Facts)-1]
	d.Lines = append(d.Lines, authoredLine{"skills", "Certifications: active CKA", []string{study.ID}})
	if _, issues := composeDraft(s, d); !strings.Contains(strings.Join(issues, " "), "claimed certification status") {
		t.Fatal("writer promoted studying to active", issues)
	}
	d.Lines[len(d.Lines)-1].Sources = []string{active.ID}
	if _, issues := composeDraft(s, d); len(issues) > 0 {
		t.Fatal(issues)
	}
	claims := []printedClaim{{ID: "C1", Group: "skills", Text: "Certifications: active CKA"}}
	verdict := blindVerdict{Decision: "approve", ClaimEvidence: []claimEvidence{{ID: "C1", Status: "supported", FactIDs: []string{study.ID}}}}
	if _, err := verdict.resolveDatedEvidence(claims, s.Brief.Facts, missingSourcedQuantity, c, day); err == nil {
		t.Fatal("accepted blind fact review with preparation as evidence")
	}
	verdict.ClaimEvidence[0].FactIDs = []string{active.ID}
	if _, err := verdict.resolveDatedEvidence(claims, s.Brief.Facts, missingSourcedQuantity, c, day); err != nil {
		t.Fatal(err)
	}
	items := []pdfEvidenceItem{{ID: "L1", Text: study.Text}, {ID: "L2", Text: validCredential}, {ID: "L3", Text: "active CKA", ContextField: "employer"}}
	for _, tc := range []struct {
		status, id string
		valid      bool
	}{{"shown", "L1", false}, {"shown", "L2", true}, {"shown", "L3", false}, {"partial", "L1", true}, {"not_shown", "", true}} {
		row := criterionAssessment{ID: "R1", Status: tc.status, Explanation: "Reviewed the printed credential evidence."}
		if tc.id != "" {
			row.EvidenceIDs = []string{tc.id}
		}
		v := blindVerdict{Criteria: []criterionAssessment{row}}
		if err := v.checkCriteriaOn(c, items, day); (err == nil) != tc.valid {
			t.Error(tc, err)
		}
	}
}

func TestCertificationTrackerAndProfile(t *testing.T) {
	cs := setupApplyTest(t)
	if _, err := testDB.Exec("INSERT INTO job_requirements(job_id,kind,name,required) VALUES(7,'certification','CKA',1)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		testDB.Exec("DELETE FROM job_requirements WHERE job_id=7 AND kind='certification' AND name='CKA'")
	})
	text := "Professional development: Preparing for the CKA exam."
	m := callTool(t, cs, "compare_resume", map[string]any{"job_id": 7, "resume": text})
	rows := m["evidence"].(map[string]any)["requirements"].([]any)
	seen := false
	for _, row := range rows {
		r := row.(map[string]any)
		if r["requirement"] == "CKA" {
			seen = true
			if r["status"] != "review" || r["note"] == nil {
				t.Fatal(r)
			}
		}
	}
	if !seen {
		t.Fatal("structured credential missing")
	}
	form := url.Values{"job_id": {"7"}, "content": {text}}
	req := httptest.NewRequest("POST", "http://127.0.0.1:8080/resume-preview", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://127.0.0.1:8080")
	w := httptest.NewRecorder()
	http.DefaultServeMux.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "does not establish that the candidate holds this credential") {
		t.Fatalf("preview status %d or missing credential explanation", w.Code)
	}
	p := ProfilePage{Skills: []ProfileEntry{{Title: "Exam preparation", Bullets: "CKA", OnResume: true}}}
	if r := analyzeResume("Built scheduling tools.", "CKA", "", p, "CKA").Requirements[0]; r.Status != "missing" {
		t.Fatal(r)
	}
	p.Skills[0].Title = "Certifications"
	if r := analyzeResume("Built scheduling tools.", "CKA", "", p, "CKA").Requirements[0]; r.Status != "profile" || len(r.ProfileLines) != 1 {
		t.Fatal(r)
	}
	p.Skills[0].OnResume = false
	if r := analyzeResume("Built scheduling tools.", "CKA", "", p, "CKA").Requirements[0]; r.Status != "missing" {
		t.Fatal(r)
	}
	p.Skills = []ProfileEntry{{Title: "Certifications", Bullets: "CKA (expired)", OnResume: true}}
	source := buildPipelineSource(p, "Sam Example\nSKILLS\nCertifications: CKA", map[string]string{"skills_required": "CKA"}, nil, requirementIn{Kind: "certification", Name: "CKA", Required: true})
	for _, f := range source.Brief.Facts {
		if f.Text == "Certifications: CKA" {
			t.Fatal("stale base dropped the profile's expired status")
		}
	}
}

func TestCertificationAcronymsDatesAndSections(t *testing.T) {
	day, _ := time.Parse(time.DateOnly, "2026-12-03")
	for _, tc := range []struct {
		name, wording string
		want          bool
	}{
		{"CKA", "Certifications: Certified Kubernetes Administrator (CKA) (valid through 2028-04-03)", true},
		{"CKA", "Studying for Certified Kubernetes Administrator (CKA)", false},
		{"Certified Kubernetes Administrator", "Certifications: Certified Kubernetes Administrator (CKA) (active)", true},
		{"Certified Kubernetes Administrator (CKA)", "I currently hold the CKA credential.", true},
		{"CKA", "Worked with a Certified Kubernetes Administrator (CKA).", false},
	} {
		c := resumeCredential{Name: tc.name, Current: true}
		if got := c.assess(evidenceLines(tc.wording), tc.name, day); got.Found() != tc.want {
			t.Error(tc, got)
		}
	}
	c := []postingCriterion{{Category: "Required skill", Text: "CKA", CredentialName: "CKA"}}
	support := "Certifications: CKA (valid through April 3, 2028)\nA project runs through 2029."
	for _, tc := range []struct {
		date  string
		valid bool
	}{{"2028-04-03", true}, {"2029-04-03", false}, {"2028-04-01", false}} {
		if issue := credentialSourceIssue("Certifications: CKA (valid through "+tc.date+")", support, c, day); (issue == "") != tc.valid {
			t.Error(tc, issue)
		}
	}
	p := ProfilePage{F: map[string]string{"name": "Jordan Example"}}
	body := "Jordan Example\njordan@example.test\nEXPERIENCE\n- Reconciled transfer files.\nCERTIFICATIONS IN PROGRESS\n- Certified Kubernetes Administrator"
	if got := analyzeResume(body, "Certified Kubernetes Administrator", "", p); got.RequiredFound != 0 {
		t.Fatal(got)
	}
}

func TestCertificationAlternatives(t *testing.T) {
	day, _ := time.Parse(time.DateOnly, "2026-12-03")
	lines := evidenceLines("Preparing for the CKA exam.\nUsed Go.")
	for _, tc := range []struct {
		phrase string
		want   bool
	}{{"CKA or Go", true}, {"CKA or SQL", false}, {"CKA and Go", false}, {"Two of CKA, Go, SQL", false}} {
		if got := matchRecordedRequirement(lines, tc.phrase, []string{"CKA"}, day); got.Found() != tc.want {
			t.Error(tc, got)
		}
	}
	c := []postingCriterion{{ID: "R1", Text: "Two of CKA, Go, SQL", Category: "Published qualification"}}
	identifyRecordedCredentials(c, []string{"CKA"})
	hiring := blindVerdict{Criteria: []criterionAssessment{{ID: "R1", Status: "shown", EvidenceIDs: []string{"L1", "L2"}, Explanation: "Two matches."}}}
	if err := hiring.checkCriteriaOn(c, []pdfEvidenceItem{{ID: "L1", Text: lines[0].text}, {ID: "L2", Text: lines[1].text}}, day); err == nil {
		t.Fatal("counted exam preparation toward a minimum")
	}
}
