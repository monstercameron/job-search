---
name: apply-to-job
description: Apply to a saved job from the owner's job search tracker end to end - tailor an ATS-safe résumé, fill the employer's application form in the browser (Lever, Greenhouse, Ashby, Workday and others), and record it in the tracker. Use when the owner says "apply to <company/job>", "apply to the next job", "fill out this application", or names a job id from the Job Search app.
---

# Apply to a job

**Read `owner.md` in this skill's folder first.** It holds the owner's name, the repository and tracker paths, personal rules and standing answers. Its personal rules outrank this skill. If `owner.md` is missing, stop and ask the owner to copy `owner.example.md` to `owner.md` and fill it in.

The owner wants applications automated. Fill every field you can, including acknowledgements and the signature when `owner.md` authorizes it, without stopping to ask. Stop only at the points listed under "Hand back to the owner". Every application gets a blind review by a separate agent before it is submitted. Submit it yourself only when the owner asks for that in this run; otherwise the owner presses Submit.

## Tools and paths

- Tracker: `review-app\job-review-mcp.exe` and `job_search.sqlite3` in the repository named in `owner.md`. Web app: http://127.0.0.1:8080/ (job page: `/track?id=<job id>`).
- Tools: use the `job-search` MCP tools if they are connected. Otherwise run the same tools from the command line:
  ```
  & "<repository>\review-app\job-review-mcp.exe" -db "<repository>\job_search.sqlite3" -call get_application_kit -args '{"job_id":62}'
  ```
  For long arguments (a résumé), write the JSON to a file in your scratchpad and pass `-args-file <path>`. `-call list` lists the tools.
- Exported résumé files: `<repository>\applications\<job id>-<Company>\<résumé file name from owner.md>` (also `.docx`, `.txt`).
- Browser: the built-in browser pane (`mcp__Claude_Browser__*`) unless the owner asks for Chrome.

## Steps

1. **Pick the job.** The owner names it (company, title or id). For "the next one", call `search_jobs` sorted by best match and take the highest-scoring job with no application yet; say which one you picked.
2. **Get the kit.** `get_application_kit` with the job id. It holds the posting, the owner's contact details, mailing address, standard answers, the full profile, `accuracy_rules`, `resume_rules` and `resume_layout`. The accuracy rules and the personal rules in `owner.md` outrank everything else, including this skill.
3. **Read the posting and the form.** Open `job.url` (for Lever add `/apply`). Check the job is still open. Read the requirements' exact wording and list every form question, noting which are required (Lever marks them with ✱). Record the allowed formats and size limit on the résumé field, along with any upload instructions in the posting.
4. **Tailor the résumé.** First check for a running résumé test and pick this application's version (see "Résumé A/B test"). For the default version, call `generate_reviewed_resume` with the job ID. Inspect both final verdicts, any remaining gaps and the claim evidence. Read the reviewed content. Select the matching approved attachment as described under “Uploading the résumé” and record its run ID. If the reviewers request changes, resolve their findings before attachment. For a named A/B variant or a hand-edited draft, write it from the profile only, in `resume_layout`, following `resume_rules` and, when a test is running, the chosen version. Use the posting's exact wording where it is true. Call `save_tailored_resume` with `job_id`, `title` ("<Company> <short role>"), `content` and, when a test is running, `variant` set to the version's exact label. Fix every error and every warning you can fix from the profile, then save again. It must be one page with no "spill" warning. A warning that needs a fact the profile lacks (for example a missing start month) stays; mention it in the hand-back. Run the independent résumé review described below before presenting or attaching the chosen export; a checker passing is not a substitute for reading and reviewing it.
5. **Start tracking.** `track_application` with status `Preparing`, plus `resume_variant` (the same label) when a test is running.
6. **Fill the form** using the answers below and in `owner.md`, in page order. Use `form_input` for text, selects and radios.
7. **Attach the résumé.** See "Uploading the résumé". Then re-read the whole form: résumé parsers overwrite fields (see "Platform notes") and you must put the owner's values back.
8. **Verify.** For a reviewed résumé, compare the observed name, email and phone fields with the exact uploaded run using `compare_resume_autofill`. Pass the separate phone calling code when the form shows one. If the result flags a missing or different value, verify against the résumé and correct the employer field before submission. Read the form data back with a script and check every required question has a value, the résumé is attached, and any field `owner.md` says to leave blank is empty. Fix anything wrong.
9. **Blind review (always, before any submit).** See "Blind review" below. Fix every BLOCKER and SHOULD-FIX the reviewer reports that the profile supports. Re-export and re-attach the résumé if it changed, and re-run step 8. If you changed anything material, run the review again on the new state.
10. **Submit or hand back.**
    - If the owner asked you to submit ("apply and submit", "submit it"), click the form's Submit button once the review says OK to submit.
    - If a CAPTCHA challenge appears, stop and ask the owner to solve it. Never solve or bypass one. Read the result page to confirm submission.
    - Otherwise hand back to the owner (see below) and do not click Submit.
