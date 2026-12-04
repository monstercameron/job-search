package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

type authoredLine struct {
	Group   string   `json:"group"`
	Text    string   `json:"text"`
	Sources []string `json:"sources"`
}
type authoredDraft struct {
	Lines []authoredLine `json:"lines"`
}
type reviewFinding struct {
	Severity   string `json:"severity"`
	Quote      string `json:"quote"`
	Issue      string `json:"issue"`
	Correction string `json:"correction"`
}
type blindVerdict struct {
	ClaimEvidence         []claimEvidence       `json:"claim_evidence,omitempty"`
	OrderReason           string                `json:"order_reason,omitempty"`
	OrderOnly             []bulletOrderProposal `json:"order_only,omitempty"`
	RemoveOptionalSummary bool                  `json:"remove_optional_summary,omitempty"`
	Criteria              []criterionAssessment `json:"criteria,omitempty"`
	Decision              string                `json:"decision"`
	Findings              []reviewFinding       `json:"findings"`
	Gaps                  []string              `json:"gaps"`
}
type pipelineRound struct {
	UnchangedFrom  int                 `json:"unresolved_from_round,omitempty"`
	FirstRead      *firstImpression    `json:"first_read,omitempty"`
	OmissionReview *omissionReview     `json:"missed_evidence_review,omitempty"`
	Comparison     *draftComparison    `json:"initial_draft_comparison,omitempty"`
	Reordered      []bulletOrderChange `json:"reordered_bullets,omitempty"`
	Number         int                 `json:"round"`
	Opening        *openingDecision    `json:"opening_comparison,omitempty"`
	LocalFindings  []string            `json:"local_findings,omitempty"`
	LocalWarnings  []string            `json:"local_warnings,omitempty"`
	Exports        *exportParseCheck   `json:"file_parse_check,omitempty"`
	PDFSHA         string              `json:"pdf_sha256,omitempty"`
	Review         *blindVerdict       `json:"blind_review,omitempty"`
	HiringReview   *blindVerdict       `json:"hiring_review,omitempty"`
}
type pipelineReport struct {
	ChecksCredentials     bool              `json:"checks_credential_evidence,omitempty"`
	ChecksFirstRead       bool              `json:"checks_first_read,omitempty"`
	ContactChanges        []string          `json:"contact_fields_updated_or_retained,omitempty"`
	UsedSavedContacts     bool              `json:"used_saved_contacts,omitempty"`
	ChecksPercentages     bool              `json:"checks_percentage_evidence,omitempty"`
	ChecksMissedEvidence  bool              `json:"checks_missed_evidence,omitempty"`
	RecentExperienceFirst bool              `json:"recent_experience_first,omitempty"`
	NewerRoleLater        bool              `json:"newer_role_later,omitempty"`
	SourceGroups          map[string]string `json:"source_groups,omitempty"`
	IndependentSources    bool              `json:"independent_sources,omitempty"`
	ASCIIWebAddresses     bool              `json:"ascii_web_addresses,omitempty"`
	ReviewDate            string            `json:"review_date,omitempty"`
	Posting               *postingSnapshot  `json:"posting_source,omitempty"`
	Status                string            `json:"status"`
	Rounds                []pipelineRound   `json:"rounds"`
	SourceMap             []authoredLine    `json:"claim_sources,omitempty"`
	Facts                 []resumeFact      `json:"cited_facts,omitempty"`
	RequiredFound         int               `json:"required_wording_found"`
	RequiredTotal         int               `json:"required_terms"`
}

func (r pipelineReport) HasCriteriaReview() bool {
	if len(r.Rounds) == 0 {
		return false
	}
	h := r.Rounds[len(r.Rounds)-1].HiringReview
	return h != nil && len(h.Criteria) > 0
}

type reviewedResume struct {
	Text   string
	PDF    []byte
	DOCX   []byte
	Report pipelineReport
}
type modelPass func(context.Context, string, any, any) error

var summarySentenceEnd = regexp.MustCompile(`[.!?]+(?:\s+|$)`)

var claimNumber = regexp.MustCompile(`[0-9]+(?:[,.][0-9]+)*(?:%|[xX]\b)?`)

