package main

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Apply the literal check to a single named credential. Duties, future hiring
// conditions and alternative routes still need the complete posting review.
type resumeCredential struct {
	Name    string
	Current bool
}

var credentialDashes = strings.NewReplacer(" – ", " - ", " — ", " - ", "‑", "-", "‐", "-")

func credentialWording(text string) string { return credentialDashes.Replace(normalizeWording(text)) }

var credentialLead = regexp.MustCompile(`(?i)^(?:(?:candidates?|applicants?|you)\s+)?(?:(?:must|required to|should)\s+)?(?:(?:hold|holds|have|possess|maintain)\s+)?(?:(?:a|an|the)\s+)?`)
var credentialPriority = regexp.MustCompile(`(?i)\s+(?:(?:is|strongly|is strongly)\s+)?(?:required|preferred)$`)
var currencyWord = regexp.MustCompile(`(?i)^(?:current|active|valid)\s+`)
var compoundCredential = regexp.MustCompile(`(?i)\b(?:or|and/or|and|within|after|obtain|pursue|eligible|eligibility|ability|willing|experience|knowledge|support|training|prepare|such as|equivalent|e\.g\.)\b|[;\n]`)

func namedResumeCredential(phrase string, recorded []string) (resumeCredential, bool) {
	title := strings.Trim(strings.TrimSpace(phrase), ".")
	title = credentialPriority.ReplaceAllString(title, "")
	title = credentialLead.ReplaceAllString(title, "")
	current := currencyWord.MatchString(title)
	title = currencyWord.ReplaceAllString(title, "")
	for _, name := range recorded {
		if credentialWording(title) == credentialWording(name) || credentialWording(title) == credentialWording(name+" certification") {
			return resumeCredential{name, current}, true
		}
	}
	if skillCountStart.MatchString(phrase) || compoundCredential.MatchString(phrase) || strings.ContainsAny(title, "/:") || len(strings.Fields(title)) > 12 {
		return resumeCredential{}, false
	}
	key := normalizeWording(title)
	if containsTerm(key, "certified") {
		before, _, _ := strings.Cut(key, "certified")
		if len(strings.Fields(before)) > 2 {
			return resumeCredential{}, false
		}
		if strings.HasSuffix(key, " certification") {
			title = strings.TrimSpace(title[:len(title)-len(" certification")])
		}
	} else { // A general request such as “industry certification” can accept many distinct credentials.
		return resumeCredential{}, false
	}
	return resumeCredential{title, current}, len(strings.Fields(title)) >= 2
}

func (c postingCriterion) credential() (resumeCredential, bool) {
	switch c.Category {
	case "Published preference", "Published qualification", "Required skill", "Preferred skill":
		if c.CredentialName != "" {
			return namedResumeCredential(c.Text, []string{c.CredentialName})
		}
		return namedResumeCredential(c.Text, nil)
	}
	return resumeCredential{}, false
}

func identifyRecordedCredentials(criteria []postingCriterion, names []string) {
	for i := range criteria {
		if group := namedSkillMinimum(criteria[i].Text); group != nil {
			for _, option := range group.options {
				if cert, ok := namedResumeCredential(option, names); ok {
					criteria[i].CredentialOptions = append(criteria[i].CredentialOptions, cert.Name)
				}
			}
		}
		if c, ok := namedResumeCredential(criteria[i].Text, names); ok {
			criteria[i].CredentialName = c.Name
		}
	}
}

type credentialLevel int

const (
	credentialAbsent credentialLevel = iota
	credentialMention
	credentialHeld
	credentialCurrent
)

var limitedCredentialHeading = regexp.MustCompile(`(?i)^(?:(?:professional |certification |exam )?(?:training|development|preparation)|(?:expired|pending|planned) (?:credentials|certifications)|(?:certifications|credentials) (?:in progress|in preparation))[: ]*$`)

// A printed long name followed by its matching initials explicitly connects
// the two spellings. This does not require a credential alias dictionary.
var credentialInitials = regexp.MustCompile(`\(([a-z][a-z0-9]{1,8})\)`)

