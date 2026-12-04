package main

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// PDF text selection often keeps visual line breaks inside a single list item.
// A typographic list mark can touch its first word. ASCII hyphens and asterisks
// need a following space so literal text such as "--flag" is preserved.
func sourceBullet(s string) (string, bool) {
	r, n := utf8.DecodeRuneInString(s)
	switch r {
	case '•', '▪', '◦', '●':
	case '-', '*':
		next, _ := utf8.DecodeRuneInString(s[n:])
		if !unicode.IsSpace(next) {
			return "", false
		}
	default:
		return "", false
	}
	body := strings.TrimSpace(s[n:])
	return body, body != ""
}

func wrapConnector(word string) bool {
	switch strings.ToLower(word) {
	case "a", "an", "the", "and", "or", "so", "that", "which", "with", "without", "through", "from", "into", "across", "during", "including", "using", "for", "to", "of", "by", "at", "in", "on", "up", "no", "not":
		return true
	}
	return false
}

func bulletContinuation(prev, line string, hanging bool) bool {
	first, _ := utf8.DecodeRuneInString(line)
	prev = strings.TrimSpace(prev)
	last, _ := utf8.DecodeLastRuneInString(prev)
	if strings.ContainsRune(".!?。！？", last) || prev == "" {
		return false
	}
	words := strings.Fields(prev)
	firstWord, _, _ := strings.Cut(line, " ")
	// Hanging indentation is a structural cue. For flush-left PDF text,
	// require continuing syntax or a sentence fragment after a long line.
	return hanging || last == '\u00ad' || ((last == '-' || last == ',') && unicode.IsLower(first)) ||
		wrapConnector(words[len(words)-1]) || (unicode.IsLower(first) && (wrapConnector(firstWord) || utf8.RuneCountInString(prev) >= 55))
}

func joinBulletText(before, after string) string {
	before = strings.TrimRightFunc(before, unicode.IsSpace)
	switch {
	case strings.HasSuffix(before, "\u00ad"):
		return strings.TrimSuffix(before, "\u00ad") + after
	case strings.HasSuffix(before, "-"):
		r, _ := utf8.DecodeLastRuneInString(strings.TrimSuffix(before, "-"))
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return before + after
		}
	}
	return before + " " + after
}

// Boundaries take precedence over indentation. PDF selection commonly drops
// blank lines between entries. Profile entries excluded from publication also
// provide boundaries, so their text cannot be joined to a published claim.
func resumeFieldBoundary(lines []string, i int, p ProfilePage, previous string, hanging bool) bool {
	line := strings.TrimSpace(lines[i])
	if strings.Contains(line, " | ") || educationDate(line) || isResumeContactLine(line) {
		return true
	}
	for _, entries := range [][]ProfileEntry{p.Experience, p.Projects, p.Education} {
		for _, e := range entries {
			if strings.EqualFold(line, e.Title) || strings.EqualFold(line, e.Org) {
				return true
			}
		}
	}
	last, _ := utf8.DecodeLastRuneInString(line)
	if strings.ContainsRune(".!?。！？", last) {
		return false
	}
	// A title or employer can precede dates, metadata or the next bullet.
	if i+1 < len(lines) {
		next := strings.TrimSpace(lines[i+1])
		if educationDate(next) || strings.Contains(next, " | ") || (next != "" && isResumeContactLine(next)) {
			return true
		}
		if _, bullet := sourceBullet(next); bullet || next == "" {
			first, _ := utf8.DecodeRuneInString(line)
			// A bare caption before another item is ambiguous. A lower-case
			// continuation after a long PDF line can still be a bullet without a period.
			return !unicode.IsLower(first) || (!hanging && utf8.RuneCountInString(previous) < 55 && !strings.HasSuffix(previous, "\u00ad"))
		}
		if i+2 < len(lines) && next != "" && educationDate(strings.TrimSpace(lines[i+2])) {
			return true
		}
	}
	return false
}

// In Profile accomplishment fields unmarked rows remain independent notes.
// In a whole résumé, only marked bullets within work, projects and education
// can take a continuation. All other physical lines retain their structure.
func resumeSourceLines(text string, p ProfilePage, pointsOnly bool) []string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	inPoints := pointsOnly
	bulletIndent := -1
	var physical string
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		prefix := raw[:len(raw)-len(strings.TrimLeftFunc(raw, unicode.IsSpace))]
		indent := len(prefix)
		if body, marked := sourceBullet(line); marked {
			out = append(out, prefix+"- "+body)
			bulletIndent = indent
			physical = body
			continue
		}
		heading := strings.ToUpper(strings.TrimSuffix(line, ":"))
		unknownHeading := isHeading(line) && !wellKnownAcronyms[line]
		// An uppercase employer or school before a date is still inside its section.
		if unknownHeading && inPoints && i+1 < len(lines) && educationDate(strings.TrimSpace(lines[i+1])) {
			unknownHeading = false
		}
		if !pointsOnly && (standardHeadings[heading] || unknownHeading) {
			section := pipelineSection(heading)
			inPoints = section == "EXPERIENCE" || section == "PROJECTS" || section == "EDUCATION"
		} else if inPoints && bulletIndent >= 0 && line != "" && bulletContinuation(physical, line, indent > bulletIndent) && (pointsOnly || !resumeFieldBoundary(lines, i, p, physical, indent > bulletIndent)) {
			out[len(out)-1] = joinBulletText(out[len(out)-1], line)
			physical = line
			continue
		}
		bulletIndent = -1
		out = append(out, raw)
	}
	return out
}

func achievementLines(text string) []string {
	var points []string
	for _, line := range resumeSourceLines(text, ProfilePage{}, true) {
		t := strings.TrimSpace(line)
		if body, ok := sourceBullet(t); ok {
			t = body
		}
		if t != "" {
			points = append(points, t)
		}
	}
	return points
}
