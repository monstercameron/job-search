package main

import (
	"slices"
	"strings"
	"testing"
)

func TestEducationAutofillUsesTheSelectedCredential(t *testing.T) {
	const school = "St. Mary’s College"
	const source = "EDUCATION\n" + school + "\n  Bachelor of Science (in progress)\nSep 2025 - Expected May 2028\n" + school + "\n  Bachelor of Arts\nMay 2021\nUniversité du Nord\n  - Undergraduate coursework in Statistics\nSKILLS\n- Tools: SQL"
	refs := educationReferences(resumeDisplayLines("Sam Example\nsam@example.test\n" + source))
	if len(refs) != 3 || refs[2].Credential != "" || refs[2].Coursework == "" {
		t.Fatal(refs)
	}
	for _, tc := range []struct {
		n                          int
		field, value, status, want string
	}{
		{1, "school", "St. Maryâ\u0080\u0099s College", "encoding", school},
		{1, "school", "St. Maryâ€™s College", "encoding", school},
		{1, "school", "St. Mary&#x2019;s College", "escaped", school},
		{1, "school", "St. Mary's College", "different", school},
		{1, "school", "St. Mary’s", "partial", school},
		{1, "school", "", "empty", school},
		{1, "school", "Bachelor of Science (in progress)", "other_field", school},
		{1, "credential", "Bachelor of Science", "partial", "Bachelor of Science (in progress)"},
		{2, "credential", "Bachelor of Science (in progress)", "different", "Bachelor of Arts"},
		{2, "credential", school, "other_field", "Bachelor of Arts"},
		{1, "dates", "2025-09 to anticipated 2028-05", "match", "Sep 2025 - Expected May 2028"},
		{1, "dates", "September 2025 – May 2028", "qualification_differs", "Sep 2025 - Expected May 2028"},
		{2, "dates", "05/2021", "match", "May 2021"},
		{2, "dates", "Graduated May 2021", "qualification_differs", "May 2021"},
		{2, "dates", "2021", "different", "May 2021"},
		{3, "credential", "", "match", ""},
		{3, "credential", "Bachelor of Science", "not_listed", ""},
		{3, "dates", "2022", "not_listed", ""},
		{3, "school", "Universite\u0301 du Nord", "match", "Université du Nord"},
	} {
		result, e := compareEducationEntries(refs, educationAutofillInput{Entry: tc.n, Field: tc.field, Value: tc.value})
		if e != nil || result.Status != tc.status || result.Expected != tc.want {
			t.Fatal(tc, result, e)
		}
	}
	for _, in := range []educationAutofillInput{{Entry: 4, Field: "school"}, {Entry: 1, Field: "grade"}, {Value: "test"}, {Entry: 1, Field: "school", Value: strings.Repeat("x", 4097)}} {
		if _, e := compareEducationEntries(refs, in); e == nil {
			t.Fatal(in.Entry, in.Field)
		}
	}
	if list, e := compareEducationEntries(refs, educationAutofillInput{}); e != nil || list.Selected != 0 || len(list.Entries) != 3 {
		t.Fatal(list, e)
	}
}

func TestEducationWrapsInReviewedArtifacts(t *testing.T) {
	const school = "St. Mary’s College of Applied Statistics and Public Administration, Northeast Research Campus"
	const degree = "Master of Science in Statistical Computing and Regional Transportation Systems Management (in progress)"
	for _, long := range []bool{false, true} {
		s, p := school, degree
		var want []wrappedResumeField
		if long {
			s += " for Population Health Research and Public Infrastructure Forecasting"
			p += " and Industrial Quality Assurance"
			want = []wrappedResumeField{{"School", s}, {"Program", p}}
		}
		input := "Sam Example\nsam@example.test\nEDUCATION\n" + s + "\n  " + p + "\nExpected May 2028\nSKILLS\nTools: SQL"
		pdf, e := encodeResumePDF(layoutPDFWithType(input, 11.5, 16), "Sam", "Sam")
		if e != nil {
			t.Fatal(e)
		}
		docx, _, e := reviewedWord(t.Context(), input, "Sam", "Sam", nil)
		if e != nil {
			t.Fatal(e)
		}
		plain := []byte(resumePlainText(input) + "\n")
		_, report, e := verifyResumeExports(input, pdf, docx, plain, true)
		if e != nil || !slices.Equal(report.WrappedEducation, want) || len(report.WrappedEmployment) != 0 {
			t.Fatal(report, e)
		}
	}
}
