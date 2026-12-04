package main

import (
	"errors"
	"html"
	"strings"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/unicode/norm"
)

type educationAutofillInput struct {
	JobID int64  `json:"job_id"`
	RunID string `json:"run_id" jsonschema:"Approved résumé run for this job"`
	Entry int    `json:"entry,omitempty" jsonschema:"One-based education entry. Omit to list this run's education records."`
	Field string `json:"field,omitempty" jsonschema:"school, credential (full degree or program field), or dates (complete dates as printed)"`
	Value string `json:"value,omitempty" jsonschema:"Text shown by the employer for that one field. An empty string means the form field is blank."`
}

type educationReference struct {
	Number     int    `json:"entry"`
	School     string `json:"school"`
	Credential string `json:"credential,omitempty"`
	Coursework string `json:"coursework,omitempty"`
	Dates      string `json:"dates,omitempty"`
}

type educationAutofillResult struct {
	Entries  []educationReference `json:"entries"`
	Selected int                  `json:"selected,omitempty"`
	Field    string               `json:"field,omitempty"`
	Expected string               `json:"expected,omitempty"`
	Status   string               `json:"status,omitempty"`
	Message  string               `json:"message,omitempty"`
}

func educationReferences(lines []resumeLine) []educationReference {
	refs := []educationReference{}
	for i := 0; i < len(lines); i++ {
		if lines[i].Kind != "educationSchool" {
			continue
		}
		entry, end := educationRecordAt(lines, i)
		ref := educationReference{Number: len(refs) + 1, School: entry.school, Credential: entry.program, Dates: entry.dates}
		if courseworkTitle.MatchString(entry.program) {
			ref.Coursework, ref.Credential = entry.program, ""
		}
		refs = append(refs, ref)
		i = end
	}
	return refs
}

func (r educationAutofillResult) Reference() *educationReference {
	if r.Selected < 1 || r.Selected > len(r.Entries) {
		return nil
	}
	return &r.Entries[r.Selected-1]
}

func compareEducationEntries(refs []educationReference, in educationAutofillInput) (educationAutofillResult, error) {
	r := educationAutofillResult{Entries: refs, Selected: in.Entry, Field: in.Field}
	if in.Entry == 0 && in.Field == "" && in.Value == "" {
		return r, nil
	}
	ref := r.Reference()
	if ref == nil {
		return educationAutofillResult{}, errors.New("choose an education entry from this reviewed résumé")
	}
	if len(in.Value) > 4096 {
		return educationAutofillResult{}, errors.New("the observed education field exceeds 4 KiB")
	}
	switch in.Field {
	case "school":
		r.Expected = ref.School
	case "credential":
		r.Expected = ref.Credential
	case "dates":
		r.Expected = ref.Dates
	default:
		return educationAutofillResult{}, errors.New("choose school, credential or dates")
	}
	clean := func(s string) string { return strings.Join(strings.Fields(norm.NFC.String(s)), " ") }
	got, want := clean(in.Value), clean(r.Expected)
	switch {
	case strings.EqualFold(got, want):
		r.Status, r.Message = "match", "The field matches this résumé entry."
	case want == "":
		r.Status, r.Message = "not_listed", "This résumé entry has no value for that field. Check what the employer filled in."
		if in.Field == "credential" && ref.Coursework != "" {
			r.Message = "This entry lists coursework. Check the degree field before claiming a credential."
		}
	case got == "":
		r.Status, r.Message = "empty", "The employer left this field blank. The approved wording is shown below."
	case in.Field == "dates" && educationDate(got) && educationDate(want):
		actual, aq := educationDateComparison(got)
		expected, eq := educationDateComparison(want)
		switch {
		case actual != expected:
			r.Status, r.Message = "different", "The dates or their precision differ. Check the complete dates of study in this entry."
		case aq != eq:
			r.Status, r.Message = "qualification_differs", "The calendar dates agree. Check whether the form describes graduation as expected or completed."
		default:
			r.Status, r.Message = "match", "The dates have the same meaning and precision."
		}
	case (in.Field == "school" && strings.EqualFold(got, clean(ref.Credential))) || (in.Field == "credential" && strings.EqualFold(got, clean(ref.School))):
		r.Status, r.Message = "other_field", "This value belongs in the other education field. Compare the school and credential below."
	case got != want && html.UnescapeString(got) == want:
		r.Status, r.Message = "escaped", "The form shows an escaped character. Use the spelling from the approved entry."
	case incorrectlyDecodedField(want, got):
		r.Status, r.Message = "encoding", "The spelling changed during text conversion. Use the spelling from the approved entry."
	case strings.HasPrefix(want, got):
		r.Status, r.Message = "partial", "The form contains only the beginning of the approved field. Check the complete wording below."
	default:
		r.Status, r.Message = "different", "Check this field against the approved entry below."
	}
	return r, nil
}

func educationDateComparison(text string) (calendar, qualifier string) {
	value, expected := educationDateValue(text)
	if expected {
		qualifier = "expected"
	} else {
		word, _, _ := strings.Cut(strings.ToLower(text), " ")
		if word == "graduated" || word == "completed" {
			qualifier = word
		}
	}
	return employmentDateKey(value), qualifier
}

func incorrectlyDecodedField(want, got string) bool {
	for _, encoding := range []*charmap.Charmap{charmap.ISO8859_1, charmap.Windows1252} {
		changed, _ := encoding.NewDecoder().String(want)
		if changed != want && strings.Join(strings.Fields(changed), " ") == got {
			return true
		}
	}
	return false
}
