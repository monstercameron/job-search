package main

import (
	"context"
	"strings"
	"testing"
)

func TestPrintedEmploymentCalendar(t *testing.T) {
	const text = "Alex Example\nalex@example.test\nWORK EXPERIENCE\nDeveloper, Maple Dispatch | 01/2020 – 12/2022\n- Updated route planning.\nAnalyst, Elm Logistics | 1/2021 to 12/2023\n- Reconciled dispatch reports.\nPROJECTS\nGarden | 2010 – 2019\n- Built the irrigation controller."
	files, err := buildResumeFiles("Alex Example", text)
	if err != nil {
		t.Fatal(err)
	}
	body, err := verifyResumeFile(text, "pdf", files[".pdf"], true)
	if err != nil {
		t.Fatal(err)
	}
	blocks := criterionQuoteBlocks(text, body)
	months := calendarForEvidence(blocks, "2026-12-03")
	if months.PossibleMonths != 48 || months.MinimumMonths != 48 || len(months.DateLines) != 2 {
		t.Fatalf("overlapping roles or project dates counted incorrectly: %+v", months)
	}

	c := postingCriterion{ID: "R1", Category: "Published qualification", Text: "At least 5 years of professional experience."}
	model := func(_ context.Context, role string, input, output any) error {
		in := input.(map[string]any)
		cal := in["printed_employment_calendar"].(employmentCalendar)
		if cal.PossibleMonths != 48 {
			t.Fatal("reviewer received incorrect arithmetic")
		}
		*output.(*blindVerdict) = blindVerdict{Decision: "approve", Findings: []reviewFinding{}, Gaps: []string{}, Criteria: []criterionAssessment{{ID: "R1", Status: "shown", Explanation: "Two three-year jobs.", EvidenceIDs: []string{cal.DateLines[0].ID, cal.DateLines[1].ID}}}}
		return nil
	}
	result, err := reviewDraft(context.Background(), model, "hiring_reviewer", map[string]any{"review_date": "2026-12-03", "printed_employment_calendar": months}, []postingCriterion{c}, blocks)
	if err != nil || result.Decision != "approve" || result.Criteria[0].Status != "partial" || !strings.Contains(result.Criteria[0].Explanation, "48 distinct calendar months") {
		t.Fatalf("misleading experience claim reached the report: %+v, %v", result, err)
	}
}

func TestCalendarBoundaries(t *testing.T) {
	for _, test := range []struct {
		name              string
		dates             []string
		minimum, possible int
	}{
		{"gap", []string{"Jan 2020 – Dec 2020", "Feb 2022 – Jan 2023"}, 24, 24},
		{"duplicate", []string{"Jan 2020 – Dec 2020", "01/2020 – 12/2020"}, 12, 12},
		{"touching", []string{"Jan 2020 – Jul 2020", "Jul 2020 – Dec 2020"}, 12, 12},
		{"year precision", []string{"2020 – 2023"}, 26, 48},
		{"one month somewhere in a year", []string{"2020 – 2020"}, 1, 12},
		{"overlapping flexible roles", []string{"2020 – 2020", "2020 – 2020", "Jun 2020 – Aug 2020"}, 3, 12},
		{"distinct years with unspecified months", []string{"2020 – 2020", "2022 – 2022"}, 2, 24},
		{"ongoing", []string{"2026/09 — Present"}, 4, 4},
		{"future", []string{"Jan 2027 – Dec 2027", "Nov 2026 – Jan 2027"}, 2, 2},
		{"incomplete or reversed", []string{"2018", "Dec 2022 – Jan 2022", "Spring 2020 – 2023", "13/2023 – 2024"}, 0, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			var items []pdfEvidenceItem
			for _, dates := range test.dates {
				items = append(items, pdfEvidenceItem{Text: dates, employmentField: "roleDates"})
			}
			got := calendarForEvidence(items, "2026-12-03")
			if got.MinimumMonths != test.minimum || got.PossibleMonths != test.possible {
				t.Fatal(got)
			}
		})
	}
}

