package main

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"
)

var privateRule = regexp.MustCompile(`(?i)(\bsalary\b|\bcompensation\b|\bcurrent pay\b|\bpassword\b|\baccess token\b|\bapi key\b|\$\s*[0-9])`)

type resumeFact struct {
	ID    string `json:"id"`
	Group string `json:"group"`
	Text  string `json:"text"`
}

type resumeGroup struct {
	ID      string `json:"id"`
	Section string `json:"section"`
	Heading string `json:"heading"`
}

type writingBrief struct {
	RecentExperienceFirst bool               `json:"recent_experience_first,omitempty"`
	Criteria              []postingCriterion `json:"criteria"`
	Posting               map[string]string  `json:"posting"`
	Groups                []resumeGroup      `json:"groups"`
	Facts                 []resumeFact       `json:"facts"`
	Rules                 []string           `json:"restrictions"`
}

type pipelineSource struct {
	credentialNames             []string
	savedHeader, contactChanges []string
	privateContacts             []*regexp.Regexp
	usedSavedContacts           bool
	asciiWebAddresses           bool
	Snapshot                    *postingSnapshot
	Brief                       writingBrief
	Profile                     ProfilePage
	Header                      []string
	education                   map[string]resumeEducation
	employmentOrgs              map[string]string // exact employer field used to split comma-bearing job headings
	projectHeadings             map[string]string // approved URLs enter the rendered résumé locally
	projectLinks                []string
}

// Use local contact details during rendering only. Keep application answers,
// salary, addresses and entries excluded from the résumé outside model inputs.
func (s pipelineSource) scrub(text string) string {
	text = norm.NFC.String(text)
	for _, link := range s.projectLinks {
		text = strings.ReplaceAll(text, norm.NFC.String(link), "[project link]")
	}
	for _, value := range s.privateContacts {
		text = value.ReplaceAllString(text, "[private]")
	}
	for _, key := range []string{"mailing_address", "email", "phone", "linkedin", "github", "website", "current_pay", "salary_floor", "name"} {
		if v := strings.TrimSpace(s.Profile.F[key]); len(v) > 2 {
			text = strings.ReplaceAll(text, norm.NFC.String(v), "[private]")
		}
	}
	return emailRe.ReplaceAllString(phoneRe.ReplaceAllString(text, "[private]"), "[private]")
}

// Omit locally inserted URL fields from the review copy. Every other field
// stays in reading order, including dates printed alongside a link.
func (s pipelineSource) reviewerText(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		fields := strings.Split(line, " | ")
		kept := fields[:0]
		for _, field := range fields {
			if !slices.Contains(s.projectLinks, strings.TrimSpace(field)) {
				kept = append(kept, field)
			}
		}
		lines[i] = strings.Join(kept, " | ")
	}
	return s.scrub(strings.Join(lines, "\n"))
}

// Keep approved project links available to the renderer. The model gets the
// name and non-link metadata. A replacement saved heading supersedes the
// profile version, including a deliberate omission of the link.
func (s *pipelineSource) groupHeading(id, section, heading string) string {
	if section != "PROJECTS" {
		return s.scrub(heading)
	}
	title, details := projectFields(heading)
	public := []string{s.scrub(title)}
	model := []string{s.scrub(title)}
	delete(s.projectHeadings, id)
	for _, part := range strings.Split(details, " | ") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if len(strings.Fields(part)) == 1 && projectAddressField(part) {
			if webLinkTarget(part) == "" {
				continue
			}
			if !slices.Contains(s.projectLinks, part) {
				s.projectLinks = append(s.projectLinks, part)
			}
			public = append(public, part)
			continue
		}
		clean := s.scrub(part)
		if strings.Contains(clean, "[private]") {
			continue
		}
		model = append(model, clean)
		public = append(public, clean)
	}
	modelText := strings.Join(model, " | ")
	if out := strings.Join(public, " | "); out != modelText && !strings.Contains(out, "[private]") {
		s.projectHeadings[id] = out
	}
	return modelText
}

