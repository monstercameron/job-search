package main

import (
	"errors"
	"strings"

	"golang.org/x/text/unicode/norm"
)

type employmentAutofillInput struct {
	JobID    int64  `json:"job_id"`
	RunID    string `json:"run_id" jsonschema:"Approved résumé run ID"`
	Entry    int    `json:"entry,omitempty" jsonschema:"One-based entry from this run's list. Omit to list its comparable work entries."`
	JobTitle string `json:"job_title,omitempty" jsonschema:"Title observed on the employer form. Empty means the field is blank."`
	Employer string `json:"employer,omitempty" jsonschema:"Employer observed on the same form row. Empty means the field is blank."`
}

type employmentReference struct {
	Number   int    `json:"entry"`
	Title    string `json:"job_title"`
	Employer string `json:"employer"`
	Dates    string `json:"dates,omitempty"`
}

type employmentAutofillResult struct {
	Entries        []employmentReference `json:"entries"`
	Selected       int                   `json:"selected,omitempty"`
	TitleStatus    string                `json:"job_title_status,omitempty"`
	EmployerStatus string                `json:"employer_status,omitempty"`
	Message        string                `json:"message,omitempty"`
}

func employmentReferences(text string) []employmentReference {
	return employmentReferencesFromLines(resumeDisplayLines(text))
}

func employmentReferencesFromLines(lines []resumeLine) []employmentReference {
	entries := []employmentReference{}
	work := false
	for i, l := range lines {
		if l.Kind == "heading" {
			work = pipelineSection(l.Text) == "EXPERIENCE"
		}
		if !work || l.Kind != "roleTitle" || i+1 >= len(lines) || lines[i+1].Kind != "roleEmployer" {
			continue
		}
		entry := employmentReference{Number: len(entries) + 1, Title: l.Text, Employer: lines[i+1].Text}
		if i+2 < len(lines) && lines[i+2].Kind == "roleDates" {
			entry.Dates = lines[i+2].Text
		}
		entries = append(entries, entry)
	}
	return entries
}

func employmentFieldStatus(observed, expected, other string) string {
	clean := func(s string) string { return strings.Join(strings.Fields(norm.NFC.String(s)), " ") }
	value := clean(observed)
	switch {
	case value == "":
		return "empty"
	case strings.EqualFold(value, clean(expected)):
		return "match"
	case strings.EqualFold(value, clean(other)):
		return "other_field"
	default:
		return "different"
	}
}

func compareEmploymentEntries(entries []employmentReference, in employmentAutofillInput) (employmentAutofillResult, error) {
	result := employmentAutofillResult{Entries: entries}
	if in.Entry == 0 && in.JobTitle == "" && in.Employer == "" {
		return result, nil
	}
	if in.Entry < 1 || in.Entry > len(entries) {
		return result, errors.New("choose a listed work entry from this reviewed résumé")
	}
	entry := entries[in.Entry-1]
	result.Selected = entry.Number
	result.TitleStatus = employmentFieldStatus(in.JobTitle, entry.Title, entry.Employer)
	result.EmployerStatus = employmentFieldStatus(in.Employer, entry.Employer, entry.Title)
	switch {
	case result.TitleStatus == "match" && result.EmployerStatus == "match":
		result.Message = "The job title and employer match this résumé entry."
	case result.TitleStatus == "other_field" && result.EmployerStatus == "other_field":
		result.Message = "The employer form swapped the job title and employer."
	default:
		result.Message = "Check the fields below against this résumé entry."
	}
	return result, nil
}

func (r employmentAutofillResult) Reference() *employmentReference {
	if r.Selected < 1 || r.Selected > len(r.Entries) {
		return nil
	}
	return &r.Entries[r.Selected-1]
}

func workFieldLabel(status string) string {
	switch status {
	case "match":
		return "Matches"
	case "empty":
		return "Blank on the form"
	case "other_field":
		return "Contains the other field"
	default:
		return "Different from the résumé"
	}
}
func (r employmentAutofillResult) TitleLabel() string    { return workFieldLabel(r.TitleStatus) }
func (r employmentAutofillResult) EmployerLabel() string { return workFieldLabel(r.EmployerStatus) }

func compareReviewedEmployment(dir string, rec pipelineRecord, in employmentAutofillInput) (employmentAutofillResult, error) {
	_, data, err := reviewedFileBytes(dir, rec, "txt")
	if err != nil {
		return employmentAutofillResult{}, err
	}
	return compareEmploymentEntries(employmentReferences(string(data)), in)
}