func TestNumericDateRangesStayWithTheSourceRole(t *testing.T) {
	p := promotionProfile()
	for _, dates := range []string{"01/2019 – 03/2022", "2019/1 — 2022/3", "2019-01 to 2022-03"} {
		heading := "Analyst, Maple Dispatch | " + dates
		if id, _ := savedEmploymentGroup(heading, p.Experience); id != "experience2" {
			t.Fatalf("lost %s", dates)
		}
		body := promotionHeader + heading + "\n- Reconciled dispatch exceptions."
		brief := buildPipelineSource(p, body, nil, nil).Brief
		found := false
		for _, f := range brief.Facts {
			if f.Text == "Reconciled dispatch exceptions." && f.Group == "experience2" {
				found = true
			}
		}
		if !found {
			t.Fatalf("lost the saved accomplishment from %s", heading)
		}
		if strings.Contains(strings.Join(checkResume(body, p, "", "").Warnings, " "), "gives a year without a month") {
			t.Fatal("month precision lost", dates)
		}
	}
	p.Experience[1].OnResume = false
	if id, _ := savedEmploymentGroup("Analyst, Maple Dispatch | 1/2019 – 03/2022", p.Experience); id != "" {
		t.Fatal("resurrected an excluded job")
	}
	for _, invalid := range []string{"13/2019 – 03/2022", "1/19 – 3/22", "01/02/19 – 03/04/22", "2019/00 – 2022/11"} {
		if resumeDateLine.MatchString(invalid) {
			t.Fatalf("accepted ambiguous or invalid date %q", invalid)
		}
	}
	for _, dates := range []string{"2020 — Present", "2019-01 to 2022"} {
		ds := roleDates("Analyst | " + dates)
		if len(ds) != 2 || (!yearOnly.MatchString(ds[0]) && !yearOnly.MatchString(ds[1])) {
			t.Fatal("lost year-only endpoint", dates, ds)
		}
	}
}

func TestYearOnlyEvidenceAndAlternativePaths(t *testing.T) {
	items := []pdfEvidenceItem{
		{ID: "L1", Text: "2020 – 2023", employmentField: "roleDates"},
		{ID: "L2", Text: "Eight years of professional experience."},
	}
	for _, tc := range []struct {
		requirement string
		ids         []string
		status      string
	}{
		{"4 years of work experience", []string{"L1"}, "partial"},
		{"2 years of work experience", []string{"L1"}, "shown"},
		{"8 years of work experience", []string{"L1", "L2"}, "shown"},
		{"Degree or 8 years of work experience", []string{"L1"}, "shown"},
		{"5 years using SQL", []string{"L1"}, "shown"},
	} {
		c := postingCriterion{ID: "R1", Category: "Published qualification", Text: tc.requirement}
		rows := []criterionAssessment{{Criterion: &c, Status: "shown", EvidenceIDs: tc.ids}}
		checkEmploymentMonths(rows, items, "2026-12-03")
		if rows[0].Status != tc.status {
			t.Fatalf("%s: %+v", tc.requirement, rows[0])
		}
	}
}

func TestReviewedEmploymentDatesPreservePrecision(t *testing.T) {
	for from, want := range map[string]string{
		"01/2020 to 12/2022":    "Jan 2020 - Dec 2022",
		"2020/1 — Current":      "Jan 2020 - Present",
		"September 2020 - 2022": "Sep 2020 - 2022",
		"2020 – 2023":           "2020 - 2023",
		"2022":                  "2022",
		"Spring 2020 – 2023":    "Spring 2020 - 2023",
		"01/03/20 – 02/03/22":   "01/03/20 – 02/03/22",
	} {
		const head = "Analyst (Dispatch), Maple Logistics | "
		if got := reviewedEmploymentHeading(head + from); got != head+want {
			t.Errorf("%q became %q", from, got)
		}
	}
}