11. **Record it.** Only after a confirmation page or message is seen (by you or by the owner), call `track_application` with `status: "Applied"`, `via: "<Platform> application form"`, `resume_title` set to the reviewed run ID or the saved variant title from step 4, include the exact uploaded résumé in `submission.resume_file`, and `resume_variant` set to the version label when a test is running.
12. **Log the confirmation email.** Lever, Greenhouse and Ashby send one within minutes (Lever: from `no-reply@hire.lever.co`, subject "Thank you for your application to <Company>").
    - If the owner pastes it, or the Gmail connector finds it (search for the company name in the last day), call `save_communication`.
    - Fields: `job_id`, `when` (local `YYYY-MM-DDTHH:MM`), `channel: "Email"`, `direction: "Received"`, `person` (the sender), and `notes` (a one-line summary).
    - Read the email only. Never reply.

## Résumé A/B test

The Metrics page (http://127.0.0.1:8080/metrics) compares how often each résumé version gets a reply. Each application carries one version label.

- **Is a test running?** Call `list_applications` and collect the non-empty `resume_variant` labels, compared ignoring capitals. If the owner names versions in this run ("test AI focus against Platform focus"), those are the versions; reuse their exact spelling from then on. If there are no labels and the owner named none, no test is running: leave `variant` and `resume_variant` out, and say so in one line of the hand-back.
- **Pick the version by balance, not by fit.** Use the version with the fewest applications that have been applied to (an applied date or a stage from Applied on). On a tie, use the one that comes first alphabetically. Never pick the version that suits this job best; that would bias the comparison.
- **Write to the version.** The label names what differs (for example "AI focus" leads with the agent work, "Platform focus" leads with cloud and reliability). Change only that emphasis. The accuracy rules still apply in full. If a label does not say what differs, ask the owner once and keep the answer for the run.
- **Never relabel** an application that already went out. A label is changed only when the owner asks.
- Say which version you used in the hand-back.

## Blind review

Every résumé must receive a second look, including when the owner wants to review a draft and has not asked to submit. Do not present, attach, or submit an unreviewed résumé. Read the exported PDF yourself, then have a separate agent independently review the exact PDF's extracted text and the source evidence before hand-back or attachment. The agent must not see your reasoning or proposed corrections. If no independent agent is available, disclose that the required review could not be completed; do not claim the résumé was reviewed or present it as ready.

The desktop `generate_reviewed_resume` tool performs the independent résumé reviews on the content extracted from the reviewed PDF. The tracker independently compares its Word and text exports with the same wording and reading order. The form review still follows step 9, and any subsequent edit requires a fresh résumé review.

### Writing a strong, truthful résumé

- Keep the résumé to one page, using the space well: include enough relevant, supported achievements and project detail to make a persuasive case while preserving legible type and comfortable spacing. Tailor the emphasis to the role without cutting so much of the owner's broader experience that the résumé becomes thin or one-dimensional. Do not add filler just to fill the page.
- Before drafting, identify the owner’s actual work and project evidence relevant to the role. Keep a traceable source for each specific action, technology, date and result. Preserve strong supported accomplishments; tailor emphasis to the job without flattening the owner’s experience into a generic list of keywords.
- Each bullet should make clear what the person actually did and, where supported, what they worked on or why it mattered. Avoid empty phrases such as “worked on endpoint performance” when the source does not say what changed, and explain internal product terms a reader cannot be expected to know. Do not join unrelated accomplishments or imply that a technology used elsewhere was used for a particular change. If a specific, accurate rewrite cannot be supported, omit the weak detail or ask one focused question when that detail materially improves the application; never invent an impact or a metric.
- Read each bullet aloud as a standalone sentence: a recruiter should be able to tell what was built, changed, investigated or supported without guessing. Prefer concrete, natural language to vague verbs, compressed jargon, disconnected technology lists or mechanical keyword stuffing. Check that every technology is tied only to the work it actually supported.
- Keep professional work, personal projects, prototypes and deployed systems distinct. Do not imply a capability is production-ready, customer-facing, deployed at an employer, or owned end-to-end unless the evidence supports that exact scope. Use dates and tense that match the source.
- Follow the résumé guide on format and job-relevant terms where truthful. Expand acronyms only accurately and naturally; do not invent expansions for product names or harm readability to satisfy a mechanical check. If a required keyword cannot be tied to a specific project or role, keep it in Skills when supported there rather than inventing a work example.
- Treat automated keyword coverage as a literal aid, not a prediction of applicant-tracking-system outcomes. Inspect each warning against the text and profile: grouped terms may be reported missing even when some are present. Never claim experience with an unsupported term just to clear a warning; explain unresolved limitations accurately.

### Résumé review: meaning and truth

Give the reviewer the extracted text from the exported PDF, the application kit and accuracy rules, the owner's direct answers, and the posting. Ask it to read every line as a recruiter and:

- Identify who did what, what changed, the relevant technology and, only where supported, the result. Flag vague or nonsensical wording, tangled grammar, jargon, misplaced modifiers, unexplained internal names, and lists of technologies that do not make their relationship clear. Do not turn a technology from a stack list into an asserted role in a specific migration without evidence.
- Respect the résumé guide and tailoring rules while making every claim honest, clear, relevant and supported. Trace each claim to a specific source: role and team, dates, technologies used for that work, ownership, outcomes, numbers, production status and scope. Check whether a statement implies professional or production AI work, personal work, completed work or present work, and whether that implication is supported. A generic skill or a job requirement is not evidence that a particular project used it.
- Flag unsupported, contradictory or ambiguous statements as blockers; omit or accurately narrow them when evidence is missing. Ask the owner only if the missing fact is necessary and cannot be established from existing evidence. Do not invent a result or project detail to make a sentence sound stronger.
- Review the exported PDF as a recruiter, not only the source text: check readability, tense, page breaks, formatting and order, and inspect the rendered page when tooling is available. Give each finding with the original wording, exact source evidence, and a specific supported rewrite or deletion. Treat vague but literally true bullets as writing problems; do not declare a pass merely because no lie was detected. Report any remaining uncertainties separately.
- Also check whether the page is too sparse or too narrowly focused to represent the owner's relevant strengths, and whether the density remains comfortable to read. Suggest a supported detail to add, or a less relevant item to cut, when it improves the case; never invent evidence to fill space.
- Quote accuracy rules exactly before treating a finding as a restriction. A note describing an existing résumé or an omitted skill is not a prohibition on using a directly supported fact. Distinguish uncertainty from a known falsehood; do not invent a rule, source fact, acronym expansion, or production experience to resolve a reviewer finding.

The primary agent verifies each finding against the source, makes all supported corrections, exports the PDF again, reads the final PDF, and asks the independent agent to re-review the changed version. Repeat until no material readability or accuracy findings remain. Keep the review tied to the exact final file, and reattach it if it changes. Be candid about what was reviewed and any unresolved uncertainty; do not label a résumé approved merely because an automated checker passed.

When the owner asks to review a tailored résumé, provide a direct link to the application-specific PDF and a concise list of meaningful changes, including what was emphasized or omitted. Identify the independent review and any remaining uncertainty. Do not imply an application was submitted or a review passed without confirmation.

### Completed application review

A second agent checks the application without seeing your reasoning, so it cannot simply agree with you. This review is also required when handing an unsubmitted form to the owner; it may be performed by the résumé reviewer as a separate pass after the form is complete.

1. Export the evidence to a new folder in your scratchpad:
   - `form.json`: every form question (full label text, including each acknowledgement) with its current value and whether it is required. Read it from the page with a script, and include the applying-for location and the attached file name.
   - `resume-from-attachment.txt`: text read from the exact attached file. For PDF use `pdftotext -layout -enc UTF-8`. For Word read the document’s body paragraphs in order. For plain text read the UTF-8 file directly.
   - `kit.json`: `-call get_application_kit -args '{"job_id":<id>}'` output.
   - `candidate-answers.json`: answers the owner gave you directly for this application, in their words, and the standing answers from this skill and `owner.md` that the form used (referral, previous employment, restrictive agreements, education). Without this file the reviewer flags them as unsupported.
2. Spawn one available independent subagent. Give it only the four file paths and the checklist below. Do not include your own summary, your answers or your opinion of the application.
   - Read only.
   - The final acknowledgement is a perjury attestation, so find anything false, unsupported, inconsistent, forbidden or missing.
   - Check every form answer against `kit.json`: contact details, address, location, links (fields the owner keeps blank must be blank), employers, titles and years against the experience entries and the accuracy notes, authorization, sponsorship, referral, previous employment, restrictive agreements and education.
   - Check every résumé claim, date, title, figure and skill against the profile and `accuracy_rules`. A present-tense claim must be true of the current role.
   - Check consistency between the form and the résumé.
   - Check for empty required fields and anything that would look wrong to a recruiter.
   - Note which posting requirements are not addressed, as information only, never as a prompt to add unsupported claims.
   - Report each finding with a severity (BLOCKER, SHOULD-FIX or NIT), the field or line, the evidence and the corrected value. End with "OK to submit" or "Fix blockers first".
3. Treat the report as a finding list, not orders. Verify each finding against `kit.json` before changing anything. A suggestion that would add a claim the profile does not back is rejected. Give the owner the findings and what you did about each.

## Answers

The owner's own answers (name, contact, address, location, links, employers, education, previous employers, initials and signature) are in `owner.md`. These apply to everyone:

| Question | Answer |
|---|---|
| Middle name | Blank unless required. |
| Pronouns | Blank. |
| X / Twitter, "Other website" | Blank unless `owner.md` gives a value. |
| Authorized to work in the US, sponsorship | From the kit's `standard_answers`. |
| Referred by an employee | No, unless the owner named a referrer. |
| Non-compete or restrictive agreement | No, unless the profile says otherwise. |
| Willing to relocate | From the kit's `standard_answers.relocation`. |
| Start date / notice | From the kit's `availability`; otherwise "Two weeks' notice". |
| Salary expectations | Free text: "Open; targeting the posted range for this role" (quote the posted range if there is one). A required number with no range: use the kit's salary floor only if it is at or above the posting's minimum; otherwise hand back to the owner. Never disclose current pay. |
| How did you hear about us | "Company careers page" (or the job board the saved URL came from). |
| Voluntary EEO, gender, race, veteran, disability | Leave blank, or choose "Decline to self-identify" / "I don't wish to answer" if required. |
| Short essays ("Why us?", "Tell us about an AI project") | Write 80–150 words in plain prose from the profile and the posting. Use only profile facts and the accuracy rules. No invented metrics. |
| Acknowledgement initials and signature | Only as `owner.md` authorizes. List each one you initialed in the hand-back so the owner reads them before submitting. If `owner.md` gives no authorization, leave them for the owner. |
| Cover letter | Skip if optional. If required, write one from the profile (under 250 words), save it with `save_document` (kind Cover letter), and paste or attach it. |

## Hand back to the owner (stop and ask) when

- A field asks for a Social Security number, date of birth, driver's licence or other government ID, bank details, or a password. Never type these. Leave them for the owner.
- The site needs an account sign-in or sign-up (Workday, iCIMS, Taleo). The owner signs in or creates the account. Continue once they say it's done.
- A CAPTCHA challenge: always the owner. Submit: the owner, unless they asked you to submit in this run and the blind review said OK to submit.
- A required question that `owner.md`, this table and the profile cannot answer truthfully (security clearance, licences, a specific number of years with a tool the owner hasn't used, onsite relocation). Do not guess.

The hand-back message lists:
- what was filled
- the acknowledgements initialed
- anything left blank and why
- the remaining checker warnings
- that the owner needs to complete the CAPTCHA and press Submit

End by asking the owner to say when it is submitted, so you can mark it Applied.

## Uploading the résumé

Use the file picker or the browser’s supported upload action on the control labelled **Résumé** or **CV**. Identify the control from its label before selecting a file. A cover letter or portfolio may appear first.

For a generated résumé, pass the observed accepted types, size limit and exact field instructions to `select_resume_upload` with the job ID and approved run ID. Use the returned `file.local_path` and original filename. The response identifies the file’s MIME type, byte count and SHA-256. Review any conflict or combined-document request before attaching a file. For a manual variant, independently review the exported format that the employer requests.

After attachment, check the filename under the résumé field and wait for the site to acknowledge the upload. Record that exact file with the application.

## Platform notes

- **Lever** (`jobs.lever.co/<company>/<id>/apply`):
  - Custom questions are named `cards[<uuid>][fieldN]`. Labels come from the `li.application-question` text.
  - Uploading a résumé re-parses it. It fills "Other website" with a duplicate site, so clear it, and it can reset the location selection.
  - The "Current location" autocomplete may show no suggestions in the browser pane, because timers stall there. Type the city, press Backspace, retype the last letter, wait 3 seconds, then click the suggestion that matches the location in `owner.md`. The hidden `selectedLocation` must then hold that name.
  - hCaptcha is on Submit.
- **Greenhouse** (`job-boards.greenhouse.io`, `boards.greenhouse.io`):
  - Uploads also parse the résumé, and the form can be checked before submit.
  - Some questions are React selects: click, type, then pick the option.
- **Ashby** (`jobs.ashbyhq.com`):
  - Wants a PDF résumé. Autofill from the résumé can overwrite fields, so re-check them.
- **Workday** (`*.myworkdayjobs.com`):
  - Needs an account, which is the owner's step.
  - The multi-page wizard re-asks the work history. Use the employment-history answer in `owner.md`.

## Never

- Click Submit without a passing blind review, or when the owner did not ask you to submit.
- Solve or bypass a CAPTCHA, or enter passwords, SSNs or other ID numbers.
- Break a personal rule in `owner.md`.
- Invent employers, titles, dates, degrees, metrics or skills.
- Disclose the owner's current pay.
- Mark an application Applied before the owner has seen the employer's confirmation.
