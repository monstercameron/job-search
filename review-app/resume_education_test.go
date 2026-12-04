package main

import (
	"encoding/json"
	"strings"
	"testing"
)

const educationHeader = "Alex Example\nalex@example.test\n\nEDUCATION\n"

func TestEducationFieldsSurviveExportAndReimport(t *testing.T) {
	const school = "State University, North Campus"
	const program = "Bachelor of Science in Statistics (in progress)"
	const date = "Expected May 2028"
	for _, body := range []string{
		program + ", " + school + " | " + date, school + " | " + program + " | " + date,
		program + " | " + school + " | " + date, school + "\n" + program + "\n" + date,
		school + ", " + program + " | " + date,
		program + "\n" + school + "\n" + date,
		program + " | " + date + "\n" + school,
		program + "\n" + school + "\t\t" + date,
		school + "\t" + date + "\n" + program,
		school + "\n" + date + "\n" + program,
	} {
		raw := educationHeader + body + "\nElm College\nAssociate of Science in Analytics\nMay 2021\n- Studied statistical inference.\nSKILLS\nTools: SQL"
		plain := resumePlainText(raw)
		if !strings.Contains(plain, school+"\n  "+program+"\n"+date+"\nElm College\n  Associate of Science in Analytics\nMay 2021") || resumePlainText(plain) != plain {
			t.Fatal(plain)
		}
		files, err := buildResumeFiles("Alex Example", raw)
		if err != nil {
			t.Fatal(err)
		}
		for _, format := range []string{"pdf", "docx"} {
			if _, err = verifyResumeFile(raw, format, files["."+format], true); err != nil {
				t.Fatal(format, err)
			}
		}
		if verifyResumeFieldBlocks(raw, strings.ReplaceAll(plain, program+"\n"+date, program+" "+date)) == nil {
			t.Fatal("accepted a merged program and date")
		}
	}
	for _, raw := range []string{"Workshop, Module Two | Module Three", "Bachelor of Science, North University, Elm College | May 2021"} {
		if _, ok := combinedEducation(raw, nil); ok {
			t.Fatalf("guessed a field for %s", raw)
		}
	}
}

func TestDegreeFirstKeepsEducationEvidenceWithItsOwnSchool(t *testing.T) {
	const program = "Bachelor of Science in Analytics"
	p := ProfilePage{Education: []ProfileEntry{
		{Title: program, Org: "Maple University", End: "2028-05", OnResume: true},
		{Title: program, Org: "Birch College", End: "2021-05", OnResume: true},
		{Title: program, Org: "Cedar Institute", End: "2020-05"},
	}}
	raw := educationHeader + program + "\nMaple University | Expected May 2028\n- Modeled demand for the transit capstone.\n" +
		program + " | May 2021\nBirch College\n- Reconciled dispatch scans in a lab.\n" +
		program + "\nCedar Institute\nMay 2020\n- Unpublished project."
	src := buildPipelineSource(p, raw, nil, nil)
	notes := map[string]string{}
	for _, f := range src.Brief.Facts {
		notes[f.Text] = f.Group
	}
	if src.education["education1"].dates != "Expected May 2028" || notes["Modeled demand for the transit capstone."] != "education1" || notes["Reconciled dispatch scans in a lab."] != "education2" || notes["Unpublished project."] != "" {
		t.Fatal(src.education, notes)
	}
}

func TestEducationStackKeepsConflictingOrAmbiguousFields(t *testing.T) {
	for _, raw := range []string{
		"Maple University | May 2021\nBachelor of Science | May 2024",
		"Maple University\nBachelor of Science | Expected May 2028\nMay 2020",
		"Maple University | additional campus\nBachelor of Science",
		"Bachelor of School Leadership\nCollege of Bachelor Studies",
		"Maple University\nSKILLS\nSQL",
	} {
		lines := parseResume(educationHeader + raw)
		for _, l := range lines {
			if strings.HasPrefix(l.Kind, "education") {
				t.Fatalf("guessed a credential in %q: %+v", raw, lines)
			}
		}
	}
	// A verified name resolves an orientation that is ambiguous by vocabulary.
	entries := []ProfileEntry{{Title: "Bachelor of School Leadership", Org: "College of Bachelor Studies"}}
	got, ok := orderedEducation(entries[0].Title, entries[0].Org, entries, false)
	if !ok || got.program != entries[0].Title || got.school != entries[0].Org {
		t.Fatal(got)
	}
}

