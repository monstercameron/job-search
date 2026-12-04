package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"golang.org/x/text/unicode/norm"
)

// Résumé files for upload. Both renderers read the same plain-text layout
// (see resumeFormat) and produce single-column, text-based files. Verify
// reading order on the finished PDF and Word files before releasing them.

const resumeFormat = `Plain text, one item per line:
line 1: your name
line 2: headline (title and focus)
line 3: contact details separated by " | " (location | email | phone | website | GitHub | LinkedIn)
section headings on their own line in capitals: SUMMARY, WORK EXPERIENCE, SKILLS, PROJECTS
role lines: "Title, Company (Team) | Mon YYYY – Mon YYYY" or "– Present"
bullets: lines starting with "- "
skills: one group per line, "Group: item, item, item"`

type resumeLine struct {
	Kind string // name, headline, contact, heading, role, bullet, text, blank
	Text string
}

var headingRe = regexp.MustCompile(`^[A-Z][A-Z &/,-]{2,40}$`)

func isHeading(s string) bool {
	letters := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			letters++
		}
	}
	return letters >= 3 && headingRe.MatchString(s)
}

// A canonical date line distinguishes a three-line employment header from prose.
const resumeYear = `(?:19|20)\d{2}`
const resumeMonthNumber = `(?:0?[1-9]|1[0-2])`
const resumeDateEndpoint = `(?:` + resumeMonthNumber + `/` + resumeYear + `|` + resumeYear + `/` + resumeMonthNumber + `|(?:[a-z]{3,9}\.?\s+)?` + resumeYear + `(?:-(?:0[1-9]|1[0-2]))?)`

var resumeDateLine = regexp.MustCompile(`(?i)^(` + resumeDateEndpoint + `)(?:\s*(?:[-–—]|to)\s*(` + resumeDateEndpoint + `|present|current|now))?$`)

var typographicDateSeparator = regexp.MustCompile(`[ \t]*[–—][ \t]*`)

// Apply the portable separator when composing a new résumé. The saved source
// notes and previously approved files retain their own punctuation.
func portableResumeDate(value string) string {
	if strings.ContainsAny(value, "–—") && educationDate(value) {
		return typographicDateSeparator.ReplaceAllString(value, " - ")
	}
	return value
}

func portableHeadingDates(heading string) string {
	parts := strings.Split(heading, " | ")
	for i := 1; i < len(parts); i++ {
		parts[i] = portableResumeDate(parts[i])
	}
	return strings.Join(parts, " | ")
}

func splitEmploymentHeading(line, org string) []resumeLine {
	info, dates, ok := strings.Cut(line, " | ")
	if (ok && !resumeDateLine.MatchString(dates)) || (!ok && org == "") {
		return nil
	}
	var title, company string
	if org != "" {
		if i := strings.LastIndex(info, ", "+org); i >= 0 {
			rest := info[i+2+len(org):]
			if rest == "" || (ok && strings.ContainsAny(rest[:1], " (,")) || (strings.HasPrefix(rest, " (") && strings.HasSuffix(rest, ")")) {
				title, company = info[:i], info[i+2:]
			}
		}
	}
	if !ok && title == "" {
		return nil // splitting an undated identity requires its verified employer
	}
	if title == "" {
		depth, split := 0, -1
		for i, r := range info {
			switch r {
			case '(':
				depth++
			case ')':
				depth--
			case ',':
				if depth == 0 && strings.HasPrefix(info[i:], ", ") {
					if split >= 0 {
						return nil
					}
					split = i
				}
			}
			if depth < 0 {
				return nil
			}
		}
		if depth == 0 && split >= 0 {
			title, company = info[:split], info[split+2:]
		}
	}
	if strings.TrimSpace(title) == "" || strings.TrimSpace(company) == "" {
		return nil
	}
	fields := []resumeLine{{"roleTitle", title}, {"roleEmployer", company}}
	if ok {
		fields = append(fields, resumeLine{"roleDates", dates})
	}
	return fields
}

func possibleRoleField(line resumeLine) bool {
	return line.Kind == "text" || (line.Kind == "heading" && !standardHeadings[line.Text])
}