func (s *pipelineSource) fact(group, line string) {
	line = strings.TrimSpace(s.scrub(line))
	if line == "" || strings.Contains(line, "[private]") {
		return
	}
	for _, f := range s.Brief.Facts {
		if group == f.Group && strings.EqualFold(line, f.Text) {
			return
		}
	}
	s.Brief.Facts = append(s.Brief.Facts, resumeFact{fmt.Sprintf("F%d", len(s.Brief.Facts)+1), group, line})
}

func workHistoryHeading(heading string) bool {
	return heading == "WORK HISTORY" || heading == "EMPLOYMENT HISTORY" || heading == "EMPLOYMENT"
}

func pipelineSection(heading string) string {
	switch {
	case strings.Contains(heading, "EXPERIENCE"), workHistoryHeading(heading):
		return "EXPERIENCE"
	case strings.Contains(heading, "SKILLS"):
		return "SKILLS"
	case strings.Contains(heading, "SUMMARY"):
		return "SUMMARY"
	case strings.Contains(heading, "PROJECTS"):
		return "PROJECTS"
	case strings.Contains(heading, "EDUCATION"):
		return "EDUCATION"
	}
	return ""
}

var trackedPostingFields = []string{"title", "company", "skills_required", "skills_preferred", "responsibilities", "experience_required", "education_requirement", "seniority", "seniority_level", "years_min", "degree_level", "industry"}

// A shared title prefix or a title appearing inside a URL does not identify
// a project. Include unpublished entries in resolving duplicate identities.
func savedProjectGroup(heading string, entries []ProfileEntry) string {
	name, details := projectFields(heading)
	identity := normalizeWording(name)
	fields := strings.Split(normalizeWording(details), " | ")
	var printedDate string
	for _, field := range fields {
		if resumeDateLine.MatchString(field) {
			printedDate = employmentDateKey(field)
		}
	}
	best := -1
	group := ""
	for i, entry := range entries {
		title, org := normalizeWording(entry.Title), normalizeWording(entry.Org)
		hasOrg := org != "" && (identity == title+", "+org || slices.Contains(fields, org))
		if title == "" || (identity != title && identity != title+", "+org) {
			continue
		}
		dates := dateRange(entry.Start, entry.End)
		if dates != "" && printedDate != "" && employmentDateKey(dates) != printedDate {
			continue
		}
		score := 0
		if hasOrg {
			score++
		}
		if dates != "" && printedDate != "" {
			score++
		}
		if score < best {
			continue
		}
		if score == best {
			group = ""
			continue
		}
		best, group = score, ""
		if entry.OnResume && (org == "" || hasOrg) && (dates == "" || printedDate != "") {
			group = fmt.Sprintf("projects%d", i+1)
		}
	}
	return group
}

