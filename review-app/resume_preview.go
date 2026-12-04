package main

import (
	"errors"
	"html"
	"strings"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/unicode/norm"
)

const previewByteLimit = 128 * 1024

type previewInput struct {
	JobID int64  `json:"job_id"`
	RunID string `json:"run_id" jsonschema:"Approved résumé run ID"`
	Text  string `json:"text" jsonschema:"Full text shown in the employer's résumé preview"`
}

type previewLine struct {
	Number int    `json:"line"`
	Text   string `json:"expected"`
}

type previewResult struct {
	Status    string            `json:"status"`
	Message   string            `json:"message"`
	Lines     []previewLine     `json:"lines_not_found,omitempty"`
	Omissions []previewOmission `json:"omissions,omitempty"`
	Encoding  bool              `json:"character_encoding_difference,omitempty"`
	Entities  bool              `json:"escaped_characters,omitempty"`
}

func checkReviewedPreview(dir string, in previewInput) (previewResult, error) {
	if len(in.Text) > previewByteLimit {
		return previewResult{}, errors.New("the résumé preview exceeds 128 KiB")
	}
	_, reference, err := pipelineFile(dir, in.JobID, in.RunID, "txt")
	if err != nil {
		return previewResult{}, err
	}
	return comparePreview(string(reference), in.Text), nil
}

// Keep punctuation and accents significant. Wrap spaces around normalized text
// so a whole word such as Go cannot match inside a longer word such as Golang.
func previewWords(text string) string {
	return " " + comparableResume(norm.NFC.String(text)) + " "
}

func comparePreview(reference, observed string) previewResult {
	actual := previewWords(observed)
	if actual == "  " {
		return previewResult{Status: "empty", Message: "The employer preview contains no résumé text."}
	}
	if actual == previewWords(reference) {
		return previewResult{Status: "match", Message: "The preview preserves the résumé wording and reading order. Spacing, line wrapping and list markers can differ."}
	}
	result := previewResult{Status: "different", Message: "The preview differs from the approved résumé. The following lines could not be found with their original wording."}
	decoded := html.UnescapeString(actual)
	for i, source := range strings.Split(reference, "\n") {
		line := previewWords(source)
		if line == "  " || strings.Contains(actual, line) {
			continue
		}
		result.Lines = append(result.Lines, previewLine{Number: i + 1, Text: strings.TrimSpace(source)})
		for _, word := range strings.Fields(line) {
			// Only flag a transformation when it explains a specific source
			// word in the observed preview. Never use a repair to award a match.
			token := " " + word + " "
			if strings.Contains(actual, token) {
				continue
			}
			if decoded != actual && strings.Contains(decoded, token) {
				result.Entities = true
			}
			for _, encoding := range []*charmap.Charmap{charmap.ISO8859_1, charmap.Windows1252} {
				garbled, _ := encoding.NewDecoder().String(word)
				if garbled != word && strings.Contains(actual, previewWords(garbled)) {
					result.Encoding = true
				}
			}
		}
	}
	if len(result.Lines) == 0 {
		result.Message = "Every résumé line appears in the preview. The order, repeated wording or additional text differs."
	}
	result.Omissions = missingPreviewBlocks(reference, actual)
	if len(result.Omissions) != 0 {
		result.Message = "The supplied preview omits the material listed below. The remaining wording and order match the approved résumé."
	}
	return result
}
