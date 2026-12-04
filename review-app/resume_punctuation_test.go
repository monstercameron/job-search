package main

import (
	"bytes"
	"strings"
	"testing"

	pdfreader "github.com/ledongthuc/pdf"
)

func TestPDFListReplacementCoversGeneratedMarkers(t *testing.T) {
	for _, tc := range []struct{ name, bullet string }{
		{"Alex Example", "Measured 10–20% gains and recorded the • symbol."},
		{"Łukasz Example", "Measured 10–20% gains and recorded the • symbol."},
		{"李明", "Reviewed 測定 results and recorded the • symbol."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := tc.name + "\nalex@example.test\nEXPERIENCE\nSystems Engineer\nElm Logistics\n2020 - Present\n- " + tc.bullet + "\nSKILLS\n- Languages: Go"
			files, err := buildResumeFiles(tc.name, source)
			if err != nil {
				t.Fatal(err)
			}
			data := files[".pdf"]
			if !bytes.HasPrefix(data, []byte("%PDF-1.5")) {
				t.Fatal("PDF header predates marked-content replacement text")
			}
			doc, err := pdfreader.NewReader(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			var markerCount int
			inLabel, drewMarker := false, false
			pdfreader.Interpret(doc.Page(1).V.Key("Contents"), func(stack *pdfreader.Stack, op string) {
				switch op {
				case "BDC":
					props := stack.Pop()
					tag := stack.Pop()
					if inLabel || props.Key("ActualText").RawString() != "-" || tag.Name() != "Span" {
						t.Fatal("unexpected replacement text")
					}
					inLabel, drewMarker = true, false
				case "Tj":
					glyph := stack.Pop().RawString()
					if inLabel {
						// One glyph in either WinAnsi or the embedded Unicode font.
						if drewMarker || (glyph != "\x95" && glyph != "\x20\x22") {
							t.Fatalf("replacement covers more than the list marker: %x", []byte(glyph))
						}
						drewMarker = true
					}
				case "EMC":
					if !inLabel || !drewMarker {
						t.Fatal("empty or unbalanced replacement span")
					}
					markerCount++
					inLabel = false
				}
			})
			if inLabel || markerCount != 2 {
				t.Fatal("expected two generated list labels", markerCount)
			}
			word, err := extractResumeWord(files[".docx"])
			if err != nil || !strings.Contains(word, "- "+tc.bullet+"\n") || !strings.Contains(word, "- Languages: Go") {
				t.Fatal("Word must preserve content punctuation and readable list labels", err)
			}
		})
	}
}

func TestDatePunctuationStaysWithinDateFields(t *testing.T) {
	const heading = "Tools – North | 2019–2022 | https://example.test/2019–2022"
	if got := portableHeadingDates(heading); got != "Tools – North | 2019 - 2022 | https://example.test/2019–2022" {
		t.Fatal(got)
	}
	for _, tc := range []struct{ src, want string }{
		{"2020-01—Present", "2020-01 - Present"},
		{"Sep 2022 – Expected May 2028", "Sep 2022 - Expected May 2028"},
		{"Feb 2024", "Feb 2024"},
		{"10–20%", "10–20%"},
		{"Seasonal – regional", "Seasonal – regional"},
	} {
		if got := portableResumeDate(tc.src); got != tc.want {
			t.Errorf("%q produced %q", tc.src, got)
		}
	}
}
