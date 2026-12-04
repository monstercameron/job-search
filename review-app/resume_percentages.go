package main

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const tensWords = "twenty|thirty|forty|fifty|sixty|seventy|eighty|ninety"

var smallCardinal = `(?:(?:` + tensWords + `)(?:[ -](?:` + strings.Join(smallNumberWords[1:10], "|") + `))?|` + strings.Join(smallNumberWords[:20], "|") + `)`
var wordDigit = "(?:" + strings.Join(smallNumberWords[:10], "|") + ")"

// Keep larger or fractional expressions intact even when comparing them
// literally. The trailing "five" in "one hundred and five" cannot prove 5%.
const fractionWord = `(?:half|halves|quarter|quarters|third|thirds|fourth|fourths|fifth|fifths|tenth|tenths)`

var mixedFraction = `(?:` + smallCardinal + `[ -]+and[ -]+)?(?:a|` + smallCardinal + `)[ -]+` + fractionWord
var fractionalDigits = `point[ -]+` + wordDigit + `(?:[ -]+` + wordDigit + `)*`
var percentWord = `\b(?:half(?:[ -]+(?:a|of[ -]+one))?|` + mixedFraction + `|` + fractionalDigits + `|` + smallCardinal + `(?:[ -]+(?:hundred|thousand|million|billion)(?:[ -]+(?:and[ -]+)?` + smallCardinal + `)?)*(?:[ -]+` + fractionalDigits + `)?)\b`
var quantityToken = regexp.MustCompile(`(?i)((?:[0-9]+[ \t]+)?[0-9]+/[0-9]+|[0-9]+(?:[.,][0-9]+)*|\.[0-9]+|` + percentWord + `)(?:[ \t]*-?[ \t]*(basis[ -]+points?\b|bps?\b|percentage[ -]+points?\b|percent[ -]+points?\b|%[ -]+points?\b|pp\b|p\.p\.(?:[ \t]|$)?|per[ \t]+cent\b|percent\b|%))?`)
var percentPrefix = regexp.MustCompile(`(?i)(?:\b(?:no more than|no less than|a maximum of|a minimum of|as much as|as many as|as high as|as low as|maximum of|minimum of|up to|at most|at least|less than|fewer than|more than|greater than|under|below|over|above|estimated at|estimated|approximately|roughly|around|about|nearly|almost|negative|positive|from|to|by)\b|\bapprox\.|[<>]=?|[≤≥~≈])[ \t]*$`)
var percentSuffix = regexp.MustCompile(`(?i)^(?:[ \t]+(?:or (?:less|fewer|more)|at (?:most|least))\b|\+)`)
var percentChange = regexp.MustCompile(`(?i)^[ \t-]+(?:increase|decrease|reduction|gain|growth|improvement|drop|decline|faster|slower|higher|lower)\b`)
var tens = strings.Split(tensWords, "|")
var betweenPrefix = regexp.MustCompile(`(?i)\bbetween[ \t]+$`)

type percentage struct {
	low, high, unit string
	bound, basis    string
	approx          bool
	quote           string
}

func percentageValue(raw string) string {
	s := strings.ToLower(raw)
	if n := slices.Index(smallNumberWords, s); n >= 0 {
		return strconv.Itoa(n)
	}
	if s == "one hundred" {
		return "100"
	}
	words := strings.Fields(strings.ReplaceAll(s, "-", " "))
	if len(words) > 0 && len(words) <= 2 {
		if n := slices.Index(tens, words[0]); n >= 0 && (len(words) == 1 || slices.Contains(smallNumberWords[1:10], words[1])) {
			v := (n + 2) * 10
			if len(words) == 2 {
				v += slices.Index(smallNumberWords, words[1])
			}
			return strconv.Itoa(v)
		}
	}
	if s[0] >= 'a' && s[0] <= 'z' {
		return strings.Join(words, " ")
	}
	whole, fraction, decimal := strings.Cut(s, ".")
	whole = strings.TrimLeft(whole, "0")
	if whole == "" {
		whole = "0"
	}
	if decimal && strings.TrimRight(fraction, "0") != "" {
		return whole + "." + strings.TrimRight(fraction, "0")
	}
	return whole
}

func (p *percentage) qualify(word string) {
	switch strings.ToLower(strings.TrimSpace(word)) {
	case "negative":
		p.low = "-" + strings.TrimPrefix(p.low, "-")
	case "positive":
		// A leading plus and an unsigned value are equivalent here.
	case "from", "to", "by":
		p.basis = strings.ToLower(strings.TrimSpace(word))
	case "up to", "at most", "no more than", "a maximum of", "as much as", "as many as", "as high as", "maximum of", "<=", "≤", "or less", "or fewer":
		p.bound = "ceiling"
	case "at least", "no less than", "a minimum of", "minimum of", "as low as", ">=", "≥", "or more", "+":
		p.bound = "floor"
	case "under", "below", "less than", "fewer than", "<":
		p.bound = "below"
	case "over", "above", "more than", "greater than", ">":
		p.bound = "above"
	case "nearly", "almost":
		p.approx = true
		p.bound = "below"
	default:
		p.approx = true
	}
}

