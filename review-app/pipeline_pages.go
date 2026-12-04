package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type autofillInput struct {
	JobID       int64  `json:"job_id"`
	RunID       string `json:"run_id" jsonschema:"Reviewed résumé run ID"`
	Field       string `json:"field" jsonschema:"name, email or phone"`
	Value       string `json:"value" jsonschema:"Value observed on the employer form, including an empty string for a blank field"`
	CallingCode string `json:"calling_code,omitempty" jsonschema:"Observed separate country calling code, for example +1"`
}

type autofillResult struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

type resumeStudioPage struct {
	Nav           Nav
	Job           Job
	Current       *pipelineRecord
	History       []pipelineRecord
	Active        *pipelineRecord
	Preview       *previewResult
	Education     *educationAutofillResult
	Employment    *employmentAutofillResult
	Autofill      *autofillResult
	Upload        *uploadChoice
	UploadInput   uploadInput
	ComparedField string
}

const studioHTML = `{{define "criticVerdict"}}<p><strong>{{.Decision}}</strong></p>{{range .Findings}}<p><strong>{{.Severity}}</strong> {{.Issue}} {{with .Quote}}<q>{{.}}</q>{{end}} {{.Correction}}</p>{{end}}{{if .Gaps}}<details><summary>Remaining job requirements</summary><ul>{{range .Gaps}}<li>{{.}}</li>{{end}}</ul></details>{{end}}{{end}}
{{define "resumeStudio"}}{{template "top" .Nav}}
<p><a href="/track?id={{.Job.ID}}#documents">Back to {{.Job.Title}} at {{.Job.Company}}</a></p>
<section class="panel"><h1>Tailored résumé</h1><p>{{.Job.Title}} · {{.Job.Company}}</p>
{{if .Active}}<p role="status">{{.Active.Phase}}. This page refreshes while the review runs.</p>
{{else}}<form method="post" action="/resume-pipeline"><input type="hidden" name="job_id" value="{{.Job.ID}}">
<p>Two writers independently tailor a résumé to this job using your professional evidence. An editor compares eligible drafts and cites the passages that decided the choice. A fact-checker traces the selected résumé’s claims to your evidence. A separate reader sees the exported résumé without the job posting. The hiring reviewer checks whether the work that stood out addresses this employer’s priorities. A final reviewer looks for a stronger work or project example you could use for this employer. You can download the résumé after review.</p>
<p class="meta">Uses your signed-in Codex CLI. It sends the posting, professional evidence and publication rules to the model. The tracker adds your contact details locally.</p>
<details><summary>Supply the employer’s posting text</summary><input type="hidden" name="posting_url" value="{{.Job.URL}}"><label>Original job description <textarea name="posting_text" rows="7"></textarea></label><p class="meta">Pasted text takes precedence for this run. Otherwise the tracker checks Greenhouse, Lever or Ashby and falls back to a saved copy or the tracker fields.</p></details>
<label>Employment order <select name="recent_experience_first"><option value="">Saved order</option><option value="1">Most recent first</option></select></label>
<label><input type="checkbox" name="use_saved_contacts" value="1"> Use the saved résumé’s name and reply details for this application</label>
<label><input type="checkbox" name="ascii_web_addresses" value="1"> Use ASCII web addresses for this application</label><p class="meta">Choose this if an employer’s form changes accented or non-Latin characters in your portfolio URL.</p>
<button class="btn primary">Generate and review résumé</button></form>{{end}}</section>
{{with .Current}}<section class="panel"><h2>{{.Phase}}</h2>{{if .Error}}<p>{{.Error}}</p>{{end}}
{{if .Report.ContactChanges}}<p>{{if .Report.UsedSavedContacts}}Kept saved résumé details{{else}}Updated from Profile{{end}} · {{range $i, $v := .Report.ContactChanges}}{{if $i}}, {{end}}{{$v}}{{end}}</p>{{end}}
{{if .Report.RecentExperienceFirst}}<p>Employment order · Most recent first</p>{{else if .Report.NewerRoleLater}}<p>A more recent role appears below an older one. Choose <strong>Most recent first</strong> above to lead with recent work in a new version.</p>{{end}}
{{if .Report.ASCIIWebAddresses}}<p>International web addresses use their ASCII URL spelling in this version.</p>{{end}}
{{with .Report.Posting}}<details><summary>Job posting used for this review</summary><p>{{if .Cached}}Saved copy of {{end}}{{.Origin}}{{with .Title}} · {{.}}{{end}}{{with .ReadAt}} · captured {{.}}{{end}}</p>{{with .URL}}<p><a href="{{.}}">Original listing</a></p>{{end}}{{with .Note}}<p>{{.}}</p>{{end}}{{if .Text}}<ol>{{range .SourceLines}}<li id="posting-line-{{.Line}}" value="{{.Line}}">{{.Text}}</li>{{end}}</ol>{{end}}{{with .CriteriaBasis}}<p>Criterion source · {{.}}</p>{{end}}{{with .Fields}}<details><summary>Saved tracker fields</summary><dl>{{range $key,$value:=.}}<dt>{{$key}}</dt><dd>{{$value}}</dd>{{end}}</dl></details>{{end}}</details>{{end}}
{{if eq .Report.Status "approved"}}{{if and .Report.RequiredTotal (not .Report.HasCriteriaReview)}}<p>Required skill wording found for {{.Report.RequiredFound}} of {{.Report.RequiredTotal}} recorded terms.</p>{{end}}
{{with $.Upload}}<h3>File for this application</h3><p role="status">{{.Message}}</p>
{{with .File}}<p><a class="btn primary" href="/resume-pipeline/file?job={{$.Current.JobID}}&amp;run={{$.Current.ID}}&amp;format={{.Format}}" download>{{.Name}}</a> <small>{{.Bytes}} bytes</small></p>{{end}}
{{if .Evidence}}<ul>{{range .Evidence}}<li>{{if .Line}}<a href="#posting-line-{{.Line}}">{{.Source}} · line {{.Line}}</a>{{else}}{{.Source}}{{end}} · {{.Text}}</li>{{end}}</ul>{{end}}{{end}}
<details {{if $.UploadInput.RunID}}open{{end}} id="upload-check"><summary>Check the employer’s upload field</summary>
<form id="resume-upload-form" method="post" action="/resume-pipeline#upload-check" autocomplete="off"><input type="hidden" name="action" value="select_upload"><input type="hidden" name="job_id" value="{{.JobID}}"><input type="hidden" name="run" value="{{.ID}}">
<label>Accepted file types <input name="accept" value="{{$.UploadInput.Accept}}" maxlength="1024" placeholder=".pdf,.docx"></label>
<label>Maximum file size <input name="max_size" value="{{$.UploadInput.MaxSize}}" maxlength="60" placeholder="2 MB"></label>
<label>Instructions beside the résumé field <textarea name="instructions" maxlength="4096" rows="2">{{$.UploadInput.Instructions}}</textarea></label><button class="btn">Choose a matching file</button></form></details>
<p class="linkrow-inline"><a href="/resume-pipeline/file?job={{.JobID}}&amp;run={{.ID}}&amp;format=pdf">Reviewed PDF</a> · <a href="/resume-pipeline/file?job={{.JobID}}&amp;run={{.ID}}&amp;format=docx">Word</a> · <a href="/resume-pipeline/file?job={{.JobID}}&amp;run={{.ID}}&amp;format=txt">Plain text</a></p>
<details {{if $.Preview}}open{{end}} id="preview"><summary>Check employer résumé preview</summary>
<label>File used for this preview <select form="resume-upload-form" name="preview_format"><option value="">Unspecified</option><option value="pdf" {{if eq $.UploadInput.PreviewFormat "pdf"}}selected{{end}}>PDF</option><option value="docx" {{if eq $.UploadInput.PreviewFormat "docx"}}selected{{end}}>Word</option><option value="txt" {{if eq $.UploadInput.PreviewFormat "txt"}}selected{{end}}>Plain text</option></select></label>
<label>Full résumé text shown by the employer <textarea form="resume-upload-form" name="preview" rows="5" autocomplete="off"></textarea></label>
<button class="btn" form="resume-upload-form" formaction="/resume-pipeline#preview" name="compare_preview" value="1">Compare preview with approved résumé</button>
{{with $.Preview}}<p role="status">{{.Message}}</p>{{if .Encoding}}<p>Some characters changed during text conversion. Compare the spelling with the approved plain text.{{with $.Upload}}{{with .File}}{{if eq .Format "txt"}} <a href="/resume-pipeline/file?job={{$.Job.ID}}&amp;run={{$.Current.ID}}&amp;format=txt">Download the matching plain-text résumé</a>.{{end}}{{end}}{{end}}</p>{{end}}{{if .Entities}}<p>The preview contains escaped characters such as &amp;amp; in place of the original punctuation.</p>{{end}}
{{if .Omissions}}<ul aria-label="Missing résumé content">{{range .Omissions}}<li><strong>{{.Label}}</strong> · {{if eq .Kind "employment"}}Work entry{{else}}Section{{end}} · approved lines {{.FirstLine}}–{{.LastLine}}</li>{{end}}</ul>{{end}}
{{if .Lines}}{{if .Omissions}}<details><summary>Compare individual lines</summary>{{end}}<ul>{{range .Lines}}<li>Line {{.Number}} · {{.Text}}</li>{{end}}</ul>{{if .Omissions}}</details>{{end}}{{end}}{{if eq .Status "different"}}<p>If the employer offers an editable résumé text field, you can paste the approved plain text there and check again.</p>{{end}}{{end}}</details>
<details {{if $.Autofill}}open{{end}}><summary>Check employer autofill</summary>
<form method="post" action="/resume-pipeline#autofill" id="autofill" autocomplete="off">
<input type="hidden" name="action" value="compare_autofill"><input type="hidden" name="job_id" value="{{.JobID}}"><input type="hidden" name="run" value="{{.ID}}">
<label>Employer field <select name="field"><option value="phone">Phone</option><option value="email" {{if eq $.ComparedField "email"}}selected{{end}}>Email</option><option value="name" {{if eq $.ComparedField "name"}}selected{{end}}>Full name</option></select></label>
<label>Value shown on the employer form <input name="value" maxlength="500"></label>
<label>Separate phone calling code, if shown <input name="calling_code" placeholder="+1" maxlength="4"></label>
<button class="btn">Compare with this résumé</button></form>{{with $.Autofill}}<p role="status">{{.Message}}</p>{{end}}</details>
{{with $.Education}}{{if .Entries}}<details id="education-autofill" {{if .Selected}}open{{end}}><summary>Check education autofill</summary>
<form method="post" action="/resume-pipeline#education-autofill" autocomplete="off">
<input type="hidden" name="action" value="compare_education"><input type="hidden" name="job_id" value="{{$.Job.ID}}"><input type="hidden" name="run" value="{{$.Current.ID}}">
<label>Education entry <select name="entry">{{range .Entries}}<option value="{{.Number}}" {{if eq .Number $.Education.Selected}}selected{{end}}>{{.School}} · {{if .Credential}}{{.Credential}}{{else}}{{.Coursework}}{{end}}{{with .Dates}} · {{.}}{{end}}</option>{{end}}</select></label>
<label>Education field <select name="field"><option value="school">School</option><option value="credential" {{if eq .Field "credential"}}selected{{end}}>Full degree or credential</option><option value="dates" {{if eq .Field "dates"}}selected{{end}}>Complete education dates</option></select></label>
<label>Value shown in the education field <input name="value" maxlength="1000"></label><button class="btn">Compare education field</button></form>
{{if .Selected}}<p role="status">{{.Message}}</p>{{with .Reference}}<dl><dt>School</dt><dd>{{.School}}</dd>{{with .Credential}}<dt>Degree or credential</dt><dd>{{.}}</dd>{{end}}{{with .Coursework}}<dt>Coursework</dt><dd>{{.}}</dd>{{end}}{{with .Dates}}<dt>Education dates</dt><dd>{{.}}</dd>{{end}}</dl>{{end}}{{end}}</details>{{end}}{{end}}
{{with $.Employment}}<details {{if .Selected}}open{{end}}><summary>Check work history autofill</summary>{{if .Entries}}
<form method="post" action="/resume-pipeline#work-autofill" id="work-autofill" autocomplete="off">
<input type="hidden" name="action" value="compare_employment"><input type="hidden" name="job_id" value="{{$.Job.ID}}"><input type="hidden" name="run" value="{{$.Current.ID}}">
<label>Entry in this résumé <select name="entry">{{range .Entries}}<option value="{{.Number}}" {{if eq .Number $.Employment.Selected}}selected{{end}}>{{.Title}} · {{.Employer}}{{with .Dates}} · {{.}}{{end}}</option>{{end}}</select></label>
<label>Job title on the form <input name="job_title" maxlength="1000"></label>
<label>Employer on the form <input name="employer" maxlength="1000"></label>
<button class="btn">Compare work entry</button></form>
{{if .Selected}}<p role="status">{{.Message}}</p>{{with .Reference}}<dl><dt>Job title · {{$.Employment.TitleLabel}}</dt><dd>{{.Title}}</dd><dt>Employer · {{$.Employment.EmployerLabel}}</dt><dd>{{.Employer}}</dd></dl>{{end}}{{end}}{{else}}<p>This résumé version has no separate job title and employer fields to compare.</p>{{end}}</details>{{end}}{{end}}
{{range .Report.Rounds}}<h3>Draft {{.Number}}</h3>{{if .UnchangedFrom}}<p>The reviewers’ findings from draft {{.UnchangedFrom}} still apply to this wording.</p>{{end}}{{with .Comparison}}<details><summary>Why this draft was selected</summary>{{with .Criterion}}<p><strong>Job criterion</strong> · {{.Text}}{{if .FirstLine}} · <a href="#posting-line-{{.FirstLine}}">posting line {{.FirstLine}}</a>{{end}}</p>{{end}}<p>{{.Reason}}</p>{{if .SelectedLine}}<dl><dt>Selected draft{{with .SelectedPassage}} · passage {{.}}{{else}}{{with .SelectedVersion}} · {{.}}{{end}}{{end}}</dt><dd><q>{{.SelectedLine}}</q></dd><dt>Alternative draft{{with .OtherPassage}} · passage {{.}}{{else}}{{with .AlternativeVersion}} · {{.}}{{end}}{{end}}</dt><dd><q>{{.OtherLine}}</q></dd></dl>{{end}}</details>{{end}}{{with .Reordered}}<details><summary>Bullet order revised</summary><p>The hiring reviewer requested a change in emphasis. The tracker moved the original bullets within each entry and sent the new files for review.</p>{{range .}}<strong>{{.Heading}}</strong><ol>{{range .After}}<li>{{.}}</li>{{end}}</ol><details><summary>Previous order</summary><ol>{{range .Before}}<li>{{.}}</li>{{end}}</ol></details>{{end}}</details>{{end}}{{with .Opening}}<details><summary>Why this opening</summary><p><strong>{{.Label}}</strong> · {{.Reason}}</p></details>{{end}}{{with .Exports}}<p>File checks passed. PDF and Word preserved the résumé text in reading order. Employment fields were checked wherever the source identified them separately. Both files meet the 2.5 MB size limit.{{with .PDFLinks}} The tracker verified {{.}} web {{if eq . 1}}link{{else}}links{{end}} in the PDF.{{end}}{{with .WordLayout}} {{if .Pages}}Microsoft Word rendered one page{{else}}The local layout estimate fits one Word page{{end}} with {{.BodyPoints}} pt body text{{if .CompactHeadings}} and compact section spacing{{end}}.{{end}}</p>{{with .WrappedEducation}}<details><summary>Education fields that wrap in the PDF</summary><ul>{{range .}}<li><strong>{{.Label}}</strong> · {{.Text}}</li>{{end}}</ul><p>Compare the employer’s education fields with this résumé after uploading.</p></details>{{end}}{{with .WrappedEmployment}}<details><summary>Employment fields that wrap in the PDF</summary><p>Check these fields after upload. The Word file keeps each one in its own paragraph.</p><ul>{{range .}}<li><strong>{{.Label}}</strong> · {{.Text}}</li>{{end}}</ul></details>{{end}}{{end}}{{range .LocalFindings}}<p>{{.}}</p>{{end}}{{if .LocalWarnings}}<details><summary>Layout and wording notes</summary><ul>{{range .LocalWarnings}}<li>{{.}}</li>{{end}}</ul></details>{{end}}
{{with .Review}}<h4>Fact check</h4>{{template "criticVerdict" .}}{{with .ClaimEvidence}}<p>Checked the source evidence for {{len .}} résumé lines.</p>{{end}}{{end}}
{{with .OmissionReview}}<details><summary>Check for missed evidence</summary>{{if .FromRound}}<p>The résumé wording matches draft {{.FromRound}}. Its requested revision still applies.</p>{{end}}<p><strong>{{if eq .Decision "revise"}}Revision requested{{else}}Draft retained{{end}}</strong> · {{.Reason}}</p>{{with .Criterion}}<p>Job criterion · {{.Text}}{{if .FirstLine}} · <a href="#posting-line-{{.FirstLine}}">posting line {{.FirstLine}}</a>{{end}}</p>{{end}}{{if .Fact}}<p>{{.Heading}}</p><blockquote>{{.Fact.Text}}</blockquote>{{end}}</details>{{end}}
{{with .FirstRead}}<details><summary>What stood out without the job posting</summary><p>{{.Focus}}</p>{{range .Quotes}}<blockquote>{{.}}</blockquote>{{end}}</details>{{end}}
{{with .HiringReview}}<h4>Hiring review</h4>{{template "criticVerdict" .}}{{with .OrderReason}}<p>{{.}}</p>{{end}}
{{if .Criteria}}<details><summary>Evidence for {{len .Criteria}} job criteria</summary><p>{{.CriteriaSummary}}. Each quotation comes from the reviewed PDF. A résumé can earn approval while a job requirement remains open.</p><dl>{{range .Criteria}}{{with .Criterion}}<dt><strong class="criterion-text">{{.Text}}</strong> · {{.Category}}{{if .FirstLine}} · <a href="#posting-line-{{.FirstLine}}">posting line {{.FirstLine}}{{if ne .LastLine .FirstLine}}–{{.LastLine}}{{end}}</a>{{end}}{{if .GroupText}} within “{{.GroupText}}”{{end}}{{if .Years}} · recorded minimum of {{.Years}} years{{end}}</dt>{{end}}<dd>{{.Label}}. {{.Explanation}}{{if and (ne .Status "shown") .Criterion}}{{if .Criterion.CredentialName}}<p class="meta">If you hold this credential, add its exact title and current status or validity date to a résumé-enabled Profile entry. Keep exam preparation labeled as training.</p>{{end}}{{end}}{{with .Count}}{{template "skillCount" .}}{{end}}{{range .Quotes}}<blockquote>{{.}}</blockquote>{{end}}</dd>{{end}}</dl></details>{{end}}{{end}}{{end}}
{{if .Report.SourceMap}}<details><summary>Evidence for each résumé line</summary>{{if .Report.IndependentSources}}<p>The fact-checker selected the profile notes supporting each claim in this version.{{with .Report.PercentageLineCount}} The tracker also checked percentage units, ranges and qualifiers in {{.}} {{if eq . 1}}line{{else}}lines{{end}}.{{end}}</p>{{end}}{{$facts := .Report.FactIndex}}{{$groups := .Report.SourceGroups}}<dl>{{range .Report.SourceMap}}<dt>{{.Text}}</dt><dd><ul>{{range .Sources}}{{$note := index $facts .}}<li>{{if $note.Text}}{{$note.Text}} <small>{{with index $groups $note.Group}}{{.}} · {{end}}{{.}}</small>{{else}}{{.}}{{end}}</li>{{end}}</ul></dd>{{end}}</dl></details>{{end}}</section>{{end}}
{{if .History}}<section class="panel"><h2>Previous runs</h2><ul>{{range .History}}<li><a href="/resume-pipeline?job={{.JobID}}&amp;run={{.ID}}">{{.Started}} · {{.Phase}}</a></li>{{end}}</ul></section>{{end}}{{template "bottom"}}{{end}}`

