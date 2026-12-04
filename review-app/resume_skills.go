package main

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A list of uppercase technologies can look like a new section heading.
// Retain actual section headings, including headings not used by the tracker.
func skillListLine(text string, profile []ProfileEntry) bool {
	if !isHeading(text) || wellKnownAcronyms[text] {
		return true
	}
	parts := strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == '/' })
	acronyms := len(parts) > 1
	for _, part := range parts {
		term := strings.TrimSpace(part)
		if len(term) > 5 || strings.IndexFunc(term, func(r rune) bool { return r < 'A' || r > 'Z' }) >= 0 {
			acronyms = false
		}
		if len(parts) > 1 && wellKnownAcronyms[term] {
			return true
		}
		for _, entry := range profile {
			for _, item := range splitItems(entry.Bullets) {
				if strings.EqualFold(term, item) {
					return true
				}
			}
		}
	}
	return acronyms
}

func skillLabel(text string) (label, items string) {
	// Skip colons that belong to a URL, a C++ qualified name, or a tool.
	for i, r := range text {
		if r == ':' && i > 0 && (i+1 == len(text) || strings.HasPrefix(text[i+1:], " ") || strings.HasPrefix(text[i+1:], "\t")) {
			return strings.TrimSpace(text[:i]), strings.TrimSpace(text[i+1:])
		}
	}
	return "", text
}

// A semicolon or pipe can introduce a second explicit category on one line.
func inlineSkillGroups(line string) []string {
	var groups []string
	for _, part := range splitOutsideParentheses(line, ";|") {
		label, _ := skillLabel(part)
		if len(groups) == 0 || label != "" {
			groups = append(groups, part)
		} else {
			groups[len(groups)-1] += ", " + part
		}
	}
	if len(groups) <= 1 {
		return []string{line}
	}
	return groups
}

// A standalone category label qualifies all its following rows up to the
// next category or section. Join these before exporting and sourcing them.
func joinSkillRows(lines []resumeLine) []resumeLine {
	var expanded []resumeLine
	for _, line := range lines {
		if line.Kind == "skillGroup" && strings.ContainsAny(line.Text, ";|") {
			for _, group := range inlineSkillGroups(line.Text) {
				expanded = append(expanded, resumeLine{"skillGroup", group})
			}
		} else {
			expanded = append(expanded, line)
		}
	}
	lines = expanded
	out := make([]resumeLine, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if line.Kind == "skillGroup" {
			label, items := skillLabel(line.Text)
			if label != "" && items == "" {
				var body []string
				for j := i + 1; j < len(lines) && lines[j].Kind == "skillGroup"; j++ {
					next, values := skillLabel(lines[j].Text)
					if next != "" {
						break
					}
					body = append(body, values)
					i = j
				}
				if len(body) > 0 {
					line.Text = label + ": " + strings.Join(body, ", ")
				}
			}
		}
		out = append(out, line)
	}
	return out
}

type skillPublication struct {
	includedByLabel map[string]map[string]bool
	excludedLabels  map[string]bool
	includedItems   map[string]bool
	excludedTerms   []string
	limited         map[string][]string
}

var skillScope = regexp.MustCompile(`(?i)\b(personal|coursework|classroom|learning|beginner|basic|basics|exposure|hobby|prototype|prototyping|experimental|expired|lapsed|revoked|in progress|exam prep(?:aration)?|preparing|pending)\b`)

func skillNames(name string) []string {
	for _, aliases := range resumeAliases {
		if slices.ContainsFunc(aliases, func(alias string) bool { return strings.EqualFold(name, alias) }) {
			var out []string
			for _, alias := range aliases {
				out = append(out, normalizeWording(alias))
			}
			return out
		}
	}
	return []string{name}
}

