package main

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

// Each group names the same technology. Related products and adjacent skills
// stay separate. Aliases count as a different kind of evidence from wording.
var resumeAliases = [][]string{
	{"Amazon Web Services", "AWS"}, {"Google Cloud Platform", "GCP"},
	{"JavaScript", "JS"}, {"TypeScript", "TS"}, {"Golang", "Go"},
	{"Kubernetes", "K8s"}, {"PostgreSQL", "Postgres"}, {"Node.js", "NodeJS"},
	{"continuous integration", "CI"},
	{"machine learning", "ML"}, {"large language model", "LLM"},
	{"large language models", "LLMs"}, {"natural language processing", "NLP"},
	{"user experience", "UX"}, {"user interface", "UI"},
}

type termEvidence struct {
	Term string `json:"term"`
	Line string `json:"line"`
}

type requirementEvidence struct {
	Note          string              `json:"note,omitempty"`
	Count         *skillCountEvidence `json:"skill_count,omitempty"`
	ContextFields []string            `json:"mentions_outside_skill_evidence,omitempty"`
	Requirement   string              `json:"requirement"`
	Priority      string              `json:"priority"`
	Status        string              `json:"status"` // exact, alias, profile, partial or missing
	Lines         []termEvidence      `json:"evidence,omitempty"`
	Unmatched     []string            `json:"unmatched_terms,omitempty"`
	ProfileLines  []termEvidence      `json:"profile_evidence,omitempty"`
}

type resumeEvidence struct {
	Requirements   []requirementEvidence `json:"requirements"`
	RequiredFound  int                   `json:"required_found"`
	RequiredTotal  int                   `json:"required_total"`
	PreferredFound int                   `json:"preferred_found"`
	PreferredTotal int                   `json:"preferred_total"`
}

func (r requirementEvidence) Found() bool { return r.Status == "exact" || r.Status == "alias" }

func (r requirementEvidence) Label() string {
	switch r.Status {
	case "exact":
		return "Posting wording found"
	case "alias":
		return "Equivalent wording found"
	case "profile":
		return "Found in your profile only"
	case "review":
		return "Review the complete qualification"
	case "partial":
		return "Part of the requirement found"
	default:
		return "No supporting wording found"
	}
}

type evidenceLine struct{ text, normalized string }

var resumeLink = regexp.MustCompile(`(?i)\b(?:https?://|www\.)\S+`)

func evidenceLines(text string) []evidenceLine {
	var lines []evidenceLine
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			wording, _ := skillLineParts(line)
			lines = append(lines, evidenceLine{line, wording})
		}
	}
	return lines
}

func equalResumeText(a, b string) bool {
	return strings.EqualFold(norm.NFC.String(a), norm.NFC.String(b))
}

func normalizeWording(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(norm.NFC.String(s)), " "))
}

// Only the candidate's résumé-enabled entries supply suggestions. In
// particular, a target role, employer name, link or accuracy note isn't proof.
func profileEvidenceLines(p ProfilePage) []evidenceLine {
	parts := []string{p.F["headline"], p.F["summary"]}
	for _, entries := range [][]ProfileEntry{p.Experience, p.Education} {
		for _, e := range entries {
			if e.OnResume {
				parts = append(parts, e.Title, strings.Join(achievementLines(e.Bullets), "\n"))
			}
		}
	}
	for _, e := range p.Skills {
		if !e.OnResume {
			continue
		}
		if strings.TrimSpace(e.Bullets) == "" {
			parts = append(parts, e.Title)
			continue
		}
		for _, line := range achievementLines(e.Bullets) {
			parts = append(parts, e.Title+": "+line)
		}
	}
	for _, project := range p.Projects {
		if project.OnResume {
			parts = append(parts, achievementLines(project.Bullets)...)
		}
	}
	return evidenceLines(strings.Join(parts, "\n"))
}

var unsupportedWording = regexp.MustCompile(`\b(no (prior |professional |direct )?(experience|knowledge|background|exposure)|never (used|worked)|(?:did|do|does) not use|without using|not (experienced|proficient|familiar)|unfamiliar with|want to learn|hope to learn)\b`)
var evidenceClauseBreak = regexp.MustCompile(`(?i)[;!?]\s*|\.\s+|\s+(?:but|whereas|however)\b[, ]*\s*`)

