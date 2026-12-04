package main

import (
	"slices"
	"strings"
	"testing"
)

func TestPreviewKeepsSignedQuantities(t *testing.T) {
	const source = "- -20 °C minimum"
	if got := comparePreview(source, "•-20 °C minimum"); got.Status != "match" {
		t.Fatalf("standalone bullet changed a signed quantity: %+v", got)
	}
	if got := comparePreview("- 20 °C minimum", "•-20 °C minimum"); got.Status != "different" {
		t.Fatal("an added minus sign went undetected")
	}
}

func TestPreviewDetectsEncodingAcrossBrokenWord(t *testing.T) {
	// The UTF-8 bytes of ą become Ä and a NEL when read as Latin-1.
	got := comparePreview("Dąbrowski", "DÄ\u0085browski")
	if !got.Encoding || got.Status != "different" {
		t.Fatal(got)
	}
}

func TestEmployerPreview(t *testing.T) {
	const source = "Renée Reed\nSUMMARY\n- Built C++ for R&D.\nGo\n"
	for _, tc := range []struct {
		name, observed, status string
		missing                int
		encoding, entities     bool
	}{
		{"wrap and accents", "Rene\u0301e Reed\nSUMMARY\n• Built C++\nfor R&D.\nGo", "match", 0, false, false},
		{"broken index", "RenÃ©e Reed\nSUMMARY\nBuilt C++ for R&amp;D.\nGo", "different", 2, true, true},
		{"lost punctuation and embedded word", "Renée Reed\nSUMMARY\nBuilt C for R&D.\nGolang", "different", 2, false, false},
		{"reordered", "Go\nRenée Reed\nSUMMARY\nBuilt C++ for R&D.", "different", 0, false, false},
		{"extra", "Renée Reed\nSUMMARY\nBuilt C++ for R&D.\nGo\nGo", "different", 0, false, false},
		{"empty", "  \n", "empty", 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := comparePreview(source, tc.observed)
			if got.Status != tc.status || len(got.Lines) != tc.missing || got.Encoding != tc.encoding || got.Entities != tc.entities {
				t.Fatalf("%+v", got)
			}
			if tc.name == "broken index" && (got.Lines[0].Number != 1 || got.Lines[1].Number != 3) {
				t.Fatalf("source line numbers: %+v", got.Lines)
			}
		})
	}
}

func TestPreviewOmissions(t *testing.T) {
	const header = "Taylor West\ntaylor@example.test\n"
	const work = "WORK EXPERIENCE\n"
	const analyst = "Analyst\nTern Studio\nJan 2022 - Dec 2024\n- Reconciled 14 weekly reports.\n"
	const lead = "Lead Analyst\nTern Studio\nJan 2025 - Present\n- Trained shift leads.\n"
	const education = "EDUCATION\nElm University\n"
	const skills = "SKILLS\n- SQL and R\n"
	const full = header + work + analyst + lead + education + skills
	firstJob := previewOmission{"employment", "Analyst at Tern Studio", 4, 7}
	workSection := previewOmission{"section", "WORK EXPERIENCE", 3, 11}
	skillsSection := previewOmission{"section", "SKILLS", 14, 15}
	for _, tc := range []struct {
		name, reference, observed string
		want                      []previewOmission
	}{
		{"job at shared employer", full, header + work + lead + education + skills, []previewOmission{firstJob}},
		{"whole work history", full, header + education + skills, []previewOmission{workSection}},
		{"header survives", full, header + work + education + skills, []previewOmission{{"section", "WORK EXPERIENCE", 4, 11}}},
		{"two separate omissions", full, header + work + lead + education, []previewOmission{firstJob, skillsSection}},
		{"whole last section", full, header + work + analyst + lead + education, []previewOmission{skillsSection}},
		{"only missing heading", full, header + analyst + lead + education + skills, nil},
		{"reordered", full, header + work + lead + analyst + education + skills, nil},
		{"partial role", full, strings.Replace(full, "- Trained shift leads.", "", 1), nil},
		{"changed quantity too", full, strings.Replace(header+work+analyst+education+skills, "14", "40", 1), nil},
		{"new text too", full, header + work + lead + education + skills + "preview incomplete", nil},
		{"copied header only", full, header, nil},
		{"copied fields only", full, lead + education + skills, nil},
		{"ambiguous identical roles", header + work + analyst + analyst + skills, header + work + analyst + skills, nil},
		{"different jobs sharing title", strings.Replace(full, "Lead Analyst", "Analyst", 1), strings.Replace(header+work+lead+education+skills, "Lead Analyst", "Analyst", 1), []previewOmission{firstJob}},
		{"wrapped retained text", full, strings.Replace(header+work+lead+education+skills, "shift leads.", "shift\nleads.", 1), []previewOmission{firstJob}},
		{"prose contains heading", full, strings.Replace(header+work+lead+education+skills, "shift leads.", "the EDUCATION coordinator.", 1), nil},
		{"truncated bullet", full, header + work + analyst + strings.TrimSuffix(lead, "leads.\n"), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := comparePreview(tc.reference, tc.observed)
			if got.Status != "different" || !slices.Equal(got.Omissions, tc.want) {
				t.Fatalf("expected omissions %+v, got %+v", tc.want, got)
			}
		})
	}
}

func TestPreviewAlignmentRejectsOverlappingAlternatives(t *testing.T) {
	blocks := []previewBlock{{words: "scan"}, {words: "scan records"}, {words: "records"}}
	if retainedPreviewBlocks(blocks, "scan records") != nil {
		t.Fatal("two different sets of complete blocks explain these words")
	}
}
