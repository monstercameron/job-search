package main

import (
	"cmp"
	"slices"

	"golang.org/x/text/unicode/norm"
)

// Each ID refers to a printed item the hiring reviewer can already read.
// Slots are local positions in the sourced draft and never leave the tracker.
type workBulletGroup struct {
	Group   string   `json:"group"`
	Heading string   `json:"heading"`
	Items   []string `json:"items"`
	slots   []int
}

type bulletOrderProposal struct {
	Group string   `json:"group"`
	Items []string `json:"items"`
}

type bulletOrderChange struct {
	Heading string   `json:"heading"`
	Before  []string `json:"before"`
	After   []string `json:"after"`
}

func reviewableBulletGroups(roles []resumeGroup, draft authoredDraft, printed []pdfEvidenceItem) []workBulletGroup {
	byText := map[string]string{}
	position := map[string]int{}
	for i, item := range printed {
		position[item.ID] = i
		key := normalizeWording(norm.NFC.String(item.Text))
		if _, exists := byText[key]; exists {
			byText[key] = "" // identical printed text has no unique location
		} else {
			byText[key] = item.ID
		}
	}
	var groups []workBulletGroup
	for _, role := range roles {
		if role.Section != "EXPERIENCE" && role.Section != "PROJECTS" {
			continue
		}
		group := workBulletGroup{Group: role.ID, Heading: role.Heading}
		for i, line := range draft.Lines {
			if line.Group != role.ID {
				continue
			}
			group.Items = append(group.Items, byText[normalizeWording(norm.NFC.String(line.Text))])
			group.slots = append(group.slots, i)
		}
		if len(group.Items) > 1 && !slices.Contains(group.Items, "") {
			groups = append(groups, group)
		}
	}
	slices.SortStableFunc(groups, func(a, b workBulletGroup) int {
		return cmp.Compare(position[a.Items[0]], position[b.Items[0]])
	})
	return groups
}

func (v blindVerdict) onlyReordersBullets() bool {
	if v.Decision != "revise" || v.RemoveOptionalSummary || len(v.OrderOnly) == 0 {
		return false
	}
	for _, f := range v.Findings {
		if f.Severity != "note" {
			return false
		}
	}
	return true
}

// Apply complete within-role permutations as one edit. If any proposal
// cannot be resolved against this PDF, use the normal writer revision.
func reorderReviewedBullets(draft authoredDraft, groups []workBulletGroup, proposals []bulletOrderProposal) (authoredDraft, []bulletOrderChange) {
	if len(proposals) == 0 {
		return draft, nil
	}
	revised := authoredDraft{Lines: slices.Clone(draft.Lines)}
	byGroup := map[string]workBulletGroup{}
	for _, g := range groups {
		byGroup[g.Group] = g
	}
	var changes []bulletOrderChange
	for _, p := range proposals {
		group, ok := byGroup[p.Group]
		if !ok || len(p.Items) != len(group.Items) {
			return draft, nil
		}
		delete(byGroup, p.Group)
		available := map[string]int{}
		for i, id := range group.Items {
			available[id] = group.slots[i]
		}
		change := bulletOrderChange{Heading: group.Heading}
		for i, id := range p.Items {
			from, ok := available[id]
			if !ok {
				return draft, nil
			}
			delete(available, id)
			to := group.slots[i]
			revised.Lines[to] = draft.Lines[from]
			change.Before = append(change.Before, draft.Lines[to].Text)
			change.After = append(change.After, draft.Lines[from].Text)
		}
		if !slices.Equal(group.Items, p.Items) {
			changes = append(changes, change)
		}
	}
	return revised, changes
}