func percentageAt(text string, match []int, prefixStart int) percentage {
	p := percentage{low: percentageValue(text[match[2]:match[3]])}
	if match[4] >= 0 {
		unit := strings.ToLower(text[match[4]:match[5]])
		switch {
		case strings.HasPrefix(unit, "basis") || unit == "bp" || unit == "bps":
			p.unit = "basis points"
		case strings.Contains(unit, "point") || strings.HasPrefix(unit, "pp") || strings.HasPrefix(unit, "p.p."):
			p.unit = "percentage points"
		default:
			p.unit = "percent"
		}
	}
	start := match[0]
	if start > 0 && (text[start-1] == '-' || text[start-1] == '+') &&
		(start == 1 || strings.ContainsRune(" \t(:=", rune(text[start-2]))) {
		if text[start-1] == '-' {
			p.low = "-" + p.low
		}
		start--
	} else if strings.HasSuffix(text[:start], "−") {
		p.low = "-" + p.low
		start -= len("−")
	}
	for {
		mod := percentPrefix.FindStringIndex(text[prefixStart:start])
		if mod == nil {
			break
		}
		p.qualify(text[prefixStart+mod[0] : prefixStart+mod[1]])
		start = prefixStart + mod[0]
	}
	end := match[1]
	if suffix := percentSuffix.FindString(text[end:]); suffix != "" {
		p.qualify(suffix)
		end += len(suffix)
	}
	if p.basis == "" && percentChange.MatchString(text[end:]) {
		p.basis = "by"
	}
	p.quote = strings.TrimSpace(text[start:end])
	return p
}

// Test for a unit first. Most résumé lines contain dates, titles or skills.
var percentageUnitMarker = regexp.MustCompile(`(?i)%|percent|per[ \t]+cent|basis[ -]+point|bps?\b|pp\b|p\.p\.`)

// Extract complete percentage expressions. Keep other text for the existing
// number check so a percentage cannot serve as evidence for a count.
func percentageClaims(text string) ([]percentage, string) {
	if !percentageUnitMarker.MatchString(text) {
		return nil, text
	}
	var metrics []percentage
	var other strings.Builder
	last := 0
	tokens := quantityToken.FindAllStringSubmatchIndex(text, -1)
	for i := 0; i < len(tokens); i++ {
		m := tokens[i]
		prefixStart := 0
		if i > 0 {
			prefixStart = tokens[i-1][1]
		}
		p := percentageAt(text, m, prefixStart)
		end := m[1]
		if i+1 < len(tokens) {
			next := tokens[i+1]
			between := text[end:next[0]]
			join := strings.ToLower(strings.Trim(between, " \t"))
			isRange := join == "-" || join == "–" || join == "—" || join == "to" || join == "through" || join == "and" && betweenPrefix.MatchString(text[prefixStart:m[0]])
			if isRange && next[4] >= 0 {
				q := percentageAt(text, next, end)
				if join == "-" {
					q.low = strings.TrimPrefix(q.low, "-")
				}
				if p.unit == "" || p.unit == q.unit {
					p.unit = q.unit
					end = next[1]
					i++
					if p.basis == "from" && join == "to" {
						metrics = append(metrics, p)
						p = q
						p.basis = "to"
					} else {
						p.high = q.low
						p.quote = text[m[0]:end]
					}
				}
			}
		}
		if p.unit == "" {
			continue
		}
		metrics = append(metrics, p)
		other.WriteString(text[last:m[0]])
		other.WriteByte(' ')
		last = end
	}
	other.WriteString(text[last:])
	return metrics, other.String()
}

func (source percentage) supports(claim percentage) bool {
	if source.unit != claim.unit || source.approx && !claim.approx ||
		source.basis != "" && claim.basis != "" && source.basis != claim.basis {
		return false
	}
	if source.high != "" && claim.high == "" {
		return claim.bound == "ceiling" && claim.low == source.high || claim.bound == "floor" && claim.low == source.low
	}
	if source.low != claim.low || source.high != claim.high {
		return false
	}
	if source.bound == claim.bound {
		return true
	}
	switch claim.bound {
	case "ceiling":
		return source.bound == "" || source.bound == "below"
	case "floor":
		return source.bound == "" || source.bound == "above"
	}
	return false
}

func percentageSupported(claim percentage, sources []percentage) bool {
	return slices.ContainsFunc(sources, func(s percentage) bool { return s.supports(claim) })
}

func (r pipelineReport) PercentageLineCount() int {
	if !r.ChecksPercentages {
		return 0
	}
	count := 0
	for _, line := range r.SourceMap {
		if metrics, _ := percentageClaims(line.Text); len(metrics) > 0 {
			count++
		}
	}
	return count
}

func missingSourcedQuantity(text, evidence string) string {
	claims, otherClaims := percentageClaims(text)
	sources, otherSources := percentageClaims(evidence)
	for _, claim := range claims {
		if !percentageSupported(claim, sources) {
			return strings.TrimPrefix(claim.quote, "by ")
		}
	}
	return missingClaimNumber(otherClaims, otherSources)
}
