package main

import (
	"slices"
	"strings"
	"testing"
)

func TestWorkHistorySourceAttribution(t *testing.T) {
	p := ProfilePage{F: map[string]string{"name": "Alex Example", "email": "alex@example.test"}, Experience: []ProfileEntry{
		{Title: "Planner", Org: "Ash Transport", Place: "Dover, DE", Start: "2021-04", End: "2023-12", OnResume: true},
		{Title: "Planner", Org: "Elm Dispatch", Start: "2018-02", End: "2020-06", OnResume: true},
		{Title: "Planner", Org: "Pine Parts", Start: "2016-01", End: "2017-12", OnResume: false},
	}}
	for _, heading := range []string{"Work History", "Employment History:", "Employment", "WORK EXPERIENCE"} {
		t.Run(heading, func(t *testing.T) {
			base := "Alex Example\nalex@example.test\n" + heading + "\nPlanner\nApr 2021 – Dec 2023\nAsh Transport, Dover, DE\n- Updated cold-chain delivery schedules.\nPlanner\nFeb 2018 – Jun 2020\nElm Dispatch\n- Routed repair crews to depots.\nPlanner\nJan 2016 – Dec 2017\nPine Parts\n- Excluded role note.\nPlanner\nJan 2015 – Dec 2015\nOther Company\n- Unmatched role note.\nSkills\nTools: SQL"
			s := buildPipelineSource(p, base, nil, nil)
			for note, want := range map[string]string{"Updated cold-chain delivery schedules.": "experience1", "Routed repair crews to depots.": "experience2", "Excluded role note.": "", "Unmatched role note.": ""} {
				var groups []string
				for _, f := range s.Brief.Facts {
					if f.Text == note {
						groups = append(groups, f.Group)
					}
				}
				if want == "" && len(groups) > 0 || want != "" && !slices.Equal(groups, []string{want}) {
					t.Errorf("%q: got %v, want %q", note, groups, want)
				}
			}
			if strings.Contains(strings.Join(resumeTips(base), " "), "Give work history a recognizable heading") {
				t.Error("unrecognized work history")
			}
			if strings.Contains(strings.Join(checkResume(base, p, "", "").Errors, " "), "Add an EXPERIENCE") {
				t.Error("work section rejected")
			}
		})
	}
}

func TestWorkHistoryAutofill(t *testing.T) {
	raw := "Alex Example\nalex@example.test\nWORK HISTORY\nPlanner\nAsh Transport\nApr 2021 – Dec 2023\n- Updated schedules.\nPlanner\nElm Dispatch\n2019\n- Reviewed routes.\nCoordinator\n  Birch Services\n- Triaged claims.\nPROJECTS\nSchedule Monitor\n- Built a calendar."
	entries := employmentReferences(raw)
	if len(entries) != 3 || entries[0].Employer != "Ash Transport" || entries[1].Title != "Planner" || entries[2].Dates != "" {
		t.Fatal(entries)
	}
	for _, tc := range []struct {
		entry                    int
		title, org, wantT, wantO string
	}{
		{1, "", "Planner", "empty", "other_field"}, {1, "Ash Transport", "Planner", "other_field", "other_field"},
		{1, "planner", "  Ash   Transport ", "match", "match"}, {2, "Planner", "Ash Transport", "match", "different"},
		{3, "Coordinator", "Birch Services", "match", "match"}, {3, "", "", "empty", "empty"},
	} {
		result, e := compareEmploymentEntries(entries, employmentAutofillInput{Entry: tc.entry, JobTitle: tc.title, Employer: tc.org})
		if e != nil || result.TitleStatus != tc.wantT || result.EmployerStatus != tc.wantO || result.Reference().Number != tc.entry {
			t.Fatal(result, e)
		}
	}
	if s := employmentFieldStatus("Cafe\u0301 et Fils", "Café et Fils", "Same"); s != "match" {
		t.Fatal(s)
	}
	for _, input := range []employmentAutofillInput{{Entry: 4}, {Entry: -1}, {Employer: "observed"}} {
		if _, e := compareEmploymentEntries(entries, input); e == nil {
			t.Fatal("accepted invalid entry", input)
		}
	}
	if x, e := compareEmploymentEntries(entries, employmentAutofillInput{}); e != nil || x.Selected != 0 || len(x.Entries) != 3 {
		t.Fatal("list", x, e)
	}
}

func TestDateBetweenEmploymentIdentities(t *testing.T) {
	const bullet = "Scheduled refrigerated freight."
	makeBase := func(a, b string) string {
		return "Alex Example\nalex@example.test\nWork History\n" + a + "\nApr 2021 – Dec 2023\n" + b + "\n- " + bullet + "\nSKILLS\nTools: SQL"
	}
	profile := ProfilePage{Experience: []ProfileEntry{{Title: "Planner", Org: "Ash Transport", Start: "2021-04", End: "2023-12", OnResume: true}}}
	for _, tc := range []struct {
		p               ProfilePage
		a, b, want, org string
	}{
		{ProfilePage{}, "Job title: Planner", "Employer: Ash Transport", "base1", "Ash Transport"},
		{ProfilePage{}, "Company: Ash Transport", "Title: Planner", "base1", "Ash Transport"},
		{profile, "Ash Transport", "Planner", "experience1", "Ash Transport"},
		{ProfilePage{}, "Ash Transport", "Planner", "", ""},
	} {
		s := buildPipelineSource(tc.p, makeBase(tc.a, tc.b), nil, nil)
		var found string
		for _, fact := range s.Brief.Facts {
			if fact.Text == bullet {
				found = fact.Group
			}
		}
		if found != tc.want || found != "" && s.employmentOrgs[found] != tc.org {
			t.Fatal(tc, found, s.Brief.Groups)
		}
	}
}