func studioURL(job int64, id string) string {
	return fmt.Sprintf("/resume-pipeline?job=%d&run=%s", job, id)
}
func registerPipelinePages(db *sql.DB) {
	http.HandleFunc("/resume-pipeline", func(w http.ResponseWriter, r *http.Request) {
		if webBuild {
			http.Error(w, "Résumé generation runs in the local desktop tracker.", http.StatusNotImplemented)
			return
		}
		dir := dataDir
		id := positive(r.URL.Query().Get("job"))
		switch r.Method {
		case http.MethodPost:
			if !localPost(r) {
				http.Error(w, "Local browser origin required", 403)
				return
			}
			// A URL-encoded UTF-8 preview can take three bytes per input byte.
			r.Body = http.MaxBytesReader(w, r.Body, 3*(previewByteLimit+1024+4096+60)+1024)
			if err := parseForm(r); err != nil {
				http.Error(w, "Invalid form", 400)
				return
			}
			id = positive(r.FormValue("job_id"))
		case http.MethodGet:
		default:
			http.Error(w, "Method not allowed", 405)
			return
		}
		job, err := loadJob(db, id)
		if err == sql.ErrNoRows || id == 0 {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "Could not read job", 500)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		action := r.PostForm.Get("action")
		if action == "select_upload" && r.PostForm.Get("compare_preview") == "1" {
			action = "compare_preview"
		}
		compare := action == "compare_education" || action == "compare_employment" || action == "compare_autofill" || action == "compare_preview" || action == "select_upload"
		if action != "" && !compare {
			http.Error(w, "Unknown action", 400)
			return
		}
		if r.Method == http.MethodPost && !compare {
			in := generationInput{JobID: id, UseSavedContacts: r.PostForm.Get("use_saved_contacts") == "1", RecentExperienceFirst: r.PostForm.Get("recent_experience_first") == "1", ASCIIWebAddresses: r.PostForm.Get("ascii_web_addresses") == "1", PostingURL: r.PostForm.Get("posting_url"), PostingText: r.PostForm.Get("posting_text")}
			if err := in.validate(job.URL); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			rec, started, err := startPipeline(dir, id)
			if err != nil {
				http.Error(w, "Could not start generation", 500)
				return
			}
			if !started && (in.UseSavedContacts || in.PostingText != "" || in.ASCIIWebAddresses || in.RecentExperienceFirst) {
				http.Error(w, "A review is already running. Start a new review with these settings once it finishes.", 409)
				return
			}
			if started {
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 83*time.Minute)
					defer cancel()
					if _, err := executePipeline(ctx, db, dir, rec, in, codexResumePass); err != nil {
						log.Printf("store résumé run %s: %v", rec.ID, err)
					}
				}()
			}
			http.Redirect(w, r, studioURL(id, rec.ID), http.StatusSeeOther)
			return
		}
		page := resumeStudioPage{Nav: loadNav(db, "apps", "Tailored résumé"), Job: job}
		pipelineWork.Lock()
		active, running := pipelineWork.active[pipelineDirectory(dir, id)]
		pipelineWork.Unlock()
		if running {
			page.Active = &active
			if !compare {
				w.Header().Set("Refresh", "6")
			}
		}
		page.History, err = pipelineHistory(dir, id)
		if err != nil {
			http.Error(w, "Could not read review history", 500)
			return
		}
		requested := r.URL.Query().Get("run")
		if compare {
			requested = r.PostForm.Get("run")
		}
		if (action == "compare_employment" || action == "compare_education") && requested == "" {
			http.Error(w, "Select an approved résumé version.", http.StatusBadRequest)
			return
		}
		if action == "compare_preview" {
			result, err := checkReviewedPreview(dir, previewInput{JobID: id, RunID: requested, Text: r.PostForm.Get("preview")})
			if os.IsNotExist(err) {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				http.Error(w, "Could not compare the preview. Check the reviewed version and the 128 KiB text limit.", 400)
				return
			}
			page.Preview = &result
		}
		if action == "compare_autofill" {
			in := autofillInput{JobID: id, RunID: requested, Field: r.PostForm.Get("field"), Value: r.PostForm.Get("value"), CallingCode: r.PostForm.Get("calling_code")}
			result, err := checkReviewedAutofill(dir, in)
			if os.IsNotExist(err) {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				http.Error(w, "Could not compare the field. Check the selected field, calling code and reviewed version.", 400)
				return
			}
			page.Autofill = &result
			page.ComparedField = in.Field
		}
		for i := range page.History {
			if requested == "" || page.History[i].ID == requested {
				page.Current = &page.History[i]
				break
			}
		}
		if requested != "" && page.Current == nil && (!running || active.ID != requested) {
			http.Error(w, "This run has no saved review. If the server stopped, start a new run from the job.", 404)
			return
		}
		if page.Current != nil && page.Current.Report.Status == "approved" {
			in := uploadInput{JobID: id, RunID: page.Current.ID}
			if action == "select_upload" || action == "compare_preview" {
				in.Accept = r.PostForm.Get("accept")
				in.MaxSize = r.PostForm.Get("max_size")
				in.Instructions = r.PostForm.Get("instructions")
				in.PreviewFormat = r.PostForm.Get("preview_format")
				page.UploadInput = in
				in.PreviewText = r.PostForm.Get("preview")
			}
			choice, err := chooseResumeUpload(dir, *page.Current, in)
			if err != nil {
				if action == "select_upload" {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				choice = uploadChoice{Status: "unavailable", Message: "The attachment could not be verified. Check this run’s files before uploading."}
				if action == "compare_preview" {
					choice.Message = "The preview was compared. File selection needs attention. " + err.Error()
				}
			}
			page.Upload = &choice
			work := employmentAutofillInput{}
			if action == "compare_employment" {
				work.Entry = int(positive(r.PostForm.Get("entry")))
				if work.Entry == 0 {
					http.Error(w, "Select a work entry from this résumé.", http.StatusBadRequest)
					return
				}
				work.JobTitle, work.Employer = r.PostForm.Get("job_title"), r.PostForm.Get("employer")
			}
			_, plain, fileErr := reviewedFileBytes(dir, *page.Current, "txt")
			if fileErr == nil {
				lines := resumeDisplayLines(string(plain))
				fields, err := compareEmploymentEntries(employmentReferencesFromLines(lines), work)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				page.Employment = &fields
				in := educationAutofillInput{}
				if action == "compare_education" {
					in.Entry = int(positive(r.PostForm.Get("entry")))
					in.Field, in.Value = r.PostForm.Get("field"), r.PostForm.Get("value")
					if in.Entry == 0 {
						http.Error(w, "Select an education entry from this résumé.", http.StatusBadRequest)
						return
					}
				}
				ed, err := compareEducationEntries(educationReferences(lines), in)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				page.Education = &ed
			} else if action == "compare_education" || action == "compare_employment" {
				http.Error(w, "Could not verify the archived résumé text for this entry.", http.StatusBadRequest)
				return
			}
		} else if action == "select_upload" || action == "compare_employment" || action == "compare_education" {
			http.Error(w, "An approved résumé review is required.", http.StatusConflict)
			return
		}
		render(w, "resumeStudio", page)
	})
	http.HandleFunc("/resume-pipeline/file", func(w http.ResponseWriter, r *http.Request) {
		if webBuild || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		name, b, err := pipelineFile(dataDir, positive(q.Get("job")), q.Get("run"), q.Get("format"))
		if os.IsNotExist(err) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "Could not verify this reviewed file", 409)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", mime.TypeByExtension(filepath.Ext(name)))
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		_, _ = w.Write(b)
	})
}

