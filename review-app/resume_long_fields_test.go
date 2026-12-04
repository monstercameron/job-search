package main

import (
	"slices"
	"strings"
	"testing"
)

func TestLongEmploymentFieldsInVerifiedFiles(t *testing.T) {
	const nearTitle = "Senior Software Engineer for Multiregional Cold Chain Transportation Infrastructure and Operations"
	const nearCompany = "Northwestern Freight Transportation and Intermodal Distribution Services Cooperative of the Great Lakes"
	const longTitle = "Principal Engineer for Commercial Transportation Scheduling, National Fleet Operations and Cold Chain Reporting Systems"
	const longCompany = "International Cooperative for Refrigerated Distribution, Transportation Planning and Multiregional Freight Management Services"
	for _, tc := range []struct {
		title, company string
		wrapped        bool
	}{
		{"Dispatch Engineer", "Elm Logistics", false}, {nearTitle, nearCompany, false}, {longTitle, longCompany, true},
	} {
		text := strings.Join([]string{"Alex Example", "Dispatch Operations", "alex@example.test", "EXPERIENCE", tc.title, tc.company, "Feb 2020 – Dec 2023", "- Reviewed freight records.", "SKILLS", "- Tools: SQL"}, "\n")
		pages := layoutPDFWithType(text, 11.5, 16)
		if len(pages) != 1 {
			t.Fatal("fixture should fit one page")
		}
		pdf, e := encodeResumePDF(pages, "Example", "Example")
		if e != nil {
			t.Fatal(e)
		}
		word, e := resumeDOCX(text, "Example", "Example")
		if e != nil {
			t.Fatal(e)
		}
		_, report, e := verifyResumeExports(text, pdf, word, []byte(resumePlainText(text)+"\n"), true)
		if e != nil {
			t.Fatal(e)
		}
		var wanted []wrappedResumeField
		if tc.wrapped {
			wanted = []wrappedResumeField{{"Job title", tc.title}, {"Employer", tc.company}}
		}
		if !slices.Equal(report.WrappedEmployment, wanted) {
			t.Fatal(report.WrappedEmployment, wanted)
		}
		for _, field := range []struct {
			text      string
			preferred float64
			bold      bool
		}{{tc.title, 12, true}, {tc.company, 11.5, false}} {
			size := resumeFieldSize(field.text, field.preferred, 504, field.bold)
			if size < 10 || tc.wrapped && size != field.preferred {
				t.Fatal("unnecessary reduction or illegible field", size)
			}
			if tc.wrapped {
				continue
			}
			found := slices.ContainsFunc(pages[0], func(d pdfDraw) bool { return d.text == field.text && d.size == size && d.bold == field.bold })
			if !found || textWidth(field.text, size, field.bold) > 504 {
				t.Fatal("field did not fit in one line", field.text, size)
			}
			if size < field.preferred && textWidth(field.text, size+0.5, field.bold) <= 504 {
				t.Fatal("could have used larger type")
			}
		}
	}
}

func TestWrappedFieldChecksFollowRepeatedEntries(t *testing.T) {
	const group = "Senior Reporting Engineer\nMaple Dispatch\nJan 2020 – Dec 2023"
	text := "Alex Example\nalex@example.test\nEXPERIENCE\n" + group + "\n- Planned a route.\n" + group + "\n- Reviewed a shipment."
	second := strings.LastIndex(text, group)
	broken := text[:second] + strings.Replace(group, "Reporting Engineer", "Reporting\nEngineer", 1) + text[second+len(group):]
	fields, e := inspectResumeFieldBlocks(text, broken, "pdf")
	if e != nil || !slices.Equal(fields, []wrappedResumeField{{"Job title", "Senior Reporting Engineer"}}) {
		t.Fatal(fields, e)
	}
	if _, e := inspectResumeFieldBlocks(text, broken, "docx"); e == nil {
		t.Fatal("accepted a Word field split across paragraphs")
	}
	merged := text[:second] + strings.Replace(group, "Engineer\nMaple", "Engineer Maple", 1) + text[second+len(group):]
	if _, e := inspectResumeFieldBlocks(text, merged, "pdf"); e == nil {
		t.Fatal("first identical entry masked a merged field in the second entry")
	}
}