func composeDraft(s pipelineSource, d authoredDraft) (string, []string) {
	text, _, problems := composeReviewDraft(s, d)
	return text, problems
}

// Return authored lines alongside the rendered text so the fact-checker and
// the evidence panel follow the same section, role and bullet sequence.
func composeReviewDraft(s pipelineSource, d authoredDraft) (string, authoredDraft, []string) {
	var printed authoredDraft
	facts := map[string]resumeFact{}
	for _, f := range s.Brief.Facts {
		facts[f.ID] = f
	}
	groups := map[string]bool{"headline": true, "summary": true, "skills": true}
	projectGroups := map[string]resumeGroup{}
	var orderedProjects []resumeGroup
	for _, g := range s.Brief.Groups {
		groups[g.ID] = true
		if g.Section == "PROJECTS" {
			projectGroups[g.ID] = g
		}
	}
	byGroup := map[string][]authoredLine{}
	seen := map[string]bool{}
	var problems []string
	if len(d.Lines) > 65 {
		return "", printed, []string{"Condense the draft to one page."}
	}
	for _, l := range d.Lines {
		t := norm.NFC.String(strings.TrimSpace(l.Text))
		if !groups[l.Group] || t == "" || strings.ContainsAny(t, "\r\n") || len(l.Sources) == 0 {
			problems = append(problems, "Each line needs one valid group, one text line and supporting fact IDs.")
			continue
		}
		if l.Group == "skills" {
			_, items := skillLabel(t)
			if items == "" || len(inlineSkillGroups(t)) > 1 {
				problems = append(problems, "Put each skills category and its supported items together on one cited line.")
			}
		}
		if seen[normalizeWording(t)] {
			problems = append(problems, "Remove the duplicated line: "+t)
		}
		seen[normalizeWording(t)] = true
		var support strings.Builder
		for _, id := range l.Sources {
			f, ok := facts[id]
			if !ok || !factAllowedForLine(l.Group, f) {
				problems = append(problems, "Use evidence from the same role or project for: "+t)
				continue
			}
			support.WriteString(f.Text + "\n")
		}
		if issue := credentialSourceIssue(t, support.String(), s.Brief.Criteria, credentialReviewDay()); issue != "" {
			problems = append(problems, issue)
		}
		if n := missingSourcedQuantity(t, support.String()); n != "" {
			problems = append(problems, "Remove or source the numeric claim "+n+" in: "+t+" Keep the original unit, range and qualifiers.")
		}
		if s.scrub(t) != t || strings.Contains(t, "[private]") || strings.Contains(t, "[project link]") {
			problems = append(problems, "Remove private details from the generated body.")
		}
		if project, ok := projectGroups[l.Group]; ok && len(byGroup[l.Group]) == 0 {
			orderedProjects = append(orderedProjects, project)
		}
		l.Text = t
		byGroup[l.Group] = append(byGroup[l.Group], l)
	}
	if len(byGroup["headline"]) != 1 || len(byGroup["summary"]) > 1 || len(byGroup["skills"]) == 0 {
		return "", printed, append(problems, "Supply one headline, at most one summary, and at least one skills line.")
	}
	if len(s.Header) == 0 {
		return "", printed, append(problems, "Add the candidate's name and contact details to the profile or base résumé.")
	}
	printed.Lines = append(printed.Lines, byGroup["headline"]...)
	out := []string{s.Header[0], byGroup["headline"][0].Text}
	out = append(out, s.Header[1:]...)
	var summarySentences []string
	if summary := byGroup["summary"]; len(summary) != 0 {
		printed.Lines = append(printed.Lines, summary[0])
		out = append(out, "", "SUMMARY", summary[0].Text)
		summarySentences = summarySentenceEnd.Split(normalizeWording(summary[0].Text), -1)
	}

	for _, section := range []string{"EXPERIENCE", "PROJECTS", "EDUCATION"} {
		sectionGroups := s.Brief.Groups
		if section == "EXPERIENCE" && s.Brief.RecentExperienceFirst {
			sectionGroups = recentEmployment(s.Brief.Groups, byGroup)
		}
		if section == "PROJECTS" {
			sectionGroups = orderedProjects
		}
		started := false
		for _, g := range sectionGroups {
			if g.Section != section || len(byGroup[g.ID]) == 0 {
				continue
			}
			if !started {
				out = append(out, "", section)
				started = true
			}
			heading := g.Heading
			var fields []resumeLine
			if section == "EXPERIENCE" {
				heading = reviewedEmploymentHeading(heading)
				fields = splitEmploymentHeading(heading, s.employmentOrgs[g.ID])
			}
			education, isEducation := s.education[g.ID]
			if isEducation && education.school != "" {
				out = append(out, education.school, "  "+education.program)
				if education.dates != "" {
					out = append(out, portableResumeDate(education.dates))
				}
			} else if len(fields) == 0 {
				if local := s.projectHeadings[g.ID]; local != "" {
					heading = local
				}
				out = append(out, portableHeadingDates(heading))
			} else {
				for _, field := range fields {
					if len(fields) == 2 && field.Kind == "roleEmployer" {
						out = append(out, "  "+field.Text)
					} else {
						out = append(out, field.Text)
					}
				}
			}
			if isEducation {
				// The credential is printed in the heading, ahead of its coursework.
				for _, claim := range byGroup[g.ID] {
					if claim.Text == education.program {
						printed.Lines = append(printed.Lines, claim)
					}
				}
			}
			for _, claim := range byGroup[g.ID] {
				line := claim.Text
				if isEducation && line == education.program {
					continue
				}
				if (section == "EXPERIENCE" || section == "PROJECTS") && slices.Contains(summarySentences, strings.TrimRight(normalizeWording(line), ".!?")) {
					problems = append(problems, fmt.Sprintf("The summary repeats the full work bullet %q. Keep the example with its source and shorten or omit the summary.", line))
				}
				out = append(out, "- "+line)
				printed.Lines = append(printed.Lines, claim)
			}
		}
		if section == "EXPERIENCE" && !started {
			problems = append(problems, "Include supported work experience.")
		}
	}
	out = append(out, "", "SKILLS")
	for _, claim := range byGroup["skills"] {
		out = append(out, claim.Text)
		printed.Lines = append(printed.Lines, claim)
	}
	return strings.Join(out, "\n"), printed, problems
}

