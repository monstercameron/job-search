package main

import (
	"fmt"
	"strings"
	"time"
)

// Dates are compared at their printed precision. Month names, ISO months
// and different range separators can describe the same saved employment.
func employmentDateKey(dates string) string {
	parts := resumeDateLine.FindStringSubmatch(strings.TrimSpace(dates))
	if parts == nil {
		return normalizeWording(dates)
	}
	return employmentDatePart(parts[1]) + "/" + employmentDatePart(parts[2])
}

func employmentDatePart(text string) string {
	text = strings.ReplaceAll(strings.TrimSpace(text), ".", "")
	switch strings.ToLower(text) {
	case "now", "current", "present":
		return "present"
	case "":
		return ""
	}
	if strings.HasPrefix(strings.ToLower(text), "sept ") {
		text = "Sep " + text[5:]
	}
	for _, layout := range []string{"Jan 2006", "January 2006", "2006-01", "1/2006", "2006/1"} {
		if t, err := time.Parse(layout, text); err == nil {
			return t.Format("2006-01")
		}
	}
	return strings.ToLower(text)
}

// The reviewed export uses one date style across roles. The source heading
// retains its original wording, including team names and date precision.
func reviewedEmploymentHeading(heading string) string {
	separator := strings.LastIndex(heading, " | ")
	if separator < 0 {
		return heading
	}
	heading = heading[:separator+3] + portableResumeDate(heading[separator+3:])
	parts := resumeDateLine.FindStringSubmatch(heading[separator+3:])
	if parts == nil {
		return heading
	}
	var dates []string
	for _, endpoint := range parts[1:] {
		value := employmentDatePart(endpoint)
		switch value {
		case "":
		case "present":
			dates = append(dates, "Present")
		default:
			if _, _, ok := parseMonth(value); !ok {
				return heading
			}
			dates = append(dates, fmtMonth(value))
		}
	}
	return heading[:separator+3] + strings.Join(dates, " - ")
}

// Match the complete title and employer before using dates to distinguish
// repeated positions. Excluded entries participate in resolving ambiguity.
func savedEmploymentGroup(heading string, entries []ProfileEntry) (id string, boundary bool) {
	identity, dates, dated := strings.Cut(heading, " | ")
	name := normalizeWording(identity)
	bestIdentity, bestDate := 0, -1
	for i, e := range entries {
		title, org := normalizeWording(e.Title), normalizeWording(e.Org)
		// A different employer for a known title still ends the previous
		// role, even if that employer has no approved profile entry.
		if (org != "" && (name == org || strings.HasSuffix(name, ", "+org))) || (title != "" && strings.HasPrefix(name, title+", ")) {
			boundary = true
		}
		if title == "" {
			continue
		}
		strength := 0
		switch {
		case org != "" && name == title+", "+org:
			strength = 4
		case org != "" && strings.HasPrefix(name, title+", "+org+" (") && strings.HasSuffix(name, ")"):
			strength = 3
		case org != "" && dated && dateRange(e.Start, e.End) != "" && qualifiedTitleAtEmployer(name, title, org):
			strength = 3
		case name == title:
			strength = 2
		case org == "" && strings.HasPrefix(name, title+", ") && !strings.Contains(strings.TrimPrefix(name, title+", "), ", "):
			strength = 1
		default:
			continue
		}
		boundary = true
		if strength < bestIdentity {
			continue
		}
		if strength > bestIdentity {
			bestIdentity, bestDate, id = strength, -1, ""
		}
		precision := 0
		if dated {
			if !resumeDateLine.MatchString(dates) {
				continue
			}
			if d := dateRange(e.Start, e.End); d != "" {
				if employmentDateKey(d) != employmentDateKey(dates) {
					continue
				}
				precision++
			}
		}
		if precision == bestDate {
			id = ""
		}
		if precision > bestDate {
			bestDate, id = precision, ""
			if e.OnResume {
				id = fmt.Sprintf("experience%d", i+1)
			}
		}
	}
	return id, boundary
}

