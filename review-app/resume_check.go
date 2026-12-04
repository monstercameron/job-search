package main

import (
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// The sourced product behavior behind these editorial rules is documented in ATS-RESEARCH.md.
var atsRules = []string{
	"Use only candidate facts supported by the profile and permitted by its accuracy notes. Keep entries excluded from the résumé off it. Do not infer qualifications from target roles or the job description.",
	"Review required qualifications first, then preferred ones. Where accurate, use the posting's terminology and show the relevant work in a specific experience or project bullet.",
	"Some recruiter searches match the typed wording. If a familiar abbreviation differs from the posting, consider giving both the full term and abbreviation once when accurate and readable.",
	"Keep the exported résumé selectable and in a single reading order. Use ordinary headings, consistent date ranges, and contact information in the document body.",
	"Use specific months and years when known. Preserve the precision in the profile. Never guess a month, a duration, an outcome or a number.",
	"Use concise action-led bullets, prioritize relevant recent work, and keep the résumé within the tracker's two-page editorial target.",
	"Include education only when the profile permits it. Include the candidate's chosen professional contact links and never add X or Twitter.",
	"Keep relevant examples in context. Repeating terms to raise a count adds no support to the local review.",
	"Export a text-based PDF or DOCX and use a file type the employer accepts. Check any autofilled fields against the source.",
}

var (
	degreeRe      = regexp.MustCompile(`(?i)\bbachelor|\bmaster'?s\s+(degree|of|in)\b|\bassociate'?s?\s+degree|\b(b\.s\.|b\.a\.|m\.s\.|a\.s\.|a\.a\.|ph\.d)|\bmba\b|\bdegree\s+in\b|\bgraduated\b`)
	twitterRe     = regexp.MustCompile(`(?i)\b(x\.com|twitter)\b`)
	figureRe      = regexp.MustCompile(`\$\s?\d[\d,.]*\s?[kKmMbB]?|\d[\d,.]*\s?%|\b\d{1,3}(,\d{3})+\b|\b\d+\.\d+[xX]\b|\b\d+[xX]\b`)
	emailRe       = regexp.MustCompile(`[^\s@|]+@[^\s@|]+\.[a-zA-Z]{2,}`)
	phoneRe       = regexp.MustCompile(`\+[1-9](?:[ .()-]*[0-9]){6,14}\b|\(?\d{3}\)?[ .-]?\d{3}[ .-]?\d{4}`)
	pronounRe     = regexp.MustCompile(`(?i)(^|\s)(i|my|me|i'm|i've)\s`)
	regionRe      = regexp.MustCompile(`(?i)\b(county|metro(politan)?|area|region)\b`)
	acronymRe     = regexp.MustCompile(`\b[A-Z][A-Z0-9]{1,5}\b`)
	dutyLead      = regexp.MustCompile(`(?i)^(responsible for|duties included|tasked with|worked on|worked with|participated in|helped with)\b`)
	spacedColumns = regexp.MustCompile(`\S {3,}\S`)
	yearOnly      = regexp.MustCompile(`^(19|20)\d{2}$`)
)

// wellKnownAcronyms are searched in their short form, so they need no long form.
var wellKnownAcronyms = map[string]bool{
	"AI": true, "API": true, "SQL": true, "HTML": true, "CSS": true, "REST": true, "JSON": true, "XML": true,
	"HTTP": true, "HTTPS": true, "URL": true, "UI": true, "UX": true, "IT": true, "HR": true, "US": true,
	"USA": true, "PDF": true, "NET": true, "AWS": true, "CI": true, "CD": true, "QA": true, "IDE": true,
	"CEO": true, "CTO": true, "VP": true, "OS": true, "CPU": true, "GPU": true, "PHP": true,
}

// educationOnResume is true when the Profile puts at least one education
// entry on the résumé. Without one the résumé may hold no education section
// and no degree, so a tailored version cannot claim schooling the owner left
// off on purpose or does not have.
func educationOnResume(p ProfilePage) bool {
	for _, e := range p.Education {
		if e.OnResume {
			return true
		}
	}
	return false
}

// employerAcronym is true when an all-caps word is part of an employer or
// title in the Profile's experience, such as a company that goes by its
// initials; those need no spelling out.
func employerAcronym(a string, p ProfilePage) bool {
	for _, e := range p.Experience {
		if strings.Contains(e.Org, a) || strings.Contains(e.Title, a) {
			return true
		}
	}
	return false
}

// roleDates returns the date range after the last " | " of a role line, split
// into its start and end.
func roleDates(line string) []string {
	i := strings.LastIndex(line, "|")
	if i < 0 {
		return nil
	}
	parts := resumeDateLine.FindStringSubmatch(strings.TrimSpace(line[i+1:]))
	if parts == nil {
		return nil
	}
	return parts[1:]
}

var standardHeadings = map[string]bool{
	"SUMMARY": true, "PROFESSIONAL SUMMARY": true, "EXPERIENCE": true, "WORK EXPERIENCE": true,
	"WORK HISTORY": true, "EMPLOYMENT HISTORY": true, "EMPLOYMENT": true,
	"ADDITIONAL EXPERIENCE": true, "RELATED EXPERIENCE": true, "RELEVANT EXPERIENCE": true,
	"PROFESSIONAL EXPERIENCE": true, "SKILLS": true, "TECHNICAL SKILLS": true, "PROJECTS": true,
	"SELECTED PROJECTS": true, "CERTIFICATIONS": true, "AWARDS": true, "VOLUNTEER EXPERIENCE": true,
	"EDUCATION": true, "EDUCATION AND TRAINING": true, "TEACHING": true, "PUBLICATIONS": true,
}

// ResumeCheck is the result of checking a tailored résumé.
type ResumeCheck struct {
	Evidence           resumeEvidence `json:"evidence"`
	OK                 bool           `json:"ok"`
	Errors             []string       `json:"errors"`
	Warnings           []string       `json:"warnings"`
	Words              int            `json:"words"`
	MatchedSkills      []string       `json:"matched_job_skills"`
	MissingInProfile   []string       `json:"missing_but_in_profile"`
	MissingNotProfile  []string       `json:"missing_and_not_in_profile"`
	PreferredMatched   []string       `json:"matched_preferred_skills"`
	PreferredInProfile []string       `json:"preferred_missing_but_in_profile"`
	Pages              int            `json:"pdf_pages"`
}

// profileCorpus is every fact the profile holds, on or off the résumé, lower-cased.
func profileCorpus(p ProfilePage) string {
	var b strings.Builder
	for _, k := range []string{"name", "headline", "location", "summary", "target_roles", "accuracy_notes"} {
		b.WriteString(p.F[k] + "\n")
	}
	for _, list := range [][]ProfileEntry{p.Experience, p.Skills, p.Projects, p.Education} {
		for _, e := range list {
			fmt.Fprintf(&b, "%s\n%s\n%s\n%s %s\n%s\n", e.Title, e.Org, e.Place, e.Start, e.End, e.Bullets)
			fmt.Fprintf(&b, "%s\n", dateRange(e.Start, e.End))
		}
	}
	return strings.ToLower(b.String())
}

func splitSkills(s string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == '\n' || r == ',' }) {
		if t := strings.TrimSpace(part); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// checkResume applies the hard accuracy rules (errors block saving) and the
// ATS guidance (warnings), and reports which of the job's skills it covers.
func checkResume(text string, p ProfilePage, required, preferred string, sourceNotes ...resumeFact) ResumeCheck {
	return checkResumeForJob(text, p, required, preferred, nil, sourceNotes)
}

func checkResumeForJob(text string, p ProfilePage, required, preferred string, credentials []string, sourceNotes []resumeFact) ResumeCheck {
	c := ResumeCheck{Errors: []string{}, Warnings: []string{}, MatchedSkills: []string{}, MissingInProfile: []string{}, MissingNotProfile: []string{}, PreferredMatched: []string{}, PreferredInProfile: []string{}}
	errf := func(f string, a ...any) { c.Errors = append(c.Errors, fmt.Sprintf(f, a...)) }
	warnf := func(f string, a ...any) { c.Warnings = append(c.Warnings, fmt.Sprintf(f, a...)) }
	lines := parseResume(text)
	c.Evidence = analyzeResume(text, required, preferred, p, credentials...)
	corpus := profileCorpus(p)
	c.Words = len(strings.Fields(text))

	if strings.TrimSpace(text) == "" {
		errf("The résumé is empty.")
		return c
	}
	headings := map[string]bool{}
	replyFields := map[string]string{}
	section := ""
	for _, l := range lines {
		switch l.Kind {
		case "name":
			if n := norm.NFC.String(strings.TrimSpace(p.F["name"])); n != "" && !strings.EqualFold(l.Text, n) {
				warnf("The printed name differs from the current Profile. Check which name you intend to use for this application.")
			}
		case "contact":
			for _, span := range replySpans(l.Text) {
				if replyFields[span.kind] == "" {
					replyFields[span.kind] = l.Text[span.start:span.end]
				}
			}
			if loc := strings.TrimSpace(strings.Split(l.Text, "|")[0]); regionRe.MatchString(loc) {
				warnf("The contact line gives a region. Check the location autofilled on the application and use your city and state if appropriate.")
			}
		case "heading":
			section = l.Text
			headings[l.Text] = true
			if workHistoryHeading(l.Text) {
				headings["EXPERIENCE"] = true
			}
			if strings.Contains(l.Text, "EDUCATION") && !educationOnResume(p) {
				errf("Remove the %s section: your Profile keeps education off the résumé, so it has no education section and lists no degree.", l.Text)
			} else if !standardHeadings[l.Text] {
				warnf("%q is not a standard heading; ATS parsers expect SUMMARY, EXPERIENCE, SKILLS or PROJECTS.", l.Text)
			}
		case "bullet":
			if dutyLead.MatchString(l.Text) {
				warnf("The bullet starting %q describes a duty. Name the specific contribution in plain language and preserve the level of ownership.", clip(l.Text, 65))
			}
			if len(l.Text) > 230 {
				warnf("Shorten the bullet starting %q (%d characters; keep under about 230).", clip(l.Text, 50), len(l.Text))
			}
			if pronounRe.MatchString(" " + l.Text + " ") {
				warnf("Drop first person from the bullet starting %q.", clip(l.Text, 50))
			}
		case "role", "roleEmployer", "roleDates":
			dates := roleDates(l.Text)
			if l.Kind == "roleDates" {
				dates = roleDates("Role | " + l.Text)
			}
			for _, d := range dates {
				if yearOnly.MatchString(strings.TrimSpace(d)) {
					warnf("The role line %q gives a year without a month. Use a consistent date range. Add the month only if your profile supports it.", clip(l.Text, 80))
					break
				}
			}
			if l.Kind != "roleDates" && pipelineSection(section) == "EXPERIENCE" && !roleInProfile(l.Text, p) {
				warnf("The role line %q does not match a company in your profile's experience. Check it is real and spelled as in the profile.", clip(l.Text, 80))
			}
		}
	}
	var short []string
	shortSeen := map[string]bool{}
	for _, l := range lines {
		if l.Kind != "bullet" && l.Kind != "text" {
			continue
		}
		for _, a := range acronymRe.FindAllString(l.Text, -1) {
			if wellKnownAcronyms[a] || employerAcronym(a, p) || shortSeen[a] || strings.Contains(text, "("+a+")") || strings.Contains(text, a+" (") {
				continue
			}
			shortSeen[a] = true
			short = append(short, a)
		}
	}
	if len(short) > 0 {
		warnf("Spell out once, next to the short form: %s. For example \"large language model (LLM)\"; this makes both wordings available for keyword searches.", strings.Join(short, ", "))
	}
	if m := degreeRe.FindString(text); m != "" && !educationOnResume(p) {
		errf("Remove %q: your Profile has no education on the résumé, so never claim or imply a degree.", m)
	}
	if m := twitterRe.FindString(text); m != "" {
		errf("Remove %q: never list or link your X account.", m)
	}
	if r, found := unsupportedResumeRune(text); found {
		errf("%s.", fontCoverageError(r))
	}
	if strings.Contains(text, "\t") || spacedColumns.MatchString(text) {
		warnf("Tabs or runs of spaces look like a table or columns. Review the exported document in reading order. Complicated layouts can interfere with parsing.")
	}
	if !headings["EXPERIENCE"] && !headings["WORK EXPERIENCE"] && !headings["PROFESSIONAL EXPERIENCE"] {
		errf("Add an EXPERIENCE section heading on its own line.")
	}
	if !headings["SKILLS"] && !headings["TECHNICAL SKILLS"] {
		warnf("Add a SKILLS section to help readers locate your technologies.")
	}
	if replyFields["email"] == "" {
		errf("Put your email on the contact line under your name (not only in a footer).")
	}
	if replyFields["phone"] == "" {
		if strings.TrimSpace(p.F["phone"]) == "" {
			warnf("No phone number: add one to the Profile (Contact details); most application forms and recruiters expect it on the résumé.")
		} else {
			warnf("The contact line omits the phone number listed in the Profile.")
		}
	}
	for _, key := range []string{"email", "phone"} {
		now, printed := profileReply(p, key), replyFields[key]
		if now != "" && printed != "" && !sameReplyValue(key, now, printed) {
			warnf("The printed %s differs from the current Profile. Check the intended reply details for this application.", key)
		}
	}
	pages, last := pdfPages(text)
	c.Pages = pages
	switch {
	case pages > 2:
		warnf("The PDF runs to %d pages. Cut to two at most: drop older or less relevant bullets and projects.", pages)
	case pages == 2 && last <= 8:
		warnf("Only %d line(s) spill onto page 2. Trim a bullet or two so it fits on one page.", last)
	}
	var figureSources strings.Builder
	figureSources.WriteString(corpus)
	for _, f := range sourceNotes {
		figureSources.WriteByte('\n')
		figureSources.WriteString(strings.ToLower(f.Text))
	}
	claims, otherText := percentageClaims(text)
	sources, otherSources := percentageClaims(figureSources.String())
	seen := map[string]bool{}
	for _, claim := range claims {
		key := strings.ToLower(claim.quote)
		if !seen[key] && !percentageSupported(claim, sources) {
			warnf("The source notes do not support the figure %q with this unit and qualifier.", claim.quote)
			seen[key] = true
		}
	}
	for _, f := range figureRe.FindAllString(otherText, -1) {
		key := strings.ToLower(strings.TrimSpace(f))
		if seen[key] {
			continue
		}
		seen[key] = true
		if !strings.Contains(otherSources, key) && !strings.Contains(otherSources, strings.ReplaceAll(key, ",", "")) {
			warnf("The figure %q could not be found in the source notes. Use only figures you can back up and are allowed to share.", f)
		}
	}
	for _, r := range c.Evidence.Requirements {
		if r.Priority == "Preferred" {
			if r.Found() {
				c.PreferredMatched = append(c.PreferredMatched, r.Requirement)
			} else if r.Status == "profile" {
				c.PreferredInProfile = append(c.PreferredInProfile, r.Requirement)
			}
			continue
		}
		switch {
		case r.Found():
			c.MatchedSkills = append(c.MatchedSkills, r.Requirement)
		case r.Status == "profile":
			c.MissingInProfile = append(c.MissingInProfile, r.Requirement)
		default:
			c.MissingNotProfile = append(c.MissingNotProfile, r.Requirement)
		}
	}
	if len(c.MissingInProfile) > 0 {
		warnf("Required skills your profile supports but this résumé omits: %s. Add them where they are true.", strings.Join(c.MissingInProfile, "; "))
	}
	c.OK = len(c.Errors) == 0
	return c
}

func roleInProfile(line string, p ProfilePage) bool {
	l := strings.ToLower(line)
	for _, e := range p.Experience {
		for _, org := range strings.FieldsFunc(e.Org, func(r rune) bool { return r == ',' || r == '(' || r == ')' }) {
			if o := strings.ToLower(strings.TrimSpace(org)); len(o) >= 3 && strings.Contains(l, o) {
				return true
			}
		}
	}
	return false
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