func credentialSpellings(text, name string) (string, string) {
	expand := func(phrase string, target string) string {
		for _, indices := range credentialInitials.FindAllStringSubmatchIndex(phrase, -1) {
			short := phrase[indices[2]:indices[3]]
			before := strings.TrimRight(phrase[:indices[0]], " ")
			words := strings.Fields(before)
			if len(words) < len(short) {
				continue
			}
			long := strings.Join(words[len(words)-len(short):], " ")
			var initials strings.Builder
			for _, word := range strings.Fields(long) {
				initials.WriteByte(word[0])
			}
			if initials.String() != short || (target != short && target != long) {
				continue
			}
			return strings.TrimSuffix(before, long) + target + phrase[indices[1]:]
		}
		return phrase
	}
	if m := credentialInitials.FindStringSubmatch(name); m != nil {
		if short := expand(name, m[1]); short == m[1] {
			long := strings.TrimSpace(strings.TrimSuffix(name, m[0]))
			if containsTerm(text, long) {
				name = long
			} else {
				name = short
			}
		}
	}
	return expand(text, name), name
}

var credentialOwner = regexp.MustCompile(`^(?:(?:professional\s+)?(?:certifications?|credentials?|licenses?|licences?|skills)\s*:\s*)?(?:(?:i\s+)?(?:currently\s+)?(?:earned|hold|holds|obtained|received|renewed|maintain|maintains|am|is)\s+)?(?:as\s+)?(?:(?:a|an|the)\s+)?((?:current|active|valid)\s+)?$`)

// Lists under a credential label commonly contain several short titles. A
// label or free-standing qualifier on a neighboring item can apply to the
// whole list. Only isolate items when every item is itself a clear title.
var credentialListLabel = regexp.MustCompile(`^(?:professional )?(?:certifications?|credentials?|licen[cs]es?)$`)
var ambiguousCredentialItem = regexp.MustCompile(`\b(?:training|pending|planned|expired|exam|renewal|preparation|inactive|lapsed|revoked|studying|current|active|valid|progress)\b`)

func credentialList(text, target string) []string {
	label, items := skillLabel(text)
	if !credentialListLabel.MatchString(label) || !strings.Contains(items, ",") {
		return nil
	}
	parts := splitOutsideParentheses(items, ",")
	if len(parts) < 2 {
		return nil
	}
	for _, part := range parts {
		if ambiguousCredentialItem.MatchString(part) {
			return nil
		}
		if _, ok := namedResumeCredential(part, nil); !ok && part != target {
			return nil
		}
	}
	return parts
}

var credentialSuffix = regexp.MustCompile(`^(?:(?:certification|credential|certificate|license|licence|holder)\b\s*)?(?:is\s+)?(current|active|valid|in good standing)?$`)

// Interpret only a stated validity date. Issuance dates and exam dates alone
// establish neither the issuer's renewal period nor today's status.
var credentialContinuation = regexp.MustCompile(`[.;]\s*(?:(?:it|credential|certification) (?:is |has )?)?(expired|expires|revoked|lapsed|pending|in progress|not current|no longer|valid through|valid until)\b`)
var validityDate = regexp.MustCompile(`^(?:(?:certification|credential)\s+)?(?:valid (?:through|until)|expires(?: on)?|expiration(?: date)?|expiry(?: date)?)\s*:?\s*(.+)$`)

func credentialExpiry(s string) (time.Time, bool) {
	date := strings.TrimSpace(strings.ReplaceAll(s, ",", ""))
	for _, layout := range []string{"2006-01-02", "January 2 2006", "Jan 2 2006", "2 January 2006", "2 Jan 2006", "2006-01", "January 2006", "Jan 2006", "2006"} {
		t, err := time.Parse(layout, date)
		if err != nil {
			continue
		}
		// With month or year precision, only dates through the first day
		// of that period are certain to precede or equal the expiry.
		return t, true
	}
	return time.Time{}, false
}

func (c resumeCredential) level(text string, asOf time.Time) credentialLevel {
	level, _ := c.printedStatus(text, asOf)
	return level
}