func TestCourseworkSurvivesAsARecordWithoutADegree(t *testing.T) {
	const program = "Undergraduate coursework in Statistics"
	raw := educationHeader + program + ", Maple University | 2020 – 2021"
	want := "Maple University\n2020 – 2021\n  - " + program
	plain := resumePlainText(raw)
	if !strings.Contains(plain, want) || resumePlainText(plain) != plain {
		t.Fatal(plain)
	}
	p := ProfilePage{Education: []ProfileEntry{{Title: program, Org: "Maple University", Start: "2020", End: "2021", OnResume: true}}}
	source := buildPipelineSource(p, plain+"\n- Used linear regression.", nil, nil)
	found := false
	for _, f := range source.Brief.Facts {
		if f.Group == "education1" && f.Text == "Used linear regression." {
			found = true
		}
	}
	if !found {
		t.Fatal("could not reimport a coursework record")
	}
	files, err := buildResumeFiles("Alex Example", raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"pdf", "docx"} {
		body, err := verifyResumeFile(raw, format, files["."+format], true)
		if err != nil || !strings.Contains(body, program) {
			t.Fatal(format, err)
		}
	}
}

func TestEducationEvidenceUsesExactApprovedCredential(t *testing.T) {
	p := ProfilePage{Education: []ProfileEntry{
		{Title: "Undergraduate coursework in Analytics", Org: "Pine Learning", OnResume: true},
		{Title: "Undergraduate coursework in Analytics and Finance", Org: "Pine Learning"},
		{Title: "Undergraduate coursework in Analytics", Org: "Pine Learning East"},
	}}
	raw := educationHeader + "Pine Learning\nUndergraduate coursework in Analytics\n- Approved note.\nUndergraduate coursework in Analytics and Finance, Pine Learning | 2020 – 2021\n- Excluded program note.\nUndergraduate coursework in Analytics, Pine Learning East\n- Excluded provider note.\nSKILLS\nTools: SQL"
	s := buildPipelineSource(p, raw, nil, nil)
	data, _ := json.Marshal(s.Brief)
	if strings.Contains(string(data), "Excluded") || strings.Contains(string(data), "Pine Learning East") || strings.Contains(string(data), "and Finance") || !strings.Contains(string(data), "Approved note.") {
		t.Fatal(string(data))
	}
	p.Education[0].OnResume = false
	s = buildPipelineSource(p, raw, nil, nil)
	data, _ = json.Marshal(s.Brief)
	if strings.Contains(string(data), "Approved note.") || len(s.Brief.Groups) != 0 {
		t.Fatal("resurrected an excluded credential")
	}
	p.Education = nil
	if brief := buildPipelineSource(p, raw, nil, nil).Brief; len(brief.Groups) != 0 {
		t.Fatal("education requires profile permission", brief.Groups)
	}
}

func TestCredentialNeedsNoInventedSupportingBullet(t *testing.T) {
	const program = "Applied Analytics (in progress)"
	s0, _ := pipelineFixture()
	p := s0.Profile
	p.Education = []ProfileEntry{{Title: program, Org: "Pine Learning", Start: "2025-09", End: "2028-05", OnResume: true}}
	raw := profileText(p) + "\nEDUCATION\n" + program + ", Pine Learning | Expected May 2028"
	s := buildPipelineSource(p, raw, nil, nil)
	var draft authoredDraft
	for _, line := range []struct{ group, text, fact string }{
		{"headline", "Engineer", "Engineer, Pine Works | Mar 2021 – Present"},
		{"experience1", "Built Go services for warehouse teams.", "Built Go services for warehouse teams."},
		{"education1", program, program + ", Pine Learning | Sep 2025 – Expected May 2028"},
		{"skills", "Tools: Go, SQL", "Tools: Go, SQL"},
	} {
		found := ""
		for _, f := range s.Brief.Facts {
			if f.Text == line.fact {
				found = f.ID
				break
			}
		}
		if found == "" {
			t.Fatal("missing source", line.fact)
		}
		draft.Lines = append(draft.Lines, authoredLine{line.group, line.text, []string{found}})
	}
	raw, problems := composeDraft(s, draft)
	if len(problems) > 0 || strings.Count(raw, program) != 1 || !strings.Contains(raw, "Pine Learning\n  "+program+"\nSep 2025 - Expected May 2028") {
		t.Fatal(problems, raw)
	}
	files, err := buildResumeFiles("Sam Example", raw)
	if err != nil {
		t.Fatal(err)
	}
	body, err := verifyResumeFile(raw, "pdf", files[".pdf"], true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := claimsForReview(draft, body); err != nil {
		t.Fatal(err)
	}
	if id := savedEducationGroup(program, "Pine Learning", "Graduated May 2028", []ProfileEntry{{Title: program, Org: "Pine Learning", End: "2028-05", OnResume: true}}); id != "" {
		t.Fatal("attached a graduation assertion to an ongoing program")
	}
	if id := savedEducationGroup(program, "Pine Learning", "Expected May 2029", p.Education); id != "" {
		t.Fatal("matched conflicting dates")
	}
	if id := savedEducationGroup(program, "Pine Learning", "", append(p.Education, p.Education[0])); id != "" {
		t.Fatal("matched ambiguous credential")
	}
}
