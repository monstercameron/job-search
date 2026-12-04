package main

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Capture reply details as values, leaving labels, punctuation and URL paths intact.
var replyEmail = regexp.MustCompile("(?i)[\\pL\\pN.!#$%&'*+/=?^_`{}~-]+@[\\pL\\pN-]+(?:\\.[\\pL\\pN-]+)+")
var replyValue = regexp.MustCompile("(?i)(" + replyEmail.String() + ")|(?:" + phoneRe.String() + ")(?:[ \\t]*(?:ext(?:ension)?\\.?|x|#)[ \\t]*[0-9]+)?")

type replySpan struct {
	kind       string
	start, end int
}

func replySpans(line string) []replySpan {
	var fields []replySpan
	links := resumeWebLinks(line)
	for _, loc := range replyValue.FindAllStringSubmatchIndex(line, -1) {
		if slices.ContainsFunc(links, func(l resumeWebLink) bool { return loc[0] < l.end && loc[1] > l.start }) {
			continue
		}
		kind := "phone"
		if loc[2] >= 0 {
			kind = "email"
		}
		fields = append(fields, replySpan{kind, loc[0], loc[1]})
	}
	return fields
}

// Compare formatting separately from digits. Extension digits retain their own boundary.
var replyExtension = regexp.MustCompile(`(?i)[ \t]*(?:ext(?:ension)?\.?|x|#)[ \t]*([0-9]+)$`)
var phoneSeparators = strings.NewReplacer(" ", "", "\t", "", "(", "", ")", "", "-", "", ".", "")

func sameReplyValue(kind, a, b string) bool {
	if kind == "email" {
		return strings.EqualFold(a, b)
	}
	normalize := func(v string) string {
		return phoneSeparators.Replace(replyExtension.ReplaceAllString(v, "x${1}"))
	}
	return normalize(a) == normalize(b)
}

func profileReply(p ProfilePage, key string) string {
	value := norm.NFC.String(strings.TrimSpace(p.F[key]))
	if value == "" || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return ""
	}
	if key == "name" {
		if isResumeContactLine(value) {
			return ""
		}
		return value
	}
	spans := replySpans(value)
	if len(spans) == 1 && spans[0] == (replySpan{key, 0, len(value)}) {
		return value
	}
	return ""
}

// Remove redundant standalone reply fields created when two saved addresses are
// replaced by one current address. Leave other fields and mixed prose intact.
var replySeparator = regexp.MustCompile(`\s*\|\s*|\s+[·•]\s+`)
var replyLabel = regexp.MustCompile(`(?i)^(?:(?:alt(?:ernate)?|personal|work|home|office|mobile|cell|primary|secondary)[ -]*)?(?:e-?mail|phone|tel(?:ephone)?|mobile|cell)?\s*:?\s*$`)

func distinctReplyLines(lines []string, current map[string]string) []string {
	seen := map[string]bool{}
	out := []string{lines[0]}
	for _, line := range lines[1:] {
		fields := replySeparator.Split(line, -1)
		var kept []string
		for _, f := range fields {
			spans := replySpans(f)
			if len(spans) == 1 {
				m := spans[0]
				v := strings.TrimSpace(f[m.start:m.end])
				if current[m.kind] != "" && sameReplyValue(m.kind, v, current[m.kind]) && replyLabel.MatchString(strings.TrimSpace(f[:m.start])) && strings.TrimSpace(f[m.end:]) == "" {
					if seen[m.kind] {
						continue
					}
					seen[m.kind] = true
				}
			}
			kept = append(kept, f)
		}
		if len(kept) == len(fields) {
			out = append(out, line)
		} else if len(kept) > 0 {
			out = append(out, strings.Join(kept, " | "))
		}
	}
	return out
}

func (s *pipelineSource) prepareContacts(lines []resumeLine) {
	for _, line := range lines {
		switch line.Kind {
		case "name":
			if !isResumeContactLine(line.Text) {
				s.Header = append(s.Header, line.Text)
				continue
			}
			// A base that begins with an address has no name line.
			s.Header = append(s.Header, "")
			fallthrough
		case "contact":
			s.Header = append(s.Header, line.Text)
		}
	}
	if len(s.Header) == 0 {
		s.Header = []string{""}
	}
	s.savedHeader = slices.Clone(s.Header)
	current := map[string]string{}
	for _, key := range []string{"name", "email", "phone"} {
		current[key] = profileReply(s.Profile, key)
	}
	var oldValues []string
	if name := s.Header[0]; current["name"] != "" && name != current["name"] {
		s.Header[0] = current["name"]
		s.contactChanges = append(s.contactChanges, "name")
		if name != "" {
			oldValues = append(oldValues, name)
		}
	}
	seenEmail := false
	for i := 1; i < len(s.Header); i++ {
		line := s.Header[i]
		for _, link := range resumeWebLinks(line) {
			oldValues = append(oldValues, line[link.start:link.end])
		}
		var updated strings.Builder
		end := 0
		for _, span := range replySpans(line) {
			seenEmail = seenEmail || span.kind == "email"
			was, now := line[span.start:span.end], current[span.kind]
			oldValues = append(oldValues, was)
			if now == "" || sameReplyValue(span.kind, was, now) {
				continue
			}
			if !slices.Contains(s.contactChanges, span.kind) {
				s.contactChanges = append(s.contactChanges, span.kind)
			}
			updated.WriteString(line[end:span.start])
			updated.WriteString(now)
			end = span.end
		}
		if end != 0 {
			updated.WriteString(line[end:])
			s.Header[i] = updated.String()
		}
	}
	if !seenEmail && current["email"] != "" {
		s.Header = append(s.Header, current["email"])
		s.contactChanges = append(s.contactChanges, "email")
	}
	if len(s.contactChanges) != 0 {
		s.Header = distinctReplyLines(s.Header, current)
	}
	for _, v := range oldValues {
		s.privateContacts = append(s.privateContacts, regexp.MustCompile("(?i)"+regexp.QuoteMeta(v)))
	}
}

func (s *pipelineSource) selectSavedContacts() {
	if len(s.savedHeader) > 0 && s.savedHeader[0] != "" {
		s.Header = slices.Clone(s.savedHeader)
		s.usedSavedContacts = true
	}
}
