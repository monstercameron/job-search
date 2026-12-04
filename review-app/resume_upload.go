package main

import (
	"errors"
	"fmt"
	"math/big"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type uploadInput struct {
	PreviewFormat string `json:"preview_format,omitempty" jsonschema:"Optional format of the earlier reviewed upload that produced the employer preview: pdf, docx or txt"`
	PreviewText   string `json:"preview_text,omitempty" jsonschema:"Optional full résumé text from that employer preview, compared locally to this reviewed version"`
	JobID         int64  `json:"job_id"`
	RunID         string `json:"run_id" jsonschema:"Approved résumé run for this job"`
	Accept        string `json:"accept,omitempty" jsonschema:"Comma-separated extensions or MIME types observed on the résumé field, for example .pdf,.docx. Leave blank if unspecified."`
	MaxSize       string `json:"max_size,omitempty" jsonschema:"Maximum size shown for this field, for example 500 KB, 2 MiB, or a byte count. Prefix with < for a strict limit."`
	Instructions  string `json:"instructions,omitempty" jsonschema:"Optional exact instructions beside the résumé field, excluding other attachments."`
}

type uploadEvidence struct {
	Source string `json:"source"`
	Text   string `json:"text"`
	Line   int    `json:"posting_line,omitempty"`
}

type resumeUploadFile struct {
	Format string `json:"format"`
	Name   string `json:"name"`
	MIME   string `json:"mime"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
	Path   string `json:"local_path"`
}

type uploadChoice struct {
	Status   string            `json:"status"`
	Message  string            `json:"message"`
	File     *resumeUploadFile `json:"file,omitempty"`
	Evidence []uploadEvidence  `json:"evidence,omitempty"`
}

var uploadTypes = map[string]string{"pdf": "application/pdf", "docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "txt": "text/plain"}

type uploadLimits struct {
	allowed    [][]string // each source limits the available formats independently
	preferred  []string
	maxBytes   *int64
	evidence   []uploadEvidence
	unresolved bool
}

func (p *uploadLimits) permits(ext string) bool {
	for _, formats := range p.allowed {
		if !slices.Contains(formats, ext) {
			return false
		}
	}
	return true
}

func (p *uploadLimits) limit(n int64) {
	if p.maxBytes == nil || n < *p.maxBytes {
		p.maxBytes = &n
	}
}

var sizeValue = regexp.MustCompile(`(?i)^([0-9]+(?:\.[0-9]+)?)\s*(bytes?|[km]i?b|b)?$`)

func uploadSize(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	strict := strings.HasPrefix(raw, "<") && !strings.HasPrefix(raw, "<=")
	if strict {
		raw = strings.TrimPrefix(raw, "<")
	} else {
		raw = strings.TrimPrefix(raw, "<=")
	}
	raw = strings.TrimSpace(raw)
	m := sizeValue.FindStringSubmatch(raw)
	if m == nil {
		return 0, errors.New("enter a file size such as 500 KB, 2 MiB or 250000 bytes")
	}
	scale := int64(1)
	switch strings.ToLower(m[2]) {
	case "kb":
		scale = 1000
	case "kib":
		scale = 1024
	case "mb":
		scale = 1000000
	case "mib":
		scale = 1048576
	}
	amount, ok := new(big.Rat).SetString(m[1])
	if !ok || amount.Sign() <= 0 {
		return 0, errors.New("the size limit must be positive")
	}
	amount.Mul(amount, new(big.Rat).SetInt64(scale))
	n := new(big.Int).Quo(amount.Num(), amount.Denom())
	if strict && amount.IsInt() {
		n.Sub(n, big.NewInt(1))
	}
	if !n.IsInt64() {
		return 0, errors.New("size limit is too large")
	}
	return n.Int64(), nil
}

var acceptToken = regexp.MustCompile(`^(?:\.?[a-z0-9][a-z0-9_+-]*|[a-z0-9.+-]+/(?:[a-z0-9.+-]+|\*))$`)

func allowedUploadFormats(raw string) ([]string, error) {
	var formats []string
	for _, entry := range strings.Split(raw, ",") {
		v := strings.ToLower(strings.TrimSpace(entry))
		switch v {
		case "word", "word document", "microsoft word":
			v = "docx"
		case "plain text":
			v = "txt"
		}
		if !acceptToken.MatchString(v) {
			return nil, fmt.Errorf("enter accepted types separated by commas, such as .pdf,.docx or application/pdf")
		}
		for ext, mime := range uploadTypes {
			if v == mime {
				v = ext
				break
			}
		}
		v = strings.TrimPrefix(v, ".")
		if !slices.Contains(formats, v) {
			formats = append(formats, v)
		}
	}
	return formats, nil
}

var resumeNoun = regexp.MustCompile(`\b(?:resumes?|curriculum vitae|cvs?)\b`)

const uploadFormatPattern = `(?:pdfs?|docx|doc|txt|rtf|odt|docm|pages|zip|png|jpe?g|plain[- ]text|(?:microsoft |ms )?word)`

var formatWord = regexp.MustCompile(`\b` + uploadFormatPattern + `\b`)
var wordExtension = regexp.MustCompile(`\b(?:(?:microsoft |ms )?word)(?: document| format| file)?\s*\(\s*\.(docx?|docm)\s*\)`)
var otherDocument = regexp.MustCompile(`\b(?:cover(?:ing)? letter|portfolio|writing sample|transcript|references|work samples?)s?\b`)
var specialUpload = regexp.MustCompile(`\b(?:combin(?:e|ed)|merg(?:e|ed)|password.protect(?:ed)?|zip archive|both)\b`)
var ambiguousUpload = regexp.MustCompile(`\b(?:not|never|except|excluding|instead|without|rather than|do not|don't|cannot|forbid(?:den)?|avoid)\b|\bno\s+(?:pdf|word|docx?|txt|rtf|plain text)`)
var maxIndicator = regexp.MustCompile(`\b(?:max(?:imum)?|limit|up to|no (?:larger|greater|more) than|at most|under|below|less than|smaller than)\b|<=?`)
var strictIndicator = regexp.MustCompile(`(?:under|below|less than|smaller than|<)\s*$`)
var sizeInText = regexp.MustCompile(`\b[0-9]+(?:\.[0-9]+)?\s*(?:bytes?|[km]i?b)\b`)
var sentenceBreak = regexp.MustCompile(`[.!?][\t ]+`)
var fileLabel = regexp.MustCompile(`^(?:(?:accepted|supported|allowed|required|preferred)\s+)?(?:file (?:types?|formats?|size)|formats?|maximum size|max\.? size|size limit)\b`)
var resumeLabel = regexp.MustCompile(`^(?:(?:upload|attach|submit|send|provide) )?(?:your )?(?:resume|cv|curriculum vitae)(?:\s*[/|]\s*(?:resume|cv))?[\s\.:*]*$`)
var adjacentFormat = regexp.MustCompile(`\b(?:resumes?|cvs?|curriculum vitae)\s*(?:[/|]\s*(?:resume|cv)\s*)?(?:(?:must|should|can|may) be\s+)?(?:(?:uploaded|submitted|provided|sent|attached)\s+)?(?:(?:as|in)\s+(?:(?:an?|the|either)\s+)?)?[\s(:,.\-]*` + uploadFormatPattern + `\b|\b` + uploadFormatPattern + `(?: file| document| format)?\s+(?:resume|cv)\b|\b(?:as|in)\s+(?:an?\s+)?` + uploadFormatPattern + `\s+(?:format|file|document)\b`)
var preferenceBefore = regexp.MustCompile(`\b(?:prefer(?:red|ably)?)[\s:(]+(?:an?\s+)?(\.?\b` + uploadFormatPattern + `\b)`)
var preferenceAfter = regexp.MustCompile(`\b(` + uploadFormatPattern + `)\b(?:\s+format)?\s+(?:is\s+)?preferred\b`)
var formatClause = regexp.MustCompile(`\b(?:file types?|file formats?|format only|accepted formats?|supported formats?|in (?:an? )?[a-z0-9]+ format)\b`)
var attachmentAction = regexp.MustCompile(`\b(?:attach|upload|submit|send|provide)(?:ed|ted)?\b`)
var fileSkillContext = regexp.MustCompile(`\b(?:experience|proficiency|skills?|knowledge|familiarity|expertise|proficient)\b`)
var explicitExtension = regexp.MustCompile(`(?:^|[ ,(:])\.[a-z][a-z0-9]{1,5}\b`)
var exclusionInstruction = regexp.MustCompile(`\b(?:do not|never|don't|cannot|avoid)\s+(?:attach|upload|submit|send)\b`)
var formatAnd = regexp.MustCompile(`\b` + uploadFormatPattern + `\s+and\s+\.?` + uploadFormatPattern + `\b`)
var fileListWords = regexp.MustCompile(`\b(?:or|and|only|please|format|files?|documents?|accepted|preferred|supported|allowed)\b`)

func formatList(t string) bool {
	if !formatWord.MatchString(t) {
		return false
	}
	rest := fileListWords.ReplaceAllString(formatWord.ReplaceAllString(t, ""), "")
	return strings.Trim(rest, " \t\r,./:;()|*-") == ""
}

func formatsInText(t string) []string {
	t = wordExtension.ReplaceAllString(t, "$1")
	var out []string
	for _, word := range formatWord.FindAllString(t, -1) {
		switch word {
		case "pdfs":
			word = "pdf"
		case "plain text", "plain-text":
			word = "txt"
		case "word", "ms word", "microsoft word":
			word = "docx"
		}
		if !slices.Contains(out, word) {
			out = append(out, word)
		}
	}
	return out
}

func uploadText(s string) string {
	return strings.ToLower(strings.NewReplacer("é", "e", "É", "e", "’", "'").Replace(strings.TrimSpace(s)))
}

// Interpret explicit résumé upload instructions. Keep the employer's words
// with the decision. A combined packet or unclear prohibition needs inspection.
func (p *uploadLimits) readInstructions(text, source string, field bool) {
	related := false
	for n, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			related = false
			continue
		}
		for _, part := range sentenceBreak.Split(line, -1) {
			quote := strings.TrimSpace(part)
			t := uploadText(strings.TrimLeft(quote, "#•*- "))
			resume, other := resumeNoun.MatchString(t), otherDocument.MatchString(t)
			label := fileLabel.MatchString(t)
			size := sizeInText.MatchString(t) && maxIndicator.MatchString(t)
			continuation := related && (label || formatList(t) || size && len(strings.Fields(t)) <= 6)
			related = !other && (resumeLabel.MatchString(t) || resume && adjacentFormat.MatchString(t) || continuation)
			if other && !resume || !field && !resume && !continuation {
				continue
			}
			formats := formatsInText(t)
			combined := other && (len(formats) > 0 || specialUpload.MatchString(t) || strings.Contains(t, "one file") || strings.Contains(t, "single file"))
			explicitType := explicitExtension.MatchString(t) && (field || attachmentAction.MatchString(t) && !fileSkillContext.MatchString(t))
			formatInstruction := adjacentFormat.MatchString(t) || formatClause.MatchString(t) || explicitType || exclusionInstruction.MatchString(t)
			if !(size || label || combined || formatInstruction || continuation || field && (len(formats) > 0 || maxIndicator.MatchString(t))) {
				continue
			}
			if len(formats) == 0 && !size && !combined && !label && !formatInstruction && !maxIndicator.MatchString(t) {
				continue
			}
			if resumeLabel.MatchString(t) {
				continue
			}
			e := uploadEvidence{Source: source, Text: quote}
			if !field {
				e.Line = n + 1
			}
			p.evidence = append(p.evidence, e)
			p.applyInstruction(t, formats, size, combined)
		}
	}
}

func (p *uploadLimits) applyInstruction(t string, formats []string, size, combined bool) {
	if combined || len(formats) > 1 && fileSkillContext.MatchString(t) || ambiguousUpload.MatchString(t) || specialUpload.MatchString(t) || formatAnd.MatchString(t) && !strings.Contains(t, "accept") && !strings.Contains(t, "support") && !fileLabel.MatchString(t) {
		p.unresolved = true
		return
	}
	if size {
		matches := sizeInText.FindAllStringIndex(t, -1)
		if len(matches) != 1 {
			p.unresolved = true
			return
		}
		start, end := matches[0][0], matches[0][1]
		value := t[start:end]
		if strictIndicator.MatchString(t[:start]) {
			value = "<" + value
		}
		limit, err := uploadSize(value)
		if err != nil {
			p.unresolved = true
			return
		}
		p.limit(limit)
	}
	if len(formats) == 0 {
		if !size {
			p.unresolved = true
		}
		return
	}
	if !strings.Contains(t, "prefer") {
		p.allowed = append(p.allowed, formats)
		return
	}
	if len(formats) == 1 {
		p.preferred = append(p.preferred, formats[0])
		return
	}
	match := preferenceAfter.FindStringSubmatch(t)
	if len(match) == 0 {
		match = preferenceBefore.FindStringSubmatch(t)
	}
	if len(match) == 0 {
		p.unresolved = true
		return
	}
	p.preferred = append(p.preferred, formatsInText(match[1])...)
	p.allowed = append(p.allowed, formats)
}

// Older approvals predate the field-layout measurement. Use only the files
// from that review. When a legacy attachment cannot be checked, its original
// selection rules still apply and the chosen attachment is verified below.
func reviewedFieldWraps(dir string, rec pipelineRecord) []wrappedResumeField {
	last := rec.Report.Rounds[len(rec.Report.Rounds)-1]
	var stored []wrappedResumeField
	if last.Exports != nil {
		stored = slices.Concat(last.Exports.WrappedEmployment, last.Exports.WrappedEducation)
		if last.Exports.WrappedEmployment != nil && last.Exports.WrappedEducation != nil {
			return stored
		}
	}
	_, plain, err := reviewedFileBytes(dir, rec, "txt")
	if err != nil {
		return stored
	}
	_, pdf, err := reviewedFileBytes(dir, rec, "pdf")
	if err != nil {
		return stored
	}
	text := string(plain)
	_, wrapped, err := inspectResumeFile(text, "pdf", pdf, true)
	if err != nil || len(wrapped) == 0 {
		return stored
	}
	_, word, err := reviewedFileBytes(dir, rec, "docx")
	if err != nil {
		return stored
	}
	if _, err = verifyResumeFile(text, "docx", word, true); err != nil {
		return stored
	}
	return wrapped
}

func chooseResumeUpload(dir string, rec pipelineRecord, in uploadInput) (uploadChoice, error) {
	if rec.Report.Status != "approved" {
		return uploadChoice{}, errors.New("select an approved résumé review")
	}
	if err := validatedApproval(rec.Report, rec.Hashes["pdf"]); err != nil {
		return uploadChoice{}, err
	}
	if len(in.Accept) > 1024 || len(in.MaxSize) > 60 || len(in.Instructions) > 4096 {
		return uploadChoice{}, errors.New("the upload field instructions exceed the input limit")
	}
	if len(in.PreviewText) > previewByteLimit {
		return uploadChoice{}, errors.New("the résumé preview exceeds 128 KiB")
	}
	if in.PreviewFormat != "" && uploadTypes[in.PreviewFormat] == "" {
		return uploadChoice{}, errors.New("choose PDF, Word or plain text for the previous upload")
	}
	var p uploadLimits
	if src := rec.Report.Posting; src != nil {
		p.readInstructions(src.Text, "Employer posting", false)
	}
	if s := strings.TrimSpace(in.Instructions); s != "" {
		p.readInstructions(s, "Résumé field", true)
	}
	if s := strings.TrimSpace(in.Accept); s != "" {
		formats, err := allowedUploadFormats(s)
		if err != nil {
			return uploadChoice{}, err
		}
		p.allowed = append(p.allowed, formats)
		p.evidence = append(p.evidence, uploadEvidence{"Résumé field types", s, 0})
	}
	if s := strings.TrimSpace(in.MaxSize); s != "" {
		n, err := uploadSize(s)
		if err != nil {
			return uploadChoice{}, err
		}
		p.limit(n)
		p.evidence = append(p.evidence, uploadEvidence{"Résumé field size limit", s, 0})
	}
	result := uploadChoice{Evidence: p.evidence}
	if p.unresolved {
		result.Status = "check_instructions"
		result.Message = "Read the quoted upload instructions before choosing a file."
		return result, nil
	}
	wrapped := reviewedFieldWraps(dir, rec)
	order := slices.Clone(p.preferred)
	var preview previewResult
	if in.PreviewFormat != "" && strings.TrimSpace(in.PreviewText) != "" {
		_, plain, err := reviewedFileBytes(dir, rec, "txt")
		if err != nil {
			return uploadChoice{}, err
		}
		preview = comparePreview(string(plain), in.PreviewText)
	}
	changedEncoding := preview.Encoding && in.PreviewFormat != "txt"
	if changedEncoding && len(p.allowed) > 0 && p.permits("txt") {
		// Keep other employer preferences first. Retry an explicitly accepted
		// format before reusing the file whose preview changed the spelling.
		order = slices.DeleteFunc(order, func(ext string) bool { return ext == in.PreviewFormat })
		order = append(order, "txt")
	}
	if len(wrapped) > 0 && len(p.allowed) > 0 && p.permits("docx") {
		order = append(order, "docx")
	}
	missing := len(preview.Omissions) > 0
	if missing && len(p.allowed) > 0 {
		// Try another employer-preferred file first, then the plain text
		// used for comparison. Keep the original as a size/type fallback.
		order = append(order, "txt", "docx", "pdf")
		order = slices.DeleteFunc(order, func(ext string) bool { return ext == in.PreviewFormat })
		order = append(order, in.PreviewFormat)
	} else {
		order = append(order, "pdf", "docx", "txt")
	}
	for _, ext := range order {
		if _, ok := uploadTypes[ext]; !ok {
			continue
		}
		if !p.permits(ext) || rec.Files[ext] == "" {
			continue
		}
		name, b, err := reviewedFileBytes(dir, rec, ext)
		if err != nil {
			return uploadChoice{}, err
		}
		if p.maxBytes != nil && int64(len(b)) > *p.maxBytes {
			continue
		}
		result.File = &resumeUploadFile{ext, name, uploadTypes[ext], len(b), rec.Hashes[ext], filepath.Join(pipelineDirectory(dir, rec.JobID), rec.ID, name)}
		result.Status = "selected"
		result.Message = "This reviewed file matches the supplied format and size information."
		if len(p.evidence) == 0 {
			result.Status = "default"
			result.Message = "PDF is the tracker default. Check the résumé field for employer-specific instructions."
		}
		if missing {
			if ext != in.PreviewFormat && len(p.allowed) > 0 {
				result.Message += " The earlier preview omitted a section or job. Try this accepted format and check the new preview for the missing material."
			} else {
				result.Message += " The earlier preview omitted a section or job. Check the employer’s extracted text or editable fields against the approved résumé."
			}
		}
		if changedEncoding {
			if ext == "txt" {
				result.Message += " The previous upload changed characters in the employer preview. The field accepts this verified plain-text version. Check its preview after uploading."
			} else if ext == in.PreviewFormat {
				result.Message += " The earlier preview of this format changed characters. Check the spelling in the employer form."
			}
		}
		if len(wrapped) > 0 {
			var labels []string
			for _, field := range wrapped {
				name := strings.ToLower(field.Label)
				if !slices.Contains(labels, name) {
					labels = append(labels, name)
				}
			}
			fields := strings.Join(labels, ", ")
			switch ext {
			case "docx":
				result.Message += " The PDF wraps these fields across lines (" + fields + "). The reviewed Word file keeps each field in one paragraph."
			case "pdf":
				result.Message += " Check these fields after upload because they wrap in this PDF (" + fields + ")."
			}
		}
		return result, nil
	}
	result.Status = "no_match"
	result.Message = "None of the approved files meets all supplied format and size requirements."
	return result, nil
}
