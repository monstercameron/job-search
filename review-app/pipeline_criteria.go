package main

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

type postingCriterion struct {
	CredentialOptions []string `json:"credential_options,omitempty"`
	CredentialName    string   `json:"credential_name,omitempty"`
	DurationSkill     string   `json:"duration_skill,omitempty"`
	FirstLine         int      `json:"posting_line,omitempty"`
	LastLine          int      `json:"posting_end_line,omitempty"`
	ID                string   `json:"id"`
	Category          string   `json:"category"`
	Text              string   `json:"text"`
	Years             int      `json:"minimum_years,omitempty"`
	GroupText         string   `json:"within_group,omitempty"`
}

type criterionAssessment struct {
	Count       *skillCountEvidence `json:"skill_count,omitempty"`
	EvidenceIDs []string            `json:"evidence_ids"`
	ID          string              `json:"id"`
	Status      string              `json:"status"`
	Quotes      []string            `json:"quotes"`
	Explanation string              `json:"explanation"`
	// The tracker attaches the saved criterion after checking ID and quotations.
	Criterion *postingCriterion `json:"criterion,omitempty"`
}

func (v blindVerdict) CriteriaSummary() string {
	counts := map[string]int{}
	for _, row := range v.Criteria {
		counts[row.Status]++
	}
	return fmt.Sprintf("%d shown · %d partially shown · %d not shown", counts["shown"], counts["partial"], counts["not_shown"])
}

func (a criterionAssessment) Label() string {
	switch a.Status {
	case "shown":
		return "Shown in the résumé"
	case "partial":
		return "Partially shown"
	default:
		return "Not shown in the résumé"
	}
}

func skillKey(text string) string {
	key := normalizeWording(text)
	for _, group := range resumeAliases {
		for _, name := range group {
			if normalizeWording(name) == key {
				return normalizeWording(group[0])
			}
		}
	}
	return key
}

