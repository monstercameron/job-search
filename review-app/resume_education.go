package main

import (
	"fmt"
	"regexp"
	"strings"
)

type resumeEducation struct {
	program, school, dates string
}

var unfinishedStudy = regexp.MustCompile(`(?i)\b(?:in[ -]progress|currently enrolled|degree (?:incomplete|not (?:completed|awarded))|no degree)\b`)
var courseworkTitle = regexp.MustCompile(`(?i)^(?:(?:undergraduate|graduate|postgraduate|university|college|relevant|completed|additional) )*coursework\b`)

func (e resumeEducation) fields() []resumeLine {
	if courseworkTitle.MatchString(e.program) {
		fields := []resumeLine{{"educationSchool", e.school}}
		if e.dates != "" {
			fields = append(fields, resumeLine{"educationDates", e.dates})
		}
		return append(fields, resumeLine{"educationCoursework", e.program})
	}
	fields := []resumeLine{{"educationSchool", e.school}, {"educationProgram", e.program}}
	if e.dates != "" {
		fields = append(fields, resumeLine{"educationDates", e.dates})
	}
	return fields
}

// Read the field kinds emitted by fields. An education description follows
// any date so a résumé importer can keep it with its own school.
func educationRecordAt(lines []resumeLine, i int) (resumeEducation, int) {
	last := i
	e := resumeEducation{school: lines[i].Text}
	for last+1 < len(lines) {
		next := lines[last+1]
		switch next.Kind {
		case "educationProgram", "educationCoursework":
			e.program = next.Text
		case "educationDates":
			e.dates = next.Text
		default:
			return e, last
		}
		last++
	}
	return e, last
}

var schoolWord = regexp.MustCompile(`(?i)(?:^|[^\pL])(university|college|institute|academy|school|polytechnic|conservatory|universidad|universität|université)(?:$|[^\pL])`)
var programWord = regexp.MustCompile(`\b(?i:bachelor|master|associate|doctor|doctorate|diploma|certificate|certification|coursework|course|training|apprenticeship)\b|\b(?:[BMA]\.?[AS]|MBA|BSc|MSc|GED|Ph\.?D)\b`)

var expectedEducationRange = regexp.MustCompile(`(?i)^(` + resumeDateEndpoint + `)\s*(?:[-–—]|to)\s*(?:expected|anticipated|projected)\s+(` + resumeDateEndpoint + `)$`)

func educationDateValue(s string) (value string, expected bool) {
	s = strings.TrimSpace(s)
	if parts := expectedEducationRange.FindStringSubmatch(s); parts != nil {
		return parts[1] + " – " + parts[2], true
	}
	label, rest, _ := strings.Cut(s, " ")
	switch strings.ToLower(label) {
	case "expected", "anticipated", "projected":
		return strings.TrimSpace(rest), true
	case "completed", "graduated":
		return strings.TrimSpace(rest), false
	}
	return strings.TrimSpace(s), false
}

func educationDate(s string) bool {
	value, _ := educationDateValue(s)
	return resumeDateLine.MatchString(value)
}

func (e resumeEducation) heading() string {
	head := e.program
	if e.school != "" {
		head += ", " + e.school
	}
	if e.dates != "" {
		head += " | " + e.dates
	}
	return head
}

func educationIdentity(heading string) (name, dates string) {
	name, dates, ok := strings.Cut(heading, " | ")
	if ok && !educationDate(dates) {
		return heading, ""
	}
	return name, dates
}

// A comma can belong to either field. Split only at a unique boundary
// supported by the profile or by a program and institution on opposite sides.
func combinedEducation(heading string, entries []ProfileEntry) (resumeEducation, bool) {
	parts := strings.Split(heading, " | ")
	dates := ""
	if n := len(parts); n > 1 && educationDate(parts[n-1]) {
		dates, parts = parts[n-1], parts[:n-1]
	}
	if len(parts) == 2 {
		e, ok := orderedEducation(parts[0], parts[1], entries, false)
		e.dates = dates
		return e, ok
	}
	if len(parts) != 1 {
		return resumeEducation{}, false
	}
	name := parts[0]
	var known resumeEducation
	for _, e := range entries {
		if e.Org != "" && (equalResumeText(name, e.Title+", "+e.Org) || equalResumeText(name, e.Org+", "+e.Title)) {
			next := resumeEducation{e.Title, e.Org, dates}
			if known.program != "" && (!equalResumeText(known.program, e.Title) || !equalResumeText(known.school, e.Org)) {
				return resumeEducation{}, false
			}
			known = next
		}
	}
	if known.program != "" {
		return known, true
	}
	parts = strings.Split(name, ", ")
	var found resumeEducation
	for i := 1; i < len(parts); i++ {
		left, right := strings.Join(parts[:i], ", "), strings.Join(parts[i:], ", ")
		switch {
		case programWord.MatchString(parts[0]) && schoolWord.MatchString(parts[i]):
			if found.program != "" {
				return resumeEducation{}, false
			}
			found = resumeEducation{left, right, dates}
		case schoolWord.MatchString(parts[0]) && programWord.MatchString(parts[i]):
			if found.program != "" {
				return resumeEducation{}, false
			}
			found = resumeEducation{right, left, dates}
		}
	}
	return found, found.program != ""
}

