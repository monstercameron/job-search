package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

func TestRecentEmploymentUsesOnlySupportedDatesAndSelectedRoles(t *testing.T) {
	groups := []resumeGroup{
		{ID: "missing", Section: "EXPERIENCE", Heading: "Assistant, Birch"},
		{ID: "jan", Section: "EXPERIENCE", Heading: "Analyst, Elm | 2020/01 – 2023/01"},
		{ID: "project", Section: "PROJECTS", Heading: "Later project | 2025"},
		{ID: "year", Section: "EXPERIENCE", Heading: "Developer, Elm | 2021 – 2023"},
		{ID: "old", Section: "EXPERIENCE", Heading: "Intern, Ash | 2019"},
		{ID: "dec", Section: "EXPERIENCE", Heading: "Senior Analyst, Elm | Feb 2023 to Dec 2023"},
		{ID: "current", Section: "EXPERIENCE", Heading: "Consultant, Oak | 2022 – Present"},
		{ID: "alsoDec", Section: "EXPERIENCE", Heading: "Volunteer, Pine | 12/2023"},
		{ID: "current2", Section: "EXPERIENCE", Heading: "Coordinator, Palm | 2024-01 — Current"},
		{ID: "season", Section: "EXPERIENCE", Heading: "Director, Pine | Spring 2016 – Spring 2018"},
	}
	saved := slices.Clone(groups)
	selected := make(map[string][]authoredLine)
	for _, g := range groups {
		selected[g.ID] = []authoredLine{{Group: g.ID, Text: "Verified work."}}
	}
	ids := func() []string {
		var out []string
		for _, g := range recentEmployment(groups, selected) {
			out = append(out, g.ID)
		}
		return out
	}
	if got := ids(); !slices.Equal(got, []string{"current", "current2", "dec", "year", "alsoDec", "jan", "old", "season", "missing"}) {
		t.Fatal(got)
	}
	delete(selected, "jan")
	if got := ids(); !slices.Equal(got, []string{"current", "current2", "year", "dec", "alsoDec", "old", "season", "missing"}) {
		t.Fatal("omitted role affected order", got)
	}
	if !slices.Equal(groups, saved) {
		t.Fatal("changed the source groups")
	}
}

func TestApprovedWorkOrderAndSourceAttribution(t *testing.T) {
	s, d := pipelineFixture()
	s.Brief.Groups = append(s.Brief.Groups, resumeGroup{ID: "closed", Section: "EXPERIENCE", Heading: "Analyst, Cedar Warehouse | 2018 – 2020"})
	s.Brief.Groups[0], s.Brief.Groups[len(s.Brief.Groups)-1] = s.Brief.Groups[len(s.Brief.Groups)-1], s.Brief.Groups[0]
	s.fact("closed", "Reconciled weekly shipment reports.")
	f := s.Brief.Facts[len(s.Brief.Facts)-1]
	d.Lines = append(d.Lines, authoredLine{Group: "closed", Text: f.Text, Sources: []string{f.ID}})
	for _, recent := range []bool{false, true} {
		s.Brief.RecentExperienceFirst = recent
		body, printed, issues := composeReviewDraft(s, d)
		if len(issues) > 0 {
			t.Fatal(issues)
		}
		files, err := buildResumeFiles("Sam Example", body)
		if err != nil {
			t.Fatal(err)
		}
		pdf, _, err := verifyResumeExports(body, files[".pdf"], files[".docx"], files[".txt"], true)
		if err != nil {
			t.Fatal(err)
		}
		var workOrder []string
		for _, claim := range printed.Lines {
			if claim.Group == "closed" || claim.Group == "experience1" {
				workOrder = append(workOrder, claim.Group)
			}
		}
		if len(workOrder) != 2 || (workOrder[0] == "experience1") != recent || printed.Lines[len(printed.Lines)-1].Group != "skills" {
			t.Fatal("printed evidence order", printed)
		}
		blocks := criterionQuoteBlocks(body, pdf)
		if newerRoleAppearsLater(blocks) == recent {
			t.Fatal("incorrect saved-order suggestion", recent)
		}
		for _, format := range []string{"pdf", "docx"} {
			raw, err := verifyResumeFile(body, format, files["."+format], true)
			if err != nil {
				t.Fatal(err)
			}
			if (strings.Index(raw, "Cedar Warehouse") > strings.Index(raw, "Pine Works")) != recent {
				t.Errorf("%s order mismatched selected mode", format)
			}
			for _, want := range []string{"Analyst\nCedar Warehouse\n2018 - 2020\n", "Engineer\nPine Works\nMar 2021 - Present\n"} {
				if !strings.Contains(raw, want) {
					t.Errorf("%s lost work fields", format)
				}
			}
		}
	}
}

func TestEmploymentOrderHintNeedsUnambiguousDates(t *testing.T) {
	for _, tc := range []struct {
		dates []string
		hint  bool
	}{
		{[]string{"Mar 2023", "2023", "Feb 2023"}, false},
		{[]string{"Feb 2023", "2023", "Mar 2023"}, true},
		{[]string{"2023", "Dec 2023"}, false},
		{[]string{"2021", "2020 – Current"}, true},
	} {
		var items []pdfEvidenceItem
		for _, d := range tc.dates {
			items = append(items, pdfEvidenceItem{Text: d, employmentField: "roleDates"})
		}
		if newerRoleAppearsLater(items) != tc.hint {
			t.Fatal(tc)
		}
	}
	var html bytes.Buffer
	run := pipelineRecord{Report: pipelineReport{Status: "approved", NewerRoleLater: true}}
	if err := pages.ExecuteTemplate(&html, "resumeStudio", resumeStudioPage{Current: &run}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html.String(), "A more recent role appears below an older one.") {
		t.Fatal("missing order suggestion")
	}
}

func TestVerifiedUndatedEmploymentFieldsRoundTrip(t *testing.T) {
	const head = "Coordinator, Birch Services"
	if fields := splitEmploymentHeading(head, ""); len(fields) != 0 {
		t.Fatal("guessed an employer in an undated free-text heading")
	}
	if fields := splitEmploymentHeading(head, "Other Services"); len(fields) != 0 {
		t.Fatal("ignored an employer mismatch")
	}
	if fields := splitEmploymentHeading("Coordinator, Birch Services East", "Birch Services"); len(fields) != 0 {
		t.Fatal("matched only part of an undated employer name")
	}
	fields := splitEmploymentHeading(head, "Birch Services")
	if len(fields) != 2 || fields[0].Text != "Coordinator" || fields[1].Text != "Birch Services" {
		t.Fatal(fields)
	}
	const src = "Alex Example\nalex@example.test\nEXPERIENCE\nCoordinator\n  Birch Services\n- Triaged shipment reports."
	plain := resumePlainText(src)
	if plain != src || resumePlainText(plain) != plain {
		t.Fatal("undated role lost its identity in plain text", plain)
	}
	if e := verifyResumeFieldBlocks(src, strings.Replace(src, "Coordinator\n  Birch Services", head, 1)); e == nil {
		t.Fatal("accepted a merged employer")
	}
	s := buildPipelineSource(ProfilePage{}, plain, nil, nil)
	var group string
	for _, g := range s.Brief.Groups {
		if g.Heading == head && g.Section == "EXPERIENCE" {
			group = g.ID
		}
	}
	matched := slices.ContainsFunc(s.Brief.Facts, func(f resumeFact) bool { return f.Group == group && f.Text == "Triaged shipment reports." })
	if group == "" || !matched {
		t.Fatal("reimport lost the undated role")
	}
}