// A saved title can name its team in parentheses before the employer.
func qualifiedTitleAtEmployer(name, title, org string) bool {
	role, ok := strings.CutSuffix(name, ", "+org)
	if !ok {
		return false
	}
	qualifier, ok := strings.CutPrefix(role, title+" (")
	if !ok {
		return false
	}
	qualifier, ok = strings.CutSuffix(qualifier, ")")
	return ok && strings.TrimSpace(qualifier) != "" && !strings.ContainsAny(qualifier, "()")
}

// Some saved résumés use pipes between all three fields. Require a profile
// match so that a location or department is never mistaken for an employer.
func profilePipeRole(line resumeLine, profile []ProfileEntry) []resumeLine {
	if line.Kind != "role" {
		return nil
	}
	parts := strings.Split(line.Text, " | ")
	if len(parts) != 3 || !resumeDateLine.MatchString(parts[2]) {
		return nil
	}
	for _, e := range profile {
		if e.Org != "" && equalResumeText(e.Title, parts[0]) && equalResumeText(e.Org, parts[1]) {
			return []resumeLine{{"roleTitle", parts[0]}, {"roleEmployer", parts[1]}, {"roleDates", parts[2]}}
		}
	}
	return nil
}

func nextResumeContent(lines []resumeLine, i int) int {
	for i < len(lines) && lines[i].Kind == "blank" {
		i++
	}
	return i
}

func splitDatedRole(text string) (string, string, bool) {
	title, dates, ok := strings.Cut(text, " | ")
	if !ok || strings.TrimSpace(title) == "" || !resumeDateLine.MatchString(dates) {
		return "", "", false
	}
	return strings.TrimSpace(title), dates, true
}

type stackedRole struct {
	title, dates string
	bullets, end int
}

func stackedRoleAt(lines []resumeLine, i int, company string, profile []ProfileEntry) (stackedRole, bool) {
	if i >= len(lines) {
		return stackedRole{}, false
	}
	line := lines[i]
	var title, dates string
	next := i + 1
	switch {
	case line.Kind == "role":
		var ok bool
		title, dates, ok = splitDatedRole(line.Text)
		if !ok {
			return stackedRole{}, false
		}
	case possibleRoleField(line):
		next = nextResumeContent(lines, next)
		if next >= len(lines) || !resumeDateLine.MatchString(lines[next].Text) {
			return stackedRole{}, false
		}
		title, dates = line.Text, lines[next].Text
		next++
	default:
		return stackedRole{}, false
	}
	// A comma can introduce the next employer. It belongs to a stacked
	// title only when the profile supplies that complete title here.
	if strings.Contains(title, ", ") {
		known := false
		for _, e := range profile {
			if equalResumeText(e.Org, company) && equalResumeText(e.Title, title) {
				known = true
				break
			}
		}
		if !known {
			return stackedRole{}, false
		}
	}
	bullets := nextResumeContent(lines, next)
	if bullets >= len(lines) || lines[bullets].Kind != "bullet" {
		return stackedRole{}, false
	}
	end := bullets + 1
	for end < len(lines) && (lines[end].Kind == "bullet" || lines[end].Kind == "blank") {
		end++
	}
	return stackedRole{title, dates, bullets, end}, true
}

func employerStack(lines []resumeLine, i int, profile []ProfileEntry) ([]resumeLine, int) {
	line := lines[i]
	company := line.Text
	var overall string
	if line.Kind == "role" {
		var ok bool
		company, overall, ok = splitDatedRole(company)
		if !ok {
			return nil, i
		}
	} else if !possibleRoleField(line) {
		return nil, i
	}
	label, name, labelled := strings.Cut(company, ":")
	labelled = labelled && (strings.EqualFold(label, "Company") || strings.EqualFold(label, "Employer"))
	if labelled {
		company = strings.TrimSpace(name)
	}
	if company == "" || resumeDateLine.MatchString(company) {
		return nil, i
	}
	known := false
	for _, e := range profile {
		if equalResumeText(company, e.Org) {
			known = true
			break
		}
	}
	if !labelled && !known {
		for _, e := range profile {
			if equalResumeText(company, e.Title) {
				return nil, i
			}
		}
	}
	next := nextResumeContent(lines, i+1)
	var roles []stackedRole
	for {
		role, ok := stackedRoleAt(lines, next, company, profile)
		if !ok {
			break
		}
		roles = append(roles, role)
		next = role.end
	}
	if len(roles) == 0 || (!labelled && !known && len(roles) < 2) {
		return nil, i
	}
	if !labelled && !known && overall != "" {
		// A shared company tenure must span the role dates. A title without
		// bullets followed by unrelated positions is not an employer label.
		full := strings.SplitN(employmentDateKey(overall), "/", 2)
		if len(full) != 2 || full[1] == "" {
			return nil, i
		}
		startMatch, endMatch := false, false
		for _, role := range roles {
			a, b, _ := strings.Cut(employmentDateKey(role.dates), "/")
			startMatch = startMatch || a == full[0]
			endMatch = endMatch || b == full[1]
		}
		if !startMatch || !endMatch {
			return nil, i
		}
	}
	var out []resumeLine
	for _, role := range roles {
		out = append(out, resumeLine{"roleTitle", role.title}, resumeLine{"roleEmployer", company}, resumeLine{"roleDates", role.dates})
		out = append(out, lines[role.bullets:role.end]...)
	}
	return out, next
}