// Extract the qualifier separately so technology names such as Visual Basic
// and Basic Authentication keep their literal meaning.
func profileSkillNames(item string) (names []string, qualifier string) {
	text := normalizeWording(item)
	name, details, paren := strings.Cut(text, " (")
	if paren {
		details = strings.TrimSuffix(details, ")")
	} else {
		for _, sep := range []string{" — ", " – ", " - "} {
			if head, tail, ok := strings.Cut(text, sep); ok && skillScope.MatchString(tail) {
				name, details = head, tail
				break
			}
		}
	}
	names = skillNames(name)
	if parts := splitItems(details); len(parts) > 1 && !skillScope.MatchString(details) {
		for _, part := range parts {
			names = append(names, skillNames(part)...)
		}
	}
	return names, details
}

func newSkillPublication(entries []ProfileEntry) skillPublication {
	p := skillPublication{includedByLabel: map[string]map[string]bool{}, excludedLabels: map[string]bool{}, includedItems: map[string]bool{}, limited: map[string][]string{}}
	unrestricted := map[string]bool{}
	for _, e := range entries {
		label := normalizeWording(e.Title)
		if e.OnResume {
			if p.includedByLabel[label] == nil {
				p.includedByLabel[label] = map[string]bool{}
			}
		} else {
			p.excludedLabels[label] = true
		}
		for _, item := range splitOutsideParentheses(e.Bullets, ",\n·;|•") {
			names, qualifier := profileSkillNames(item)
			if !e.OnResume {
				p.excludedTerms = append(p.excludedTerms, names...)
				continue
			}
			p.includedItems[normalizeWording(item)] = true
			p.includedByLabel[label][normalizeWording(item)] = true
			scope := skillScope.FindString(label + " " + qualifier)
			for _, name := range names {
				if scope == "" {
					unrestricted[name] = true
					p.includedItems[name] = true
					p.includedByLabel[label][name] = true
				} else if !slices.Contains(p.limited[name], scope) {
					p.limited[name] = append(p.limited[name], scope)
				}
			}
		}
	}
	for term := range unrestricted {
		delete(p.limited, term)
	}
	return p
}

// Keep identifiers intact. Dropping C must not remove C++, C# or Objective-C.
// Version and scope qualifiers after an excluded tool still belong to that tool.
func skillHasName(item, name string) bool {
	boundary := func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(".+#_-", r)
	}
	if name == "" {
		return false
	}
	for from := 0; from < len(item); {
		i := strings.Index(item[from:], name)
		if i < 0 {
			return false
		}
		start := from + i
		end := start + len(name)
		before, _ := utf8.DecodeLastRuneInString(item[:start])
		after, _ := utf8.DecodeRuneInString(item[end:])
		if (start == 0 || boundary(before)) && (end == len(item) || boundary(after)) {
			return true
		}
		from = end
	}
	return false
}

// Keep the current profile's qualifier when an older skills list mentions
// the same tool. Independently approved employment facts remain available.
func (p skillPublication) losesScope(item, label string) bool {
	for name, scopes := range p.limited {
		if skillHasName(item, name) && !slices.ContainsFunc(scopes, func(scope string) bool { return skillHasName(label+" "+item, scope) }) {
			return true
		}
	}
	return false
}

func (p skillPublication) savedLine(text string, lastLabel *string) string {
	label, items := skillLabel(text)
	if label != "" {
		*lastLabel = normalizeWording(label)
	}
	allowedInGroup := p.includedByLabel[*lastLabel]
	if p.excludedLabels[*lastLabel] && allowedInGroup == nil {
		return ""
	}
	if items == "" {
		return ""
	}
	kept := []string{}
	removed := false
	for _, item := range splitOutsideParentheses(items, ",\n·;|•") {
		normalized := normalizeWording(item)
		hiddenInGroup := p.excludedLabels[*lastLabel] && !allowedInGroup[normalized]
		blocked := slices.ContainsFunc(p.excludedTerms, func(term string) bool { return skillHasName(normalized, term) })
		if hiddenInGroup || (!p.includedItems[normalized] && blocked) || p.losesScope(normalized, *lastLabel) {
			removed = true
			continue
		}
		kept = append(kept, item)
	}
	if !removed {
		return text
	}
	if len(kept) == 0 {
		return ""
	}
	items = strings.Join(kept, ", ")
	if label != "" {
		return label + ": " + items
	}
	return items
}
