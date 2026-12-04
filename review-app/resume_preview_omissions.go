package main

import (
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"
)

type previewOmission struct {
	Kind      string `json:"kind"`
	Label     string `json:"label"`
	FirstLine int    `json:"first_line"`
	LastLine  int    `json:"last_line"`
}

type previewBlock struct {
	previewOmission
	words string
}

// Use the archived file's physical line numbers. If the import parser has
// joined, split or reordered a legacy layout, keep the ordinary line diff.
func previewBlocks(reference string) []previewBlock {
	raw := strings.Split(norm.NFC.String(reference), "\n")
	fields := parseResume(reference)
	if len(raw) != len(fields) {
		return nil
	}
	for i, field := range fields {
		line := strings.TrimSpace(raw[i])
		if field.Kind == "heading" {
			line = strings.ToUpper(strings.TrimSuffix(line, ":"))
		} else if body, marked := sourceBullet(line); marked {
			line = body
		}
		if line != field.Text {
			return nil
		}
	}

	var blocks []previewBlock
	add := func(kind, label string, start, end int) {
		for start < end && strings.TrimSpace(raw[start]) == "" {
			start++
		}
		for end > start && strings.TrimSpace(raw[end-1]) == "" {
			end--
		}
		if start < end {
			words := strings.TrimSpace(previewWords(strings.Join(raw[start:end], "\n")))
			blocks = append(blocks, previewBlock{previewOmission{kind, label, start + 1, end}, words})
		}
	}
	kind, start, work := "identity", 0, false
	for i := 0; i < len(fields); {
		line := fields[i]
		switch {
		case line.Kind == "heading":
			add(kind, "", start, i)
			add("heading", line.Text, i, i+1)
			work = pipelineSection(line.Text) == "EXPERIENCE"
			i++
			kind, start = "content", i
		case work && line.Kind == "roleTitle" && i+1 < len(fields) && fields[i+1].Kind == "roleEmployer":
			add(kind, "", start, i)
			label := line.Text + " at " + fields[i+1].Text
			end := i + 2
			if end < len(fields) && fields[end].Kind == "roleDates" {
				end++
			}
			for end < len(fields) && (fields[end].Kind == "bullet" || fields[end].Kind == "blank") {
				end++
			}
			add("employment", label, i, end)
			i, start = end, end
		default:
			i++
		}
	}
	add(kind, "", start, len(fields))
	return blocks
}

// Count ways to read the complete preview by keeping or dropping whole blocks.
// Two paths to the same byte offset suffice to establish ambiguity. Keep the
// counts so the unique path, when one exists, can be traced back to source lines.
func retainedPreviewBlocks(blocks []previewBlock, actual string) []bool {
	text := strings.TrimSpace(actual) + " "
	paths := []map[int]int{{0: 1}}
	for _, block := range blocks {
		part := block.words + " "
		previous := paths[len(paths)-1]
		next := make(map[int]int, len(previous))
		for offset, count := range previous {
			next[offset] = min(2, next[offset]+count)
			if strings.HasPrefix(text[offset:], part) {
				end := offset + len(part)
				next[end] = min(2, next[end]+count)
			}
		}
		paths = append(paths, next)
	}
	offset := len(text)
	if paths[len(blocks)][offset] != 1 {
		return nil
	}
	kept := make([]bool, len(blocks))
	for i := len(blocks) - 1; i >= 0; i-- {
		if paths[i][offset] == 0 {
			kept[i] = true
			offset -= len(blocks[i].words) + 1
		}
	}
	return kept
}

func missingPreviewBlocks(reference, actual string) []previewOmission {
	blocks := previewBlocks(reference)
	kept := retainedPreviewBlocks(blocks, actual)
	if len(kept) == 0 || blocks[0].Kind != "identity" || !kept[0] {
		return nil
	}

	var missing []previewOmission
	hasBody := false
	for i := 1; i < len(blocks); {
		header := blocks[i]
		end := i + 1
		for end < len(blocks) && blocks[end].Kind != "heading" {
			end++
		}
		body := kept[i+1 : end]
		if header.Kind != "heading" || len(body) == 0 {
			return nil
		}
		if !slices.Contains(body, true) {
			first := header.FirstLine
			if kept[i] {
				first = blocks[i+1].FirstLine
			}
			missing = append(missing, previewOmission{"section", header.Label, first, blocks[end-1].LastLine})
		} else {
			if !kept[i] {
				return nil
			}
			hasBody = true
			for j := i + 1; j < end; j++ {
				if !kept[j] {
					if blocks[j].Kind != "employment" {
						return nil
					}
					missing = append(missing, blocks[j].previewOmission)
				}
			}
		}
		i = end
	}
	if !hasBody {
		return nil
	}
	return missing
}