// Start with approved profile groups. Attach saved-base bullets only when their
// heading identifies one group unambiguously, so a claim stays with its employer.
func buildPipelineSource(p ProfilePage, base string, job map[string]string, ownerRules []string, reqs ...requirementIn) pipelineSource {
	s := pipelineSource{Profile: p, credentialNames: recordedCredentials(reqs), education: map[string]resumeEducation{}, employmentOrgs: map[string]string{}, projectHeadings: map[string]string{}, Brief: writingBrief{Posting: map[string]string{}}}
	sourceText := base
	profileOnly := strings.TrimSpace(sourceText) == ""
	if profileOnly {
		renderProfile := p
		renderProfile.F = maps.Clone(p.F)
		for _, k := range []string{"name", "email", "phone"} {
			if renderProfile.F != nil {
				renderProfile.F[k] = profileReply(p, k)
			}
		}
		sourceText = profileText(renderProfile)
	}
	sourceLines := parseResumeWithProfile(sourceText, p)
	s.prepareContacts(sourceLines)
	if profileOnly {
		s.Header[0] = profileReply(p, "name")
		s.savedHeader = nil
	}
	fields := trackedPostingFields
	if strings.TrimSpace(job["description"]) != "" {
		fields = []string{"title", "company", "description"}
	}
	for _, k := range fields {
		if v := strings.TrimSpace(job[k]); v != "" {
			s.Brief.Posting[k] = s.scrub(v)
		}
	}
	s.Brief.Rules = append([]string{}, atsRules...)
	for _, v := range append(append([]string{}, p.Notes...), ownerRules...) {
		if privateRule.MatchString(v) {
			continue
		}
		if t := strings.TrimSpace(s.scrub(v)); t != "" {
			s.Brief.Rules = append(s.Brief.Rules, t)
		}
	}
	for _, set := range []struct {
		section string
		entries []ProfileEntry
	}{{"EXPERIENCE", p.Experience}, {"PROJECTS", p.Projects}, {"EDUCATION", p.Education}} {
		for i, e := range set.entries {
			if !e.OnResume {
				continue
			}
			id := fmt.Sprintf("%s%d", strings.ToLower(set.section), i+1)
			heading := e.Title
			if e.Org != "" {
				heading += ", " + e.Org
			}
			if d := dateRange(e.Start, e.End); d != "" {
				heading += " | " + d
			}
			if set.section == "PROJECTS" && e.URL != "" {
				heading += " | " + e.URL
			}
			heading = s.groupHeading(id, set.section, heading)
			s.Brief.Groups = append(s.Brief.Groups, resumeGroup{id, set.section, heading})
			if set.section == "EDUCATION" {
				s.education[id] = resumeEducation{s.scrub(e.Title), s.scrub(e.Org), dateRange(e.Start, e.End)}
			} else if set.section == "EXPERIENCE" {
				s.employmentOrgs[id] = s.scrub(e.Org)
			}
			if set.section != "EDUCATION" {
				s.fact(id, heading)
			}
			for _, line := range achievementLines(e.Bullets) {
				s.fact(id, line)
			}
		}
	}
	for _, v := range []string{p.F["headline"], p.F["summary"]} {
		s.fact("background", v)
	}
	for _, e := range p.Skills {
		if e.OnResume {
			s.fact("skills", e.Title+": "+strings.Join(splitItems(e.Bullets), ", "))
		}
	}
	section, group, skillCategory := "", "", ""
	skillRules := newSkillPublication(p.Skills)
	for i := 0; i < len(sourceLines); i++ {
		line := sourceLines[i]
		if section == "EDUCATION" && line.Kind != "heading" {
			switch line.Kind {
			case "bullet":
				if group != "" {
					s.fact(group, line.Text)
				}
			case "blank":
			default:
				var entry resumeEducation
				if line.Kind == "educationSchool" {
					entry, i = educationRecordAt(sourceLines, i)
				} else {
					entry.program, entry.dates = educationIdentity(line.Text)
				}
				group = savedEducationGroup(entry.program, entry.school, entry.dates, p.Education)
				if g, ok := s.education[group]; ok {
					if dates, matched := savedEducationDates(g.dates, entry.dates); matched {
						g.dates = dates
						s.education[group] = g
					}
				}
			}
			continue
		}
		companyField := ""
		if section == "EXPERIENCE" {
			if title, employer, dates, end := dateBetweenEmploymentFields(sourceLines, i, p.Experience); end > i {
				i = end
				if employer == "" {
					group = "" // An unidentified role must still end the preceding role’s evidence.
					continue
				}
				line = resumeLine{"role", title + ", " + employer + " | " + dates}
				companyField = employer
			}
		}
		if section == "EXPERIENCE" && line.Kind == "heading" && pipelineSection(line.Text) == "" {
			if _, known := savedEmploymentGroup(line.Text, p.Experience); known {
				line.Kind = "text"
			}
		}
		if section == "PROJECTS" && (line.Kind == "role" || line.Kind == "text") && i+1 < len(sourceLines) && sourceLines[i+1].Kind == "projectDetails" {
			line = resumeLine{"role", line.Text + " | " + sourceLines[i+1].Text}
			i++
		}
		if line.Kind == "roleTitle" && i+1 < len(sourceLines) && sourceLines[i+1].Kind == "roleEmployer" {
			i++
			companyField = sourceLines[i].Text
			line = resumeLine{"role", line.Text + ", " + companyField}
			if i+1 < len(sourceLines) && sourceLines[i+1].Kind == "roleDates" {
				i++
				line.Text += " | " + sourceLines[i].Text
			}
		}
		switch line.Kind {
		case "name", "contact":
			continue
		case "headline":
			s.fact("background", line.Text)
		case "heading":
			section = pipelineSection(line.Text)
			group, skillCategory = "", ""
		default:
			switch section {
			case "SUMMARY":
				s.fact("background", line.Text)
			case "SKILLS":
				s.fact("skills", skillRules.savedLine(line.Text, &skillCategory))
			case "EXPERIENCE", "PROJECTS":
				isGroup := line.Kind == "role" || (line.Kind == "text" && section != "EXPERIENCE")
				jobGroup := ""
				if section == "EXPERIENCE" && (line.Kind == "text" || line.Kind == "role") {
					var boundary bool
					jobGroup, boundary = savedEmploymentGroup(line.Text, p.Experience)
					isGroup = isGroup || boundary
				}
				if isGroup {
					group = jobGroup
					if section == "PROJECTS" {
						group = savedProjectGroup(line.Text, p.Projects)
					}
					// A saved base can supply the groups when no profile entries
					// of this kind exist. Never resurrect excluded profile entries.
					emptyProfile := section == "EXPERIENCE" && len(p.Experience) == 0 || section == "PROJECTS" && len(p.Projects) == 0
					if group == "" && emptyProfile {
						group = fmt.Sprintf("base%d", len(s.Brief.Groups)+1)
						s.Brief.Groups = append(s.Brief.Groups, resumeGroup{ID: group, Section: section})
					}
					if group != "" {
						if companyField != "" {
							s.employmentOrgs[group] = s.scrub(companyField)
						}
						for i, g := range s.Brief.Groups {
							if g.ID == group {
								// A sparse title can identify a role while leaving out
								// an employer or dates already present in the profile.
								if section != "EXPERIENCE" || g.Heading == "" || len(splitEmploymentHeading(line.Text, s.employmentOrgs[group])) == 3 {
									s.Brief.Groups[i].Heading = s.groupHeading(g.ID, section, line.Text)
								}
								s.fact(group, s.Brief.Groups[i].Heading)
								break
							}
						}
					}
				} else if group != "" {
					s.fact(group, line.Text)
				}
			}
		}
	}
	for i, g := range s.Brief.Groups {
		if e, ok := s.education[g.ID]; ok {
			s.Brief.Groups[i].Heading = e.heading()
			s.fact(g.ID, e.heading())
		}
	}
	// A later project can introduce a URL also quoted in an earlier fact or
	// posting. Redact the complete link set before releasing the brief.
	s.Brief.Criteria = s.postingCriteria(job, reqs)
	identifyRecordedCredentials(s.Brief.Criteria, s.credentialNames)
	if s.Brief.Posting["description"] == "" {
		appendResumeTerms(s.Brief.Posting, reqs)
	}
	for key, v := range s.Brief.Posting {
		s.Brief.Posting[key] = s.scrub(v)
	}
	for i, v := range s.Brief.Rules {
		s.Brief.Rules[i] = s.scrub(v)
	}
	for i, v := range s.Brief.Facts {
		s.Brief.Facts[i].Text = s.scrub(v.Text)
	}
	for i, v := range s.Brief.Groups {
		s.Brief.Groups[i].Heading = s.scrub(v.Heading)
	}
	return s
}

