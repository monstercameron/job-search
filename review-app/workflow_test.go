package main

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func workflowDB(t *testing.T) *sql.DB {
	t.Helper()
	db := freshDB(t, fileDSN(filepath.Join(t.TempDir(), "fictional.sqlite3"), true))
	_, err := db.Exec(`INSERT INTO jobs(id,company,title,url,date_found,category,source,score_total,posting_status) VALUES
 (1,'Paper Planet','Editor','https://paper.example/jobs/1','2030-04-01','Editing','Board',85,'Open'),
 (2,'Paper Planet','Designer','https://paper.example/jobs/2','2030-04-01','Design','Board',70,'Open'),
 (3,'Cardboard Moon','Editor','https://moon.example/jobs/3','2030-04-01','Editing','Referral',NULL,'Open')`)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestScreeningReuseAndReadiness(t *testing.T) {
	ctx := context.Background()
	db := workflowDB(t)
	for _, scope := range []string{"general", "employer"} {
		for _, id := range []int64{1, 2, 3} {
			if err := linkQuestion(ctx, db, id, "Available on weekends?", scope); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n := count(t, db, "screening_questions"); n != 3 {
		t.Fatal(n)
	}
	if _, err := db.Exec("UPDATE screening_questions SET answer='Yes' WHERE scope='' OR scope='paper planet'"); err != nil {
		t.Fatal(err)
	}
	if err := setProgress(ctx, db, 2, "Complete verification", "https://paper.example/form/2"); err != nil {
		t.Fatal(err)
	}
	rows, err := readiness(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]string{1: "Ready", 2: "Needs browser action", 3: "Needs answer"}
	for _, r := range rows {
		if r.State != want[r.ID] {
			t.Fatalf("%+v", r)
		}
	}
	if len(rows) != 3 {
		t.Fatal(rows)
	}
	if err := setProgress(ctx, db, 1, "", "https://paper.example/form/2?utm_source=test"); err != nil {
		t.Fatal(err)
	}
	duplicates, err := duplicateForms(ctx, db)
	if err != nil || len(duplicates[1]) != 1 || duplicates[1][0] != 2 {
		t.Fatal(duplicates, err)
	}
}

func TestEmployerMailDedupMatchAndOutcomes(t *testing.T) {
	ctx := context.Background()
	db := workflowDB(t)
	m := employerMail{MessageID: "fixture-1", Company: "Paper Planet", Role: "Editor", Kind: "Interview", Received: "2030-04-05", Window: 2, Unit: "business days"}
	out, err := importEmployerMail(ctx, db, m)
	if err != nil || out.Duplicate || out.FollowUp != "2030-04-09" {
		t.Fatal(out, err)
	}
	out, err = importEmployerMail(ctx, db, m)
	if err != nil || !out.Duplicate {
		t.Fatal(out, err)
	}
	m.Company = "Cardboard Moon"
	if _, err = importEmployerMail(ctx, db, m); err == nil {
		t.Fatal("cross-job duplicate accepted")
	}
	m.Company = "Paper Planet"
	m.Role = "Unknown"
	if _, err = importEmployerMail(ctx, db, m); err == nil {
		t.Fatal("unmatched role accepted")
	}
	m.Role = "Editor"
	m.MessageID = "fixture-older"
	m.Kind = "Rejection"
	m.Received = "2030-04-01"
	m.Window = 0
	if _, err = importEmployerMail(ctx, db, m); err != nil {
		t.Fatal(err)
	}
	m.Kind = "Receipt"
	m.MessageID = "fixture-newer"
	m.Received = "2030-04-06"
	if _, err = importEmployerMail(ctx, db, m); err != nil {
		t.Fatal(err)
	}
	var status, follow string
	if err = db.QueryRow("SELECT status,follow_up_date FROM jobs WHERE id=1").Scan(&status, &follow); err != nil || status != "Interviewing" || follow != "2030-04-09" {
		t.Fatal(status, follow, err)
	}
	m.Role = "Designer"
	m.MessageID = "fixture-other"
	if _, err = importEmployerMail(ctx, db, m); err != nil {
		t.Fatal(err)
	}
	groups, err := workflowOutcomes(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, g := range groups {
		if g.Dimension == "Lead source" && g.Label == "Board" {
			found = true
			if g.Sent != 2 || g.Replies != 1 || g.Interviews != 1 || g.Rate(g.Replies) != "50%" {
				t.Fatal(g)
			}
		}
	}
	if !found || count(t, db, "communications") != 4 {
		t.Fatal(groups)
	}
	if _, err = db.Exec("INSERT INTO jobs(company,title,url,date_found) VALUES('Paper Planet','Designer','https://paper.example/jobs/4','2030-04-01')"); err != nil {
		t.Fatal(err)
	}
	m.MessageID = "fixture-ambiguous"
	if _, err = importEmployerMail(ctx, db, m); err == nil {
		t.Fatal("ambiguous role accepted")
	}
	if count(t, db, "employer_messages") != 4 {
		t.Fatal("partial import")
	}
}

func TestSubmissionKeepsOriginals(t *testing.T) {
	db := workflowDB(t)
	ctx := context.Background()
	_, err := db.Exec(`INSERT INTO applications(id,job_id,status) VALUES(10,1,'Preparing'),(11,2,'Preparing');
 INSERT INTO application_documents(id,application_id,kind,title,content) VALUES(1,10,'Resume','Original','first resume'),(2,10,'Cover letter','Letter','first letter'),(3,11,'Resume','Other','other role')`)
	if err != nil {
		t.Fatal(err)
	}
	sent := sentMaterials{SubmittedAt: "2030-04-05T12:30", ResumeID: 3, Confirmation: "Fixture receipt", LetterID: 2, Answers: "Question: Answer", ResumeFile: &submittedFile{Name: "sample.txt", Content: []byte("exact file")}}
	track := mcpTrack{JobID: 1, Status: "Applied", AppliedDate: "2030-04-05", Submission: &sent}
	if _, _, err = trackApplication(ctx, db, track); err == nil {
		t.Fatal("foreign document accepted")
	}
	if count(t, db, "submission_history") != 0 {
		t.Fatal("partial snapshot")
	}
	sent.ResumeID = 1
	if _, _, err = trackApplication(ctx, db, track); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE application_documents SET content='later draft'"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = trackApplication(ctx, db, track); err != nil {
		t.Fatal(err)
	}
	if count(t, db, "submission_history") != 1 {
		t.Fatal("duplicate snapshot")
	}
	var resume, letter, answers string
	var file []byte
	if err = db.QueryRow("SELECT resume_text,letter_text,answers,content FROM submission_history JOIN submitted_files ON submission_id=id").Scan(&resume, &letter, &answers, &file); err != nil || resume != "first resume" || letter != "first letter" || answers != sent.Answers || !bytes.Equal(file, []byte("exact file")) {
		t.Fatal(resume, letter, answers, err)
	}
	if _, err = db.Exec("UPDATE submission_history SET answers='later'"); err == nil {
		t.Fatal("mutable history")
	}
}

type boardTransport func(*http.Request) (*http.Response, error)

func (f boardTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestCheckPublicBoardEvidence(t *testing.T) {
	raw := "https://job-boards.greenhouse.io/fixture/jobs/123?token=private-fixture"
	for _, c := range []struct {
		code       int
		body, want string
	}{{200, `{"id":123,"title":"Editor"}`, "Open"}, {200, `{"id":321,"title":"Other"}`, "Unverified"}, {429, "", "Unverified"}, {403, "", "Unverified"}, {200, "challenge", "Unverified"}, {404, "", "Closed"}} {
		client := &http.Client{Transport: boardTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != "https://boards-api.greenhouse.io/v1/boards/fixture/jobs/123" || r.Method != "GET" || r.Header.Get("Cookie") != "" {
				t.Fatal(r.URL)
			}
			return &http.Response{StatusCode: c.code, Body: io.NopCloser(strings.NewReader(c.body))}, nil
		})}
		if got, _ := inspectPosting(context.Background(), client, raw); got != c.want {
			t.Fatal(c, got)
		}
	}
	for _, url := range []string{"http://127.0.0.1/", "https://jobs.lever.co.evil.example/a/b", "https://guest@boards.greenhouse.io/fixture/jobs/123", "https://boards.greenhouse.io:444/fixture/jobs/123"} {
		if p := publicBoard(url); p.Provider != "" {
			t.Fatal(url, p)
		}
	}
}