// Prefer an exact Profile pair, including unpublished credentials, before
// using words such as College and Bachelor to distinguish the fields.
func orderedEducation(first, second string, entries []ProfileEntry, indented bool) (resumeEducation, bool) {
	var forward, reverse bool
	for _, entry := range entries {
		forward = forward || (equalResumeText(first, entry.Org) && equalResumeText(second, entry.Title))
		reverse = reverse || (equalResumeText(second, entry.Org) && equalResumeText(first, entry.Title))
	}
	if !forward && !reverse {
		forward = schoolWord.MatchString(first) && programWord.MatchString(second)
		reverse = schoolWord.MatchString(second) && programWord.MatchString(first)
	}
	switch {
	case forward && reverse:
		return resumeEducation{}, false
	case reverse:
		return resumeEducation{school: second, program: first}, true
	case forward || indented:
		return resumeEducation{school: first, program: second}, true
	}
	return resumeEducation{}, false
}

// A tab or spaced pipe can separate a field from its graduation date. Leave
// other compound lines available to the general importer with their text intact.
func educationStackField(l resumeLine) (name, dates string) {
	if !possibleRoleField(l) && l.Kind != "role" {
		return "", ""
	}
	name = l.Text
	before, after, split := strings.Cut(name, " | ")
	if !split {
		before, after, split = strings.Cut(name, "\t")
	}
	if split {
		name, dates = strings.TrimSpace(before), strings.TrimSpace(after)
		if !educationDate(dates) {
			return "", ""
		}
	}
	if educationDate(name) {
		return "", ""
	}
	return name, dates
}

func stackedEducation(lines []resumeLine, indented []bool, i int, entries []ProfileEntry) (resumeEducation, int, bool) {
	first, dates := educationStackField(lines[i])
	next := i + 1
	if first == "" || next >= len(lines) {
		return resumeEducation{}, i, false
	}
	standaloneDate := func(j int) bool {
		return j < len(lines) && possibleRoleField(lines[j]) && educationDate(lines[j].Text)
	}
	if dates == "" && standaloneDate(next) {
		dates = lines[next].Text
		next++
	}
	if next >= len(lines) {
		return resumeEducation{}, i, false
	}
	second, otherDate := educationStackField(lines[next])
	isCoursework := lines[next].Kind == "bullet" && courseworkTitle.MatchString(lines[next].Text)
	if isCoursework {
		second = lines[next].Text
	}
	if second == "" || (dates != "" && otherDate != "") {
		return resumeEducation{}, i, false
	}
	e, ok := orderedEducation(first, second, entries, indented[next])
	if !ok || (isCoursework && e.program != second) {
		return resumeEducation{}, i, false
	}
	if dates == "" {
		dates = otherDate
	}
	if standaloneDate(next + 1) {
		if dates != "" {
			return resumeEducation{}, i, false
		}
		next++
		dates = lines[next].Text
	}
	e.dates = dates
	return e, next, true
}

// Format the education section before employment expansion changes line indexes.
// A two-space program indent is the plain export's field delimiter for unusual
// school names, coursework and training providers.
func expandResumeEducation(lines []resumeLine, indented []bool, entries []ProfileEntry) []resumeLine {
	var out []resumeLine
	inEducation := false
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if inEducation && !standardHeadings[l.Text] {
			if l.Kind == "role" || l.Kind == "text" {
				if e, ok := combinedEducation(l.Text, entries); ok {
					out = append(out, e.fields()...)
					continue
				}
			}
			if e, end, ok := stackedEducation(lines, indented, i, entries); ok {
				out = append(out, e.fields()...)
				i = end
				continue
			}
		}
		if l.Kind == "heading" {
			inEducation = pipelineSection(l.Text) == "EDUCATION"
		}
		out = append(out, l)
	}
	return out
}

// A standalone expected graduation can qualify the end of an attendance range
// without losing its recorded start. Preserve the precision of both endpoints.
func savedEducationDates(profile, saved string) (string, bool) {
	if saved == "" {
		return profile, true
	}
	if profile == "" {
		return saved, true
	}
	value, expected := educationDateValue(saved)
	if employmentDateKey(profile) == employmentDateKey(value) {
		return saved, true
	}
	if expected {
		profileParts := resumeDateLine.FindStringSubmatch(profile)
		savedParts := resumeDateLine.FindStringSubmatch(value)
		if profileParts != nil && savedParts != nil && profileParts[2] != "" && savedParts[2] == "" && employmentDatePart(profileParts[2]) == employmentDatePart(savedParts[1]) {
			return profileParts[1] + " – " + saved, true
		}
	}
	return "", false
}

// The saved base can contribute notes to a published education entry. Include
// excluded entries in identity and date comparisons to prevent a partial match
// from attaching their coursework or awards to a different credential.
func savedEducationGroup(program, school, dates string, entries []ProfileEntry) string {
	label, _, _ := strings.Cut(strings.ToLower(dates), " ")
	if label == "graduated" && (courseworkTitle.MatchString(program) || unfinishedStudy.MatchString(program)) {
		return ""
	}
	best, id := -1, ""
	for i, e := range entries {
		if !equalResumeText(program, e.Title) || !equalResumeText(school, e.Org) {
			continue
		}
		score := 0
		if d := dateRange(e.Start, e.End); dates != "" && d != "" {
			if _, ok := savedEducationDates(d, dates); !ok {
				continue
			}
			score++
		}
		if score == best {
			id = ""
		}
		if score > best {
			best, id = score, ""
			if e.OnResume {
				id = fmt.Sprintf("education%d", i+1)
			}
		}
	}
	return id
}
