package main

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

// Only assign a numerical wording check to an explicit closed list of names.
// Complex alternatives and experience qualifiers still go to the hiring reader.
var countToken = `(?:[1-9][0-9]?|` + strings.Join(smallNumberWords[1:], "|") + `|all|both)`
var skillCountStart = regexp.MustCompile(`(?i)\b(` + countToken + `)(?: or more)? of\b\s*`)
var skillListDescription = regexp.MustCompile(`(?i)^(?:(?:the|these)\s+)?(?:following\b\s*)?(?:(?:programming |technical )?(?:languages|technologies|tools|platforms|skills|frameworks|databases|systems|options)\s*)?$`)
var nonMinimum = regexp.MustCompile(`(?i)\b(?:at most|up to|fewer than|less than|(?:no|not) (?:more|greater) than|not over|not|exactly|only)\s*$|(?:<=?|≤)\s*$`)
var inclusiveLowerBound = regexp.MustCompile(`(?i)\b(?:no|not) (?:fewer|less) than\s*$`)
var exclusiveLowerBound = regexp.MustCompile(`(?i)\b(?:more than|greater than|over)\s*$|>\s*$`)
var countRange = regexp.MustCompile(`(?i)\b` + countToken + `\s*(?:[-–—]|or|to)\s*$`)
var namedOptionSeparator = regexp.MustCompile(`(?i)\s*,\s*(?:(?:and|or)\s+)?|\s*\n\s*|\s+(?:and|or)\s+`)
var countListHeading = regexp.MustCompile(`(?i)\b` + countToken + `(?: or more)? of\b[^.!?:\n]{0,90}:\s*$`)

type skillMinimum struct {
	minimum int
	options []string
}

type skillCountEvidence struct {
	Minimum int      `json:"minimum"`
	Matched []string `json:"matched_options"`
}

func namedSkillMinimum(text string) *skillMinimum {
	m := skillCountStart.FindStringSubmatchIndex(text)
	if m == nil {
		return nil
	}
	prefix := text[:m[0]]
	if countRange.MatchString(prefix) || (nonMinimum.MatchString(prefix) && !inclusiveLowerBound.MatchString(prefix)) {
		return nil
	}
	count := strings.ToLower(text[m[2]:m[3]])
	tail := strings.TrimSpace(text[m[1]:])
	if label, body, colon := strings.Cut(tail, ":"); colon {
		if !skillListDescription.MatchString(strings.TrimSpace(label)) {
			return nil
		}
		tail = strings.TrimSpace(body)
	}
	group := &skillMinimum{}
	seen := map[string]bool{}
	for _, option := range namedOptionSeparator.Split(strings.TrimSuffix(tail, "."), -1) {
		option = strings.TrimSpace(option)
		// Parenthetical aliases refer to the same option (e.g. Go (Golang)).
		if name, alias, ok := strings.Cut(option, " ("); ok && strings.HasSuffix(alias, ")") && skillKey(name) == skillKey(strings.TrimSuffix(alias, ")")) {
			option = name
		}
		option = strings.TrimSuffix(option, ".")
		// Slash-separated languages can represent alternatives; reserve automatic
		// counts for unambiguous names and familiar indivisible skill phrases.
		if left, right, slash := strings.Cut(option, "/"); slash {
			switch {
			case skillKey(left) == skillKey(right):
				option = left
			case strings.EqualFold(option, "CI/CD"), strings.EqualFold(option, "TCP/IP"), strings.EqualFold(option, "C/C++"):
			default:
				return nil
			}
		}
		switch strings.ToLower(option) {
		case "equivalent", "similar", "comparable", "other", "others", "etc":
			return nil
		}
		if !shortOptionName.MatchString(norm.NFC.String(option)) {
			return nil
		}
		key := skillKey(option)
		if !seen[key] {
			group.options = append(group.options, option)
			seen[key] = true
		}
	}
	// Overlapping alternatives need interpretation to avoid crediting the same language twice.
	if len(group.options) == 0 || (seen["c/c++"] && (seen["c"] || seen["c++"])) {
		return nil
	}
	switch count {
	case "all":
		group.minimum = len(group.options)
	case "both":
		group.minimum = 2
	default:
		group.minimum = slices.Index(smallNumberWords, count)
		if group.minimum < 0 {
			group.minimum, _ = strconv.Atoi(count)
		}
		if exclusiveLowerBound.MatchString(prefix) {
			group.minimum++
		}
	}
	return group
}

func (g skillMinimum) compare(lines []evidenceLine, phrase string, credentials []string, day time.Time) requirementEvidence {
	count := &skillCountEvidence{Minimum: g.minimum, Matched: []string{}}
	r := requirementEvidence{Requirement: phrase, Status: "missing", Count: count}
	exactMatches := 0
	for _, option := range g.options {
		ev, alias := credentialOption(lines, option, credentials, day)
		if ev.Line == "" && strings.EqualFold(option, "C/C++") {
			for _, language := range []string{"C++", "C"} {
				if ev, alias = findEvidence(lines, language); ev.Line != "" {
					break
				}
			}
		}
		if ev.Line == "" {
			r.Unmatched = append(r.Unmatched, option)
			continue
		}
		if !alias {
			exactMatches++
		}
		count.Matched = append(count.Matched, option)
		r.Lines = append(r.Lines, ev)
	}
	switch {
	case len(count.Matched) >= count.Minimum:
		r.Status = "exact"
		if exactMatches < count.Minimum {
			r.Status = "alias"
		}
		r.Unmatched = nil
	case len(count.Matched) > 0:
		r.Status = "partial"
	}
	return r
}
