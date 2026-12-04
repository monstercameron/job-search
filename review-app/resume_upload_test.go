package main

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func verifyEncodingUploadSelection(t *testing.T, run reviewedResume, name string) {
	t.Helper()
	dir := t.TempDir()
	rec := pipelineRecord{ID: "20261203T140000Z-0123456789abcdef", JobID: 1, Report: run.Report}
	if err := storePipelineRecord(dir, &rec, run, name); err != nil {
		t.Fatal(err)
	}
	correct := run.Text
	broken := strings.Replace(correct, "Zoë", "ZoÃ«", 1)
	if correct == broken {
		t.Fatal("the fixture needs the candidate's accented name")
	}
	for _, tc := range []struct{ format, preview, accept, instructions, size, want string }{
		{"pdf", broken, ".pdf,.docx,.txt", "", "", "txt"},
		{"docx", broken, ".pdf,.docx,.txt", "", "", "txt"},
		{"pdf", correct, ".pdf,.txt", "", "", "pdf"},
		{"pdf", strings.Replace(correct, "Zoë", "Zoe", 1), ".pdf,.txt", "", "", "pdf"},
		{"pdf", broken, ".pdf,.docx", "", "", "pdf"},
		{"pdf", broken, ".pdf,.txt", "Résumé in PDF format only", "", "pdf"},
		{"pdf", broken, ".pdf,.docx,.txt", "Word preferred", "", "docx"},
		{"pdf", broken, ".pdf,.txt", "PDF preferred", "", "txt"},
		{"pdf", broken, "", "", "", "pdf"},
		{"txt", broken, ".pdf,.txt", "", "", "pdf"},
		{"pdf", broken, ".pdf,.txt", "", "1 B", ""},
	} {
		choice, err := chooseResumeUpload(dir, rec, uploadInput{Accept: tc.accept, MaxSize: tc.size, Instructions: tc.instructions, PreviewFormat: tc.format, PreviewText: tc.preview})
		if err != nil {
			t.Fatal(err)
		}
		if tc.want == "" {
			if choice.File != nil || choice.Status != "no_match" {
				t.Fatal(choice)
			}
		} else if choice.File == nil || choice.File.Format != tc.want || choice.File.SHA256 != rec.Hashes[tc.want] {
			t.Errorf("previous %s, formats %q, instructions %q: wanted %s, got %v", tc.format, tc.accept, tc.instructions, tc.want, choice.File)
		}
	}
}

func TestEmployerUploadInstructions(t *testing.T) {
	for _, tc := range []struct {
		name, text         string
		field              bool
		allowed, preferred []string
		max                int64
		check              bool
	}{
		{name: "Mochi posting", text: "Submit your resume as a PDF.", allowed: []string{"pdf"}},
		{name: "Procom posting", text: "Create Word templates.\nPlease send your resume in Word format only.", allowed: []string{"docx"}},
		{name: "scoped field", text: "Résumé / CV\nAccepted file types: .pdf, .docx, .txt\nMax size 2 MiB\nCover letter: PDF required", allowed: []string{"pdf", "docx", "txt"}, max: 2097152},
		{name: "case and strict size", text: "Upload your CV (DOCX, under 3 KB)", allowed: []string{"docx"}, max: 2999},
		{name: "follow-up size", text: "Submit your résumé as a DOCX.\nMaximum file size 1 KB", allowed: []string{"docx"}, max: 1000},
		{name: "skills with leading dot", text: "Show your experience with .NET on your resume."},
		{name: "mixed instructions and skills", text: "Send your resume as PDF with an example of your Word skills.", check: true},
		{name: "unknown named format", text: "Your résumé must be in XPS format.", check: true},
		{name: "plural", text: "Résumés must be sent as a PDF.", allowed: []string{"pdf"}},
		{name: "irrelevant skills", text: "Submit a résumé describing your Microsoft Word skills. PDF rendering is required.\nUpload your cover letter as a PDF."},
		{name: "both skills", text: "Your resume should demonstrate both teamwork and leadership."},
		{name: "legacy Word", text: "Submit your résumé in Microsoft Word (.doc) format.", allowed: []string{"doc"}},
		{name: "preference", text: "PDF preferred, but DOCX accepted", field: true, allowed: []string{"pdf", "docx"}, preferred: []string{"pdf"}},
		{name: "alternatives", text: "Upload your résumé as PDF or Word (Word preferred).", allowed: []string{"pdf", "docx"}, preferred: []string{"docx"}},
		{name: "soft Word", text: "Word preferred", field: true, preferred: []string{"docx"}},
		{name: "combined packet", text: "Upload your resume and cover letter as one PDF.", check: true},
		{name: "prohibition", text: "Do not upload a PDF résumé.", check: true},
		{name: "multiple attachments", text: "Send your resume in PDF and Word.", check: true},
		{name: "unsupported", text: "Submit your CV as RTF.", allowed: []string{"rtf"}},
		{name: "unknown type", text: "Submit your CV in .xps format.", check: true},
		{name: "worded limit", text: "Maximum file size: two megabytes", field: true, check: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p uploadLimits
			p.readInstructions(tc.text, "Fixture", tc.field)
			var a []string
			for _, group := range p.allowed {
				a = append(a, group...)
			}
			var max int64
			if p.maxBytes != nil {
				max = *p.maxBytes
			}
			if !reflect.DeepEqual(a, tc.allowed) || !reflect.DeepEqual(p.preferred, tc.preferred) || max != tc.max || p.unresolved != tc.check {
				t.Fatalf("allowed=%v preferred=%v max=%d check=%v evidence=%v", a, p.preferred, max, p.unresolved, p.evidence)
			}
		})
	}
}

