package main

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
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
	Requirement  string         `json:"requirement"`
	Priority     string         `json:"priority"`
	Status       string         `json:"status"` // exact, alias, profile, partial or missing
	Lines        []termEvidence `json:"evidence,omitempty"`
	Unmatched    []string       `json:"unmatched_terms,omitempty"`
	ProfileLines []termEvidence `json:"profile_evidence,omitempty"`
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
			lines = append(lines, evidenceLine{line, normalizeWording(emailRe.ReplaceAllString(resumeLink.ReplaceAllString(line, " "), " "))})
		}
	}
	return lines
}

func normalizeWording(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// Only the candidate's résumé-enabled entries supply suggestions. In
// particular, a target role, employer name, link or accuracy note isn't proof.
func profileEvidenceLines(p ProfilePage) []evidenceLine {
	parts := []string{p.F["headline"], p.F["summary"]}
	for _, entries := range [][]ProfileEntry{p.Experience, p.Skills, p.Projects, p.Education} {
		for _, e := range entries {
			if e.OnResume {
				parts = append(parts, e.Title, e.Bullets)
			}
		}
	}
	return evidenceLines(strings.Join(parts, "\n"))
}

var unsupportedWording = regexp.MustCompile(`\b(no (prior |professional |direct )?(experience|knowledge|background)|never (used|worked)|not (experienced|proficient|familiar)|unfamiliar with|want to learn|hope to learn)\b`)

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
			if containsTerm(l.normalized, f) && !unsupportedWording.MatchString(l.normalized) {
				return termEvidence{form, l.text}, f != target
			}
		}
	}
	return termEvidence{}, false
}

var resumeOr = regexp.MustCompile(`(?i)\s+(?:or|and/or)\s+`)
var resumeAnd = regexp.MustCompile(`(?i)\s+and\s+`)

// Explicit AND requires every part, even when parts occur on different lines.
// Preserve punctuation in skill names such as CI/CD, C++ and A/B testing.
func matchRequirement(lines []evidenceLine, phrase string) requirementEvidence {
	best := requirementEvidence{Requirement: phrase, Status: "missing"}
	if e, alias := findEvidence(lines, phrase); e.Line != "" {
		best.Lines = []termEvidence{e}
		best.Status = "exact"
		if alias {
			best.Status = "alias"
		}
		return best
	}
	for _, alternative := range resumeOr.Split(phrase, -1) {
		switch normalizeWording(alternative) {
		case "equivalent", "similar", "equivalent experience":
			continue
		}
		r := requirementEvidence{Requirement: phrase, Status: "exact"}
		for _, term := range resumeAnd.Split(alternative, -1) {
			ev, alias := findEvidence(lines, term)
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

func analyzeResume(resume, required, preferred string, p ProfilePage) resumeEvidence {
	body, profile := evidenceLines(resume), profileEvidenceLines(p)
	report := resumeEvidence{Requirements: []requirementEvidence{}}
	for _, group := range []struct{ priority, terms string }{{"Required", required}, {"Preferred", preferred}} {
		seen := map[string]bool{}
		for _, phrase := range splitSkills(group.terms) {
			key := normalizeWording(phrase)
			if seen[key] {
				continue
			}
			seen[key] = true
			r := matchRequirement(body, phrase)
			r.Priority = group.priority
			if !r.Found() {
				needed := []string{phrase}
				if r.Status == "partial" {
					needed = r.Unmatched
				}
				for _, term := range needed {
					if e := matchRequirement(profile, term); e.Found() {
						r.ProfileLines = append(r.ProfileLines, e.Lines...)
						if r.Status == "missing" {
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
func jobForResume(ctx context.Context, db *sql.DB, jobID int64) (map[string]string, error) {
	job, err := jobFields(ctx, db, jobID)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, "SELECT name,required FROM job_requirements WHERE job_id=? ORDER BY id", jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var required bool
		if err := rows.Scan(&name, &required); err != nil {
			return nil, err
		}
		key := "skills_preferred"
		if required {
			key = "skills_required"
		}
		job[key] = strings.TrimSpace(strings.TrimSpace(job[key]) + "\n" + name)
	}
	return job, rows.Err()
}

func reviewJobResume(ctx context.Context, db *sql.DB, jobID int64, resume string) (resumeEvidence, error) {
	job, err := jobForResume(ctx, db, jobID)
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
	return analyzeResume(resume, req, pref, p), nil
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
