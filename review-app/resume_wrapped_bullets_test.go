package main

import (
	"slices"
	"strings"
	"testing"
)

func TestPastedPDFBulletsRetainSourceAndProject(t *testing.T) {
	const first = "Compared retry policies on recorded routes and reduced duplicate dispatch events in the pilot only, with no"
	const last = "measurement after rollout."
	const project = "Built a checker that traced barcode scans to their original input files and exported a"
	const detail = "reconciliation report for reviewers."
	const nextPoint = "Added a repeatable test for duplicate records."
	p := ProfilePage{Experience: []ProfileEntry{{Title: "Developer", Org: "Maple Dispatch", Start: "2020-01", End: "2022-12", OnResume: true}}, Projects: []ProfileEntry{{Title: "Depot Inspector", OnResume: true}}}
	base := "Alex Example\nalex@example.test\nEXPERIENCE\nDeveloper\nMaple Dispatch\nJan 2020 - Dec 2022\n• " + first + "\n" + last + "\nPROJECTS\nDepot Inspector\n• " + project + "\n" + detail + "\n• " + nextPoint + "\nSKILLS\nTools: Go"
	s := buildPipelineSource(p, base, nil, nil)
	for want, group := range map[string]string{first + " " + last: "experience1", project + " " + detail: "projects1", nextPoint: "projects1"} {
		if !slices.ContainsFunc(s.Brief.Facts, func(f resumeFact) bool { return f.Text == want && f.Group == group }) {
			t.Errorf("missing complete source under %s: %s", group, want)
		}
	}
	plain := resumePlainText(base)
	if !strings.Contains(plain, "- "+project+" "+detail+"\n- "+nextPoint) || strings.Contains(plain, "\n"+last) || resumePlainText(plain) != plain {
		t.Fatal(plain)
	}
}

func TestWrappedBulletStopsAtAnExcludedOrUnrelatedProject(t *testing.T) {
	p := ProfilePage{Projects: []ProfileEntry{{Title: "Route Ledger", OnResume: true}, {Title: "Route Ledger Internal", OnResume: false}}}
	base := "Alex Example\nalex@example.test\nPROJECTS\nRoute Ledger\n- Wrote a public index for\n  route summaries.\nRoute Ledger Internal\n- Internal employer detail.\nRoute Ledger Extension\n- Different project's work.\nSKILLS\nTools: SQL"
	s := buildPipelineSource(p, base, nil, nil)
	for _, f := range s.Brief.Facts {
		if strings.Contains(f.Text, "Internal") || strings.Contains(f.Text, "Different project's") || strings.Contains(f.Text, "Extension") {
			t.Fatal("copied a different project's evidence", f)
		}
	}
	if !slices.ContainsFunc(s.Brief.Facts, func(f resumeFact) bool {
		return f.Group == "projects1" && f.Text == "Wrote a public index for route summaries."
	}) {
		t.Fatal(s.Brief.Facts)
	}
}

func TestSourceWrapBoundariesAndLiteralCharacters(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{"- Analyzed recorded dispatch events from several operational depots so\nsupervisors could investigate late shipments\n- A second bullet", "- Analyzed recorded dispatch events from several operational depots so supervisors could investigate late shipments\n- A second bullet"},
		{"• Traced events with\n  SQL across two depots.", "- Traced events with SQL across two depots."},
		{"▪Wrote cross-\nplatform tests.", "- Wrote cross-platform tests."},
		{"◦ Joined reconcil\u00ad\niation records.", "- Joined reconciliation records."},
		{"●\u00a0Updated the SQL query.\nDocumented a separate procedure.", "- Updated the SQL query.\nDocumented a separate procedure."},
		{"- Report for\n\nDifferent Project\n- Other note.", "- Report for\n\nDifferent Project\n- Other note."},
		{"- Report for\nLong Name Of Another Project On A New Line\n- Other note.", "- Report for\nLong Name Of Another Project On A New Line\n- Other note."},
		{"- Wrote tests for\nEngineer\nDepot Logistics\nJan 2021 - May 2024", "- Wrote tests for\nEngineer\nDepot Logistics\nJan 2021 - May 2024"},
		{"- Used tools for\n2024\nPUBLICATIONS\n- One piece for\nOutside the test.", "- Used tools for\n2024\nPUBLICATIONS\n- One piece for\nOutside the test."},
		{"Engineer\nMAPLE DISPATCH\n2020 - 2023\n• Traced events for\n  route planners.", "Engineer\nMAPLE DISPATCH\n2020 - 2023\n- Traced events for route planners."},
		{"- Added support for\n--report\n- Another feature.", "- Added support for\n--report\n- Another feature."},
	} {
		got := strings.Join(resumeSourceLines("EXPERIENCE\n"+tc.body, ProfilePage{}, false), "\n")
		if got != "EXPERIENCE\n"+tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
	p := ProfilePage{Experience: []ProfileEntry{{Title: "Engineer", Org: "Maple Dispatch", OnResume: true, Bullets: "- Replayed scans for\n  night dispatchers.\nKept vendor records.\nUpdated reports."}}}
	want := []string{"Replayed scans for night dispatchers.", "Kept vendor records.", "Updated reports."}
	if got := achievementLines(p.Experience[0].Bullets); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	text := profileText(p)
	if !strings.Contains(text, "- "+strings.Join(want, "\n- ")) {
		t.Fatal(text)
	}
	if got := analyzeResume("EXPERIENCE\n- Configured continuous\n  integration for deployments.", "continuous integration", "", p); got.RequiredFound != 1 {
		t.Fatal(got)
	}
}

func TestSavedProjectNeedsDistinctIdentity(t *testing.T) {
	p := []ProfileEntry{{Title: "Atlas", OnResume: true}, {Title: "Atlas", Org: "Birch", OnResume: false}, {Title: "Atlas Plus", OnResume: true, Start: "2022-03", End: "2023-04"}}
	for _, tc := range []struct{ heading, want string }{
		{"Atlas", ""}, {"Atlas | Birch", ""}, {"Atlas, Birch", ""}, {"Atlas Plus | Mar 2022 - Apr 2023", "projects3"}, {"Atlas Extension", ""}, {"Atlas Plus | Mar 2020 - Apr 2021", ""},
	} {
		if got := savedProjectGroup(tc.heading, p); got != tc.want {
			t.Errorf("%s: %s", tc.heading, got)
		}
	}
}
