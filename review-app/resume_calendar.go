package main

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A year-only endpoint spans all its possible months. Present ends at the
// recorded review month, even when a reader opens the report much later.
func endpointMonths(text string, asOf int) (first, last int, ok bool) {
	key := employmentDatePart(text)
	if key == "present" {
		return asOf, asOf, true
	}
	t, precise, valid := parseMonth(key)
	if !valid {
		return 0, 0, false
	}
	first = t.Year()*12 + int(t.Month()) - 1
	if !precise {
		return first, first + 11, true
	}
	return first, first, true
}

type employmentCalendar struct {
	DateLines      []pdfEvidenceItem `json:"printed_date_lines"`
	PossibleMonths int               `json:"maximum_distinct_calendar_months"`
	MinimumMonths  int               `json:"minimum_distinct_calendar_months"`
	Unresolved     []string          `json:"unresolved_date_lines,omitempty"`
}

func calendarForEvidence(items []pdfEvidenceItem, reviewDate string) employmentCalendar {
	var calendar employmentCalendar
	day, err := time.Parse(time.DateOnly, reviewDate)
	if err != nil {
		return calendar
	}
	asOf := day.Year()*12 + int(day.Month()) - 1
	possible, shortest := map[int]bool{}, map[int]bool{}
	type monthWindow struct{ first, last int }
	var flexible []monthWindow
	for _, item := range items {
		dates := item.Text
		switch item.employmentField {
		case "role":
			_, dates, _ = strings.Cut(item.Text, " | ")
		case "roleDates":
		default:
			continue
		}
		parts := resumeDateLine.FindStringSubmatch(dates)
		if parts == nil || parts[2] == "" {
			calendar.Unresolved = append(calendar.Unresolved, item.ID)
			continue
		}
		start, lateStart, okStart := endpointMonths(parts[1], asOf)
		earlyEnd, end, okEnd := endpointMonths(parts[2], asOf)
		if !okStart || !okEnd || start > end {
			calendar.Unresolved = append(calendar.Unresolved, item.ID)
			continue
		}
		calendar.DateLines = append(calendar.DateLines, pdfEvidenceItem{ID: item.ID, Text: dates})
		for month := start; month <= min(end, asOf); month++ {
			possible[month] = true
		}
		// Choose valid, ordered endpoints that span the fewest months.
		// A role that could start after the review contributes zero to the minimum.
		lateStart = min(lateStart, end)
		earlyEnd = max(earlyEnd, start)
		if lateStart > asOf {
			continue
		}
		if earlyEnd < lateStart {
			// A role printed as “2022 – 2022” could occupy any single month.
			flexible = append(flexible, monthWindow{earlyEnd, lateStart})
			continue
		}
		for month := lateStart; month <= min(earlyEnd, asOf); month++ {
			shortest[month] = true
		}
	}
	// Reuse an already covered month wherever possible. The earliest end
	// among uncovered windows can also satisfy every later window containing it.
	sort.Slice(flexible, func(i, j int) bool { return flexible[i].last < flexible[j].last })
	for _, window := range flexible {
		month := window.first
		for month <= window.last && !shortest[month] {
			month++
		}
		if month > window.last {
			shortest[window.last] = true
		}
	}
	calendar.PossibleMonths, calendar.MinimumMonths = len(possible), len(shortest)
	return calendar
}

// Only a standalone overall minimum can be decided from dates alone. Education
// alternatives and requirements for particular work stay with the hiring reader.
var overallYears = regexp.MustCompile(`(?i)^(?:(?:a |an )?(?:minimum(?: of)?|at least)\s+)?([1-9][0-9]?)\+?\s+years?\s+(?:of\s+)?(?:(?:overall|professional|work|relevant|industry|full[- ]time)\s+)*experience(?:\s+(?:required|preferred))?[.!]?$`)

func overallMinimum(c postingCriterion) int {
	if c.Category == "Experience" && c.Text == "Overall professional experience" {
		return c.Years
	}
	switch c.Category {
	case "Experience", "Published qualification", "Published preference":
		if m := overallYears.FindStringSubmatch(c.Text); m != nil {
			n, _ := strconv.Atoi(m[1])
			return n
		}
	}
	return 0
}

func checkEmploymentMonths(rows []criterionAssessment, items []pdfEvidenceItem, reviewDate string) {
	byID := make(map[string]pdfEvidenceItem, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}
	for i := range rows {
		row := &rows[i]
		years := overallMinimum(*row.Criterion)
		if row.Status != "shown" || years == 0 {
			continue
		}
		// If a cited sentence independently describes career duration, its
		// meaning belongs to the reviewer. Compare dates only for role fields.
		var cited []pdfEvidenceItem
		allFields := true
		for _, id := range row.EvidenceIDs {
			item := byID[id]
			if item.employmentField == "" {
				allFields = false
				break
			}
			cited = append(cited, item)
		}
		if !allFields {
			continue
		}
		months := calendarForEvidence(cited, reviewDate)
		if len(months.DateLines) == 0 || len(months.Unresolved) > 0 {
			continue
		}
		switch {
		case months.PossibleMonths < years*12:
			row.Status = "partial"
			row.Explanation = fmt.Sprintf("The cited date ranges cover at most %d distinct calendar months. The %d-year minimum requires %d months.", months.PossibleMonths, years, years*12)
		case months.MinimumMonths < years*12:
			row.Status = "partial"
			row.Explanation = fmt.Sprintf("The cited year-only dates could cover %d years, but the missing months make that duration uncertain.", years)
		}
	}
}