// parseResume classifies each line of the résumé text.
func parseResume(text string) []resumeLine { return parseResumeWithProfile(text, ProfilePage{}) }

func parseResumeWithProfile(text string, p ProfilePage) []resumeLine {
	text = norm.NFC.String(text)
	var out []resumeLine
	seenHeading, seenContact := false, false
	var indented []bool
	inProjects, inSkills := false, false
	head := 0
	for _, raw := range resumeSourceLines(text, p, false) {
		s := strings.TrimSpace(raw)
		indented = append(indented, strings.HasPrefix(raw, "  "))
		switch {
		case s == "":
			out = append(out, resumeLine{Kind: "blank"})
		case inProjects && strings.HasPrefix(raw, "  ") && len(out) > 0 && (out[len(out)-1].Kind == "text" || out[len(out)-1].Kind == "role") && !strings.HasPrefix(s, "- ") && !strings.HasPrefix(s, "• ") && !strings.HasPrefix(s, "* "):
			out = append(out, resumeLine{"projectDetails", s})
		case len(out) > 0 && out[len(out)-1].Kind == "heading" && strings.HasSuffix(out[len(out)-1].Text, "SUMMARY") && isHeading(s) && !standardHeadings[s]:
			out = append(out, resumeLine{"text", s})
		case inSkills && !standardHeadings[strings.ToUpper(strings.TrimSuffix(s, ":"))] && skillListLine(s, p.Skills):
			if strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "• ") || strings.HasPrefix(s, "* ") {
				_, s, _ = strings.Cut(s, " ")
				s = strings.TrimSpace(s)
			}
			out = append(out, resumeLine{"skillGroup", s})
		case standardHeadings[strings.ToUpper(strings.TrimSuffix(s, ":"))] || ((seenHeading || seenContact) && isHeading(s) && !wellKnownAcronyms[s]):
			seenHeading = true
			inProjects = strings.Contains(strings.ToUpper(s), "PROJECT")
			inSkills = pipelineSection(strings.ToUpper(s)) == "SKILLS"
			out = append(out, resumeLine{"heading", strings.ToUpper(strings.TrimSuffix(s, ":"))})
		case !seenHeading && head == 0:
			head++
			out = append(out, resumeLine{"name", s})
		case !seenHeading && isResumeContactLine(s):
			seenContact = true
			head++
			out = append(out, resumeLine{"contact", s})
		case !seenHeading:
			head++
			out = append(out, resumeLine{"headline", s})
		case strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "• ") || strings.HasPrefix(s, "* "):
			out = append(out, resumeLine{"bullet", strings.TrimSpace(s[strings.Index(s, " "):])})
		case strings.Contains(s, " | "):
			out = append(out, resumeLine{"role", s})
		default:
			out = append(out, resumeLine{"text", s})
		}
	}
	// An indented employer immediately between a title and its first bullet
	// marks an undated role. Do this before expansion changes raw line indexes.
	inWork := false
	for i := 0; i < len(out); i++ {
		if inWork && i+2 < len(out) && possibleRoleField(out[i]) && possibleRoleField(out[i+1]) &&
			indented[i+1] && !indented[i] && out[i+2].Kind == "bullet" {
			out[i].Kind, out[i+1].Kind = "roleTitle", "roleEmployer"
			i++
			continue
		}
		if out[i].Kind == "heading" {
			inWork = pipelineSection(out[i].Text) == "EXPERIENCE"
		}
	}
	out = expandResumeEducation(out, indented, p.Education)
	out = expandEmploymentStacks(out, p.Experience)
	out = joinSkillRows(out)
	// Recognize titles, employers and dates already on separate lines, including
	// an uppercase company name. Use only complete three-field blocks.
	inExperience := false
	for i := 0; i < len(out); i++ {
		if inExperience && i+2 < len(out) && possibleRoleField(out[i]) && possibleRoleField(out[i+1]) && resumeDateLine.MatchString(out[i+2].Text) {
			out[i].Kind, out[i+1].Kind, out[i+2].Kind = "roleTitle", "roleEmployer", "roleDates"
			i += 2
			continue
		}
		if out[i].Kind == "heading" {
			inExperience = pipelineSection(out[i].Text) == "EXPERIENCE"
		}
	}
	return out
}