func TestUploadFieldTypesAndSize(t *testing.T) {
	out, err := allowedUploadFormats(" .PDF, application/pdf, application/msword, APPLICATION/VND.OPENXMLFORMATS-OFFICEDOCUMENT.WORDPROCESSINGML.DOCUMENT, text/plain ")
	if err != nil || !reflect.DeepEqual(out, []string{"pdf", "application/msword", "docx", "txt"}) {
		t.Fatal(out, err)
	}
	if _, err := allowedUploadFormats(".docx .pdf"); err == nil {
		t.Fatal("ambiguous list parsed")
	}
	for text, want := range map[string]int64{"1 KB": 1000, "1 KiB": 1024, "<0.5 KiB": 511, "<=512 bytes": 512, "0.0015 KB": 1, "<1.1 B": 1} {
		if got, err := uploadSize(text); err != nil || got != want {
			t.Errorf("%s: %d %v", text, got, err)
		}
	}
	for _, text := range []string{"", "0", "-5", "five MB", "<<2 KB", "<=<20 B", "2 MB + 1"} {
		if _, err := uploadSize(text); err == nil {
			t.Errorf("accepted %q", text)
		}
	}
}

func verifyReviewedUploadSelection(t *testing.T, dir string, rec pipelineRecord) {
	t.Helper()
	old := rec.Report.Posting
	rec.Report.Posting = &postingSnapshot{Text: "Please send your resume in Word format only."}
	for _, tc := range []struct{ accept, status, ext string }{
		{".doc,.docx,.pdf", "selected", "docx"}, {".pdf", "no_match", ""}, {"application/msword", "no_match", ""},
	} {
		choice, err := chooseResumeUpload(dir, rec, uploadInput{Accept: tc.accept})
		if err != nil || choice.Status != tc.status {
			t.Fatalf("%v %v", choice, err)
		}
		if tc.ext == "" {
			if choice.File != nil {
				t.Fatal("attached conflicting file")
			}
			continue
		}
		f := choice.File
		if f == nil || f.Format != tc.ext || f.Bytes == 0 || f.MIME != uploadTypes[tc.ext] || f.SHA256 != rec.Hashes[tc.ext] {
			t.Fatal(f)
		}
		for _, bound := range []struct {
			size   string
			status string
		}{{fmt.Sprint(f.Bytes), "selected"}, {fmt.Sprintf("<%d", f.Bytes), "no_match"}} {
			res, err := chooseResumeUpload(dir, rec, uploadInput{Accept: tc.accept, MaxSize: bound.size})
			if err != nil || res.Status != bound.status {
				t.Fatal(bound, res, err)
			}
		}
	}
	rec.Report.Posting = old
	verifyLongFieldUploadSelection(t, dir, rec)
	verifyOmittedSectionUploadSelection(t, dir, rec)
}