func comparableResume(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		trimmed := strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(trimmed, "•"):
			lines[i] = strings.TrimSpace(strings.TrimPrefix(trimmed, "•"))
		case strings.HasPrefix(trimmed, "- "), strings.HasPrefix(trimmed, "* "):
			lines[i] = strings.TrimSpace(trimmed[2:])
		default:
			lines[i] = trimmed
		}
	}
	return strings.Join(strings.Fields(strings.Join(lines, "\n")), " ")
}

func (v blindVerdict) validate() error {
	if v.Decision != "approve" && v.Decision != "revise" {
		return fmt.Errorf("reviewer returned no valid decision")
	}
	if v.Findings == nil || v.Gaps == nil {
		return fmt.Errorf("reviewer returned an incomplete assessment")
	}
	material := len(v.OrderOnly) != 0
	if material && strings.TrimSpace(v.OrderReason) == "" {
		return fmt.Errorf("a bullet-order revision needs a reason")
	}
	for _, f := range v.Findings {
		if !slices.Contains([]string{"blocker", "revise", "note"}, f.Severity) || strings.TrimSpace(f.Issue) == "" {
			return fmt.Errorf("invalid reviewer finding")
		}
		if f.Severity != "note" {
			material = true
			if strings.TrimSpace(f.Correction) == "" {
				return fmt.Errorf("material finding has no correction")
			}
		}
	}
	if v.RemoveOptionalSummary && v.Decision != "revise" {
		return fmt.Errorf("removing a summary requires a revision decision")
	}
	if (v.Decision == "revise") != material {
		return fmt.Errorf("review decision conflicts with its findings")
	}
	return nil
}

