package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

func todayISO() string { return time.Now().Format(time.DateOnly) }

type employerMail struct {
	MessageID string `json:"message_id" jsonschema:"Stable Gmail message ID (not thread ID)"`
	Company   string `json:"company" jsonschema:"Exact employer from the matched posting"`
	Role      string `json:"role" jsonschema:"Exact role from the matched posting; leave unresolved mail unimported"`
	JobID     int64  `json:"job_id,omitempty" jsonschema:"Only supply when the email identifies this requisition"`
	Received  string `json:"received" jsonschema:"Local date of this message in YYYY-MM-DD"`
	Kind      string `json:"kind" jsonschema:"Receipt, Recruiter reply, Interview or Rejection. An automatic acknowledgement is a Receipt."`
	Summary   string `json:"summary,omitempty" jsonschema:"Short relevant excerpt or summary, omit sensitive message contents"`
	FollowUp  string `json:"follow_up,omitempty" jsonschema:"Exact response date stated by the employer, YYYY-MM-DD"`
	Window    int    `json:"window,omitempty" jsonschema:"Upper bound of employer-stated response interval from message date, e.g. 10 for 5–10 business days"`
	Unit      string `json:"unit,omitempty" jsonschema:"days, business days or weeks"`
}

func responseDate(in employerMail) (string, error) {
	date, err := time.Parse(time.DateOnly, in.Received)
	if err != nil {
		return "", errors.New("Enter the message date as YYYY-MM-DD.")
	}
	if !validDate(in.FollowUp) || (in.FollowUp != "" && (in.FollowUp < in.Received || in.Window != 0)) {
		return "", errors.New("Enter one response date or one response window after the message date.")
	}
	if in.Window == 0 {
		return in.FollowUp, nil
	}
	if in.Window < 0 || in.Window > 365 {
		return "", errors.New("Response window must be between 1 and 365.")
	}
	switch in.Unit {
	case "days":
		date = date.AddDate(0, 0, in.Window)
	case "weeks":
		date = date.AddDate(0, 0, 7*in.Window)
	case "business days":
		for remaining := in.Window; remaining > 0; {
			date = date.AddDate(0, 0, 1)
			if date.Weekday() != time.Saturday && date.Weekday() != time.Sunday {
				remaining--
			}
		}
	default:
		return "", errors.New("Choose days, business days or weeks.")
	}
	return date.Format(time.DateOnly), nil
}

type mailResult struct {
	JobID     int64  `json:"job_id"`
	Duplicate bool   `json:"already_imported"`
	FollowUp  string `json:"message_follow_up,omitempty"`
}

func importEmployerMail(ctx context.Context, db *sql.DB, in employerMail) (mailResult, error) {
	var out mailResult
	stages := map[string]string{"Receipt": "Applied", "Recruiter reply": "Screening", "Interview": "Interviewing", "Rejection": "Rejected"}
	target := stages[in.Kind]
	if target == "" || strings.TrimSpace(in.MessageID) == "" || strings.TrimSpace(in.Company) == "" || strings.TrimSpace(in.Role) == "" {
		return out, errors.New("Supply a Gmail message ID, employer, role and message type.")
	}
	due, err := responseDate(in)
	if err != nil {
		return out, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var matches int
	if err = tx.QueryRowContext(ctx, `SELECT count(*),coalesce(min(id),0) FROM jobs WHERE lower(trim(company))=lower(?) AND lower(trim(title))=lower(?) AND (?=0 OR id=?)`,
		strings.TrimSpace(in.Company), strings.TrimSpace(in.Role), in.JobID, in.JobID).Scan(&matches, &out.JobID); err != nil {
		return out, err
	}
	if matches != 1 {
		return out, errors.New("No unique employer and role match. Check the posting and specify its job ID for duplicate titles.")
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimSpace(in.MessageID))))
	res, err := tx.ExecContext(ctx, `INSERT INTO employer_messages(message_key,job_id,received,kind,follow_up) VALUES(?,?,?,?,?) ON CONFLICT(message_key) DO NOTHING`, key, out.JobID, in.Received, in.Kind, due)
	if err != nil {
		return out, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return out, err
	}
	if n == 0 {
		var owner int64
		if err = tx.QueryRowContext(ctx, "SELECT job_id,follow_up FROM employer_messages WHERE message_key=?", key).Scan(&owner, &out.FollowUp); err != nil {
			return out, err
		}
		if owner != out.JobID {
			return out, errors.New("This Gmail message already belongs to another job.")
		}
		out.Duplicate = true
		return out, nil
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO applications(job_id,status,applied_date,follow_up_date) SELECT id,coalesce(nullif(status,''),'Research'),applied_date,follow_up_date FROM jobs WHERE id=? ON CONFLICT(job_id) DO NOTHING`, out.JobID); err != nil {
		return out, err
	}
	var aid int64
	var old, applied, follow string
	if err = tx.QueryRowContext(ctx, `SELECT id,status,coalesce(applied_date,''),coalesce(follow_up_date,'') FROM applications WHERE job_id=?`, out.JobID).Scan(&aid, &old, &applied, &follow); err != nil {
		return out, err
	}
	var newerStage, newerDue bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM employer_messages WHERE job_id=? AND received>? AND kind!='Receipt'),
 EXISTS(SELECT 1 FROM employer_messages WHERE job_id=? AND received>? AND follow_up!='')`, out.JobID, in.Received, out.JobID, in.Received).Scan(&newerStage, &newerDue); err != nil {
		return out, err
	}
	status := old
	if !newerStage && statusStage[old] != "closed" && statusRank(target) > statusRank(old) {
		status = target
	}
	// Receipt dates can lag submission. Preserve the recorded submission date.
	if due != "" && !newerDue && statusStage[status] != "closed" {
		follow = due
	}
	if statusStage[status] == "closed" {
		follow = ""
	}
	if _, err = tx.ExecContext(ctx, "UPDATE applications SET status=?,follow_up_date=?,updated_at=CURRENT_TIMESTAMP WHERE id=?", status, nullIfEmpty(follow), aid); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE jobs SET status=?,follow_up_date=? WHERE id=?", status, nullIfEmpty(follow), out.JobID); err != nil {
		return out, err
	}
	if status != old {
		if _, err = tx.ExecContext(ctx, `INSERT INTO application_events(application_id,occurred_at,kind,detail) VALUES(?,?,'Status changed',?)`, aid, in.Received, old+" → "+status); err != nil {
			return out, err
		}
	}
	note := in.Kind
	if s := strings.TrimSpace(in.Summary); s != "" {
		note += " · " + s
	}
	if due != "" {
		note += " · Employer response expected by " + due
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO communications(application_id,occurred_at,channel,direction,contact,notes) VALUES(?,?,'Email','Received',?,?)`, aid, in.Received, in.Company, note); err != nil {
		return out, err
	}
	out.FollowUp = due
	return out, tx.Commit()
}
