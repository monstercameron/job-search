package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

// The fact-checker sees the wording and its location, without the writer's
// proposed sources. The complete exported text has already passed verification.
type printedClaim struct {
	ID    string `json:"id"`
	Group string `json:"group"`
	Text  string `json:"text"`
}

type claimEvidence struct {
	// The tracker attaches the verified wording after resolving the returned ID.
	Claim   *printedClaim `json:"printed_claim,omitempty"`
	ID      string        `json:"id"`
	Status  string        `json:"status"`
	FactIDs []string      `json:"fact_ids"`
}

func factAllowedForLine(group string, f resumeFact) bool {
	return group == "headline" || group == "summary" || group == "skills" || f.Group == group
}

func missingClaimNumber(text, evidence string) string {
	numbers := claimNumber.FindAllString(evidence, -1)
	for _, number := range claimNumber.FindAllString(text, -1) {
		if !slices.Contains(numbers, number) {
			return number
		}
	}
	return ""
}

func claimsForReview(draft authoredDraft, pdfBody string) ([]printedClaim, error) {
	body := strings.Join(strings.Fields(pdfBody), " ")
	claims := make([]printedClaim, 0, len(draft.Lines))
	for i, line := range draft.Lines {
		text := norm.NFC.String(strings.TrimSpace(line.Text))
		if text == "" || !containsTerm(body, strings.Join(strings.Fields(text), " ")) {
			return nil, fmt.Errorf("could not locate the authored %s line in the verified PDF body", line.Group)
		}
		claims = append(claims, printedClaim{ID: fmt.Sprintf("C%d", i+1), Group: line.Group, Text: text})
	}
	return claims, nil
}

// Resolve returned IDs against local facts. The model cannot introduce a
// new source or silently skip a claim, even when its overall verdict approves.
func (v blindVerdict) resolveClaimEvidence(claims []printedClaim, facts []resumeFact, checkQuantity func(string, string) string) ([]authoredLine, error) {
	return v.resolveDatedEvidence(claims, facts, checkQuantity, nil, time.Time{})
}

func (v blindVerdict) resolveDatedEvidence(claims []printedClaim, facts []resumeFact, checkQuantity func(string, string) string, criteria []postingCriterion, day time.Time) ([]authoredLine, error) {
	if len(claims) == 0 || len(v.ClaimEvidence) != len(claims) {
		return nil, errors.New("assess every printed claim exactly once in claim_evidence")
	}
	rows := make(map[string]*claimEvidence, len(claims))
	for i := range v.ClaimEvidence {
		row := &v.ClaimEvidence[i]
		if _, exists := rows[row.ID]; exists {
			return nil, fmt.Errorf("duplicate claim %s", row.ID)
		}
		rows[row.ID] = row
	}
	byID := make(map[string]resumeFact, len(facts))
	for _, f := range facts {
		byID[f.ID] = f
	}
	resolved := make([]authoredLine, 0, len(claims))
	for _, claim := range claims {
		row, ok := rows[claim.ID]
		if !ok || row.FactIDs == nil || (row.Status != "supported" && row.Status != "needs_revision") {
			return nil, fmt.Errorf("supply a status and fact_ids for %s", claim.ID)
		}
		if row.Claim == nil {
			row.Claim = &claim
		} else if *row.Claim != claim {
			return nil, fmt.Errorf("recorded wording or group differs for %s", claim.ID)
		}
		var evidence strings.Builder
		for i, id := range row.FactIDs {
			f, exists := byID[id]
			if !exists || !factAllowedForLine(claim.Group, f) || slices.Contains(row.FactIDs[:i], id) {
				return nil, fmt.Errorf("%s needs distinct, existing fact IDs applicable to its %s group", claim.ID, claim.Group)
			}
			evidence.WriteString(f.Text)
			evidence.WriteByte('\n')
		}
		if row.Status == "needs_revision" {
			if v.Decision != "revise" {
				return nil, fmt.Errorf("%s needs revision and cannot be approved", claim.ID)
			}
			continue
		}
		if len(row.FactIDs) == 0 {
			return nil, fmt.Errorf("%s needs at least one supporting fact ID", claim.ID)
		}
		if issue := credentialSourceIssue(claim.Text, evidence.String(), criteria, day); issue != "" {
			return nil, fmt.Errorf("%s: %s", claim.ID, issue)
		}
		if n := checkQuantity(claim.Text, evidence.String()); n != "" {
			return nil, fmt.Errorf("the sources selected for %s do not establish %s", claim.ID, n)
		}
		resolved = append(resolved, authoredLine{Group: claim.Group, Text: claim.Text, Sources: row.FactIDs})
	}
	return resolved, nil
}

func reviewClaimSources(ctx context.Context, model modelPass, request map[string]any, claims []printedClaim, facts []resumeFact) (blindVerdict, []authoredLine, error) {
	input := maps.Clone(request)
	input["printed_claims"] = claims
	brief, _ := request["brief"].(writingBrief)
	reviewDate, _ := request["review_date"].(string)
	day, err := time.Parse(time.DateOnly, reviewDate)
	if err != nil {
		day = credentialReviewDay()
	}
	for attempt := 0; ; attempt++ {
		var v blindVerdict
		if err := model(ctx, "fact_reviewer", input, &v); err != nil {
			return v, nil, err
		}
		if err := v.validate(); err != nil {
			return v, nil, err
		}
		lines, err := v.resolveDatedEvidence(claims, facts, missingSourcedQuantity, brief.Criteria, day)
		if err == nil || attempt == 1 {
			return v, lines, err
		}
		input["assessment_correction"] = err.Error()
	}
}

func (r pipelineReport) checkApprovedSources(review blindVerdict) error {
	if !r.IndependentSources {
		return nil
	}
	for _, row := range review.ClaimEvidence {
		if row.Claim == nil {
			return errors.New("fact-check record is missing the printed claim")
		}
	}
	claims := make([]printedClaim, 0, len(r.SourceMap))
	for i, line := range r.SourceMap {
		claims = append(claims, printedClaim{ID: fmt.Sprintf("C%d", i+1), Group: line.Group, Text: line.Text})
	}
	checkQuantity := missingClaimNumber
	if r.ChecksPercentages {
		checkQuantity = missingSourcedQuantity
	}
	var criteria []postingCriterion
	var day time.Time
	if r.ChecksCredentials && r.Posting != nil {
		criteria = r.Posting.Criteria
		var err error
		day, err = time.Parse(time.DateOnly, r.ReviewDate)
		if err != nil {
			return errors.New("certification review is missing its review date")
		}
	}
	lines, err := review.resolveDatedEvidence(claims, r.Facts, checkQuantity, criteria, day)
	if err != nil {
		return err
	}
	for i, line := range lines {
		if !slices.Equal(line.Sources, r.SourceMap[i].Sources) {
			return errors.New("stored claim sources differ from the fact-checker's selection")
		}
	}
	return nil
}

func (r pipelineReport) FactIndex() map[string]resumeFact {
	result := make(map[string]resumeFact, len(r.Facts))
	for _, f := range r.Facts {
		result[f.ID] = f
	}
	return result
}