func runResumePipeline(ctx context.Context, s pipelineSource, paginate wordPaginator, progress func(int, string), model modelPass) (reviewedResume, error) {
	var n int
	runModel := model
	model = func(ctx context.Context, role string, in, out any) error {
		if progress != nil {
			progress(n, role)
		}
		err := runModel(ctx, role, in, out)
		// A timed-out CLI process supplies no output. A fresh read-only pass
		// can assess the identical artifact without repeating earlier decisions.
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			if progress != nil {
				progress(n, role+"_retry")
			}
			return runModel(ctx, role, in, out)
		}
		return err
	}
	result := reviewedResume{Report: pipelineReport{Status: "needs_revision", ChecksFirstRead: true, ChecksCredentials: true, ContactChanges: s.contactChanges, UsedSavedContacts: s.usedSavedContacts, ChecksPercentages: true, ChecksMissedEvidence: true, IndependentSources: true, RecentExperienceFirst: s.Brief.RecentExperienceFirst, ASCIIWebAddresses: s.asciiWebAddresses, Posting: s.Snapshot, ReviewDate: time.Now().Format(time.DateOnly)}}
	if len(s.Brief.Groups) == 0 || len(s.Header) == 0 || s.Header[0] == "" {
		return result, fmt.Errorf("add a base résumé or résumé-enabled experience and contact details first")
	}
	job := s.Brief.Posting
	if description := job["description"]; description != "" {
		criteria, err := reviewPostingProse(ctx, model, description)
		if err != nil {
			return result, fmt.Errorf("reading employer requirements: %w", err)
		}
		identifyRecordedCredentials(criteria, s.credentialNames)
		s.Brief.Criteria = criteria
	}
	if result.Report.Posting != nil {
		result.Report.Posting.Criteria = s.Brief.Criteria
	}
	if len(s.Brief.Criteria) == 0 && job["description"] != "" {
		return result, fmt.Errorf("the supplied posting contains no identifiable job duties or qualifications; include the full employer description")
	}
	if len(s.Brief.Criteria) == 0 {
		return result, fmt.Errorf("paste the employer listing or record its requirements or responsibilities before generating a résumé")
	}
	// An unchanged professional body still has the same cited omission, even if
	// a fresh reviewer would give a different answer about the identical text.
	challengedBodies := map[string]int{}
	// Fresh votes cannot resolve a factual or hiring objection to identical printed text.
	rejectedBodies := map[string]int{}
	var previous *authoredDraft
	var pendingOrder []bulletOrderChange
	var reorderedDraft authoredDraft
	omitOptionalSummary := false
	for n = 1; n <= 3; n++ {
		round := pipelineRound{Number: n, Reordered: pendingOrder}
		in := map[string]any{"brief": s.Brief}
		if previous != nil {
			in["previous_draft"] = previous
			in["feedback"] = result.Report.Rounds[len(result.Report.Rounds)-1]
		}
		var draft authoredDraft
		if len(pendingOrder) > 0 {
			if progress != nil {
				progress(n, "bullet_order")
			}
			draft = reorderedDraft
			pendingOrder = nil
		} else if n == 1 {
			var err error
			draft, round.Comparison, err = compareFirstDrafts(ctx, model, s)
			if err != nil {
				return result, fmt.Errorf("initial draft comparison: %w", err)
			}
		} else if err := model(ctx, "writer", in, &draft); err != nil {
			return result, fmt.Errorf("writer: %w", err)
		}
		previous = &draft
		text, printed, problems := composeReviewDraft(s, draft)
		if len(problems) == 0 && len(round.Reordered) == 0 {
			opening, err := compareOpenings(ctx, model, s, draft, text, omitOptionalSummary)
			if err != nil {
				return result, fmt.Errorf("opening comparison: %w", err)
			}
			round.Opening = opening
			if opening != nil && opening.Choice == "headline_only" {
				if len(opening.SummaryOnlySkills) > 0 {
					problems = append(problems, "Removing the summary would lose the résumé’s only coverage of "+strings.Join(opening.SummaryOnlySkills, ", ")+". Put supported qualifications in their proper work or skills line. If the evidence does not support a claim, remove it.")
				} else {
					draft.Lines = slices.DeleteFunc(slices.Clone(draft.Lines), func(line authoredLine) bool { return line.Group == "summary" })
					text, printed, problems = composeReviewDraft(s, draft)
				}
			}
		}
		var check ResumeCheck
		if text != "" {
			check = checkResumeForJob(text, s.Profile, job["skills_required"], job["skills_preferred"], s.credentialNames, s.Brief.Facts)
			problems = append(problems, check.Errors...)
			if check.Pages != 1 {
				problems = append(problems, fmt.Sprintf("The rendered draft is %d pages. Fit one legible page.", check.Pages))
			}
		}
		if len(problems) > 0 {
			for _, p := range problems {
				round.LocalFindings = append(round.LocalFindings, s.scrub(p))
			}
			result.Report.Rounds = append(result.Report.Rounds, round)
			continue
		}
		name := s.Header[0]
		// Use the more readable type setting whenever it still fits a single page.
		pages := layoutPDFWithType(text, 11.5, 16)
		if len(pages) != 1 {
			pages = layoutPDF(text)
		}
		pdf, err := encodeResumePDF(pages, name+" résumé", name)
		if errors.Is(err, errClippedResume) {
			round.LocalFindings = append(round.LocalFindings, err.Error())
			result.Report.Rounds = append(result.Report.Rounds, round)
			continue
		}
		if err != nil {
			return result, err
		}
		docx, wordLayout, err := reviewedWord(ctx, text, name+" résumé", name, paginate)
		if errors.Is(err, errWordSpill) {
			round.LocalFindings = append(round.LocalFindings, err.Error())
			result.Report.Rounds = append(result.Report.Rounds, round)
			continue
		}
		if err != nil {
			return result, err
		}
		plain := resumePlainText(text)
		actual, verified, err := verifyResumeExports(text, pdf, docx, []byte(plain+"\n"), true)
		if errors.Is(err, errClippedResume) {
			round.LocalFindings = append(round.LocalFindings, errClippedResume.Error())
			result.Report.Rounds = append(result.Report.Rounds, round)
			continue
		}
		if err != nil {
			return result, fmt.Errorf("export verification: %w", err)
		}
		verified.WordLayout = &wordLayout
		round.Exports = verified
		round.PDFSHA = fmt.Sprintf("%x", sha256.Sum256(pdf))
		reviewText, err := reviewerPDFBody(text, actual)
		if err != nil {
			return result, err
		}
		reviewText = s.reviewerText(reviewText)
		if prior := rejectedBodies[reviewText]; prior != 0 {
			past := result.Report.Rounds[prior-1]
			round.UnchangedFrom = prior
			round.Review, round.FirstRead, round.HiringReview = past.Review, past.FirstRead, past.HiringReview
			round.LocalFindings = append(round.LocalFindings, fmt.Sprintf("The professional text matches draft %d. Address its outstanding review findings.", prior))
			result.Report.Rounds = append(result.Report.Rounds, round)
			continue
		}
		for _, w := range check.Warnings {
			round.LocalWarnings = append(round.LocalWarnings, s.scrub(w))
		}
		request := map[string]any{"brief": s.Brief, "pdf_body": reviewText, "review_date": result.Report.ReviewDate, "verified_exports": verified, "pages": check.Pages, "words": check.Words, "layout_and_wording_notes": round.LocalWarnings}
		// Each critic is a fresh session with the same artifact and source
		// universe. Neither sees the writer's reasoning or the other verdict.
		blocks := criterionQuoteBlocks(text, reviewText)
		if months := calendarForEvidence(blocks, result.Report.ReviewDate); len(months.DateLines) > 0 {
			request["printed_employment_calendar"] = months
		}
		workGroups := reviewableBulletGroups(s.Brief.Groups, draft, blocks)
		claims, err := claimsForReview(printed, reviewText)
		if err != nil {
			return result, err
		}
		factReview, sourcedLines, err := reviewClaimSources(ctx, model, request, claims, s.Brief.Facts)
		if err != nil {
			result.Report.Rounds = append(result.Report.Rounds, round)
			return result, fmt.Errorf("fact_reviewer: %w", err)
		}
		round.Review = &factReview
		round.FirstRead, err = readWithoutPosting(ctx, model, s, reviewText, claims)
		if err != nil {
			result.Report.Rounds = append(result.Report.Rounds, round)
			return result, fmt.Errorf("first reader: %w", err)
		}
		request["first_read"] = round.FirstRead
		request["work_bullet_groups"] = workGroups
		hiringReview, err := reviewDraft(ctx, model, "hiring_reviewer", request, s.Brief.Criteria, blocks)
		if err != nil {
			result.Report.Rounds = append(result.Report.Rounds, round)
			return result, fmt.Errorf("hiring_reviewer: %w", err)
		}
		round.HiringReview = &hiringReview
		omitOptionalSummary = hiringReview.RemoveOptionalSummary
		if factReview.Decision == "approve" && hiringReview.Decision == "approve" {
			body := comparableResume(reviewText)
			if priorRound := challengedBodies[body]; priorRound > 0 {
				prior := *result.Report.Rounds[priorRound-1].OmissionReview
				prior.FromRound = priorRound
				round.OmissionReview = &prior
			} else {
				round.OmissionReview, err = checkMissedEvidence(ctx, model, s, printed, reviewText)
				if err != nil {
					result.Report.Rounds = append(result.Report.Rounds, round)
					return result, fmt.Errorf("omission_reviewer: %w", err)
				}
				if round.OmissionReview.Decision == "revise" {
					challengedBodies[body] = n
				}
			}
		}
		result.Report.Rounds = append(result.Report.Rounds, round)
		if round.OmissionReview != nil && !round.OmissionReview.cleared() {
			continue
		}
		if round.Review.Decision != "approve" || round.HiringReview.Decision != "approve" {
			rejectedBodies[reviewText] = n
			if n < 3 && round.Review.Decision == "approve" && round.HiringReview.onlyReordersBullets() {
				reorderedDraft, pendingOrder = reorderReviewedBullets(draft, workGroups, round.HiringReview.OrderOnly)
			}
			continue
		}
		result.Text, result.PDF, result.DOCX = plain, pdf, docx
		result.Report.Status = "approved"
		result.Report.NewerRoleLater = !s.Brief.RecentExperienceFirst && newerRoleAppearsLater(blocks)
		result.Report.SourceMap = sourcedLines
		used := map[string]bool{}
		for _, l := range sourcedLines {
			for _, id := range l.Sources {
				used[id] = true
			}
		}
		groups := map[string]string{}
		for _, g := range s.Brief.Groups {
			groups[g.ID] = g.Heading
		}
		result.Report.SourceGroups = map[string]string{}
		for _, f := range s.Brief.Facts {
			if used[f.ID] {
				if heading := groups[f.Group]; heading != "" {
					result.Report.SourceGroups[f.Group] = heading
				}
				result.Report.Facts = append(result.Report.Facts, f)
			}
		}
		result.Report.RequiredFound = check.Evidence.RequiredFound
		result.Report.RequiredTotal = check.Evidence.RequiredTotal
		return result, nil
	}
	return result, nil
}

// Start at the first printed section, whether the draft opens with a summary
// or directly with work. Only the verified professional headline may cross
// the boundary from the private header into the reviewers’ copy.
func reviewerPDFBody(source, actual string) (string, error) {
	var identity []string
	var headline string
	for _, line := range resumeDisplayLines(source) {
		switch line.Kind {
		case "headline":
			// composeDraft places its single authored headline directly after the name.
			if headline == "" {
				headline = line.Text
			}
		case "heading":
			header, body, ok := strings.Cut(actual, "\n"+line.Text+"\n")
			if !ok {
				return "", errors.New("could not locate the first section in the rendered PDF")
			}
			if comparableResume(header) != comparableResume(strings.Join(identity, "\n")) {
				return "", errors.New("could not verify where the private header ends in the rendered PDF")
			}
			body = line.Text + "\n" + strings.TrimSpace(body)
			if headline == "" {
				return body, nil
			}
			return strings.Join(strings.Fields(headline), " ") + "\n" + body, nil
		}
		identity = append(identity, line.Text)
	}
	return "", errors.New("the rendered résumé has no reviewable section")
}
