package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
)

func TestInternationalNamesInUploadFiles(t *testing.T) {
	for _, name := range []string{"Nguyễn Thị Hồng", norm.NFD.String("Trần Đặng Phương"), "Ọlá Adé", "Ḥasan Ṣāliḥ", "Ἀλέξανδρος", "Әлихан Нұрлан", "Łukasz Dąbrowski", "Ελένη Αντωνίου", "Ніна Коваль", "Zoe\u0308 C\u030Cerna\u0301", "李明", "佐藤みどり", "김민준", "Anne-Marie O’Neil"} {
		t.Run(name, func(t *testing.T) {
			source := strings.Replace(parseFixture, "Zoë Švec", name, 1)
			source = strings.Replace(source, "Œuvre Labs", "Łódź 研究所", 1)
			source = strings.Replace(source, "lookup", "Δt lookup", 1)
			source += "\nPROJECTS\n測定ツール | 2025\n- Compared measurements."
			files, err := buildResumeFiles(name, source)
			if err != nil {
				t.Fatal(err)
			}
			plain := string(files[".txt"])
			if resumePlainText(plain) != resumePlainText(source) {
				t.Fatal("round trip changed the text")
			}
			for _, format := range []string{"pdf", "docx"} {
				actual, err := verifyResumeFile(source, format, files["."+format], true)
				if err != nil {
					t.Fatal(err)
				}
				before, after, ok := strings.Cut(actual, "\nSUMMARY\n")
				if !ok || !strings.HasPrefix(before, norm.NFC.String(name)+"\n") || strings.Contains(before, "SOFTWARE ENGINEER") || !strings.HasPrefix(strings.TrimSpace(after), "SENIOR SOFTWARE ENGINEER\n") {
					t.Fatalf("unexpected %s header %q and start %q", format, before, string([]rune(after)[:min(len([]rune(after)), 80)]))
				}
				for _, field := range []string{"Łódź 研究所", "測定ツール", "Δt"} {
					if !strings.Contains(actual, field) {
						t.Fatalf("%s lost %s", format, field)
					}
				}
			}
		})
	}
}

func TestEmbeddedPDFRefusesMissingGlyphAndClipping(t *testing.T) {
	if _, err := buildResumeFiles("Name", strings.Replace(parseFixture, "Zoë Švec", "Name \U0001F9D1", 1)); err == nil || !strings.Contains(err.Error(), "U+1F9D1") {
		t.Fatal("unsupported glyph was not reported", err)
	}
	source := strings.Replace(parseFixture, "Zoë Švec", strings.Repeat("界", 50), 1)
	if _, err := buildResumeFiles("Name", source); !errors.Is(err, errClippedResume) {
		t.Fatal("accepted clipped text in an embedded font", err)
	}
}

func TestReviewSeesRelocatedHeadlineAndNoPrivateName(t *testing.T) {
	s, d := pipelineFixture()
	name := "Zoe\u0308 Černá"
	s.Profile.F["name"] = name
	s.Header[0] = norm.NFC.String(name)
	model := func(_ context.Context, role string, in, out any) error {
		input, _ := json.Marshal(in)
		if strings.Contains(norm.NFC.String(string(input)), norm.NFC.String(name)) {
			t.Fatal("name reached model")
		}
		if role == "opening_editor" {
			*out.(*openingDecision) = openingDecision{Choice: "headline_and_summary", Reason: "The summary connects this candidate’s work across roles."}
			return nil
		}
		if role == "writer" {
			*out.(*authoredDraft) = d
			return nil
		}
		if body := in.(map[string]any)["pdf_body"].(string); !strings.HasPrefix(body, "SUMMARY\nSoftware Engineer\n") || strings.Count(body, "Software Engineer") != 1 || strings.Contains(body, "sam@example") {
			t.Fatalf("reviewer header %q", body)
		}
		v := blindVerdict{Decision: "approve", Findings: []reviewFinding{}, Gaps: []string{}}
		if role == "hiring_reviewer" {
			v.Criteria = fixtureAssessments(s, in)
		}
		*out.(*blindVerdict) = v
		return nil
	}
	result, err := runWithIdenticalFirstDrafts(context.Background(), s, nil, nil, model)
	if err != nil || result.Report.Status != "approved" {
		t.Fatal("final review was not approved", err, result.Report)
	}
	verifyEncodingUploadSelection(t, result, norm.NFC.String(name))
	if s.scrub("Details for "+norm.NFC.String(name)) != "Details for [private]" {
		t.Fatal("canonically equivalent private name leaked")
	}
}

