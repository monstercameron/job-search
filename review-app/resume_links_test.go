package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestResumeWebAddresses(t *testing.T) {
	for visible, want := range map[string]string{
		"www.example.test/work":                             "https://www.example.test/work",
		"https://portfolio.test:8443/a(b)?a=a%20b&v=2#work": "https://portfolio.test:8443/a(b)?a=a%20b&v=2#work",
		"https://café.test/résumé?label=été#résumé":         "https://xn--caf-dma.test/r%C3%A9sum%C3%A9?label=%C3%A9t%C3%A9#r%C3%A9sum%C3%A9",
		"https://[2001:db8::1]:8080/work":                   "https://[2001:db8::1]:8080/work",
		"candidate@site.test":                               "", "https://name@site.test/x": "", "ftp://site.test/x": "", "file:///sample.docx": "", "//site.test/x": "", "2024.01": "", "Node.js": "", "https://site.test/%Q1": "", "https://site.test/?v=%xy": "",
	} {
		if got := webLinkTarget(visible); got != want {
			t.Errorf("%q: %q, want %q", visible, got, want)
		}
	}
}

func TestContactDomainsAndProfessionalHeadlines(t *testing.T) {
	for _, text := range []string{"folio-example.design", "example.github.io", "Portfolio:folio-example.ai", "Website: asp.net", "café-example.fr", "GitHub: https://user.example.test"} {
		if !isResumeContactLine(text) || len(resumeWebLinks(text)) != 1 {
			t.Errorf("missed contact %q", text)
		}
	}
	for _, text := range []string{"ASP.NET Developer", "Engineer | ASP.NET", "ASP.NET/C# Developer", "Software engineer working on example.com services", "Node.js", "2024.01"} {
		if isResumeContactLine(text) {
			t.Errorf("professional text classified as contact: %q", text)
		}
	}
	if title, details := projectFields("Service (ASP.NET)"); title != "Service (ASP.NET)" || details != "" {
		t.Fatal("technology qualifier treated as an address")
	}
	const field = "Portfolio:folio-example.design"
	links := resumeWebLinks(field)
	if len(links) != 1 || field[links[0].start:links[0].end] != "folio-example.design" {
		t.Fatal("link included its field label", links)
	}
}

func TestPortfolioURLsStayLocalFromSourceThroughReview(t *testing.T) {
	for _, source := range []struct{ website, project, projectTarget string }{
		{"folio-example.ai", "maple-example.design", "https://maple-example.design"},
		{"writer-example.github.io", "café-example.fr/études", "https://xn--caf-example-dbb.fr/%C3%A9tudes"},
	} {
		s, d := pipelineFixture()
		p := s.Profile
		p.Projects[0].URL = source.project
		base := "Sam Example\nASP.NET Developer\nsam@example.test\n" + source.website + "\nPROJECTS\nShelf Index (" + source.project + ")\n- Built a catalog in SQLite."
		s = buildPipelineSource(p, base, s.Brief.Posting, nil)
		payload, _ := json.Marshal(s.Brief)
		if !slices.Contains(s.Header, source.website) || slices.Contains(s.Header, "ASP.NET Developer") || strings.Contains(string(payload), source.project) || strings.Contains(string(payload), source.website) {
			t.Fatal("source contact and evidence crossed fields")
		}
		text, issues := composeDraft(s, d)
		if len(issues) > 0 {
			t.Fatal(issues)
		}
		files, err := buildResumeFiles(s.Header[0], text)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"https://" + source.website, source.projectTarget}
		body, err := extractResumePDF(files[".pdf"], true, want)
		if err != nil {
			t.Fatal(err)
		}
		word, err := extractResumeWord(files[".docx"])
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range []string{body, word, string(files[".txt"])} {
			if !strings.Contains(v, source.website) || !strings.Contains(v, source.project) || strings.Contains(v, "ASP.NET Developer") {
				t.Fatal("export lost a printed address or repeated the old headline")
			}
		}
		body, err = reviewerPDFBody(text, body)
		if err != nil {
			t.Fatal(err)
		}
		body = s.reviewerText(body)
		if strings.Contains(body, source.project) || strings.Contains(body, source.website) {
			t.Fatal("review input included a local address")
		}
	}
}

