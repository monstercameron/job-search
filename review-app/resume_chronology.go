package main

import (
	"cmp"
	"slices"
	"strings"
)

type employmentRecency struct {
	year, month int
}

// Use only the date printed on the role. A standalone year locates the
// role within that year but supplies no month. Current roles sort first.
func printedRecency(dates string) employmentRecency {
	parts := resumeDateLine.FindStringSubmatch(strings.TrimSpace(dates))
	if parts == nil {
		return employmentRecency{}
	}
	end := parts[2]
	if end == "" {
		end = parts[1]
	}
	key := employmentDatePart(end)
	if key == "present" {
		return employmentRecency{year: 10000}
	}
	t, precise, ok := parseMonth(key)
	if !ok {
		// A season names its year but does not identify an end month.
		season, year, _ := strings.Cut(strings.ToLower(end), " ")
		switch season {
		case "spring", "summer", "autumn", "fall", "winter":
			if y, _, valid := parseMonth(strings.TrimSpace(year)); valid {
				return employmentRecency{year: y.Year()}
			}
		}
		return employmentRecency{}
	}
	rank := employmentRecency{year: t.Year()}
	if precise {
		rank.month = int(t.Month())
	}
	return rank
}

func employmentDates(heading string) string {
	if i := strings.LastIndex(heading, " | "); i >= 0 {
		return heading[i+3:]
	}
	return ""
}

// Select first so a role omitted from a draft cannot affect the relative
// placement of that draft's month-specific and year-only entries.
func recentEmployment(groups []resumeGroup, selected map[string][]authoredLine) []resumeGroup {
	type datedGroup struct {
		resumeGroup
		employmentRecency
	}
	var roles []datedGroup
	byYear := make(map[int][]datedGroup)
	for _, group := range groups {
		if group.Section != "EXPERIENCE" || len(selected[group.ID]) == 0 {
			continue
		}
		role := datedGroup{group, printedRecency(employmentDates(group.Heading))}
		roles = append(roles, role)
		if role.month > 0 {
			byYear[role.year] = append(byYear[role.year], role)
		}
	}
	slices.SortStableFunc(roles, func(a, b datedGroup) int { return cmp.Compare(b.year, a.year) })
	for _, months := range byYear {
		slices.SortStableFunc(months, func(a, b datedGroup) int { return cmp.Compare(b.month, a.month) })
	}
	// Within each year, keep year-only positions in their saved slots.
	// Compare months only among the remaining positions.
	ordered := make([]resumeGroup, 0, len(roles))
	for _, role := range roles {
		group := role.resumeGroup
		if role.month > 0 {
			group = byYear[role.year][0].resumeGroup
			byYear[role.year] = byYear[role.year][1:]
		}
		ordered = append(ordered, group)
	}
	return ordered
}

// Suggest the alternative only for a demonstrable reversal in the printed
// work history. Undated entries and ambiguous same-year pairs prove nothing.
func newerRoleAppearsLater(items []pdfEvidenceItem) bool {
	var previous employmentRecency
	for _, item := range items {
		dates := item.Text
		switch item.employmentField {
		case "role":
			dates = employmentDates(item.Text)
		case "roleDates":
		default:
			continue
		}
		rank := printedRecency(dates)
		if rank.year == 0 {
			continue
		}
		if previous.year > 0 && (rank.year > previous.year ||
			rank.year == previous.year && previous.month > 0 && rank.month > previous.month) {
			return true
		}
		if rank.year != previous.year || rank.month > 0 {
			previous = rank
		}
	}
	return false
}
