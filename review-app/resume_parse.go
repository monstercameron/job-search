package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	pdfreader "github.com/ledongthuc/pdf"
)

// Greenhouse documents a 2.5 MB parsing ceiling. Use decimal MB so a file
// that passes also fits a binary-MB limit of the same nominal size.
const resumeParseSizeLimit = 2_500_000

type wrappedResumeField struct {
	Label string `json:"field"`
	Text  string `json:"text"`
}

type exportParseCheck struct {
	WrappedEducation  []wrappedResumeField `json:"wrapped_pdf_education"`
	WrappedEmployment []wrappedResumeField `json:"wrapped_pdf_employment"`
	PDFLinks          int                  `json:"verified_pdf_links,omitempty"`
	PDFBytes          int                  `json:"pdf_bytes"`
	DOCXBytes         int                  `json:"docx_bytes"`
	DOCXSHA           string               `json:"docx_sha256"`
	TextBytes         int                  `json:"txt_bytes,omitempty"`
	TextSHA           string               `json:"text_sha256,omitempty"`
	WordLayout        *reviewedWordLayout  `json:"word_layout,omitempty"`
}

var errClippedResume = errors.New("a PDF line extends beyond the printable area; shorten the unbroken text or contact link and review the export again")

func extractResumePDF(data []byte, onePage bool, expectedLinks []string) (string, error) {
	doc, err := pdfreader.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("open exported PDF: %w", err)
	}
	if doc.NumPage() < 1 || (onePage && doc.NumPage() != 1) {
		return "", fmt.Errorf("expected one PDF page, read %d", doc.NumPage())
	}
	var pages, links []string
	for i := 1; i <= doc.NumPage(); i++ {
		page := doc.Page(i)
		// The exporter uses US Letter with 54-point margins. Allow for
		// coordinate rounding when a line ends exactly on the margin.
		glyphs := page.Content().Text
		positionPDFGlyphs(glyphs)
		for _, glyph := range glyphs {
			if glyph.X < 53.9 || glyph.X+glyph.W > 558.1 || glyph.Y < 53.9 || glyph.Y > 738.1 {
				return "", errClippedResume
			}
		}
		pageLinks, err := readPageLinks(page, glyphs)
		if err != nil {
			return "", err
		}
		links = append(links, pageLinks...)
		text, err := page.GetPlainText(nil)
		if err != nil {
			return "", err
		}
		pages = append(pages, text)
	}
	if !slices.Equal(links, expectedLinks) {
		return "", errors.New("PDF links differ from the visible résumé addresses")
	}
	return strings.Join(pages, "\n"), nil
}

const wordNamespace = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"

func extractResumeWord(data []byte) (string, error) {
	doc, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	file, err := doc.Open("word/document.xml")
	if err != nil {
		return "", err
	}
	defer file.Close()
	reader := xml.NewDecoder(file)
	var text strings.Builder
	inBody, inParagraph := false, false
	for {
		token, err := reader.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		switch el := token.(type) {
		case xml.StartElement:
			if el.Name.Space != wordNamespace {
				continue
			}
			switch el.Name.Local {
			case "body":
				inBody = true
			case "p":
				inParagraph = inBody
			case "t":
				if !inParagraph {
					continue
				}
				var s string
				if err := reader.DecodeElement(&s, &el); err != nil {
					return "", err
				}
				text.WriteString(s)
			case "tab", "br":
				if inParagraph {
					text.WriteByte(' ')
				}
			case "hyperlink", "fldSimple", "fldChar", "instrText":
				return "", fmt.Errorf("Word résumé contains a %s element. Use ordinary text for consistent extraction", el.Name.Local)
			case "tbl", "txbxContent", "drawing", "pict", "vanish", "headerReference", "footerReference":
				return "", fmt.Errorf("unsupported Word layout element %s", el.Name.Local)
			case "cols":
				for _, attr := range el.Attr {
					if attr.Name.Local == "num" && attr.Value != "1" {
						return "", errors.New("Word document uses multiple columns")
					}
				}
			}
		case xml.EndElement:
			if el.Name.Space == wordNamespace && el.Name.Local == "p" && inParagraph {
				text.WriteByte('\n')
				inParagraph = false
			}
			if el.Name.Space == wordNamespace && el.Name.Local == "body" {
				inBody = false
			}
		}
	}
	return text.String(), nil
}

// Section labels are intentionally capitalized by both renderers. Everything
// else is compared as printed, normalizing only bullets and whitespace.
func expectedResumeText(text string) string {
	var lines []string
	for _, line := range resumeDisplayLines(text) {
		lines = append(lines, line.Text)
	}
	return comparableResume(strings.Join(lines, "\n"))
}

// Check field boundaries as well as words. Each project name and employment
// field must occupy its own extracted text record, allowing internal wrapping.
func verifyResumeFieldBlocks(text, extracted string) error {
	_, err := inspectResumeFieldBlocks(text, extracted, "pdf")
	return err
}

