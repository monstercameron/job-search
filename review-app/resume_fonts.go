package main

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode"

	"codeberg.org/go-pdf/fpdf"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/text/unicode/norm"
)

// The embedded fonts cover left-to-right scripts for which individual glyphs
// can be positioned directly. Check coverage before the PDF library subsets
// them. A ToUnicode map alone does not prove the font can draw a character.
//
//go:embed assets/resume-fonts/fallback.ttf.gz
var compressedResumeFallback []byte

type resumeFace struct {
	name string
	data []byte
	font *sfnt.Font
}

func parseResumeFace(name string, data []byte) *resumeFace {
	f, err := sfnt.Parse(data)
	if err != nil {
		panic("invalid embedded résumé font: " + name)
	}
	return &resumeFace{name, data, f}
}

var regularResumeFace = sync.OnceValue(func() *resumeFace { return parseResumeFace("GoRegular", goregular.TTF) })
var boldResumeFace = sync.OnceValue(func() *resumeFace { return parseResumeFace("GoBold", gobold.TTF) })
var fallbackResumeFace = sync.OnceValue(func() *resumeFace {
	reader, err := gzip.NewReader(bytes.NewReader(compressedResumeFallback))
	if err != nil {
		panic("invalid compressed résumé font")
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		panic("unreadable compressed résumé font")
	}
	return parseResumeFace("ResumeFallback", data)
})

func needsUnicodeFont(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool { return !winAnsiRune(r) })
}

func (face *resumeFace) covers(r rune) bool {
	id, err := face.font.GlyphIndex(nil, r)
	return id != 0 && err == nil && !unicode.IsControl(r) && !unicode.IsMark(r)
}

func embeddedFace(text string, bold bool) *resumeFace {
	face := regularResumeFace()
	if bold {
		face = boldResumeFace()
	}
	for _, r := range text {
		if !face.covers(r) {
			return fallbackResumeFace()
		}
	}
	return face
}

func (face *resumeFace) width(text string, size float64) float64 {
	var b sfnt.Buffer
	units := 0
	for _, r := range text {
		glyph, _ := face.font.GlyphIndex(&b, r)
		advance, _ := face.font.GlyphAdvance(&b, glyph, fixed.I(1000), font.HintingNone)
		units += advance.Round()
	}
	return float64(units) * size / 1000
}

func fontCoverageError(r rune) error {
	return fmt.Errorf("the PDF fonts cannot render %q (U+%04X) in this spelling", r, r)
}

func unsupportedResumeRune(text string) (rune, bool) {
	for _, r := range norm.NFC.String(text) {
		if r == '\r' || r == '\n' || r == '\t' || winAnsiRune(r) {
			continue
		}
		if !regularResumeFace().covers(r) && !fallbackResumeFace().covers(r) {
			return r, true
		}
	}
	return 0, false
}

func embeddedResumePDF(pages [][]pdfDraw, title, author string) ([]byte, error) {
	pdf := fpdf.New("P", "pt", "Letter", "")
	pdf.SetTitle(norm.NFC.String(title), true)
	pdf.SetAuthor(norm.NFC.String(author), true)
	pdf.SetCreator("Job review", false)
	pdf.SetAutoPageBreak(false, 0)
	loaded := make(map[string]bool)
	toWinAnsi := pdf.UnicodeTranslatorFromDescriptor("")
	for _, page := range pages {
		pdf.AddPage()
		for _, d := range page {
			if d.ruleEnd != 0 {
				pdf.SetLineWidth(0.6)
				pdf.Line(d.x, 792-d.y, d.ruleEnd, 792-d.y)
				continue
			}
			value := d.text
			simulateBold := false
			if needsUnicodeFont(value) {
				if bad, found := unsupportedResumeRune(value); found {
					return nil, fontCoverageError(bad)
				}
				face := embeddedFace(value, d.bold)
				family := face.name
				simulateBold = d.bold && face != boldResumeFace()
				if simulateBold {
					family += "Bold"
				}
				if !loaded[family] {
					pdf.AddUTF8FontFromBytes(family, "", face.data)
					loaded[family] = true
				}
				pdf.SetFont(family, "", d.size)
			} else {
				style := ""
				if d.bold {
					style = "B"
				}
				pdf.SetFont("Helvetica", style, d.size)
				value = toWinAnsi(value)
			}
			if err := pdf.Error(); err != nil {
				return nil, fmt.Errorf("load PDF font: %w", err)
			}
			// The library reads the actual embedded font's advance widths.
			// Check every run, including symbols at the end of an unbroken URL.
			if d.x < 53.9 || d.x+pdf.GetStringWidth(value) > 558.1 || d.y < 53.9 || d.y > 738.1 {
				return nil, errClippedResume
			}
			if simulateBold {
				pdf.SetLineWidth(d.size * 0.022)
				pdf.SetTextRenderingMode(2)
			}
			x := d.x
			if d.listStart {
				marker := "•"
				if !needsUnicodeFont(d.text) {
					marker = toWinAnsi(marker)
				}
				pdf.RawWriteStr(pdfListMarkerSpan)
				pdf.Text(x, 792-d.y, marker)
				pdf.RawWriteStr("EMC")
				x += pdf.GetStringWidth(marker)
				value = strings.TrimPrefix(value, marker)
			}
			pdf.Text(x, 792-d.y, value)
			width := func(s string) float64 {
				if !needsUnicodeFont(d.text) {
					s = toWinAnsi(s)
				}
				return pdf.GetStringWidth(s)
			}
			for _, a := range d.linkBoxes(width) {
				pdf.LinkString(a.left, 792-a.top, a.right-a.left, a.top-a.bottom, a.target)
			}
			if simulateBold {
				pdf.SetTextRenderingMode(0)
			}
		}
	}
	var out bytes.Buffer
	if err := pdf.Output(&out); err != nil {
		return nil, fmt.Errorf("export embedded PDF: %w", err)
	}
	// A Span carrying ActualText requires PDF 1.5. fpdf starts at 1.3
	// and may already have selected a newer version. The fixed-width header
	// change preserves every object offset in the cross-reference table.
	data := out.Bytes()
	if bytes.HasPrefix(data, []byte("%PDF-1.3")) || bytes.HasPrefix(data, []byte("%PDF-1.4")) {
		copy(data, resumePDFHeader)
	}
	return data, nil
}