// A pipe separates project metadata in saved résumés. The Profile renderer
// also supports a parenthesized portfolio URL. Ordinary title parentheses
// remain part of the name.
func projectFields(heading string) (string, string) {
	title, details, found := strings.Cut(heading, " | ")
	if !found && strings.HasSuffix(heading, ")") {
		if i := strings.LastIndex(heading, " ("); i > 0 {
			candidate := heading[i+2 : len(heading)-1]
			if len(strings.Fields(candidate)) == 1 && !dottedTechnology(candidate) && projectAddressField(candidate) {
				title, details = heading[:i], candidate
			}
		}
	}
	if strings.TrimSpace(title) == "" || strings.TrimSpace(details) == "" {
		return heading, ""
	}
	return strings.TrimSpace(title), strings.TrimSpace(details)
}

// A plain job title can outscore a name with an accent, apostrophe or hyphen
// in English name extractors. Give the name and contacts their own section,
// and keep the professional headline with the summary.
var plainName = regexp.MustCompile(`^[A-Za-z. ]+$`)

// A tool list such as “Go Services, REST APIs” can also look like a city and state.
var headlineLocation = regexp.MustCompile(`[A-Z][a-zA-Z\s]+, [A-Z]{2}`)

func groupResumeIdentity(lines []resumeLine) []resumeLine {
	var headline []resumeLine
	hasName, isolate := false, false
	for i, l := range lines {
		switch l.Kind {
		case "name":
			hasName = true
			isolate = !plainName.MatchString(l.Text)
		case "headline":
			isolate = isolate || headlineLocation.MatchString(l.Text)
			headline = append(headline, resumeLine{"text", l.Text})
		case "heading":
			if len(headline) == 0 || !hasName || !isolate || !standardHeadings[l.Text] {
				return lines
			}
			header := make([]resumeLine, 0, i+1)
			for _, h := range lines[:i] {
				if h.Kind != "headline" {
					header = append(header, h)
				}
			}
			summary := resumeLine{"heading", "SUMMARY"}
			if l.Text == "SUMMARY" || l.Text == "PROFESSIONAL SUMMARY" {
				summary = l
				i++
			}
			header = append(header, summary)
			header = append(header, headline...)
			return append(header, lines[i:]...)
		}
	}
	return lines
}

func resumeDisplayLines(text string) []resumeLine {
	var out []resumeLine
	section := ""
	for _, l := range parseResume(text) {
		if l.Kind == "heading" {
			section = l.Text
		}
		if strings.Contains(section, "PROJECT") && (l.Kind == "role" || l.Kind == "text") {
			title, details := projectFields(l.Text)
			out = append(out, resumeLine{"projectTitle", title})
			if details != "" {
				out = append(out, resumeLine{"projectDetails", details})
			}
			continue
		}
		if pipelineSection(section) == "EXPERIENCE" && l.Kind == "role" {
			if parts := splitEmploymentHeading(l.Text, ""); len(parts) > 0 {
				out = append(out, parts...)
				continue
			}
		}
		out = append(out, l)
	}
	return groupResumeIdentity(out)
}

