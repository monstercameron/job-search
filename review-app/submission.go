package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
)

// Only explicitly identified documents and answers belong in a submission.
// Leave missing evidence blank rather than copying today's drafts or answers.
type submittedFile struct {
	Name    string `json:"name"`
	Content []byte `json:"content" jsonschema:"Exact submitted file encoded as base64; up to 5 MiB"`
}

type sentMaterials struct {
	ResumeFile   *submittedFile `json:"resume_file,omitempty"`
	LetterFile   *submittedFile `json:"letter_file,omitempty"`
	Key          string         `json:"key,omitempty" jsonschema:"Stable reference for a distinct resubmission. Omit for the initial submission."`
	SubmittedAt  string         `json:"submitted_at,omitempty" jsonschema:"Verified local YYYY-MM-DD or YYYY-MM-DDTHH:MM, or RFC3339 timestamp"`
	Confirmation string         `json:"confirmation,omitempty" jsonschema:"Employer receipt or confirmation page evidence"`
	ResumeID     int64          `json:"resume_id,omitempty" jsonschema:"Saved document id of the resume actually uploaded"`
	LetterID     int64          `json:"letter_id,omitempty" jsonschema:"Saved document id of the cover letter actually sent"`
	Answers      string         `json:"answers,omitempty" jsonschema:"Exact screening questions and answers sent on this form"`
}

func archiveSubmission(ctx context.Context, tx *sql.Tx, jobID int64, s sentMaterials, applied, resumeTitle string) error {
	key := strings.TrimSpace(s.Key)
	if key == "" {
		key = "initial"
	}
	when := firstNonEmpty(s.SubmittedAt, applied)
	valid := false
	for _, layout := range []string{time.DateOnly, "2006-01-02T15:04", time.RFC3339} {
		if _, err := time.Parse(layout, when); err == nil {
			valid = true
			break
		}
	}
	if !valid {
		return errors.New("Enter the verified submission date or timestamp.")
	}
	// Hash the inputs, including document IDs and file bytes, before reading editable drafts.
	// A retry after a draft edit must keep the original snapshot.
	payload, err := json.Marshal(struct {
		Materials   sentMaterials
		When, Title string
	}{s, when, resumeTitle})
	if err != nil {
		return err
	}
	sig := fmt.Sprintf("%x", sha256.Sum256(payload))
	var previous string
	lookupErr := tx.QueryRowContext(ctx, "SELECT input_hash FROM submission_history WHERE job_id=? AND submission_key=?", jobID, key).Scan(&previous)
	if lookupErr == nil {
		if previous != sig {
			return errors.New("This submission reference already has a frozen snapshot. Use a distinct reference for a separate submission.")
		}
		return nil
	}
	if lookupErr != sql.ErrNoRows {
		return lookupErr
	}
	doc := func(id int64, kind string) (string, string, error) {
		if id == 0 {
			return "", "", nil
		}
		var name, content string
		err := tx.QueryRowContext(ctx, `SELECT d.title,d.content FROM application_documents d JOIN applications a ON a.id=d.application_id WHERE a.job_id=? AND d.id=? AND d.kind=?`, jobID, id, kind).Scan(&name, &content)
		if err == sql.ErrNoRows {
			return "", "", errors.New("The selected document must belong to this job and match the document type.")
		}
		return name, content, err
	}
	if s.ResumeID == 0 && resumeTitle != "" {
		if err := tx.QueryRowContext(ctx, `SELECT CASE WHEN count(*)=1 THEN min(d.id) ELSE 0 END FROM application_documents d JOIN applications a ON d.application_id=a.id WHERE a.job_id=? AND d.kind='Resume' AND d.title=?`, jobID, resumeTitle).Scan(&s.ResumeID); err != nil {
			return err
		}
	}
	rn, rt, err := doc(s.ResumeID, "Resume")
	if err != nil {
		return err
	}
	ln, lt, err := doc(s.LetterID, "Cover letter")
	if err != nil {
		return err
	}
	row, err := tx.ExecContext(ctx, `INSERT INTO submission_history(job_id,submission_key,submitted_at,confirmation,resume_name,resume_text,letter_name,letter_text,answers,input_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, jobID, key, when, s.Confirmation, firstNonEmpty(rn, resumeTitle), rt, ln, lt, s.Answers, sig)
	if err != nil {
		return err
	}
	id, err := row.LastInsertId()
	if err != nil {
		return err
	}
	for kind, file := range map[string]*submittedFile{"resume": s.ResumeFile, "letter": s.LetterFile} {
		if file == nil {
			continue
		}
		name := path.Base(strings.ReplaceAll(file.Name, "\\\\", "/"))
		if name == "." || name == "/" || len(file.Content) == 0 || len(file.Content) > 5<<20 {
			return errors.New("Choose a named, nonempty attachment of at most 5 MiB.")
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO submitted_files(submission_id,kind,filename,content) VALUES(?,?,?,?)", id, kind, name, file.Content); err != nil {
			return err
		}
	}
	return nil
}