// A negative claim can apply to a list of tools. Only a new sentence or clear
// clause boundary can establish separate positive evidence on the same line.
func positiveEvidenceClause(clause string) bool {
	clause = normalizeWording(clause)
	return !(strings.HasPrefix(clause, "not ") && !strings.HasPrefix(clause, "not only ")) && !unsupportedWording.MatchString(clause)
}

func supportsWording(text, term string) bool {
	if !containsTerm(text, term) {
		return false
	}
	for _, clause := range evidenceClauseBreak.Split(text, -1) {
		if positiveEvidenceClause(clause) && containsTerm(clause, term) {
			return true
		}
	}
	return false
}

func findEvidence(lines []evidenceLine, term string) (termEvidence, bool) {
	target := normalizeWording(term)
	forms := []string{target}
	for _, group := range resumeAliases {
		for _, name := range group {
			if normalizeWording(name) == target {
				forms = append(forms, group...)
				break
			}
		}
	}
	for _, form := range forms {
		f := normalizeWording(form)
		for _, l := range lines {
			if supportsWording(l.normalized, f) {
				return termEvidence{form, l.text}, f != target
			}
		}
	}
	return termEvidence{}, false
}

var resumeOr = regexp.MustCompile(`(?i)\s+(?:or|and/or)\s+`)
var resumeAnd = regexp.MustCompile(`(?i)\s+and\s+`)

// A serial comma can separate members of an explicitly disjunctive skill
// list, as in "React, Vue, or Angular". Preserve commas in a plain phrase.
func skillAlternatives(phrase string) []string {
	parts := resumeOr.Split(phrase, -1)
	if len(parts) == 1 {
		return parts
	}
	var alternatives []string
	for _, part := range parts {
		for _, item := range strings.Split(part, ",") {
			if term := strings.TrimSpace(item); term != "" {
				alternatives = append(alternatives, term)
			}
		}
	}
	return alternatives
}

// Explicit AND requires every part, even when parts occur on different lines.
// Preserve punctuation in skill names such as CI/CD, C++ and A/B testing.
func matchRequirement(lines []evidenceLine, phrase string) requirementEvidence {
	return matchRecordedRequirement(lines, phrase, nil, credentialReviewDay())
}

func matchRecordedRequirement(lines []evidenceLine, phrase string, credentials []string, day time.Time) requirementEvidence {
	if c, ok := namedResumeCredential(phrase, credentials); ok {
		return c.assess(lines, phrase, day)
	}
	if group := namedSkillMinimum(phrase); group != nil {
		return group.compare(lines, phrase, credentials, day)
	}
	if skillCountStart.MatchString(phrase) {
		return requirementEvidence{Requirement: phrase, Status: "review"}
	}
	best := requirementEvidence{Requirement: phrase, Status: "missing"}
	if e, alias := findEvidence(lines, phrase); e.Line != "" && len(skillAlternatives(phrase)) == 1 && len(resumeAnd.Split(phrase, -1)) == 1 {
		best.Lines = []termEvidence{e}
		best.Status = "exact"
		if alias {
			best.Status = "alias"
		}
		return best
	}
	for _, alternative := range skillAlternatives(phrase) {
		switch normalizeWording(alternative) {
		case "equivalent", "similar", "equivalent experience":
			continue
		}
		r := requirementEvidence{Requirement: phrase, Status: "exact"}
		for _, term := range resumeAnd.Split(alternative, -1) {
			ev, alias := credentialOption(lines, term, credentials, day)
			if ev.Line == "" {
				r.Unmatched = append(r.Unmatched, term)
			} else {
				r.Lines = append(r.Lines, ev)
				if alias {
					r.Status = "alias"
				}
			}
		}
		if len(r.Unmatched) == 0 {
			if r.Status == "exact" {
				return r
			}
			if !best.Found() {
				best = r
			}
		} else if !best.Found() && len(r.Lines) > len(best.Lines) {
			r.Status = "partial"
			best = r
		}
	}
	return best
}