// An indented project detail belongs to the preceding project. The plain
// export keeps the same field boundaries that the PDF and DOCX expose.
func resumePlainText(text string) string {
	var lines []string
	fields := resumeDisplayLines(text)
	for i, l := range fields {
		switch l.Kind {
		case "educationCoursework":
			lines = append(lines, "  - "+l.Text)
		case "bullet", "skillGroup":
			lines = append(lines, "- "+l.Text)
		case "projectDetails", "educationProgram":
			lines = append(lines, "  "+l.Text)
		case "roleEmployer":
			if i+1 >= len(fields) || fields[i+1].Kind != "roleDates" {
				lines = append(lines, "  "+l.Text)
			} else {
				lines = append(lines, l.Text)
			}
		default:
			lines = append(lines, l.Text)
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// --- PDF ------------------------------------------------------------------

// Helvetica standard-font metrics for WinAnsi character codes 32 through 255.
var helvetica = [224]int{
	278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
	1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
	333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556,
	556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584, 350,
	556, 350, 222, 556, 333, 1000, 556, 556, 333, 1000, 667, 333, 1000, 350, 611, 350,
	350, 222, 222, 333, 333, 350, 556, 1000, 333, 1000, 500, 333, 944, 350, 500, 667,
	278, 333, 556, 556, 556, 556, 260, 556, 333, 737, 370, 556, 584, 333, 737, 333,
	400, 584, 333, 333, 333, 556, 537, 278, 333, 333, 365, 556, 834, 834, 834, 611,
	667, 667, 667, 667, 667, 667, 1000, 722, 667, 667, 667, 667, 278, 278, 278, 278,
	722, 722, 778, 778, 778, 778, 778, 584, 778, 722, 722, 722, 722, 667, 667, 611,
	556, 556, 556, 556, 556, 556, 889, 500, 556, 556, 556, 556, 278, 278, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 584, 611, 556, 556, 556, 556, 500, 556, 500,
}

// winAnsi maps the characters a résumé commonly uses outside ASCII to the
// WinAnsiEncoding byte the standard PDF fonts expect.
var winAnsi = map[rune]byte{'€': 0x80, '‚': 0x82, '„': 0x84, '…': 0x85, '‘': 0x91, '’': 0x92, '“': 0x93, '”': 0x94, '•': 0x95, '–': 0x96, '—': 0x97, '™': 0x99, 'ƒ': 0x83, '†': 0x86, '‡': 0x87, 'ˆ': 0x88, '‰': 0x89, 'Š': 0x8A, '‹': 0x8B, 'Œ': 0x8C, 'Ž': 0x8E, '˜': 0x98, 'š': 0x9A, '›': 0x9B, 'œ': 0x9C, 'ž': 0x9E, 'Ÿ': 0x9F}

// encodable reports whether r can be drawn with a standard PDF font.
func winAnsiRune(r rune) bool {
	_, ok := winAnsi[r]
	return ok || (r >= 32 && r <= 126) || (r >= 0xA0 && r <= 0xFF)
}

var helveticaBold = [224]int{
	278, 333, 474, 556, 556, 889, 722, 238, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611,
	975, 722, 722, 722, 722, 667, 611, 778, 722, 278, 556, 722, 611, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 333, 278, 333, 584, 556,
	333, 556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611,
	611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500, 389, 280, 389, 584, 350,
	556, 350, 278, 556, 500, 1000, 556, 556, 333, 1000, 667, 333, 1000, 350, 611, 350,
	350, 278, 278, 500, 500, 350, 556, 1000, 333, 1000, 556, 333, 944, 350, 500, 667,
	278, 333, 556, 556, 556, 556, 280, 556, 333, 737, 370, 556, 584, 333, 737, 333,
	400, 584, 333, 333, 333, 611, 556, 278, 333, 333, 365, 556, 834, 834, 834, 611,
	722, 722, 722, 722, 722, 722, 1000, 722, 667, 667, 667, 667, 278, 278, 278, 278,
	722, 722, 778, 778, 778, 778, 778, 584, 778, 722, 722, 722, 722, 667, 667, 611,
	556, 556, 556, 556, 556, 556, 889, 556, 556, 556, 556, 556, 278, 278, 278, 278,
	611, 611, 611, 611, 611, 611, 611, 584, 611, 611, 611, 611, 611, 556, 611, 556,
}

func runeWidth(r rune, bold bool) float64 {
	code := int(r)
	if v, ok := winAnsi[r]; ok {
		code = int(v)
	}
	if code < 32 || code > 255 {
		code = int('?')
	}
	if bold {
		return float64(helveticaBold[code-32])
	}
	return float64(helvetica[code-32])
}

func textWidth(s string, size float64, bold bool) float64 {
	if needsUnicodeFont(s) {
		return embeddedFace(s, bold).width(s, size)
	}
	t := 0.0
	for _, r := range s {
		t += runeWidth(r, bold)
	}
	return t * size / 1000
}

// Keep a structured résumé field on one line when it fits at a readable size.
func resumeFieldSize(text string, preferred, width float64, bold bool) float64 {
	for size := preferred; size >= 10; size -= 0.5 {
		if textWidth(text, size, bold) <= width {
			return size
		}
	}
	return preferred
}

// wrap breaks s into lines no wider than width points.
func wrap(s string, size, width float64, bold bool) []string {
	return wrapFirstLine(s, size, width, bold, 0)
}

// extra accounts for a first-line skill label printed in a heavier font.
func wrapFirstLine(s string, size, width float64, bold bool, extra float64) []string {
	available := width - extra
	var lines []string
	cur := ""
	for _, w := range strings.Fields(s) {
		try := w
		if cur != "" {
			try = cur + " " + w
		}
		if cur != "" && textWidth(try, size, bold) > available {
			available = width
			lines = append(lines, cur)
			cur = w
			continue
		}
		cur = try
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

// PDF metadata uses UTF-16BE when a field contains a non-ASCII character.
func pdfMetadata(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r > 126 || r < 32 }) {
		return pdfString(s)
	}
	var out strings.Builder
	out.WriteString("<FEFF")
	for _, unit := range utf16.Encode([]rune(norm.NFC.String(s))) {
		fmt.Fprintf(&out, "%04X", unit)
	}
	out.WriteByte('>')
	return out.String()
}

func pdfString(s string) string {
	var b strings.Builder
	b.WriteByte('(')
	for _, r := range s {
		var c byte
		switch {
		case r >= 32 && r <= 126:
			c = byte(r)
		case winAnsi[r] != 0:
			c = winAnsi[r]
		case r >= 0xA0 && r <= 0xFF:
			c = byte(r)
		default:
			c = '?'
		}
		if c == '(' || c == ')' || c == '\\' {
			b.WriteByte('\\')
		}
		if c >= 0x80 {
			fmt.Fprintf(&b, "\\%03o", c)
		} else {
			b.WriteByte(c)
		}
	}
	b.WriteByte(')')
	return b.String()
}

// layoutPDF lays the résumé out on US Letter pages and returns each page's
// content stream. Each skills list marker stays with its category and values.
func layoutPDF(text string) [][]pdfDraw {
	pages := layoutPDFWithType(text, 10, 12.6)
	if len(pages) > 1 {
		compact := layoutPDFWithType(text, 10, 11.6)
		if len(compact) == 2 {
			if single := typesetPDF(text, 10, 11.6, true); len(single) == 1 {
				return single
			}
		}
		if len(compact) < len(pages) {
			return compact
		}
	}
	return pages
}

func layoutPDFWithType(text string, body, lead float64) [][]pdfDraw {
	return typesetPDF(text, body, lead, false)
}

// For a near-fit document the bold section heading supplies its own boundary.
// Keep the same type, line height, margins and sequence of fields.
func typesetPDF(text string, body, lead float64, compactHeadings bool) [][]pdfDraw {
	const pageW, pageH, margin = 612.0, 792.0, 54.0 // 0.75 in: the Jobscan ATS guide's minimum
	width := pageW - 2*margin
	var pages [][]pdfDraw
	var cur []pdfDraw
	y := pageH - margin
	newPage := func() {
		pages = append(pages, cur)
		cur = nil
		y = pageH - margin
	}
	draw := func(s string, x, size float64, bold bool) *pdfDraw {
		cur = append(cur, pdfDraw{text: s, x: x, y: y, size: size, bold: bold})
		return &cur[len(cur)-1]
	}
	need := func(h float64) {
		if y-h < margin {
			newPage()
		}
	}
	section := ""
	lines := resumeDisplayLines(text)
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		switch l.Kind {
		case "blank":
			if !compactHeadings || i+1 >= len(lines) || lines[i+1].Kind != "heading" {
				y -= 2
			}
		case "name":
			size := 20.0
			for size > 16 && textWidth(l.Text, size, true) > width {
				size -= 2
			}
			for _, part := range wrap(l.Text, size, width, true) {
				need(size + 6)
				y -= size - 2
				draw(part, margin, size, true)
			}
			y -= 6
		case "headline", "contact":
			size := 11.0
			if l.Kind == "contact" {
				size = 9.5
			}
			for _, w := range wrap(l.Text, size, width, false) {
				need(size * 1.3)
				y -= size * 1.3
				draw(w, margin, size, false).linkField = l.Kind == "contact"
			}
		case "heading":
			section = l.Text
			need(34)
			y -= lead + 2.4
			draw(l.Text, margin, body+1.5, true)
			if compactHeadings {
				y -= 1.5
			} else {
				y -= 4
				cur = append(cur, pdfDraw{x: margin, y: y, ruleEnd: pageW - margin})
				y -= 1
			}
		case "projectTitle":
			titleWidth := textWidth(l.Text, body, true)
			for _, w := range wrap(l.Text, body, width, true) {
				need(lead)
				y -= lead
				draw(w, margin, body, true)
			}
			// Keep a visible gap for field extractors while retaining a single
			// line of text for geometric readers. Long details wrap below.
			if i+1 < len(lines) && lines[i+1].Kind == "projectDetails" {
				details := lines[i+1].Text
				gap := 0.65 * body
				if titleWidth+gap+textWidth(details, body, false) <= width {
					draw(details, margin+titleWidth+gap, body, false).linkField = true
					i++
				}
			}
		case "roleEmployer", "roleDates", "projectDetails", "educationProgram", "educationDates":
			size := body
			if l.Kind == "roleEmployer" || l.Kind == "educationProgram" {
				size = resumeFieldSize(l.Text, body, width, false)
			}
			for _, w := range wrap(l.Text, size, width, false) {
				need(lead)
				y -= lead
				draw(w, margin, size, false).linkField = l.Kind == "projectDetails"
			}
		case "role", "roleTitle", "educationSchool":
			size := body + 0.5
			if l.Kind == "roleTitle" || l.Kind == "educationSchool" {
				size = resumeFieldSize(l.Text, size, width, true)
			}
			for _, w := range wrap(l.Text, size, width, true) {
				need(lead + 2)
				y -= lead + 2
				draw(w, margin, size, true)
			}
		case "bullet", "educationCoursework", "skillGroup":
			indent := 14.0
			if l.Kind == "skillGroup" {
				indent = textWidth("• ", body, false)
			}
			for i, w := range wrap(l.Text, body, width-indent, false) {
				need(lead)
				y -= lead
				if i == 0 {
					// Keep the visible marker and wording together for layout and font selection.
					draw("• "+w, margin+indent-textWidth("• ", body, false), body, false).listStart = true
				} else {
					draw(w, margin+indent, body, false)
				}
			}
		default:
			// "Group: items" lines get a bold label; plain lines in PROJECTS
			// are project names and are bold throughout.
			label, _, hasLabel := strings.Cut(l.Text, ": ")
			hasLabel = hasLabel && len(label) <= 32 && !strings.Contains(label, "http")
			bold := strings.Contains(section, "PROJECT") && !hasLabel
			extra := 0.0
			if hasLabel {
				extra = textWidth(label+":", body, true) - textWidth(label+":", body, false)
			}
			for i, w := range wrapFirstLine(l.Text, body, width, bold, extra) {
				need(lead)
				y -= lead
				if i == 0 && hasLabel && strings.HasPrefix(w, label+":") {
					draw(label+":", margin, body, true)
					draw(strings.TrimPrefix(w, label+":"), margin+textWidth(label+":", body, true), body, false)
					continue
				}
				draw(w, margin, body, bold)
			}
		}
	}
	return append(pages, cur)
}

// A draw stores either a text baseline or the end of a horizontal section rule.
type pdfDraw struct {
	text                       string
	x, y, size, ruleEnd        float64
	bold, linkField, listStart bool
}

// pdfPages reports how many pages the résumé fills and how many text lines
// land on the last page, so a one-line spill onto page two can be flagged.
func pdfPages(text string) (pages, lastLines int) {
	ps := layoutPDF(text)
	ys := map[float64]bool{}
	for _, draw := range ps[len(ps)-1] {
		if draw.ruleEnd == 0 {
			ys[draw.y] = true
		}
	}
	return len(ps), len(ys)
}

// resumePDF renders the résumé as a single-column, text-based PDF.
func resumePDF(text, title, author string) ([]byte, error) {
	return encodeResumePDF(layoutPDF(text), title, author)
}

// Both standard fonts use the same WinAnsi glyphs. An explicit ToUnicode map
// lets extractors recover accents and punctuation without font-name heuristics.
func resumeUnicodeMap() string {
	var body strings.Builder
	body.WriteString("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n/CMapName /ResumeWinAnsi def\n/CMapType 2 def\n1 begincodespacerange\n<00> <FF>\nendcodespacerange\n2 beginbfrange\n<20> <7E> <0020>\n<A0> <FF> <00A0>\nendbfrange\n")
	codes := make([]int, 0, len(winAnsi))
	var glyph [256]rune
	for r, code := range winAnsi {
		codes = append(codes, int(code))
		glyph[code] = r
	}
	sort.Ints(codes)
	fmt.Fprintf(&body, "%d beginbfchar\n", len(codes))
	for _, code := range codes {
		fmt.Fprintf(&body, "<%02X> <%04X>\n", code, glyph[code])
	}
	body.WriteString("endbfchar\nendcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")
	return body.String()
}

// Render a round bullet. Readers that honor PDF replacement text get the
// same list delimiter used in plain text. Only the generated marker is covered.
const resumePDFHeader = "%PDF-1.5"
const pdfListMarkerSpan = "/Span << /ActualText (-) >> BDC"

func encodeResumePDF(pages [][]pdfDraw, title, author string) ([]byte, error) {
	for _, page := range pages {
		for _, draw := range page {
			if needsUnicodeFont(draw.text) {
				return embeddedResumePDF(pages, title, author)
			}
		}
	}

	var buf bytes.Buffer
	var offsets []int
	obj := func(body string) {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	buf.WriteString(resumePDFHeader + "\n%\xe2\xe3\xcf\xd3\n")
	n := len(pages)
	kids := make([]string, n)
	for i := range pages {
		kids[i] = fmt.Sprintf("%d 0 R", 6+2*i)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n))
	cmapID := 6 + 2*n
	for i, font := range []string{"Helvetica", "Helvetica-Bold"} {
		metrics := &helvetica
		if i == 1 {
			metrics = &helveticaBold
		}
		var widths strings.Builder
		for _, w := range metrics {
			fmt.Fprintf(&widths, " %d", w)
		}
		obj(fmt.Sprintf("<< /Type /Font /Subtype /Type1 /BaseFont /%s /Encoding /WinAnsiEncoding /FirstChar 32 /LastChar 255 /Widths [%s] /ToUnicode %d 0 R >>", font, widths.String(), cmapID))
	}
	obj(fmt.Sprintf("<< /Title %s /Author %s /Creator (Job review) /CreationDate (D:%s) >>", pdfMetadata(title), pdfMetadata(author), time.Now().Format("20060102150405")))
	var annotations []pdfLinkBox
	for i, page := range pages {
		var ops, references strings.Builder
		for _, d := range page {
			if d.ruleEnd != 0 {
				fmt.Fprintf(&ops, "0.6 w %.2f %.2f m %.2f %.2f l S\n", d.x, d.y, d.ruleEnd, d.y)
				continue
			}
			font := "F1"
			if d.bold {
				font = "F2"
			}
			for _, box := range d.linkBoxes(func(s string) float64 { return textWidth(s, d.size, d.bold) }) {
				annotations = append(annotations, box)
				fmt.Fprintf(&references, " %d 0 R", cmapID+len(annotations))
			}
			fmt.Fprintf(&ops, "BT /%s %.1f Tf %.2f %.2f Td ", font, d.size, d.x, d.y)
			value := d.text
			if d.listStart {
				fmt.Fprintf(&ops, "%s %s Tj EMC ", pdfListMarkerSpan, pdfString("•"))
				value = strings.TrimPrefix(value, "•")
			}
			fmt.Fprintf(&ops, "%s Tj ET\n", pdfString(value))
		}
		content := ops.String()
		annots := ""
		if references.Len() != 0 {
			annots = " /Annots [" + references.String() + "]"
		}
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R%s >>", 7+2*i, annots))
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content), content))
	}
	cmap := resumeUnicodeMap()
	obj(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(cmap), cmap))
	for _, a := range annotations {
		obj(fmt.Sprintf("<< /Type /Annot /Subtype /Link /Rect [%.2f %.2f %.2f %.2f] /Border [0 0 0] /A << /S /URI /URI %s >> >>", a.left, a.bottom, a.right, a.top, pdfString(a.target)))
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R /Info 5 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return buf.Bytes(), nil
}

