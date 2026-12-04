package main

import (
	"strings"
	"testing"
)

const promotionHeader = "Alex Example\nalex@example.test\nEXPERIENCE\n"
const promotionRoles = "Senior Analyst | Apr 2022 – Present\n- Designed the incident dashboard.\nAnalyst | Jan 2019 – Mar 2022\n- Reconciled shipment exceptions."

func promotionProfile() ProfilePage {
	return ProfilePage{Experience: []ProfileEntry{
		{Title: "Senior Analyst", Org: "Maple Dispatch", Start: "2022-04", OnResume: true},
		{Title: "Analyst", Org: "Maple Dispatch", Start: "2019-01", End: "2022-03", OnResume: true},
	}}
}

func TestSharedEmployerKeepsEachRolesEvidence(t *testing.T) {
	for _, body := range []string{
		"Maple Dispatch\n" + promotionRoles,
		"Maple Dispatch\n" + strings.ReplaceAll(promotionRoles, " | ", "\n"),
		"MAPLE DISPATCH\n" + promotionRoles,
		"Employer: Maple Dispatch\n" + promotionRoles,
		"Maple Dispatch | January 2019 - Current\n" + promotionRoles,
	} {
		text := promotionHeader + body + "\nEngineer, Elm | 2016 – 2018\n- Operated an unrelated system.\nSKILLS\nTools: SQL"
		plain := resumePlainText(text)
		if again := resumePlainText(plain); again != plain {
			t.Fatalf("repeated export changed the role fields\n%s\n%s", plain, again)
		}
		for _, part := range []string{
			"Senior Analyst\nMaple Dispatch\nApr 2022 – Present\n- Designed the incident dashboard.",
			"Analyst\nMaple Dispatch\nJan 2019 – Mar 2022\n- Reconciled shipment exceptions.",
			"Engineer\nElm\n2016 – 2018\n- Operated an unrelated system.",
		} {
			if !strings.Contains(strings.ToLower(plain), strings.ToLower(part)) {
				t.Fatalf("missing %q in %s", part, plain)
			}
		}
		for _, profile := range []ProfilePage{promotionProfile(), {}} {
			brief := buildPipelineSource(profile, text, nil, nil).Brief
			heads := map[string]string{}
			for _, g := range brief.Groups {
				heads[g.ID] = g.Heading
			}
			hits := 0
			for _, f := range brief.Facts {
				switch f.Text {
				case "Designed the incident dashboard.", "Reconciled shipment exceptions.":
					role := "Analyst"
					if f.Text == "Designed the incident dashboard." {
						role = "Senior Analyst"
					}
					if !strings.HasPrefix(strings.ToLower(heads[f.Group]), strings.ToLower(role+", Maple Dispatch | ")) {
						t.Fatalf("misattributed %q to %q", f.Text, heads[f.Group])
					}
					hits++
				}
			}
			if hits != 2 {
				t.Fatalf("expected both role-specific facts: %+v", brief.Facts)
			}
		}
	}
}

func TestSparseSavedRolesAndExcludedBoundaries(t *testing.T) {
	p := promotionProfile()
	p.Experience = append(p.Experience, ProfileEntry{Title: "Analyst II", Org: "Maple Dispatch", Start: "2017-01", End: "2018-12"})
	for _, excluded := range []string{"Analyst II", "ANALYST II", "Analyst, Maple Dispatch East", "Lead, Maple Dispatch", "Analyst II, Maple Dispatch", "Analyst II | Maple Dispatch | Jan 2017 – Dec 2018", "Analyst, Maple Dispatch | Jan 2010 – Mar 2012", "Analyst, Maple Dispatch East | Jan 2019 – Mar 2022", "Maple Dispatch"} {
		text := promotionHeader + "Senior Analyst | Maple Dispatch | April 2022 - Current\n- First eligible note.\nAnalyst\n- Second eligible note.\n" + excluded + "\n- Excluded note."
		brief := buildPipelineSource(p, text, nil, nil).Brief
		hits := 0
		for _, f := range brief.Facts {
			switch f.Text {
			case "First eligible note.":
				if f.Group != "experience1" {
					t.Fatal(f)
				}
				hits++
			case "Second eligible note.":
				if f.Group != "experience2" {
					t.Fatal(f)
				}
				hits++
			case "Excluded note.":
				t.Fatalf("%q allowed a note into %s", excluded, f.Group)
			}
		}
		if hits != 2 || brief.Groups[1].Heading != "Analyst, Maple Dispatch | Jan 2019 – Mar 2022" {
			t.Fatal(brief)
		}
	}
	p.Experience = append(p.Experience, ProfileEntry{Title: "Analyst", Org: "Pine Reports"})
	if id, boundary := savedEmploymentGroup("Analyst", p.Experience); !boundary || id != "" {
		t.Fatal("ambiguous title", id, boundary)
	}
	if id, _ := savedEmploymentGroup("Analyst, Maple Dispatch | 2019 – 2022", p.Experience); id != "" {
		t.Fatal("imprecise dates", id)
	}
	if id, _ := savedEmploymentGroup("Analyst, Maple Dispatch | 2019-01 to 2022-03", p.Experience); id != "experience2" {
		t.Fatal("equivalent dates", id)
	}
}