func (c resumeCredential) printedStatus(text string, asOf time.Time) (credentialLevel, string) {
	name := credentialWording(c.Name)
	best := credentialAbsent
	var expiry string
	text, name = credentialSpellings(credentialWording(text), name)
	text = credentialContinuation.ReplaceAllString(text, " $1")
	clauses := evidenceClauseBreak.Split(text, -1)
	if items := credentialList(text, name); len(items) > 0 {
		clauses = items
	}
	for _, clause := range clauses {
		if !containsTerm(clause, name) {
			continue
		}
		best = max(best, credentialMention)
		before, after, _ := strings.Cut(clause, name)
		before = strings.TrimLeft(before, "-•* ")
		prefix := credentialOwner.FindStringSubmatch(before)
		if prefix == nil {
			continue
		}
		tail := strings.Trim(strings.TrimSpace(after), " ()[]|:,.–—-")
		if match := validityDate.FindStringSubmatch(tail); match != nil {
			date, ok := credentialExpiry(match[1])
			if ok && !date.Before(asOf) {
				best, expiry = credentialCurrent, match[1]
			}
			continue
		}
		suffix := credentialSuffix.FindStringSubmatch(tail)
		if suffix == nil {
			continue
		}
		if prefix[1] != "" || suffix[1] != "" || containsTerm(before, "currently") {
			best = credentialCurrent
		} else {
			best = max(best, credentialHeld)
		}
	}
	return best, expiry
}

func credentialOption(lines []evidenceLine, term string, credentials []string, day time.Time) (termEvidence, bool) {
	if c, ok := namedResumeCredential(term, credentials); ok {
		if result := c.assess(lines, term, day); result.Found() {
			return result.Lines[0], false
		}
		return termEvidence{}, false
	}
	return findEvidence(lines, term)
}

func (c resumeCredential) assess(lines []evidenceLine, phrase string, asOf time.Time) requirementEvidence {
	r := requirementEvidence{Requirement: phrase, Status: "missing"}
	level := credentialAbsent
	for _, line := range lines {
		if found := c.level(line.normalized, asOf); found > level {
			level = found
			r.Lines = []termEvidence{{c.Name, line.text}}
		}
	}
	switch {
	case level == credentialCurrent || level == credentialHeld && !c.Current:
		r.Status = "exact"
	case level != credentialAbsent:
		r.Status = "review"
		r.Note = "The cited wording does not establish that the candidate holds this credential."
		if c.Current {
			r.Note = "The cited wording does not establish that the candidate currently holds this credential."
		}
	}
	return r
}

// Keep the original precision. A year alone cannot establish a particular day.
func sameCredentialExpiry(a, b string) bool {
	first, ok := credentialExpiry(a)
	second, valid := credentialExpiry(b)
	if !ok || !valid || first != second {
		return false
	}
	return expiryPrecision(a) == expiryPrecision(b)
}

func expiryPrecision(value string) int {
	parts := strings.FieldsFunc(value, func(r rune) bool { return r == '-' || r == ' ' || r == ',' })
	return len(parts)
}

func credentialReviewDay() time.Time {
	t := time.Now()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// Only a positive statement of possession needs this gate. Lines describing
// coursework, coaching or an expired credential can retain their exact scope.
func credentialSourceIssue(text, support string, criteria []postingCriterion, day time.Time) string {
	for _, criterion := range criteria {
		c, ok := criterion.credential()
		if !ok {
			continue
		}
		claim, expiry := c.printedStatus(text, day)
		if claim < credentialHeld {
			continue
		}
		c.Current = claim == credentialCurrent
		lines := evidenceLines(support)
		if expiry != "" {
			sourced := false
			for _, line := range lines {
				_, original := c.printedStatus(line.normalized, day)
				if sameCredentialExpiry(original, expiry) {
					sourced = true
					break
				}
			}
			if !sourced {
				return fmt.Sprintf("Keep the sourced validity date for %s or omit the date.", c.Name)
			}
		}
		if !c.assess(lines, c.Name, day).Found() {
			return fmt.Sprintf("The cited facts do not establish the claimed certification status for %s. Retain the recorded status or omit the claim.", c.Name)
		}
	}
	return ""
}