// Repeating the shared employer gives each dated position a complete record.
// An unlabelled employer with no profile match requires multiple dated roles.
func expandEmploymentStacks(lines []resumeLine, profile []ProfileEntry) []resumeLine {
	var out []resumeLine
	inExperience := false
	for i := 0; i < len(lines); {
		line := lines[i]
		if inExperience && !standardHeadings[line.Text] {
			if fields := profilePipeRole(line, profile); len(fields) > 0 {
				out = append(out, fields...)
				i++
				continue
			}
			if records, end := employerStack(lines, i, profile); len(records) != 0 {
				out = append(out, records...)
				i = end
				continue
			}
		}
		if line.Kind == "heading" {
			inExperience = pipelineSection(line.Text) == "EXPERIENCE"
		}
		out = append(out, line)
		i++
	}
	return out
}

// Some base résumés place dates between the title and the employer. Use
// explicit labels or the profile to resolve which side is the employer.
// Returning the last field even on ambiguity prevents a later bullet from
// being attached to the previous job during import.
func dateBetweenEmploymentFields(lines []resumeLine, i int, profile []ProfileEntry) (title, employer, dates string, end int) {
	if !possibleRoleField(lines[i]) {
		return "", "", "", i
	}
	middle := nextResumeContent(lines, i+1)
	if middle >= len(lines) || !resumeDateLine.MatchString(lines[middle].Text) {
		return "", "", "", i
	}
	last := nextResumeContent(lines, middle+1)
	if last >= len(lines) || !possibleRoleField(lines[last]) {
		return "", "", "", i
	}
	bullet := nextResumeContent(lines, last+1)
	if bullet >= len(lines) || lines[bullet].Kind != "bullet" {
		return "", "", "", i
	}
	a, b := lines[i].Text, lines[last].Text
	dates = lines[middle].Text
	for _, pair := range [][2]string{{a, b}, {b, a}} {
		titleLabel, t, hasTitle := strings.Cut(pair[0], ": ")
		orgLabel, org, hasOrg := strings.Cut(pair[1], ": ")
		if hasTitle && hasOrg && (strings.EqualFold(titleLabel, "Job title") || strings.EqualFold(titleLabel, "Title")) &&
			(strings.EqualFold(orgLabel, "Employer") || strings.EqualFold(orgLabel, "Company")) && strings.TrimSpace(t) != "" && strings.TrimSpace(org) != "" {
			return strings.TrimSpace(t), strings.TrimSpace(org), dates, last
		}
		for _, e := range profile {
			if e.Org == "" || !equalResumeText(pair[0], e.Title) {
				continue
			}
			if !equalResumeText(pair[1], e.Org) && (e.Place == "" || !equalResumeText(pair[1], e.Org+", "+e.Place)) {
				continue
			}
			if d := dateRange(e.Start, e.End); d != "" && employmentDateKey(d) != employmentDateKey(dates) {
				continue
			}
			if employer != "" && (!equalResumeText(title, pair[0]) || !equalResumeText(employer, e.Org)) {
				return "", "", "", last
			}
			title, employer = pair[0], e.Org
		}
	}
	return title, employer, dates, last
}
