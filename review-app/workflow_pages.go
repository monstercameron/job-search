package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
)

type workflowPage struct {
	Next                                 nextFilter
	Messages                             []map[string]any
	Nav                                  Nav
	View, Filter, Notice, Today          string
	JobID                                int64
	Company, Role, Form, Posting, Action string
	Queue                                []readinessRow
	Questions, Checks, History, Docs     []map[string]any
	Duplicates                           []int64
	Outcomes                             []outcomeGroup
}

func loadWorkflow(ctx context.Context, db *sql.DB, p *workflowPage) error {
	var err error
	switch p.View {
	case "queue":
		p.Queue, err = readiness(ctx, db)
		if err != nil {
			return err
		}
		if err = p.Next.Facets.choices(db); err != nil {
			return err
		}
		if p.Next.Restricted() || p.Next.Sort != "" {
			ids, e := p.Next.ids(db, "")
			if e != nil {
				return e
			}
			byID := map[int64]readinessRow{}
			for _, row := range p.Queue {
				byID[row.ID] = row
			}
			p.Queue = nil
			for _, id := range ids {
				if row, ok := byID[id]; ok {
					p.Queue = append(p.Queue, row)
				}
			}
		}
		if p.Filter != "" {
			all := p.Queue
			p.Queue = nil
			for _, j := range all {
				if j.State == p.Filter {
					p.Queue = append(p.Queue, j)
				}
			}
		}
	case "answers":
		p.Questions, err = workflowRows(ctx, db, `SELECT q.id,q.prompt,q.scope,q.answer,count(*) AS jobs,group_concat(j.company || ' · ' || j.title,' / ') AS roles
 FROM screening_questions q JOIN job_questions l ON l.question_id=q.id JOIN jobs j ON j.id=l.job_id GROUP BY q.id ORDER BY (q.answer='') DESC,jobs DESC,q.prompt`)
	case "outcomes":
		p.Outcomes, err = workflowOutcomes(ctx, db)
	case "mail":
		p.Messages, err = workflowRows(ctx, db, `SELECT j.id,j.company,j.title,m.received,m.kind,m.follow_up FROM employer_messages m JOIN jobs j ON j.id=m.job_id ORDER BY m.received DESC,j.company,j.title,m.message_key`)
	case "job":
		err = db.QueryRowContext(ctx, `SELECT j.company,j.title,j.url,coalesce(f.form_url,''),coalesce(f.action,CASE WHEN coalesce(a.status,j.status)='Preparing' THEN j.next_action END,'') FROM jobs j LEFT JOIN form_progress f ON f.job_id=j.id LEFT JOIN applications a ON a.job_id=j.id WHERE j.id=?`, p.JobID).Scan(&p.Company, &p.Role, &p.Posting, &p.Form, &p.Action)
		if err != nil {
			return err
		}
		if p.Questions, err = workflowRows(ctx, db, linkedQuestions, p.JobID); err != nil {
			return err
		}
		if p.Checks, err = workflowRows(ctx, db, `SELECT checked_at,result,evidence,posting_url FROM posting_checks WHERE job_id=? ORDER BY id DESC`, p.JobID); err != nil {
			return err
		}
		if p.History, err = workflowRows(ctx, db, `SELECT h.*, (SELECT filename FROM submitted_files WHERE submission_id=h.id AND kind='resume') AS resume_file,(SELECT filename FROM submitted_files WHERE submission_id=h.id AND kind='letter') AS letter_file FROM submission_history h WHERE job_id=? ORDER BY submitted_at DESC,id DESC`, p.JobID); err != nil {
			return err
		}
		if p.Docs, err = workflowRows(ctx, db, `SELECT d.id,d.kind,d.title FROM application_documents d JOIN applications a ON a.id=d.application_id WHERE a.job_id=? ORDER BY d.id DESC`, p.JobID); err != nil {
			return err
		}
		others, e := duplicateForms(ctx, db)
		p.Duplicates = others[p.JobID]
		return e
	default:
		return sql.ErrNoRows
	}
	return err
}