func TestSavedTitleQualifierRequiresFullEmployerAndDates(t *testing.T) {
	p := promotionProfile()
	h := "Senior Analyst (Incident Reporting), Maple Dispatch | April 2022 - Current"
	s := buildPipelineSource(p, promotionHeader+h+"\n- Built the incident dashboard.", nil, nil)
	if s.Brief.Groups[0].Heading != h {
		t.Fatal(s.Brief.Groups)
	}
	cited := false
	for _, f := range s.Brief.Facts {
		if f.Group == "experience1" && f.Text == "Built the incident dashboard." {
			cited = true
		}
	}
	if !cited {
		t.Fatal("lost the qualified title's saved evidence")
	}
	for _, other := range []string{
		strings.Replace(h, "Maple Dispatch", "Maple Dispatch East", 1),
		strings.Replace(h, "2022", "2020", 1),
		strings.Split(h, " | ")[0],
	} {
		if id, _ := savedEmploymentGroup(other, p.Experience); id != "" {
			t.Fatalf("unexpected match for %s", other)
		}
	}
	p.Experience = append(p.Experience, ProfileEntry{Title: "Senior Analyst (Incident Reporting)", Org: "Maple Dispatch", Start: "2022-04"})
	if id, _ := savedEmploymentGroup(h, p.Experience); id != "" {
		t.Fatal("overrode an excluded exact title", id)
	}
}

func TestSharedEmployerNeedsIdentifyingInformation(t *testing.T) {
	one := "Analyst | 2021 – 2022\n- Reconciled reports."
	for _, tc := range []struct {
		body    string
		profile []ProfileEntry
		want    bool
	}{
		{"Employer: Maple Dispatch\n" + one, nil, true},
		{"Maple Dispatch\n" + one, promotionProfile().Experience, true},
		{"Maple Dispatch\n" + one, nil, false},
		{"CIVIC PROJECTS GROUP\n" + promotionRoles, nil, true},
		{"ADDITIONAL EXPERIENCE\n" + promotionRoles, nil, false},
		{"Maple Dispatch | 2001 – 2002\n" + promotionRoles, nil, false},
	} {
		count := 0
		for _, line := range parseResumeWithProfile(promotionHeader+tc.body, ProfilePage{Experience: tc.profile}) {
			if line.Kind == "roleEmployer" {
				count++
			}
		}
		if (count != 0) != tc.want {
			t.Fatalf("found %d employers for %q", count, tc.body)
		}
	}
	text := promotionHeader + "Company: Maple Dispatch, Inc.\n" + promotionRoles
	s := buildPipelineSource(ProfilePage{}, text, nil, nil)
	if len(s.Brief.Groups) != 2 {
		t.Fatal(s.Brief.Groups)
	}
	for _, g := range s.Brief.Groups {
		fields := splitEmploymentHeading(g.Heading, s.employmentOrgs[g.ID])
		if len(fields) != 3 || fields[1].Text != "Maple Dispatch, Inc." {
			t.Fatal(fields)
		}
	}
}
