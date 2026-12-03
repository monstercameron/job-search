package main

const workflowHTML = `
{{define "workflow"}}{{template "top" .Nav}}
<div class="page-head has-tile"><span class="tile" aria-hidden="true">{{icon "apps"}}</span>
{{if .JobID}}<h1>{{.Role}}</h1><p class="lede">{{.Company}} · <a href="/track?id={{.JobID}}">Application tracker</a></p>
{{else}}<h1>Application workflow</h1>{{end}}</div>
<nav class="wf-nav" aria-label="Application workflow"><a href="/workflow">Readiness queue</a><a href="/workflow?view=answers">Answer library</a><a href="/workflow?view=mail">Record Gmail update</a><a href="/workflow?view=outcomes">Outcomes</a></nav>
{{if .Notice}}<p role="status" class="notice">{{.Notice}}</p>{{end}}
{{if eq .View "queue"}}<section class="panel"><h2>Readiness queue</h2>
<form method="get" action="/workflow" class="finder">{{template "queuefields" .Next}}<label>Show jobs<select name="state"><option value="">All states</option>{{range workflowStates}}<option {{if eq . $.Filter}}selected{{end}}>{{.}}</option>{{end}}</select></label><div><button class="btn secondary">Filter queue</button> {{if or .Filter .Next.Restricted .Next.Sort}}<a href="/workflow">Clear filters</a>{{end}}</div></form>
{{range .Queue}}<article class="wf-row"><h3><a href="/workflow?job={{.ID}}">{{.Title}}</a></h3>
<p>{{.Company}} · <strong>{{.State}}</strong></p>{{if .Reason}}<p>{{.Reason}}</p>{{end}}{{if .Form}}<a href="{{.Form}}" rel="noreferrer">Open employer form</a>{{end}}</article>{{else}}<p>No jobs in this queue.</p>{{end}}</section>
{{else if eq .View "answers"}}<section class="panel"><h2>Answer library</h2>
<record-filters mode="answers" for="answers"></record-filters><div data-record-list="answers">{{range .Questions}}<article class="wf-row" data-record data-name="{{.prompt}}" data-count="{{.jobs}}" data-scope="{{if .scope}}Employer only{{else}}General{{end}}" data-facet="{{if .answer}}Answered{{else}}Unanswered{{end}}" data-find="{{.prompt}} {{.answer}} {{.roles}}"><h3>{{.prompt}}</h3><p>{{if .scope}}Employer only · {{.scope}}{{else}}General answer{{end}} · {{.jobs}} linked · {{.roles}}</p>
{{template "wfAnswer" .}}</article>{{else}}<p>Link a screening question from a job to start your answer library.</p>{{end}}</div></section>
{{else if eq .View "mail"}}<section class="panel"><h2>Record a Gmail update</h2><p>The employer and role must match a saved job. For duplicate titles, open the specific job first.</p>{{template "wfMail" .}}</section>
<section class="panel"><h2>Recorded updates</h2><record-filters mode="mail" for="messages"></record-filters><div data-record-list="messages">{{range .Messages}}<article class="wf-row" data-record data-company="{{.company}}" data-facet="{{.kind}}" data-date="{{.received}}" data-due="{{.follow_up}}"><h3><a href="/track?id={{.id}}#activity">{{.title}}</a></h3><p>{{.company}} · {{.kind}} · {{.received}}{{if .follow_up}} · Follow up {{.follow_up}}{{end}}</p></article>{{else}}<p>No employer emails recorded yet.</p>{{end}}</div></section>
{{else if eq .View "outcomes"}}<section class="panel"><h2>Application outcomes</h2><p>Rates use submitted applications in each group. Replies count jobs with a recorded recruiter reply or interview email. Interviews also include recorded interviews and interview-stage history.</p>
{{if .Outcomes}}<record-filters mode="outcomes" for="outcomes"></record-filters><div class="wf-table"><table><thead><tr><th>Group</th><th>Value</th><th>Applied</th><th>Replies</th><th>Interviews</th></tr></thead><tbody data-record-list="outcomes">
{{range .Outcomes}}<tr data-record data-name="{{.Label}}" data-facet="{{.Dimension}}" data-sent="{{.Sent}}" data-replies="{{.Replies}}" data-interviews="{{.Interviews}}"><th>{{.Dimension}}</th><td>{{.Label}}</td><td>{{.Sent}}</td><td>{{.Replies}} ({{.Rate .Replies}})</td><td>{{.Interviews}} ({{.Rate .Interviews}})</td></tr>{{end}}</tbody></table></div>{{else}}<p>No submitted applications yet.</p>{{end}}</section>
{{else}}
<section class="panel"><h2>Employer form</h2>
<a href="{{if .Form}}{{.Form}}{{else}}{{.Posting}}{{end}}" rel="noreferrer">Resume employer form</a>
<form class="editor" method="post" action="/workflow/save">{{template "wfJob" .}}<input type="hidden" name="action" value="progress">
<label>Browser action still needed<input name="browser_action" value="{{.Action}}"></label>
<label>Resume form URL<input type="url" name="form_url" value="{{.Form}}" placeholder="Employer posting is used when blank"></label>
<div><button class="btn secondary">Save form progress</button></div></form></section>

<section class="panel"><h2>Screening questions</h2>
<record-filters mode="questions" for="screening"></record-filters><div data-record-list="screening">{{range .Questions}}<article class="wf-row" data-record data-name="{{.prompt}}" data-scope="{{if .scope}}Employer only{{else}}General{{end}}" data-facet="{{if .answer}}Answered{{else}}Unanswered{{end}}" data-find="{{.prompt}} {{.answer}} {{.scope}}"><h3>{{.prompt}}</h3><p>{{if .scope}}Employer only · {{.scope}}{{else}}General answer{{end}}</p>
<form method="post" action="/workflow/save" class="editor">{{template "wfJob" $}}{{template "wfAnswerFields" .}}</form></article>{{end}}</div>
<form method="post" action="/workflow/save" class="editor">{{template "wfJob" .}}<input type="hidden" name="action" value="question">
<label>Question on the form<input required name="prompt"></label><label>Reuse this answer<select name="scope"><option value="employer">Only at this employer</option><option value="general">Across employers</option></select></label><div><button class="btn secondary">Link question</button></div></form></section>

<section class="panel"><h2>Posting checks</h2><p><a href="{{.Posting}}" rel="noreferrer">Open saved posting</a></p>
{{if .Duplicates}}<p>Shared posting or form with {{range .Duplicates}}<a href="/workflow?job={{.}}">job {{.}}</a> {{end}}</p>{{end}}
<form method="post" action="/workflow/save">{{template "wfJob" .}}<input type="hidden" name="action" value="check"><button name="result" value="Check" class="btn secondary">Check public job board</button></form>
<details class="adder"><summary>Record a browser check</summary><form method="post" action="/workflow/save" class="editor">{{template "wfJob" .}}<input type="hidden" name="action" value="check">
<label>Posting status<select name="result"><option>Open</option><option>Closed</option><option>Unverified</option></select></label><label>Posting evidence<input required name="evidence"></label><div><button class="btn secondary">Save posting check</button></div></form></details>
<record-filters mode="checks" for="checks"></record-filters><div data-record-list="checks">{{range .Checks}}<p data-record data-date="{{.checked_at}}" data-facet="{{.result}}">{{.checked_at}} UTC · <strong>{{.result}}</strong> · {{.evidence}} · <a href="{{.posting_url}}" rel="noreferrer">Checked URL</a></p>{{end}}</div></section>

<section class="panel" id="history"><h2>Submission history</h2>
<record-filters mode="history" for="history-files"></record-filters><div data-record-list="history-files">{{range .History}}<details class="adder" data-record data-name="{{.submission_key}}" data-date="{{.submitted_at}}" data-facet="{{if or .resume_file .letter_file}}With files{{else}}Without files{{end}}"><summary>{{.submitted_at}} · {{.submission_key}}</summary>
<p>Confirmation · {{if .confirmation}}{{.confirmation}}{{else}}Unrecorded{{end}}</p>
<h3>Résumé · {{if .resume_name}}{{.resume_name}}{{else}}Unrecorded{{end}}</h3><pre>{{.resume_text}}</pre>
<h3>Cover letter · {{if .letter_name}}{{.letter_name}}{{else}}Unrecorded{{end}}</h3><pre>{{.letter_text}}</pre>
{{if .resume_file}}<p><a href="/workflow/file?id={{.id}}&amp;kind=resume">Download submitted résumé · {{.resume_file}}</a></p>{{end}}{{if .letter_file}}<p><a href="/workflow/file?id={{.id}}&amp;kind=letter">Download submitted letter · {{.letter_file}}</a></p>{{end}}
<h3>Screening answers sent</h3><pre>{{if .answers}}{{.answers}}{{else}}Unrecorded{{end}}</pre></details>
{{else}}<p>No submission snapshot recorded for this job.</p>{{end}}</div>
<details class="adder"><summary>Record a confirmed submission</summary><form method="post" enctype="multipart/form-data" action="/workflow/save" class="editor">{{template "wfJob" .}}<input type="hidden" name="action" value="submission">
<label>Exact résumé file sent (optional, up to 5 MiB)<input type="file" name="resume_file"></label><label>Exact cover letter file sent (optional, up to 5 MiB)<input type="file" name="letter_file"></label>
<label>Submitted at (local time)<input required type="datetime-local" name="submitted_at"></label><label>Employer confirmation<input required name="confirmation"></label>
<label>Résumé sent<select name="resume_id"><option value="">Unrecorded</option>{{range .Docs}}{{if eq .kind "Resume"}}<option value="{{.id}}">{{.title}}</option>{{end}}{{end}}</select></label>
<label>Cover letter sent<select name="letter_id"><option value="">Unrecorded</option>{{range .Docs}}{{if eq .kind "Cover letter"}}<option value="{{.id}}">{{.title}}</option>{{end}}{{end}}</select></label>
<label>Exact screening answers sent<textarea name="sent_answers" rows="4"></textarea></label><label>Reference for a separate resubmission (optional)<input name="key"></label><div><button class="btn primary">Record submission</button></div></form></details></section>
<section class="panel"><h2>Employer email</h2><details class="adder"><summary>Record a Gmail update</summary>{{template "wfMail" .}}</details></section>
{{end}}{{template "bottom"}}{{end}}

{{define "wfJob"}}<input type="hidden" name="job_id" value="{{.JobID}}">{{end}}
{{define "wfAnswer"}}<form method="post" action="/workflow/save" class="editor">{{template "wfAnswerFields" .}}</form>{{end}}
{{define "wfAnswerFields"}}<input type="hidden" name="action" value="answer"><input type="hidden" name="question_id" value="{{.id}}">
<label>Reusable answer<textarea name="answer" rows="2">{{.answer}}</textarea></label><div><button class="btn secondary">Save answer</button></div>{{end}}
{{define "wfMail"}}<form method="post" action="/workflow/save" class="editor">{{template "wfJob" .}}<input type="hidden" name="action" value="mail">
<label>Employer<input name="company" value="{{.Company}}" required></label><label>Role title<input name="role" value="{{.Role}}" required></label>
<label>Gmail message ID<input name="message_id" required></label><label>Received on<input type="date" name="received" required value="{{.Today}}"></label>
<label>Message type<select name="kind"><option>Receipt</option><option>Recruiter reply</option><option>Interview</option><option>Rejection</option></select></label><label>Relevant summary<textarea name="summary" rows="2"></textarea></label>
<fieldset><legend>Employer response timing (optional)</legend><label>Promised date<input type="date" name="follow_up"></label><p>Or enter the upper end of the stated window from the message date.</p><label>Response window<input type="number" name="window" min="1" max="365"></label><label>Window unit<select name="unit"><option>days</option><option>business days</option><option>weeks</option></select></label></fieldset>
<div><button class="btn primary">Record email</button></div></form>{{end}}`