func TestLocationLikeSkillListStaysOutsideContactBlock(t *testing.T) {
	s, d := pipelineFixture()
	d.Lines[0].Text = "Senior Software Engineer | Go Services, REST APIs, and PostgreSQL"
	s.Header = []string{"Morgan Reed", "Raleigh, NC | morgan@example.test | +1 202-555-0142"}
	s.Profile.F["name"] = s.Header[0]
	body, problems := composeDraft(s, d)
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	lines := resumeDisplayLines(body)
	for i, l := range lines {
		if l.Text == d.Lines[0].Text && (i == 0 || lines[i-1].Kind != "heading" || lines[i-1].Text != "SUMMARY") {
			t.Fatal("headline remained in the contact block")
		}
	}
	files, err := buildResumeFiles(s.Header[0], body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(files[".txt"]), d.Lines[0].Text) {
		t.Fatal("lost the headline")
	}

}

func TestCanonicallyEquivalentSkillEvidence(t *testing.T) {
	const work = "Compared télédétection flood maps with depot coordinates."
	const group = "Knowledge of at least two of: Géocodage, Télédétection, SQL."
	body := "Nguyễn Thị Hồng\nGeospatial analyst\ngeo@example.test\nEXPERIENCE\nData Analyst\nDonnées Lâm Đồng\nJan 2020 - Dec 2023\n- " + work + "\nSKILLS\nMethods: géocodage"
	for _, input := range []string{body, norm.NFD.String(body)} {
		report := analyzeResume(input, norm.NFD.String("télédétection; "+group), "", ProfilePage{})
		if report.RequiredFound != 2 || report.RequiredTotal != 2 || report.Requirements[0].Lines[0].Line != work || report.Requirements[1].Count == nil || len(report.Requirements[1].Count.Matched) != 2 {
			t.Fatal(report)
		}
	}
	profile := ProfilePage{Experience: []ProfileEntry{{Title: "Analyste", Org: norm.NFD.String("Données Lâm Đồng"), Bullets: norm.NFD.String(work), OnResume: true}}}
	result := analyzeResume("Built depot tools.", "Télédétection", "", profile)
	if got := result.Requirements[0]; got.Status != "profile" || got.ProfileLines[0].Line != norm.NFD.String(work) {
		t.Fatal(got)
	}
	for _, tc := range []struct{ body, term string }{{"Géocodage", "Geocodage"}, {"Q\u0323", "Q"}, {"µm", "μm"}, {"C++", "C#"}} {
		if matchRequirement(evidenceLines(tc.body), tc.term).Found() {
			t.Errorf("different spellings matched: %q and %q", tc.body, tc.term)
		}
	}
	entry := ProfileEntry{Title: norm.NFD.String("Ingénieure"), Org: norm.NFD.String("Données Lâm Đồng")}
	parts := skillEmploymentFields(resumeLine{Kind: "text", Text: "Données Lâm Đồng"}, []ProfileEntry{entry})
	if len(parts) != 1 || parts[0].Kind != "roleEmployer" {
		t.Fatal(parts)
	}
	if !quotesStateSkillYears([]string{"Five years using géocodage."}, postingCriterion{Text: norm.NFD.String("géocodage"), Years: 5}) {
		t.Fatal("equivalent accent encoding lost the skill duration")
	}
}