func inspectResumeFieldBlocks(text, extracted, format string) ([]wrappedResumeField, error) {
	wrapped := []wrappedResumeField{}
	remaining := extracted
	lines := resumeDisplayLines(text)
	for i, l := range lines {
		var block []resumeLine
		switch {
		case l.Kind == "roleTitle" && i+1 < len(lines) && lines[i+1].Kind == "roleEmployer":
			block = lines[i : i+2]
			if i+2 < len(lines) && lines[i+2].Kind == "roleDates" {
				block = lines[i : i+3]
			}
		case l.Kind == "skillGroup":
			block = lines[i : i+1]
		case l.Kind == "educationSchool":
			_, last := educationRecordAt(lines, i)
			block = lines[i : last+1]
		case l.Kind == "projectTitle" && i+1 < len(lines) && lines[i+1].Kind == "projectDetails":
			block = lines[i : i+2]
		default:
			continue
		}
		var parts []string
		for _, field := range block {
			words := strings.Fields(field.Text)
			for j, w := range words {
				words[j] = regexp.QuoteMeta(w)
			}
			part := strings.Join(words, `\s+`)
			if field.Kind == "skillGroup" {
				part = `[•*-]\s+` + part
			} else if field.Kind == "educationCoursework" {
				part = `(?:[•*-]\s+)?` + part
			}
			parts = append(parts, "("+part+")")
		}
		pattern := `(?m)^[ \t]*` + strings.Join(parts, `[ \t]*\r?\n\s*`) + `[ \t]*$`
		indices := regexp.MustCompile(pattern).FindStringSubmatchIndex(remaining)
		if indices == nil {
			if l.Kind == "skillGroup" {
				return nil, errors.New("a skills row lost its group boundary in the export")
			}
			if l.Kind == "educationSchool" {
				return nil, errors.New("a school, program or education date lost its separate line in the export")
			}
			if l.Kind == "projectTitle" {
				return nil, errors.New("a project name was merged with its link or other details in the export")
			}
			return nil, errors.New("a job title, employer or date range lost its separate line in the export")
		}
		for j, field := range block {
			var label string
			switch field.Kind {
			case "roleTitle":
				label = "Job title"
			case "roleEmployer":
				label = "Employer"
			case "educationSchool":
				label = "School"
			case "educationProgram":
				label = "Program"
			default:
				continue
			}
			value := remaining[indices[2+2*j]:indices[3+2*j]]
			if !strings.ContainsAny(value, "\r\n") {
				continue
			}
			if format == "docx" {
				return nil, fmt.Errorf("the Word %s field spans multiple paragraphs", strings.ToLower(label))
			}
			wrapped = append(wrapped, wrappedResumeField{label, field.Text})
		}
		// Repeated titles, employers and dates must match their own occurrence.
		remaining = remaining[indices[1]:]
	}
	return wrapped, nil
}

func verifyResumeFile(text, format string, data []byte, onePage bool) (string, error) {
	body, _, err := inspectResumeFile(text, format, data, onePage)
	return body, err
}

func inspectResumeFile(text, format string, data []byte, onePage bool) (string, []wrappedResumeField, error) {
	if len(data) > resumeParseSizeLimit {
		return "", nil, errors.New("the exported résumé exceeds the 2.5 MB parsing limit")
	}
	var extracted string
	var err error
	switch format {
	case "pdf":
		extracted, err = extractResumePDF(data, onePage, expectedResumeLinks(text))
	case "docx":
		extracted, err = extractResumeWord(data)
	default:
		return "", nil, errors.New("unsupported résumé format")
	}
	if err != nil {
		return "", nil, fmt.Errorf("read exported %s: %w", format, err)
	}
	expected := expectedResumeText(text)
	if expected == "" || comparableResume(extracted) != expected {
		return "", nil, fmt.Errorf("the exported %s changed text or reading order", format)
	}
	wrapped, err := inspectResumeFieldBlocks(text, extracted, format)
	if err != nil {
		return "", nil, err
	}
	return strings.TrimSpace(extracted), wrapped, nil
}

func verifyResumeExports(text string, pdf, doc, plain []byte, onePage bool) (string, *exportParseCheck, error) {
	extracted, wrapped, err := inspectResumeFile(text, "pdf", pdf, onePage)
	if err != nil {
		return "", nil, err
	}
	if _, err = verifyResumeFile(text, "docx", doc, onePage); err != nil {
		return "", nil, err
	}
	if len(plain) > resumeParseSizeLimit || comparableResume(string(plain)) != comparableResume(extracted) {
		return "", nil, errors.New("the plain-text export differs from the reviewed PDF or exceeds the parsing limit")
	}
	education, employment := []wrappedResumeField{}, []wrappedResumeField{}
	for _, f := range wrapped {
		if f.Label == "School" || f.Label == "Program" {
			education = append(education, f)
		} else {
			employment = append(employment, f)
		}
	}
	return extracted, &exportParseCheck{
		WrappedEducation: education, WrappedEmployment: employment, PDFBytes: len(pdf), DOCXBytes: len(doc), TextBytes: len(plain), PDFLinks: len(expectedResumeLinks(text)),
		DOCXSHA: fmt.Sprintf("%x", sha256.Sum256(doc)), TextSHA: fmt.Sprintf("%x", sha256.Sum256(plain)),
	}, nil
}