// A comma is often a list delimiter, but splitting “React, Vue, or Angular”
// would turn a candidate's choice into three independent requirements.
func recordedSkillPhrases(text string) []string {
	var out []string
	lines := strings.Split(strings.ReplaceAll(text, ";", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		clause := strings.TrimSpace(lines[i])
		if countListHeading.MatchString(clause) {
			for i+1 < len(lines) {
				option, marked := sourceBullet(strings.TrimSpace(lines[i+1]))
				if !marked || independentListItem.MatchString(option) {
					break
				}
				clause += "\n" + option
				i++
			}
		}
		if skillCountStart.MatchString(clause) || resumeOr.MatchString(clause) {
			out = append(out, strings.TrimSpace(clause))
		} else {
			out = append(out, splitSkills(clause)...)
		}
	}
	return out
}

func (s pipelineSource) postingCriteria(job map[string]string, requirements []requirementIn) []postingCriterion {
	if description := strings.TrimSpace(job["description"]); description != "" {
		rows, _ := employerCriteria(postingPassages(s.scrub(description)), nil)
		return rows
	}
	criteria := []postingCriterion{}
	seen := map[string]bool{}
	listed := map[string]bool{}
	add := func(category, text string, years int, parent string) {
		text = strings.TrimSpace(s.scrub(text))
		key := category + "|" + normalizeWording(text)
		fullKey := fmt.Sprintf("%s|%d|%s", key, years, parent)
		if text == "" || seen[fullKey] {
			return
		}
		seen[fullKey], listed[key] = true, true
		criteria = append(criteria, postingCriterion{ID: fmt.Sprintf("R%d", len(criteria)+1), Category: category, Text: text, Years: years, GroupText: s.scrub(parent)})
	}
	for _, group := range []struct {
		category, field string
		required        bool
	}{{"Required skill", "skills_required", true}, {"Preferred skill", "skills_preferred", false}} {
		phrases := recordedSkillPhrases(job[group.field])
		rows := map[string]bool{}
		for _, req := range requirements {
			if req.Required == group.required {
				rows[skillKey(req.Name)] = true
			}
		}
		memberOf := map[string]string{}
		standalone := map[string]string{}
		for _, phrase := range phrases {
			parts := skillAlternatives(phrase)
			group := namedSkillMinimum(phrase)
			if group != nil {
				parts = group.options
			}
			if group == nil && len(parts) == 1 && strings.Contains(phrase, "/") {
				parts = strings.Split(phrase, "/")
				// Only consolidate slash groups whose complete membership the
				// tracker explicitly recorded. Leave CI/CD and A/B testing intact.
				for _, p := range parts {
					if !rows[skillKey(p)] {
						parts = nil
						break
					}
				}
			}
			if len(parts) < 2 {
				standalone[skillKey(phrase)] = phrase
				continue
			}
			for _, p := range parts {
				if k := skillKey(p); k != "" {
					memberOf[k] = phrase
				}
			}
		}
		for _, req := range requirements {
			if req.Required != group.required {
				continue
			}
			key := skillKey(req.Name)
			name, outer := req.Name, ""
			if wording := standalone[key]; wording != "" {
				name = wording
			} else if parent := memberOf[key]; parent != "" {
				if req.Years == 0 {
					continue
				}
				outer = parent
			}
			add(group.category, name, req.Years, outer)
		}
		for _, phrase := range phrases {
			if !listed[group.category+"|"+normalizeWording(s.scrub(phrase))] {
				add(group.category, phrase, 0, "")
			}
		}
	}
	// Keep alternative education and experience paths together. A comma or
	// semicolon inside a qualification does not establish separate hard gates.
	for _, line := range strings.Split(job["responsibilities"], "\n") {
		add("Responsibility", line, 0, "")
	}
	years, _ := strconv.Atoi(job["years_min"])
	experience := job["experience_required"]
	if years > 0 && strings.TrimSpace(experience) == "" {
		experience = "Overall professional experience"
	}
	add("Experience", experience, years, "")
	education := strings.TrimSpace(job["education_requirement"])
	degree := job["degree_level"]
	if education == "" {
		education = map[string]string{"preferred": "Degree preferred", "equivalent": "Degree or equivalent experience", "bachelor": "Bachelor’s degree", "master": "Master’s degree", "phd": "Doctorate"}[degree]
	}
	if education != "" && !noDegreeCriterion.MatchString(education) {
		add("Education", education, 0, "")
	}
	return criteria
}

var noDegreeCriterion = regexp.MustCompile(`(?i)^(?:no (?:formal |college |university )?(?:degree|education)(?: (?:is )?(?:required|needed|specified|mentioned))?|(?:degree|education) (?:is )?not required|none|not (?:specified|stated|mentioned))[.!]?$`)

// Employer prose can describe a skill without a separate tracker skill row.
// Education, employment at a named organization, and overall tenure may use
// school, employer, and date fields directly.
var asksForSkillUse = regexp.MustCompile(`(?i)\b(?:hands[- ]on|proficien(?:t|cy)|familiarity with|knowledge of|skilled in|(?:experience|expertise) (?:using|implementing|programming|developing|operating|with)|experience in (?:using|building|writing|developing|implementing))\b`)

type pdfEvidenceItem struct {
	ContextField    string `json:"context_field,omitempty"`
	employmentField string // local classification of the printed line
	ID              string `json:"id"`
	Text            string `json:"text"`
}

func (v *blindVerdict) checkCriteria(expected []postingCriterion, items []pdfEvidenceItem) error {
	return v.checkCriteriaOn(expected, items, credentialReviewDay())
}

func (v *blindVerdict) checkCriteriaOn(expected []postingCriterion, items []pdfEvidenceItem, day time.Time) error {
	if len(v.Criteria) != len(expected) {
		return fmt.Errorf("expected %d criterion assessments, received %d", len(expected), len(v.Criteria))
	}
	lines := map[string]pdfEvidenceItem{}
	for _, item := range items {
		lines[item.ID] = item
	}
	byID := make(map[string]criterionAssessment, len(v.Criteria))
	for _, row := range v.Criteria {
		byID[row.ID] = row
	}
	ordered := make([]criterionAssessment, 0, len(expected))
	for i := range expected {
		c := &expected[i]
		a, ok := byID[c.ID]
		if !ok || strings.TrimSpace(a.Explanation) == "" {
			return fmt.Errorf("missing assessment or explanation for %s", c.ID)
		}
		switch a.Status {
		case "shown", "partial":
			if len(a.EvidenceIDs) == 0 {
				return fmt.Errorf("%s needs a quotation from the printed résumé", c.ID)
			}
		case "not_shown":
			if len(a.EvidenceIDs) != 0 {
				return fmt.Errorf("%s has a quotation but is marked not shown", c.ID)
			}
		default:
			return fmt.Errorf("unknown evidence status for %s", c.ID)
		}
		durationTerm := c.DurationSkill
		if c.Category == "Required skill" || c.Category == "Preferred skill" {
			durationTerm = c.Text
		}
		minimum := namedSkillMinimum(c.Text)
		needsWork := minimum != nil || durationTerm != "" || c.Category == "Responsibility" || ((c.Category == "Published qualification" || c.Category == "Published preference") && asksForSkillUse.MatchString(c.Text))
		a.Quotes = nil
		var citedIDs, contextQuotes, professionalQuotes []string
		seen := map[string]bool{}
		for _, id := range a.EvidenceIDs {
			line, exists := lines[id]
			if !exists || seen[id] {
				return fmt.Errorf("%s needs distinct, valid evidence_ids from pdf_items", c.ID)
			}
			seen[id] = true
			if needsWork && line.ContextField != "" {
				contextQuotes = append(contextQuotes, line.Text)
				if durationTerm != "" {
					continue
				}
			} else {
				professionalQuotes = append(professionalQuotes, line.Text)
			}
			citedIDs = append(citedIDs, id)
			a.Quotes = append(a.Quotes, line.Text)
		}
		if len(contextQuotes) != 0 {
			if len(professionalQuotes) == 0 {
				return fmt.Errorf("%s cites only identifying fields or dates. Cite a professional passage demonstrating the work, or mark the criterion not_shown", c.ID)
			}
			if durationTerm != "" && matchRequirement(evidenceLines(strings.Join(contextQuotes, "\n")), durationTerm).Found() && !matchRequirement(evidenceLines(strings.Join(a.Quotes, "\n")), durationTerm).Found() {
				return fmt.Errorf("%s matches the skill only in an identifying field. Cite the actual skill or explain the demonstrated equivalent using its professional passage alone, or mark not_shown", c.ID)
			}
			a.EvidenceIDs = citedIDs
		}
		if minimum != nil {
			coverage := minimum.compare(evidenceLines(strings.Join(professionalQuotes, "\n")), c.Text, c.CredentialOptions, day)
			a.Count = coverage.Count
			if a.Status == "shown" && !coverage.Found() {
				return fmt.Errorf("%s cites %d distinct listed options and needs %d. Cite the professional lines showing each qualifying option or revise the assessment. Known aliases count once", c.ID, len(a.Count.Matched), a.Count.Minimum)
			}
		}
		if c.Years > 0 && durationTerm != "" && a.Status == "shown" && !quotesStateSkillYears(a.Quotes, postingCriterion{Text: durationTerm, Years: c.Years}) {
			a.Status = "partial"
			a.Explanation = fmt.Sprintf("The cited wording does not explicitly establish %d years using %s.", c.Years, durationTerm)
		}
		if cert, ok := c.credential(); ok && a.Status == "shown" {
			var quotes []evidenceLine
			for _, id := range citedIDs {
				if item := lines[id]; item.ContextField == "" {
					quotes = append(quotes, evidenceLines(item.Text)...)
				}
			}
			evidence := cert.assess(quotes, c.Text, day)
			if !evidence.Found() {
				return fmt.Errorf("%s needs a printed passage establishing the candidate holds %s at the requested status. Cite that passage, mark related evidence partial, or mark the credential not_shown", c.ID, cert.Name)
			}
		}
		a.Criterion = c
		ordered = append(ordered, a)
	}
	checkGroupedDurations(ordered)
	v.Criteria = ordered
	return nil
}

// An alternative can satisfy a grouped requirement only at its stated level.
// A mention of React cannot establish “React or Vue” through the React path
// when the saved profile asks for five years of React and Vue is absent.
func checkGroupedDurations(rows []criterionAssessment) {
	for i := range rows {
		group := &rows[i]
		if group.Status != "shown" || group.Criterion.GroupText != "" {
			continue
		}
		qualified := map[string]bool{}
		for _, option := range rows {
			c := option.Criterion
			if c.GroupText == group.Criterion.Text && c.Category == group.Criterion.Category && c.Years > 0 {
				key := skillKey(c.Text)
				if prev, ok := qualified[key]; ok {
					qualified[key] = prev && option.Status == "shown"
				} else {
					qualified[key] = option.Status == "shown"
				}
			}
		}
		if len(qualified) == 0 {
			continue
		}
		allShown := true
		for _, ok := range qualified {
			if !ok {
				allShown = false
				break
			}
		}
		if allShown {
			continue
		}
		if group.Count != nil {
			eligible := 0
			for _, name := range group.Count.Matched {
				if ok, bounded := qualified[skillKey(name)]; !bounded || ok {
					eligible++
				}
			}
			if eligible >= group.Count.Minimum {
				continue
			}
		} else if resumeOr.MatchString(group.Criterion.Text) {
			evidence := evidenceLines(strings.Join(group.Quotes, "\n"))
			// Match names in the actual citations, including known aliases.
			// Keep uncertain alternatives for review rather than assuming equivalence.
			satisfied := false
			for _, part := range skillAlternatives(group.Criterion.Text) {
				term := strings.TrimSpace(part)
				if term == "" {
					continue
				}
				ok, bounded := qualified[skillKey(term)]
				if bounded && !ok {
					continue
				}
				if matchRequirement(evidence, term).Found() {
					satisfied = true
					break
				}
			}
			if satisfied {
				continue
			}
		}
		group.Status = "partial"
		group.Explanation = "The cited work covers part of this group. The evidence does not establish the recorded experience minimum or another qualifying path."
	}
}

// The source items have passed the final PDF and Word checks. Require a
// quotation to occur within one item and in the reviewer-visible PDF.
func criterionQuoteBlocks(text, pdfBody string) []pdfEvidenceItem {
	pdf := strings.Join(strings.Fields(pdfBody), " ")
	var blocks []pdfEvidenceItem
	inExperience := false
	for _, line := range resumeDisplayLines(text) {
		if line.Kind == "heading" {
			inExperience = pipelineSection(line.Text) == "EXPERIENCE"
		}
		switch line.Kind {
		case "name", "contact", "blank", "heading":
			continue
		}
		item := strings.Join(strings.Fields(line.Text), " ")
		if item != "" && containsTerm(pdf, item) {
			block := pdfEvidenceItem{ID: fmt.Sprintf("L%d", len(blocks)+1), Text: item, ContextField: skillContextField(line.Kind)}
			if inExperience && line.Kind == "role" {
				block.ContextField = "work heading"
			}
			if inExperience {
				switch line.Kind {
				case "role", "roleDates", "roleTitle", "roleEmployer":
					block.employmentField = line.Kind
				}
			}
			blocks = append(blocks, block)
		}
	}
	return blocks
}

func reviewDraft(ctx context.Context, model modelPass, role string, request map[string]any, criteria []postingCriterion, blocks []pdfEvidenceItem) (blindVerdict, error) {
	reviewDate, _ := request["review_date"].(string)
	if role == "hiring_reviewer" {
		request = maps.Clone(request)
		request["pdf_items"] = blocks
	}
	for attempt := 0; ; attempt++ {
		var v blindVerdict
		if err := model(ctx, role, request, &v); err != nil {
			return v, err
		}
		err := v.validate()
		if role != "hiring_reviewer" {
			return v, err
		}
		if err == nil {
			day, dateErr := time.Parse(time.DateOnly, reviewDate)
			if dateErr != nil {
				day = credentialReviewDay()
			}
			err = v.checkCriteriaOn(criteria, blocks, day)
			if err == nil {
				checkEmploymentMonths(v.Criteria, blocks, reviewDate)
			}
		}
		if err == nil || attempt == 1 {
			return v, err
		}
		// The reviewer can correct an inconsistent decision or citation on the same file.
		request = maps.Clone(request)
		request["assessment_correction"] = err.Error()
	}
}

var smallNumberWords = []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen", "twenty"}

// Only credit a skill-specific minimum when the quoted wording ties that
// skill directly to the duration. Employment dates alone cannot do this.
func quotesStateSkillYears(quotes []string, c postingCriterion) bool {
	for _, alternative := range skillAlternatives(c.Text) {
		alternative = strings.TrimSpace(alternative)
		switch strings.ToLower(alternative) {
		case "", "similar", "equivalent", "equivalent experience":
			continue
		}
		all := true
		for _, term := range resumeAnd.Split(alternative, -1) {
			if !explicitSkillDuration(quotes, strings.TrimSpace(term), c.Years) {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

var uncertainDuration = regexp.MustCompile(`(?i)\b(?:up to|less than|fewer than|under|almost|not quite|no more than|at most|nearly|without|do not have|don't have|lacks?|lacking)\s*$`)

func explicitSkillDuration(quotes []string, term string, minimum int) bool {
	term = norm.NFC.String(term)
	terms := []string{term}
	for _, group := range resumeAliases {
		for _, name := range group {
			if strings.EqualFold(name, term) {
				terms = group
				break
			}
		}
	}
	var names []string
	for _, t := range terms {
		names = append(names, regexp.QuoteMeta(t))
	}
	skill := "(?:" + strings.Join(names, "|") + ")"
	number := "([0-9]+(?:\\.[0-9]+)?|" + strings.Join(smallNumberWords, "|") + ")"
	duration := number + `\+?\s*(?:years?|yrs?)\b`
	before := regexp.MustCompile(`(?i)(?:^|[^\pL\pN.+#–—-])` + duration + `\s+(?:of\s+)?(?:(?:professional|hands-on|practical)\s+)?(?:experience\s+)?(?:(?:with|in|using|developing in|working with)\s+)?` + skill + `(?:$|[^\pL\pN+#])`)
	after := regexp.MustCompile(`(?i)(?:^|[^\pL\pN+#])` + skill + `(?:\s+(?:experience\s+)?for\s+|\s*[:(]\s*)` + duration)
	for _, quote := range evidenceClauseBreak.Split(strings.Join(quotes, "; "), -1) {
		quote = strings.Join(strings.Fields(norm.NFC.String(quote)), " ")
		if !positiveEvidenceClause(quote) {
			continue
		}
		for _, re := range []*regexp.Regexp{before, after} {
			for _, m := range re.FindAllStringSubmatchIndex(quote, -1) {
				n := strings.ToLower(quote[m[2]:m[3]])
				y, err := strconv.ParseFloat(n, 64)
				if err != nil {
					y = float64(slices.Index(smallNumberWords, n))
				}
				if y < float64(minimum) {
					continue
				}
				if !uncertainDuration.MatchString(quote[:m[2]]) {
					return true
				}
			}
		}
	}
	return false
}