func submittedUpload(r *http.Request, field string) (*submittedFile, error) {
	if r.MultipartForm == nil {
		return nil, nil
	}
	file, header, err := r.FormFile(field)
	if err == http.ErrMissingFile {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if header.Size > 5<<20 {
		return nil, errors.New("Each submitted attachment must be at most 5 MiB.")
	}
	data, err := io.ReadAll(file)
	return &submittedFile{Name: header.Filename, Content: data}, err
}

func registerWorkflow(db *sql.DB) {
	http.HandleFunc("GET /workflow/file", func(w http.ResponseWriter, r *http.Request) {
		var filename string
		var content []byte
		err := db.QueryRowContext(r.Context(), "SELECT filename,content FROM submitted_files WHERE submission_id=? AND kind=?", positive(r.URL.Query().Get("id")), r.URL.Query().Get("kind")).Scan(&filename, &content)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Write(content)
	})
	http.HandleFunc("GET /workflow", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		p := workflowPage{Next: readNextFilter(q), JobID: positive(q.Get("job")), View: firstNonEmpty(q.Get("view"), "queue"), Filter: q.Get("state"), Today: todayISO()}
		if p.JobID > 0 {
			p.View = "job"
		}
		p.Nav = loadNav(db, "workflow", "Application workflow")
		if err := loadWorkflow(r.Context(), db, &p); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				http.NotFound(w, r)
			} else {
				logTracker(err)
				http.Error(w, "Could not load workflow", 500)
			}
			return
		}
		p.Notice = map[string]string{"saved": "Saved.", "duplicate": "This Gmail message was already recorded.", "mail": "Email recorded in the application timeline.", "snapshot": "Submission recorded."}[q.Get("notice")]
		w.Header().Set("Cache-Control", "no-store")
		render(w, "workflow", p)
	})
	http.HandleFunc("POST /workflow/save", func(w http.ResponseWriter, r *http.Request) {
		if !localPost(r) {
			http.Error(w, "Local browser origin required", 403)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 12<<20)
		if err := parseForm(r); err != nil {
			http.Error(w, "Invalid form", 400)
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		f := r.PostFormValue
		ctx := r.Context()
		id := positive(f("job_id"))
		var err error
		dest := fmt.Sprintf("/workflow?job=%d", id)
		notice := "saved"
		switch f("action") {
		case "question":
			err = linkQuestion(ctx, db, id, f("prompt"), f("scope"))
		case "answer":
			err = setAnswer(ctx, db, positive(f("question_id")), f("answer"))
			if id == 0 {
				dest = "/workflow?view=answers"
			}
		case "progress":
			err = setProgress(ctx, db, id, f("browser_action"), f("form_url"))
		case "check":
			err = recordPosting(ctx, db, id, f("result"), f("evidence"))
		case "mail":
			var days int
			if s := f("window"); s != "" {
				days, err = strconv.Atoi(s)
				if err != nil {
					http.Error(w, "Enter a whole number of days or weeks.", 400)
					return
				}
			}
			var out mailResult
			out, err = importEmployerMail(ctx, db, employerMail{JobID: id, Company: f("company"), Role: f("role"), MessageID: f("message_id"), Received: f("received"), Kind: f("kind"), Summary: f("summary"), FollowUp: f("follow_up"), Window: days, Unit: f("unit")})
			dest = fmt.Sprintf("/workflow?job=%d", out.JobID)
			notice = "mail"
			if out.Duplicate {
				notice = "duplicate"
			}
		case "submission":
			when := f("submitted_at")
			if len(when) < 10 || !validDate(when[:10]) || f("confirmation") == "" {
				http.Error(w, "Enter the submission date and confirmation.", 400)
				return
			}
			materials := sentMaterials{Key: f("key"), SubmittedAt: when, Confirmation: f("confirmation"), ResumeID: positive(f("resume_id")), LetterID: positive(f("letter_id")), Answers: f("sent_answers")}
			if materials.ResumeFile, err = submittedUpload(r, "resume_file"); err == nil {
				materials.LetterFile, err = submittedUpload(r, "letter_file")
			}
			if err == nil {
				_, _, err = trackApplication(ctx, db, mcpTrack{JobID: id, Status: "Applied", AppliedDate: when[:10], Submission: &materials})
			}
			notice = "snapshot"
		default:
			http.Error(w, "Unknown workflow action", 400)
			return
		}
		if err != nil {
			formProblem(w, db, err.Error(), dest, "Back to the workflow")
			return
		}
		http.Redirect(w, r, dest+"&notice="+notice, http.StatusSeeOther)
	})
}