func TestASCIIWebAddressesPreserveProseDestinationsAndReviewPrivacy(t *testing.T) {
	if got := asciiResumeLinks("Portfolio:café-example.fr/e\u0301tudes"); got != "Portfolio:https://xn--caf-example-dbb.fr/%C3%A9tudes" {
		t.Fatal("converted address differs from the original PDF destination", got)
	}
	s, d := pipelineFixture()
	p := s.Profile
	p.F["location"] = "Montréal"
	p.F["website"] = "café-example.fr"
	p.Projects[0].URL = "https://café-example.fr/études?nom=été#résumé"
	s = buildPipelineSource(p, "", s.Brief.Posting, nil)
	original, issues := composeDraft(s, d)
	if len(issues) != 0 {
		t.Fatal(issues)
	}
	want := expectedResumeLinks(original)
	if len(want) != 2 {
		t.Fatal(want)
	}
	s.useASCIIWebAddresses()
	text, issues := composeDraft(s, d)
	if len(issues) != 0 || !strings.Contains(text, "Montréal") || strings.Contains(text, "café-example") || !slices.Equal(expectedResumeLinks(text), want) {
		t.Fatal("address conversion changed prose or destinations", issues)
	}
	files, err := buildResumeFiles(s.Header[0], text)
	if err != nil {
		t.Fatal(err)
	}
	body, err := extractResumePDF(files[".pdf"], true, want)
	if err != nil {
		t.Fatal(err)
	}
	body, err = reviewerPDFBody(text, body)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s.reviewerText(body), "xn--") {
		t.Fatal("encoded address reached the reviewer")
	}
	if !strings.Contains(original, "café-example.fr/études") || !strings.Contains(text, "/%C3%A9tudes?nom=%C3%A9t%C3%A9#r%C3%A9sum%C3%A9") {
		t.Fatal("printable international address or its destination was lost")
	}
}

func TestResumePDFLinkTargetsAndRectangles(t *testing.T) {
	for _, tc := range []struct{ name, city string }{
		{"Morgan Example", "Raleigh"},
		{"Łukasz Example", "東京"},
	} {
		source := fmt.Sprintf("%s\nSoftware Engineer\n%s | contact@example.test | github.com/example | https://portfolio.test/work\n\nEXPERIENCE\nDeveloper | Example Lab | 2023 – Present\n- Documented the example.test service.\n\nPROJECTS\nFocus Ledger | 2024 | https://café.test/résumé?label=été#work\n- Tested keyboard focus after a page update.\n", tc.name, tc.city)
		output, err := buildResumeFiles(tc.name, source)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		want := []string{"https://github.com/example", "https://portfolio.test/work", "https://xn--caf-dma.test/r%C3%A9sum%C3%A9?label=%C3%A9t%C3%A9#work"}
		if !slices.Equal(want, expectedResumeLinks(source)) {
			t.Fatal(expectedResumeLinks(source))
		}
		if _, err := extractResumePDF(output[".pdf"], true, want); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(output[".txt"]), "xn--") {
			t.Fatal("target encoding leaked into display text")
		}
	}
	const dest = "https://portfolio.test/item"
	source := "Alex Example\nalex@example.test | " + dest + "\n\nPROJECTS\nOne | example.test/one\n- Prepared a guide.\n"
	pdf, err := resumePDF(source, "Example", "Alex")
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"/URI (" + dest + ")", "/URI (https://portfolio.test/evil)"}, {"/Subtype /Link", "/Subtype /Text"}} {
		damaged := bytes.Replace(pdf, []byte(pair[0]), []byte(pair[1]), 1)
		if bytes.Equal(damaged, pdf) {
			t.Fatal("fixture does not contain target")
		}
		if _, err := extractResumePDF(damaged, true, expectedResumeLinks(source)); err == nil {
			t.Fatal("unverified link passed")
		}
	}
	misplaced := bytes.Clone(pdf)
	start := bytes.Index(misplaced, []byte("/Rect ["))
	if start < 0 {
		t.Fatal("fixture has no clickable area")
	}
	end := bytes.IndexByte(misplaced[start:], ']')
	if end < 0 {
		t.Fatal("invalid link rectangle")
	}
	for i := start; i < start+end; i++ {
		if misplaced[i] >= '0' && misplaced[i] <= '9' {
			misplaced[i] = '0'
		}
	}
	if _, err := extractResumePDF(misplaced, true, expectedResumeLinks(source)); err == nil {
		t.Fatal("link outside its printed address passed")
	}
	many := source + strings.Repeat("- Prepared a keyboard navigation guide for the support team.\n", 95) + "\nPROJECTS\nTwo | example.test/two\n- Built a tool.\n"
	files, err := buildResumeFiles("Alex", many)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := extractResumePDF(files[".pdf"], false, expectedResumeLinks(many)); err != nil {
		t.Fatal(err)
	}
}