func analyzeResume(resume, required, preferred string, p ProfilePage, credentials ...string) resumeEvidence {
	day := credentialReviewDay()
	passages := resumeSkillEvidence(resume, p, false)
	profile := profileEvidenceLines(p)
	report := resumeEvidence{Requirements: []requirementEvidence{}}
	for _, group := range []struct{ priority, terms string }{{"Required", required}, {"Preferred", preferred}} {
		seen := map[string]bool{}
		for _, phrase := range recordedSkillPhrases(group.terms) {
			key := normalizeWording(phrase)
			if seen[key] {
				continue
			}
			seen[key] = true
			r := matchRecordedRequirement(passages.professional, phrase, credentials, day)
			r.Priority = group.priority
			if !r.Found() {
				needed := []string{phrase}
				if r.Status == "partial" || r.Count != nil {
					needed = r.Unmatched
				}
				r.ContextFields = passages.mentionsOnlyIn(needed)
				for _, term := range needed {
					if e := matchRecordedRequirement(profile, term, credentials, day); e.Found() {
						r.ProfileLines = append(r.ProfileLines, e.Lines...)
						if r.Status == "missing" && (r.Count == nil || len(r.ProfileLines) >= r.Count.Minimum) {
							r.Status = "profile"
						}
					}
				}
			}
			report.Requirements = append(report.Requirements, r)
			if group.priority == "Required" {
				report.RequiredTotal++
				if r.Found() {
					report.RequiredFound++
				}
			} else {
				report.PreferredTotal++
				if r.Found() {
					report.PreferredFound++
				}
			}
		}
	}
	return report
}

// jobForResume combines skills recorded with the lead and individual requirements
// recorded by set_job_profile. analyzeResume deduplicates their wording.
func jobForResume(ctx context.Context, db *sql.DB, jobID int64) (map[string]string, []string, error) {
	job, reqs, err := loadResumePosting(ctx, db, jobID)
	if err == nil {
		appendResumeTerms(job, reqs)
	}
	return job, recordedCredentials(reqs), err
}

func recordedCredentials(requirements []requirementIn) []string {
	var names []string
	for _, req := range requirements {
		if req.Kind == "certification" {
			names = append(names, req.Name)
		}
	}
	return names
}

func loadResumePosting(ctx context.Context, db *sql.DB, jobID int64) (map[string]string, []requirementIn, error) {
	job, err := jobFields(ctx, db, jobID)
	if err != nil {
		return nil, nil, err
	}
	rows, err := db.QueryContext(ctx, "SELECT kind,name,required,COALESCE(years,0) FROM job_requirements WHERE job_id=? ORDER BY id", jobID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var reqs []requirementIn
	for rows.Next() {
		var r requirementIn
		if err := rows.Scan(&r.Kind, &r.Name, &r.Required, &r.Years); err != nil {
			return nil, nil, err
		}
		reqs = append(reqs, r)
	}
	return job, reqs, rows.Err()
}

func appendResumeTerms(job map[string]string, reqs []requirementIn) {
	// Structured rows can repeat the individual choices in a saved minimum.
	// The per-option years remain available to the hiring review.
	members := map[string]map[string]bool{}
	for _, field := range []string{"skills_required", "skills_preferred"} {
		members[field] = map[string]bool{}
		for _, phrase := range recordedSkillPhrases(job[field]) {
			if group := namedSkillMinimum(phrase); group != nil {
				for _, option := range group.options {
					members[field][skillKey(option)] = true
				}
			}
		}
	}
	for _, r := range reqs {
		key := "skills_preferred"
		if r.Required {
			key = "skills_required"
		}
		if !members[key][skillKey(r.Name)] {
			job[key] = strings.TrimSpace(job[key] + "\n" + r.Name)
		}
	}
}

func reviewJobResume(ctx context.Context, db *sql.DB, jobID int64, resume string) (resumeEvidence, error) {
	job, credentials, err := jobForResume(ctx, db, jobID)
	if err != nil {
		return resumeEvidence{}, err
	}
	req, pref := job["skills_required"], job["skills_preferred"]
	if strings.TrimSpace(req+pref) == "" {
		return analyzeResume(resume, req, pref, ProfilePage{}), nil
	}
	p, err := loadProfile(db)
	if err != nil {
		return resumeEvidence{}, err
	}
	return analyzeResume(resume, req, pref, p, credentials...), nil
}

func (r resumeEvidence) legacyRequired() (matched, missing []string) {
	for _, term := range r.Requirements {
		if term.Priority != "Required" {
			continue
		}
		if term.Found() {
			matched = append(matched, term.Requirement)
		} else {
			missing = append(missing, term.Requirement)
		}
	}
	return
}
