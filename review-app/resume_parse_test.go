package main

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

const parseFixture = "Zoë Švec\nSENIOR SOFTWARE ENGINEER\nBrno | zoe@example.test | +420 601 234 567\nSUMMARY\nBuilds search tools.\nWORK EXPERIENCE\nEngineer, Œuvre Labs | Apr 2021 – Present\n- Implemented C++ and C# lookup for .NET.\nSKILLS\nLanguages: C++, C#"

func TestExportParsersPreserveFieldsAndClarity(t *testing.T) {
	text := parseFixture
	parsed := parseResume(text)
	if parsed[1].Kind != "headline" || parsed[2].Kind != "contact" {
		t.Fatal(parsed[:3])
	}
	files, err := buildResumeFiles("Zoë", text)
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"pdf", "docx"} {
		got, err := verifyResumeFile(text, format, files["."+format], true)
		if err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"Zoë Švec", "SENIOR SOFTWARE ENGINEER", "+420 601 234 567", "Œuvre Labs", "Apr 2021 – Present", "C++", "C#", ".NET"} {
			if !strings.Contains(got, field) {
				t.Errorf("%s lost %q", format, field)
			}
		}
	}
	s, _ := pipelineFixture()
	input := strings.Replace(text, "- Implemented", "- Responsible for implementing", 1)
	check := checkResume(input, s.Profile, "", "")
	if !strings.Contains(strings.Join(check.Warnings, " "), "specific contribution") {
		t.Fatal(check.Warnings)
	}
	if strings.Contains(strings.Join(check.Warnings, " "), "phone number") {
		t.Fatal("misread international phone")
	}
	if strings.Contains(strings.Join(checkResume(text, s.Profile, "", "").Warnings, " "), "specific contribution") {
		t.Fatal("flagged a concrete bullet")
	}
}

func TestWordVerificationRejectsParserDependentLinks(t *testing.T) {
	for _, content := range []string{
		`<w:hyperlink><w:r><w:t>site.example.test</w:t></w:r></w:hyperlink>`,
		`<w:fldSimple w:instr="HYPERLINK site.example.test"><w:r><w:t>site.example.test</w:t></w:r></w:fldSimple>`,
		`<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>HYPERLINK site.example.test</w:instrText></w:r>`,
	} {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		part, err := z.Create("word/document.xml")
		if err != nil {
			t.Fatal(err)
		}
		_, err = part.Write([]byte(`<w:document xmlns:w="` + wordNamespace + `"><w:body><w:p>` + content + `</w:p></w:body></w:document>`))
		if err != nil {
			t.Fatal(err)
		}
		if err = z.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err = extractResumeWord(b.Bytes()); err == nil || !strings.Contains(err.Error(), "ordinary text") {
			t.Fatal("missed parser-dependent Word link", err)
		}
	}
}

func TestEmploymentFieldsRemainSeparate(t *testing.T) {
	parts := splitEmploymentHeading("Engineer, Applied Systems, Harbor, Inc. | Feb 2022 – Present", "Harbor, Inc.")
	if len(parts) != 3 || parts[0].Text != "Engineer, Applied Systems" || parts[1].Text != "Harbor, Inc." {
		t.Fatal(parts)
	}
	team := splitEmploymentHeading("Software Engineer, Example (Orders, Shipping) | Feb 2022 – Present", "")
	if len(team) != 3 || team[1].Text != "Example (Orders, Shipping)" {
		t.Fatal(team)
	}
	if ambiguous := splitEmploymentHeading("Engineer, Applied Systems, Harbor, Inc. | Feb 2022 – Present", ""); ambiguous != nil {
		t.Fatal("guessed ambiguous employer", ambiguous)
	}
	text := "Morgan Reed\nSUMMARY\nBuilds APIs.\nEXPERIENCE\nSenior Software Engineer\nMaple Dispatch\nFeb 2022 – Present\n- Built a Go API."
	if err := verifyResumeFieldBlocks(text, strings.Replace(text, "Senior Software Engineer\nMaple Dispatch", "Senior Software Engineer Maple Dispatch", 1)); err == nil {
		t.Fatal("accepted merged employment fields")
	}
	if err := verifyResumeFieldBlocks(text, strings.Replace(text, "Senior Software Engineer", "Senior Software\nEngineer", 1)); err != nil {
		t.Fatal("rejected a wrapped job title", err)
	}
}

