package main

import (
	"fmt"
	"math"
	"strings"
	"unicode"
)

// Word uses half-points for type and twentieths of a point for spacing.
// A DOCX paragraph has its own line height even where the PDF puts two
// project fields on the same visual line.
type wordLayout struct {
	body, leading, paragraphAfter, sectionBefore, roleBefore int
	compactHeadings                                          bool
}

var wordLayouts = []wordLayout{
	{body: 22, leading: 275, paragraphAfter: 30, sectionBefore: 140, roleBefore: 85},
	{body: 21, leading: 250, paragraphAfter: 15, sectionBefore: 100, roleBefore: 55},
	{body: 20, leading: 230, paragraphAfter: 5, sectionBefore: 65, roleBefore: 35},
	{body: 20, leading: 230, paragraphAfter: 0, sectionBefore: 30, roleBefore: 20, compactHeadings: true},
}

type wordParagraph struct {
	text, style, boldPrefix      string
	size, leading, before, after int
	bold, keepNext, sectionRule  bool
}

func (layout wordLayout) paragraph(line resumeLine, next string) wordParagraph {
	p := wordParagraph{text: line.Text, size: layout.body, leading: layout.leading, after: layout.paragraphAfter}
	switch line.Kind {
	case "name":
		p.size, p.leading, p.after, p.bold = 40, 460, 35, true
		if layout.compactHeadings {
			p.after = 20
		}
	case "headline":
		p.size, p.leading = 22, 265
	case "contact":
		p.size, p.leading = 19, 224
	case "heading":
		p.style = "Heading1"
		p.sectionRule = !layout.compactHeadings
		p.size, p.leading, p.before, p.after, p.bold = layout.body+3, layout.leading+35, layout.sectionBefore, 35, true
		if layout.compactHeadings {
			p.after = 10
		}
	case "role", "roleTitle", "projectTitle", "educationSchool":
		p.size, p.leading, p.before, p.bold = layout.body+1, layout.leading+12, layout.roleBefore, true
		p.keepNext = next == "educationProgram" || next == "educationDates" || next == "educationCoursework" || next == "roleEmployer" || next == "projectDetails" || next == "bullet"
	case "roleEmployer", "roleDates", "projectDetails", "educationProgram", "educationDates":
		p.keepNext = next == "educationCoursework" || next == "educationDates" || next == "roleDates" || next == "bullet"
	case "bullet", "educationCoursework", "skillGroup":
		p.style, p.text = "ResumeBullet", "- "+line.Text
		if line.Kind == "skillGroup" {
			if label, _, ok := strings.Cut(line.Text, ": "); ok && len(label) <= 32 && !strings.Contains(label, "http") {
				p.boldPrefix = "- " + label + ":"
			}
		}
	}
	if line.Kind == "roleTitle" || line.Kind == "roleEmployer" || line.Kind == "educationSchool" || line.Kind == "educationProgram" {
		p.size = int(2 * resumeFieldSize(line.Text, float64(p.size)/2, wordBodyWidth, p.bold))
	}
	return p
}

const wordBodyWidth = 504.0 // US Letter minus two 0.75-inch margins

func wordHeight(p wordParagraph) int {
	width := wordBodyWidth
	if p.style == "ResumeBullet" {
		width -= 8 // hanging indent on continuation lines
	}
	size := float64(p.size) / 2
	height := 0
	extra := textWidth(p.boldPrefix, size, true) - textWidth(p.boldPrefix, size, false)
	for _, line := range wrapFirstLine(p.text, size, width, p.bold, extra) {
		// Word also wraps long URLs and scripts without spaces. Its
		// East Asian fallback fonts may need more leading than Arial.
		rows := max(1, int(math.Ceil(textWidth(line, size, p.bold)/width)))
		leading := p.leading
		if strings.ContainsFunc(line, func(r rune) bool {
			return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
		}) {
			leading = max(leading, p.size*17) // 1.7 times the font size, in twips
		}
		height += rows * leading
	}
	return max(height, p.leading)
}

type wordPlan struct {
	paragraphs      []wordParagraph
	bodyPoints      float64
	excessLines     int
	compactHeadings bool
}

func wordPlans(text string) []wordPlan {
	const bodyHeight = (792 - 2*54) * 20
	var lines []resumeLine
	for _, line := range resumeDisplayLines(text) {
		if line.Kind != "blank" {
			lines = append(lines, line)
		}
	}
	var plans []wordPlan
	for _, layout := range wordLayouts {
		paragraphs := make([]wordParagraph, 0, len(lines))
		height, after := 0, 0
		for i, line := range lines {
			next := ""
			if i+1 < len(lines) {
				next = lines[i+1].Kind
			}
			p := layout.paragraph(line, next)
			height += max(after, p.before) + wordHeight(p)
			after = p.after
			paragraphs = append(paragraphs, p)
		}
		// Keep two lines in reserve for fallback fonts, borders and wrapping
		// differences on hosts without a native Word page count.
		remaining := max(0, height+after+2*layout.leading-bodyHeight)
		plans = append(plans, wordPlan{paragraphs: paragraphs, bodyPoints: float64(layout.body) / 2, excessLines: (remaining + layout.leading - 1) / layout.leading, compactHeadings: layout.compactHeadings})
	}
	return plans
}

func estimatedWordPlan(plans []wordPlan) wordPlan {
	for _, plan := range plans {
		if plan.excessLines == 0 {
			return plan
		}
	}
	return plans[len(plans)-1]
}

func (p wordParagraph) writeXML(body *strings.Builder) {
	body.WriteString("<w:p><w:pPr>")
	if p.style != "" {
		fmt.Fprintf(body, `<w:pStyle w:val="%s"/>`, p.style)
	}
	if p.keepNext {
		body.WriteString("<w:keepNext/>")
	}
	body.WriteString("<w:keepLines/>")
	if p.sectionRule {
		body.WriteString(`<w:pBdr><w:bottom w:val="single" w:sz="6" w:space="1" w:color="808080"/></w:pBdr>`)
	}
	fmt.Fprintf(body, `<w:spacing w:before="%d" w:after="%d" w:line="%d" w:lineRule="atLeast"/>`, p.before, p.after, p.leading)
	// The paragraph mark must use the same font and size as the visible
	// text. Otherwise Word can reserve a taller default line for every field.
	props := func(bold bool) string {
		weight := ""
		if bold {
			weight = "<w:b/>"
		}
		return fmt.Sprintf(`<w:rPr><w:rFonts w:ascii="Arial" w:hAnsi="Arial" w:cs="Arial"/>%s<w:sz w:val="%d"/><w:szCs w:val="%d"/></w:rPr>`, weight, p.size, p.size)
	}
	body.WriteString(props(p.bold) + "</w:pPr>")
	writeRun := func(text string, bold bool) {
		if text != "" {
			fmt.Fprintf(body, `<w:r>%s<w:t xml:space="preserve">%s</w:t></w:r>`, props(bold), xmlText(text))
		}
	}
	writeRun(p.boldPrefix, true)
	writeRun(strings.TrimPrefix(p.text, p.boldPrefix), p.bold)
	body.WriteString("</w:p>")
}
