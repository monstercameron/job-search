package main

import (
	"context"
	"database/sql"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type screeningLink struct {
	JobID  int64  `json:"job_id"`
	Prompt string `json:"prompt"`
	Scope  string `json:"scope" jsonschema:"employer (default to this for employer-specific questions) or general"`
}
type screeningAnswer struct {
	QuestionID int64  `json:"question_id"`
	Answer     string `json:"answer" jsonschema:"Owner-confirmed answer; blank marks it unanswered"`
}
type formProgress struct {
	JobID   int64  `json:"job_id"`
	Action  string `json:"action" jsonschema:"Specific outstanding browser action; blank clears it"`
	FormURL string `json:"form_url,omitempty" jsonschema:"Employer form to resume; omit for the job posting"`
}

func addWorkflowTools(s *mcp.Server, db *sql.DB) {
	type request = *mcp.CallToolRequest
	type result = *mcp.CallToolResult
	mcp.AddTool(s, &mcp.Tool{Name: "list_application_readiness", Description: "List unsubmitted jobs with exact screening and browser blockers, shared postings, and the form to resume."}, func(ctx context.Context, _ request, in struct{}) (result, map[string]any, error) {
		rows, err := readiness(ctx, db)
		return nil, map[string]any{"jobs": rows}, err
	})
	mcp.AddTool(s, &mcp.Tool{Name: "link_screening_question", Description: "Link required wording to a job. Reuse a general question across employers only when appropriate."}, func(ctx context.Context, _ request, in screeningLink) (result, map[string]any, error) {
		err := linkQuestion(ctx, db, in.JobID, in.Prompt, in.Scope)
		if err != nil {
			return nil, nil, err
		}
		rows, err := workflowRows(ctx, db, linkedQuestions, in.JobID)
		return nil, map[string]any{"questions": rows}, err
	})
	mcp.AddTool(s, &mcp.Tool{Name: "save_screening_answer", Description: "Store a confirmed reusable answer for all linked jobs in its scope."}, func(ctx context.Context, _ request, in screeningAnswer) (result, map[string]any, error) {
		return nil, map[string]any{"question_id": in.QuestionID}, setAnswer(ctx, db, in.QuestionID, in.Answer)
	})
	mcp.AddTool(s, &mcp.Tool{Name: "save_form_progress", Description: "Record a browser blocker and employer form, or clear them once resolved."}, func(ctx context.Context, _ request, in formProgress) (result, map[string]any, error) {
		return nil, map[string]any{"job_id": in.JobID}, setProgress(ctx, db, in.JobID, in.Action, in.FormURL)
	})
	mcp.AddTool(s, &mcp.Tool{Name: "check_job_posting", Description: "Verify a supported public board and record dated evidence. Unsupported boards need a browser check."}, func(ctx context.Context, _ request, in mcpJobID) (result, map[string]any, error) {
		if err := recordPosting(ctx, db, in.JobID, "Check", ""); err != nil {
			return nil, nil, err
		}
		rows, err := workflowRows(ctx, db, "SELECT result,evidence,checked_at FROM posting_checks WHERE job_id=? ORDER BY id DESC LIMIT 1", in.JobID)
		return nil, map[string]any{"check": rows}, err
	})
	mcp.AddTool(s, &mcp.Tool{Name: "import_gmail_update", Description: "After reading a matched employer email with the connected Gmail tool, record its message ID, classification and response window. Use only when the employer and role are identified. The tracker deduplicates and updates the timeline, stage and follow-up together."}, func(ctx context.Context, _ request, in employerMail) (result, mailResult, error) {
		out, err := importEmployerMail(ctx, db, in)
		return nil, out, err
	})
}