func addPipelineTool(s *mcp.Server, db *sql.DB) {
	mcp.AddTool(s, &mcp.Tool{Name: "select_resume_upload", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}, Description: "Choose a hash-verified attachment from an approved résumé run using its employer instructions and the observed résumé field types and size limit. A full employer preview can identify omitted sections or jobs, or an encoding change, and guide a retry in an accepted format. Returns a local path, MIME type, byte count and SHA-256 when a file matches."}, func(_ context.Context, _ *mcp.CallToolRequest, in uploadInput) (*mcp.CallToolResult, uploadChoice, error) {
		if webBuild {
			return nil, uploadChoice{}, fmt.Errorf("use the desktop tracker for reviewed résumés")
		}
		rec, err := readPipelineRecord(dataDir, in.JobID, in.RunID)
		if err != nil {
			return nil, uploadChoice{}, err
		}
		choice, err := chooseResumeUpload(dataDir, rec, in)
		return nil, choice, err
	})
	mcp.AddTool(s, &mcp.Tool{Name: "compare_resume_preview", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}, Description: "Compare the full text shown in an employer’s résumé preview with the approved version for this job. Returns changed or missing source lines, identifiable omitted sections or employment entries, and observed encoding differences. The local tracker discards the preview after the comparison."}, func(_ context.Context, _ *mcp.CallToolRequest, in previewInput) (*mcp.CallToolResult, previewResult, error) {
		if webBuild {
			return nil, previewResult{}, fmt.Errorf("use the desktop tracker for reviewed résumés")
		}
		result, err := checkReviewedPreview(dataDir, in)
		return nil, result, err
	})
	mcp.AddTool(s, &mcp.Tool{Name: "compare_resume_education", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}, Description: "List education entries from an approved résumé, or compare one employer autofill field with its exact reviewed school, credential or dates. Coursework is listed separately. An observed value is used only for this request."}, func(_ context.Context, _ *mcp.CallToolRequest, in educationAutofillInput) (*mcp.CallToolResult, educationAutofillResult, error) {
		if webBuild {
			return nil, educationAutofillResult{}, fmt.Errorf("use the desktop tracker for reviewed résumés")
		}
		_, data, err := pipelineFile(dataDir, in.JobID, in.RunID, "txt")
		if err != nil {
			return nil, educationAutofillResult{}, err
		}
		result, err := compareEducationEntries(educationReferences(resumeDisplayLines(string(data))), in)
		return nil, result, err
	})
	mcp.AddTool(s, &mcp.Tool{Name: "compare_resume_employment", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}, Description: "List the structured work entries in an approved résumé. Pass an entry number and the employer form's job_title and employer to check that row. Returns the source values and each field's status. Observed values are discarded."}, func(_ context.Context, _ *mcp.CallToolRequest, in employmentAutofillInput) (*mcp.CallToolResult, employmentAutofillResult, error) {
		if webBuild {
			return nil, employmentAutofillResult{}, fmt.Errorf("use the desktop tracker for reviewed résumés")
		}
		rec, err := readPipelineRecord(dataDir, in.JobID, in.RunID)
		if err != nil {
			return nil, employmentAutofillResult{}, err
		}
		result, err := compareReviewedEmployment(dataDir, rec, in)
		return nil, result, err
	})
	mcp.AddTool(s, &mcp.Tool{Name: "compare_resume_autofill", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}, Description: "Compare a field observed on an employer form with a hash-verified local reviewed résumé. Accepts name, email or phone and an optional separate phone calling code. Returns the comparison without storing observed contact values or contacting the employer."}, func(_ context.Context, _ *mcp.CallToolRequest, in autofillInput) (*mcp.CallToolResult, autofillResult, error) {
		if webBuild {
			return nil, autofillResult{}, fmt.Errorf("use the desktop tracker for reviewed résumés")
		}
		result, err := checkReviewedAutofill(dataDir, in)
		return nil, result, err
	})
	mcp.AddTool(s, &mcp.Tool{Name: "generate_reviewed_resume", Description: "Generate a tailored résumé for a saved job using two independent writers, a blind comparison against the job, an opening editor when applicable, an independent first read without the posting, separate fact and hiring reviews, and a final challenge for overlooked job-specific evidence. Sends the posting and professional evidence to the signed-in model. Up to three review rounds. Returns versioned local PDF, DOCX and TXT files only on approval, plus review findings. Does not submit an application."}, func(ctx context.Context, _ *mcp.CallToolRequest, in generationInput) (*mcp.CallToolResult, map[string]any, error) {
		if webBuild {
			return nil, nil, fmt.Errorf("use the desktop tracker to generate résumés")
		}
		job, err := loadJob(db, in.JobID)
		if err != nil {
			return nil, nil, err
		}
		if err := in.validate(job.URL); err != nil {
			return nil, nil, err
		}
		dir := dataDir
		rec, fresh, err := startPipeline(dir, in.JobID)
		if err != nil {
			return nil, nil, err
		}
		if !fresh && (in.UseSavedContacts || in.PostingText != "" || in.ASCIIWebAddresses || in.RecentExperienceFirst) {
			return nil, nil, fmt.Errorf("a review is already running with its own settings")
		}
		if fresh {
			rec, err = executePipeline(ctx, db, dir, rec, in, codexResumePass)
			if err != nil {
				return nil, nil, err
			}
		}
		files := map[string]string{}
		for ext, file := range rec.Files {
			files[ext] = filepath.Join(pipelineDirectory(dir, in.JobID), rec.ID, file)
		}
		reply := map[string]any{"run": rec, "files": files, "view": studioURL(in.JobID, rec.ID)}
		if rec.Report.Status == "approved" {
			choice, err := chooseResumeUpload(dir, rec, uploadInput{})
			if err != nil {
				return nil, nil, err
			}
			reply["upload"] = choice
		}
		return nil, reply, nil
	})
}