func TestProjectFieldsSurvivePDFAndWord(t *testing.T) {
	text := parseFixture + "\nPROJECTS\nLedger (Prototype) | 2024 | https://portfolio.test/ledger\n- Built a replay tool.\nRoute Index (https://portfolio.test/index)\n- Indexed delivery routes."
	files, err := buildResumeFiles("Zoë", text)
	if err != nil {
		t.Fatal(err)
	}
	plain := string(files[".txt"])
	if resumePlainText(plain) != resumePlainText(text) || !strings.Contains(plain, "Route Index\r\n  https://portfolio.test/index") {
		t.Fatal("project link lost its plain-text field")
	}
	for _, format := range []string{"pdf", "docx"} {
		got, err := verifyResumeFile(plain, format, files["."+format], true)
		if err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"Ledger (Prototype)", "2024 | https://portfolio.test/ledger", "Route Index", "https://portfolio.test/index"} {
			if !strings.Contains(got, "\n"+field+"\n") {
				t.Errorf("%s lost field %q", format, field)
			}
		}
		merged := strings.ReplaceAll(got, "Route Index\n", "Route Index ")
		if err := verifyResumeFieldBlocks(text, merged); err == nil {
			t.Fatal("accepted a project link merged into the name")
		}
	}
}

func TestExportVerificationFailureModes(t *testing.T) {
	original := "Renée Dupont\nEngineer | Platform\nrenee@example.test\nSummary:\nBuilds systems.\nWork Experience:\nEngineer, Acme | Mar 2022 – Present\n- Wrote C++ code.\nSkills:\nTools: C++, Go"
	files, err := buildResumeFiles("Renée", original)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(original, "C++ code", "C# code", 1)
	for _, format := range []string{"pdf", "docx"} {
		if _, err := verifyResumeFile(changed, format, files["."+format], false); err == nil {
			t.Fatal("missed altered technical term in", format)
		}
		if _, err := verifyResumeFile(original, format, make([]byte, resumeParseSizeLimit+1), false); err == nil {
			t.Fatal("accepted oversized", format)
		}
	}
	badLink := strings.Replace(original, "renee@example.test", "renee@example.test | https://example.test/"+strings.Repeat("W", 120), 1)
	clipped, err := resumePDF(badLink, "Test", "Renée")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifyResumeFile(badLink, "pdf", clipped, true); err == nil {
		t.Fatal("allowed clipped text")
	}
	longName := strings.Replace(original, "Renée Dupont", strings.Repeat("Michelle ", 18)+"Dupont", 1)
	if _, err := buildResumeFiles("Michelle", longName); err != nil {
		t.Fatal("lost long name:", err)
	}
	// A bold label is wider than regular text. Exercise near-margin skill
	// lines so wrapping uses the actual first-line label width.
	for n := 65; n < 100; n++ {
		source := original + "\nObservability infrastructure: " + strings.Repeat("m ", n)
		if _, err := buildResumeFiles("Renée", source); err != nil {
			t.Fatalf("skill label overflow for %d items: %v", n, err)
		}
	}
	var zipped bytes.Buffer
	z := zip.NewWriter(&zipped)
	w, _ := z.Create("word/document.xml")
	w.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:tbl/></w:body></w:document>`))
	z.Close()
	if _, err := extractResumeWord(zipped.Bytes()); err == nil {
		t.Fatal("accepted a table layout")
	}
	long := original + strings.Repeat("\n- Documented a separate technical process.", 95)
	dense, err := buildResumeFiles("Renée", long)
	if err != nil {
		t.Fatal("manual multipage résumé:", err)
	}
	if _, err := verifyResumeFile(long, "pdf", dense[".pdf"], true); err == nil {
		t.Fatal("approved multipage PDF in single-page generator")
	}
}
