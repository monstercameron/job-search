package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Workflow data lives in the same private database as the application. A
// question's scope is part of its identity, even when its wording is identical.
func migrateWorkflow(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS screening_questions(
 id INTEGER PRIMARY KEY, prompt TEXT NOT NULL, normalized TEXT NOT NULL, scope TEXT NOT NULL,
 answer TEXT NOT NULL DEFAULT '', UNIQUE(normalized,scope));
 CREATE TABLE IF NOT EXISTS job_questions(job_id INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
 question_id INTEGER NOT NULL REFERENCES screening_questions(id), PRIMARY KEY(job_id,question_id));
 CREATE INDEX IF NOT EXISTS ix_job_questions_question ON job_questions(question_id);
 CREATE TABLE IF NOT EXISTS form_progress(job_id INTEGER PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE,
 action TEXT NOT NULL, form_url TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS posting_checks(id INTEGER PRIMARY KEY, job_id INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
 posting_url TEXT NOT NULL, checked_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP, result TEXT NOT NULL, evidence TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS ix_posting_job ON posting_checks(job_id,id);
 CREATE TABLE IF NOT EXISTS employer_messages(message_key TEXT PRIMARY KEY,job_id INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
 received TEXT NOT NULL,kind TEXT NOT NULL,follow_up TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS ix_employer_message_job ON employer_messages(job_id,received);
 CREATE TABLE IF NOT EXISTS submission_history(id INTEGER PRIMARY KEY,job_id INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
 submission_key TEXT NOT NULL, submitted_at TEXT NOT NULL, recorded_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 confirmation TEXT NOT NULL, resume_name TEXT NOT NULL,resume_text TEXT NOT NULL, letter_name TEXT NOT NULL,letter_text TEXT NOT NULL,
 answers TEXT NOT NULL, input_hash TEXT NOT NULL, UNIQUE(job_id,submission_key));
 CREATE TABLE IF NOT EXISTS submitted_files(submission_id INTEGER NOT NULL REFERENCES submission_history(id) ON DELETE CASCADE,
 kind TEXT NOT NULL,filename TEXT NOT NULL,content BLOB NOT NULL,PRIMARY KEY(submission_id,kind));
 CREATE TRIGGER IF NOT EXISTS freeze_submitted_file BEFORE UPDATE ON submitted_files BEGIN SELECT RAISE(ABORT,'Submitted files are read-only'); END;
 CREATE TRIGGER IF NOT EXISTS freeze_submission BEFORE UPDATE ON submission_history BEGIN SELECT RAISE(ABORT,'Submission history is read-only'); END;`)
	return err
}

type workflowQuery interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func workflowRows(ctx context.Context, q workflowQuery, query string, args ...any) ([]map[string]any, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return rowsAsMaps(rows)
}

const linkedQuestions = `SELECT q.id,q.prompt,q.scope,q.answer FROM job_questions l JOIN screening_questions q ON q.id=l.question_id WHERE l.job_id=? ORDER BY q.prompt`

func linkQuestion(ctx context.Context, db *sql.DB, jobID int64, prompt, scope string) error {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" || (scope != "employer" && scope != "general") {
		return errors.New("Enter a question and choose its scope.")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var company string
	if err = tx.QueryRowContext(ctx, "SELECT trim(company) FROM jobs WHERE id=?", jobID).Scan(&company); err != nil {
		return err
	}
	employer := ""
	if scope == "employer" {
		employer = strings.ToLower(company)
		if employer == "" {
			return errors.New("The job needs an employer name.")
		}
	}
	key := strings.ToLower(strings.Join(strings.Fields(prompt), " "))
	if _, err = tx.ExecContext(ctx, `INSERT INTO screening_questions(prompt,normalized,scope) VALUES(?,?,?) ON CONFLICT(normalized,scope) DO NOTHING`, prompt, key, employer); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO job_questions SELECT ?,id FROM screening_questions WHERE normalized=? AND scope=?`, jobID, key, employer); err != nil {
		return err
	}
	return tx.Commit()
}
func setAnswer(ctx context.Context, db *sql.DB, id int64, answer string) error {
	return checkedUpdate(db.ExecContext(ctx, "UPDATE screening_questions SET answer=? WHERE id=?", strings.TrimSpace(answer), id))
}
func setProgress(ctx context.Context, db *sql.DB, id int64, action, form string) error {
	form = strings.TrimSpace(form)
	if form != "" && !validWebURL(form) {
		return errors.New("Enter an HTTP or HTTPS employer form URL.")
	}
	_, err := db.ExecContext(ctx, `INSERT INTO form_progress(job_id,action,form_url) VALUES(?,?,?)
 ON CONFLICT(job_id) DO UPDATE SET action=excluded.action,form_url=excluded.form_url`, id, strings.TrimSpace(action), form)
	return err
}

type readinessRow struct {
	ID                                  int64
	Company, Title, Form, State, Reason string
}

func readiness(ctx context.Context, db *sql.DB) ([]readinessRow, error) {
	duplicates, err := duplicateForms(ctx, db)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT jobs.id,company,title,coalesce(nullif(f.form_url,''),url),
 coalesce(f.action,case when `+nextStageOf+`='Preparing' then next_action else '' end,''),
 coalesce((SELECT group_concat(q.prompt,char(10)) FROM job_questions l JOIN screening_questions q ON q.id=l.question_id WHERE l.job_id=jobs.id AND q.answer=''),''),
 coalesce((SELECT result FROM posting_checks c WHERE c.job_id=jobs.id AND c.posting_url=jobs.url ORDER BY c.id DESC LIMIT 1),''),
 lower(trim(coalesce(posting_status,''))), coalesce(application_deadline,'')
 FROM jobs LEFT JOIN form_progress f ON f.job_id=jobs.id WHERE `+nextUpWhere+` ORDER BY `+nextUpOrder)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []readinessRow
	for rows.Next() {
		var j readinessRow
		var action, questions, check, legacy, deadline string
		if err = rows.Scan(&j.ID, &j.Company, &j.Title, &j.Form, &action, &questions, &check, &legacy, &deadline); err != nil {
			return nil, err
		}
		j.State = "Ready"
		var reasons []string
		if check == "Closed" || (check == "" && (legacy == "closed" || legacy == "expired")) {
			reasons = append(reasons, "Posting closed")
		}
		if deadline != "" && validDate(deadline) && deadline < todayISO() {
			reasons = append(reasons, "Application deadline passed")
		}
		if check == "Unverified" || (check == "" && postingNeedsCheck(legacy)) {
			reasons = append(reasons, "Verify the posting in your browser")
		}
		if other := duplicates[j.ID]; len(other) > 0 {
			reasons = append(reasons, fmt.Sprintf("Shared posting or form with job %v", other))
		}
		if action != "" {
			reasons = append(reasons, action)
		}
		if len(reasons) > 0 {
			j.State = "Needs browser action"
		}
		if questions != "" {
			j.State = "Needs answer"
			reasons = append(reasons, questions)
		}
		j.Reason = strings.Join(reasons, " · ")
		result = append(result, j)
	}
	return result, rows.Err()
}