func verifyOmittedSectionUploadSelection(t *testing.T, dir string, rec pipelineRecord) {
	t.Helper()
	rec.Report.Posting = nil
	_, plain, err := reviewedFileBytes(dir, rec, "txt")
	if err != nil {
		t.Fatal(err)
	}
	preview, _, found := strings.Cut(string(plain), "\nSKILLS\n")
	if !found {
		t.Fatal("fixture missing its expected skills section")
	}
	for _, tc := range []struct{ original, accept, instructions, max, want string }{
		{"pdf", ".pdf,.docx", "", "", "docx"},
		{"pdf", ".pdf,.docx,.txt", "", "", "txt"},
		{"pdf", ".pdf,.docx,.txt", "Word preferred", "", "docx"},
		{"pdf", ".pdf,.docx,.txt", "PDF preferred", "", "txt"},
		{"pdf", ".pdf,.txt", "Upload résumé as PDF only", "", "pdf"},
		{"docx", ".docx,.pdf", "", "", "pdf"},
		{"txt", ".docx,.txt", "", "", "docx"},
		{"pdf", "", "", "", "pdf"},
		{"", ".pdf,.docx", "", "", "pdf"},
		{"pdf", ".pdf,.docx", "", "1 B", ""},
		{"pdf", ".docx,.pdf", "Submit the résumé and cover letter as one PDF", "", ""},
	} {
		result, err := chooseResumeUpload(dir, rec, uploadInput{Accept: tc.accept, MaxSize: tc.max, Instructions: tc.instructions, PreviewFormat: tc.original, PreviewText: preview})
		if err != nil {
			t.Fatal(err)
		}
		if tc.want == "" {
			if result.File != nil {
				t.Fatal(tc, result)
			}
			continue
		}
		if result.File == nil || result.File.Format != tc.want || result.File.SHA256 != rec.Hashes[tc.want] {
			t.Fatalf("%+v: %+v", tc, result)
		}
		if tc.original != "" && !strings.Contains(result.Message, "omitted") {
			t.Fatal(result.Message)
		}
	}
}

func verifyLongFieldUploadSelection(t *testing.T, dir string, rec pipelineRecord) {
	t.Helper()
	rec.Report.Posting = nil
	// Keep this synthetic parse result local to the upload-selection cases.
	rec.Report.Rounds = slices.Clone(rec.Report.Rounds)
	last := &rec.Report.Rounds[len(rec.Report.Rounds)-1]
	check := *last.Exports
	last.Exports = &check
	for _, tc := range []struct {
		wrap           bool
		in             uploadInput
		format, status string
	}{
		{false, uploadInput{Accept: ".docx,.pdf"}, "pdf", "selected"},
		{true, uploadInput{}, "pdf", "default"},
		{true, uploadInput{MaxSize: "2MiB"}, "pdf", "selected"},
		{true, uploadInput{Accept: ".pdf,.docx"}, "docx", "selected"},
		{true, uploadInput{Accept: ".pdf,.doc"}, "pdf", "selected"},
		{true, uploadInput{Accept: ".pdf,.docx", Instructions: "PDF preferred, but DOCX accepted"}, "pdf", "selected"},
		{true, uploadInput{Accept: ".pdf,.docx", Instructions: "Résumé in Word format only"}, "docx", "selected"},
		{true, uploadInput{Accept: ".txt"}, "txt", "selected"},
		{true, uploadInput{Accept: ".pdf,.docx", MaxSize: "1 B"}, "", "no_match"},
	} {
		check.WrappedEmployment = nil
		if tc.wrap {
			check.WrappedEmployment = []wrappedResumeField{{"Job title", "Senior Reporting Engineer"}}
		}
		result, e := chooseResumeUpload(dir, rec, tc.in)
		if e != nil || result.Status != tc.status {
			t.Fatal(tc, result, e)
		}
		got := ""
		if result.File != nil {
			got = result.File.Format
		}
		if got != tc.format {
			t.Fatal(tc, result)
		}
	}
}