// --- DOCX -----------------------------------------------------------------

func xmlText(s string) string {
	var b bytes.Buffer
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		default:
			if r == '\t' || r == '\n' || r >= 0x20 {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// resumeDOCX renders the résumé as a minimal Word document: Arial, one
// column, real paragraphs, headings as bold text with a bottom border.
func resumeDOCX(text, title, author string) ([]byte, error) {
	plan := estimatedWordPlan(wordPlans(text))
	return encodeResumeWord(plan.paragraphs, title, author)
}

func encodeResumeWord(paragraphs []wordParagraph, title, author string) ([]byte, error) {
	var body strings.Builder
	for _, p := range paragraphs {
		p.writeXML(&body)
	}
	document := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body.String() +
		`<w:sectPr><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1080" w:right="1080" w:bottom="1080" w:left="1080" w:header="720" w:footer="720" w:gutter="0"/></w:sectPr></w:body></w:document>`
	files := []struct{ name, body string }{
		{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/><Override PartName="/docProps/core.xml" ContentType="application/vnd.openxmlformats-package.core-properties+xml"/></Types>`},
		{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties" Target="docProps/core.xml"/></Relationships>`},
		{"docProps/core.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>` + xmlText(title) + `</dc:title><dc:creator>` + xmlText(author) + `</dc:creator></cp:coreProperties>`},
		{"word/document.xml", document},
		{"word/_rels/document.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="styles" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`},
		{"word/styles.xml", `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style><w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:pPr><w:keepNext/><w:outlineLvl w:val="0"/></w:pPr></w:style><w:style w:type="paragraph" w:styleId="ResumeBullet"><w:name w:val="Resume Bullet"/><w:basedOn w:val="Normal"/><w:pPr><w:ind w:left="160" w:hanging="160"/></w:pPr></w:style></w:styles>`},
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, f := range files {
		w, err := z.Create(f.name)
		if err != nil {
			return nil, err
		}
		if _, err = w.Write([]byte(f.body)); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// fileSlug keeps letters and digits for folder names: "GoodLeap, LLC" → "GoodLeap-LLC".
func fileSlug(s string) string { return filenamePart(s, false) }

func resumeFilename(name string) string {
	if stem := filenamePart(norm.NFC.String(name), true); stem != "" {
		return stem + "-Resume"
	}
	return "Resume"
}

func filenamePart(s string, keepUnicode bool) string {
	var b strings.Builder
	dash := false
	for _, r := range s {
		if (unicode.IsLetter(r) || unicode.IsDigit(r) || keepUnicode && unicode.IsMark(r)) && (keepUnicode || r < 128) {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func buildResumeFiles(name, text string) (map[string][]byte, error) {
	pdf, err := resumePDF(text, name+" résumé", name)
	if err != nil {
		return nil, err
	}
	doc, err := resumeDOCX(text, name+" résumé", name)
	if err != nil {
		return nil, err
	}
	plain := []byte(strings.ReplaceAll(resumePlainText(text), "\n", "\r\n") + "\r\n")
	if _, _, err = verifyResumeExports(text, pdf, doc, plain, false); err != nil {
		return nil, err
	}
	return map[string][]byte{".pdf": pdf, ".docx": doc, ".txt": plain}, nil
}

// exportResume writes "<First>-<Last>-Resume.pdf/.docx/.txt" into
// applications/<job id>-<company>/ next to the database, replacing older
// exports, and returns the paths.
func exportResume(dir, name, company string, jobID int64, rendered map[string][]byte) (map[string]string, error) {
	folder := filepath.Join(dir, "applications", fmt.Sprintf("%d-%s", jobID, fileSlug(company)))
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return nil, err
	}
	base := resumeFilename(name)
	out := map[string]string{}
	for ext, data := range rendered {
		p := filepath.Join(folder, base+ext)
		tmp := p + ".tmp"
		if err := os.WriteFile(tmp, data, 0o644); err != nil {
			return nil, err
		}
		if err := os.Rename(tmp, p); err != nil {
			return nil, fmt.Errorf("could not replace %s (is it open in another program?): %w", p, err)
		}
		out[strings.TrimPrefix(ext, ".")] = p
	}
	return out, nil
}