// The employer may misread international addresses when importing a file.
// Apply the requested representation only to locally inserted web fields.
func (s *pipelineSource) useASCIIWebAddresses() {
	s.asciiWebAddresses = true
	for i := 1; i < len(s.Header); i++ {
		s.Header[i] = asciiResumeLinks(s.Header[i])
	}
	for group, heading := range s.projectHeadings {
		parts := strings.Split(heading, " | ")
		for i := 1; i < len(parts); i++ {
			if slices.Contains(s.projectLinks, parts[i]) {
				parts[i] = asciiResumeLinks(parts[i])
			}
		}
		s.projectHeadings[group] = strings.Join(parts, " | ")
	}
	// Both spellings stay local when the selected artifact goes to review.
	for _, address := range s.projectLinks {
		if encoded := asciiResumeLinks(address); encoded != address && !slices.Contains(s.projectLinks, encoded) {
			s.projectLinks = append(s.projectLinks, encoded)
		}
	}
}

// Only narrative publication rules are eligible. The standing-answers table
// contains private form answers and is never an input to either model.
func readPublicationRules(dir string) ([]string, error) {
	b, err := os.ReadFile(filepath.Join(dir, ".claude", "skills", "apply-to-job", "owner.md"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rules []string
	section := ""
	for _, line := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "## ") {
			section = strings.ToLower(t)
			continue
		}
		if !strings.HasPrefix(t, "- ") {
			continue
		}
		v := strings.ToLower(t)
		if privateRule.MatchString(t) {
			continue
		}
		if strings.HasPrefix(section, "## personal rules") || (section == "## standing answers" && (strings.Contains(v, "résumé") || strings.Contains(v, "resume") || strings.Contains(v, "attribution:"))) {
			rules = append(rules, t[2:])
		}
	}
	return rules, nil
}

func loadPipelineSource(ctx context.Context, db *sql.DB, in generationInput, dir string) (pipelineSource, error) {
	job, reqs, err := loadResumePosting(ctx, db, in.JobID)
	if err != nil {
		return pipelineSource{}, err
	}
	p, err := loadProfile(db)
	if err != nil {
		return pipelineSource{}, err
	}
	var base string
	err = db.QueryRowContext(ctx, "SELECT value FROM tracker_settings WHERE key='base_resume'").Scan(&base)
	if err != nil && err != sql.ErrNoRows {
		return pipelineSource{}, err
	}
	rules, err := readPublicationRules(dir)
	if err != nil {
		return pipelineSource{}, err
	}
	snapshot, err := resolvePosting(ctx, boardHTTP, job["url"], in, dir)
	if err != nil {
		return pipelineSource{}, err
	}
	job["description"] = snapshot.Text
	s := buildPipelineSource(p, base, job, rules, reqs...)
	snapshot.Text = s.Brief.Posting["description"]
	snapshot.Title = s.scrub(snapshot.Title)
	if snapshot.Title != "" {
		s.Brief.Posting["title"] = snapshot.Title
	}
	snapshot.Fields = map[string]string{}
	for _, k := range trackedPostingFields {
		if v := strings.TrimSpace(job[k]); v != "" {
			snapshot.Fields[k] = v
		}
	}
	appendResumeTerms(snapshot.Fields, reqs)
	for k, v := range snapshot.Fields {
		snapshot.Fields[k] = s.scrub(v)
	}
	snapshot.CriteriaBasis = "Saved tracker fields"
	if snapshot.Text != "" {
		snapshot.CriteriaBasis = "Employer posting text"
	}
	if in.UseSavedContacts {
		s.selectSavedContacts()
	}
	if in.ASCIIWebAddresses {
		s.useASCIIWebAddresses()
	}
	s.Brief.RecentExperienceFirst = in.RecentExperienceFirst
	s.Snapshot = &snapshot
	return s, nil
}
