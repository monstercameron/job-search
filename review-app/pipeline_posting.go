package main

import (
	"context"
	"encoding/json"
	"fmt"
	stdhtml "html"
	"net/http"
	"regexp"
	"strings"
	"time"

	"golang.org/x/net/html"
)

type boardJob struct {
	ID                                             json.RawMessage
	Title, Text, JobURL, Content                   string
	Description, DescriptionPlain, DescriptionHTML string
	Additional, AdditionalPlain                    string
	Lists                                          []struct{ Text, Content string }
}

const postingTextLimit = 96 * 1024

type postingSnapshot struct {
	CriteriaBasis string             `json:"criteria_basis,omitempty"`
	Criteria      []postingCriterion `json:"assessed_criteria,omitempty"`
	Origin        string             `json:"origin"`
	URL           string             `json:"url,omitempty"`
	ReadAt        string             `json:"read_at,omitempty"`
	Title         string             `json:"published_title,omitempty"`
	Note          string             `json:"note,omitempty"`
	Text          string             `json:"text,omitempty"`
	Cached        bool               `json:"saved_copy,omitempty"`
	Fields        map[string]string  `json:"tracker_fields,omitempty"`
}

type generationInput struct {
	RecentExperienceFirst bool   `json:"recent_experience_first,omitempty" jsonschema:"Order selected employment by recency for this résumé. The default uses the saved order."`
	UseSavedContacts      bool   `json:"use_saved_contacts,omitempty" jsonschema:"Keep the name and reply details from the saved résumé for this job."`
	ASCIIWebAddresses     bool   `json:"ascii_web_addresses,omitempty" jsonschema:"Print international contact and project web addresses in their equivalent ASCII URL form for older importers."`
	JobID                 int64  `json:"job_id"`
	PostingText           string `json:"posting_text,omitempty" jsonschema:"Optional plain text copied from this employer listing, up to 96 KiB. Include headings and requirements."`
	PostingURL            string `json:"posting_url,omitempty" jsonschema:"Original listing URL, required with posting_text. Must match the saved job."`
}

func (in generationInput) validate(raw string) error {
	if len(in.PostingText) > postingTextLimit {
		return fmt.Errorf("posting text exceeds 96 KiB")
	}
	if strings.TrimSpace(in.PostingText) != "" && (formIdentity(raw) == "" || formIdentity(raw) != formIdentity(in.PostingURL)) {
		return fmt.Errorf("the posting text must belong to the current job URL")
	}
	return nil
}

var escapedPostingTag = regexp.MustCompile(`(?i)&(?:amp;)?lt;/?(?:p|div|h[1-6]|ul|ol|li|br|strong|span|section|b)(?:\s|/?&)`)
var literalPostingTag = regexp.MustCompile(`(?i)</?(?:p|div|h[1-6]|ul|ol|li|br|strong|span|section|b)(?:\s|/?>)`)

// Some employers use a bold paragraph as a subsection inside a named list.
func boldSubheading(n *html.Node) bool {
	var child *html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.TextNode && strings.TrimSpace(c.Data) == "" {
			continue
		}
		if child != nil || c.Type != html.ElementNode || (c.Data != "strong" && c.Data != "b") {
			return false
		}
		child = c
	}
	if child == nil {
		return false
	}
	var text strings.Builder
	for c := child.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.TextNode {
			return false
		}
		text.WriteString(c.Data)
	}
	s := strings.TrimSpace(text.String())
	return s != "" && len(strings.Fields(s)) <= 10 && !strings.HasSuffix(s, ".")
}

func postingHTML(raw string) string {
	raw = strings.TrimSpace(raw)
	for i := 0; i < 2 && escapedPostingTag.MatchString(raw) && !literalPostingTag.MatchString(raw); i++ {
		raw = stdhtml.UnescapeString(raw)
	}
	doc, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		return ""
	}
	var line strings.Builder
	indent := ""
	var lines []string
	flush := func() {
		if t := strings.Join(strings.Fields(line.String()), " "); t != "" && t != "-" && t != "##" {
			lines = append(lines, indent+t)
		}
		line.Reset()
		indent = ""
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			line.WriteString(n.Data)
			return
		}
		block := false
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "style", "noscript", "template":
				return
			case "p", "div", "section", "article", "ul", "ol", "li", "br", "h1", "h2", "h3", "h4", "h5", "h6", "tr", "hr":
				block = true
				// A paragraph inside a list item still belongs to that bullet.
				marker := strings.TrimSpace(line.String())
				if marker != "-" && marker != "##" {
					flush()
				}
				switch n.Data {
				case "p", "div":
					if marker != "-" && marker != "##" && boldSubheading(n) {
						line.WriteString("### ")
					}
				case "li":
					for parent := n.Parent; parent != nil; parent = parent.Parent {
						if parent.Type == html.ElementNode && parent.Data == "li" {
							indent += "  "
						}
					}
					line.WriteString("- ")
				case "h1", "h2", "h3", "h4", "h5", "h6":
					line.WriteString("## ")
				}
			case "td", "th":
				line.WriteByte(' ')
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if block {
			flush()
		}
	}
	walk(doc)
	flush()
	return strings.Join(lines, "\n")
}

func (j boardJob) body(provider string) string {
	switch provider {
	case "Greenhouse":
		return postingHTML(j.Content)
	case "Ashby":
		if body := postingHTML(j.DescriptionHTML); body != "" {
			return body
		}
		return strings.TrimSpace(j.DescriptionPlain)
	case "Lever":
		var parts []string
		add := func(markup, plain string) {
			t := postingHTML(markup)
			if t == "" {
				t = strings.TrimSpace(plain)
			}
			if t != "" {
				parts = append(parts, t)
			}
		}
		add(j.Description, j.DescriptionPlain)
		for _, section := range j.Lists {
			if t := strings.TrimSpace(section.Text); t != "" {
				parts = append(parts, "## "+t)
			}
			add(section.Content, "")
		}
		// Additional text is outside the last named Lever section.
		if strings.TrimSpace(j.Additional+j.AdditionalPlain) != "" {
			parts = append(parts, "## Additional information")
			add(j.Additional, j.AdditionalPlain)
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func resolvePosting(ctx context.Context, client *http.Client, raw string, in generationInput, dir string) (postingSnapshot, error) {
	if err := in.validate(raw); err != nil {
		return postingSnapshot{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if t := strings.TrimSpace(in.PostingText); t != "" {
		return postingSnapshot{Origin: "Provided posting text", URL: raw, ReadAt: now, Text: t}, nil
	}
	status, note, record := readBoardPosting(ctx, client, raw)
	if err := ctx.Err(); err != nil {
		return postingSnapshot{}, err
	}
	p := publicBoard(raw)
	if status == "Open" {
		body := record.body(p.Provider)
		if body != "" && len(body) <= postingTextLimit {
			title := record.Title
			if title == "" {
				title = record.Text
			}
			return postingSnapshot{Origin: p.Provider + " public listing", URL: raw, ReadAt: now, Title: title, Text: body}, nil
		}
		if len(body) > postingTextLimit {
			note += " · description exceeds 96 KiB"
		} else {
			note += " · no description supplied"
		}
	}
	// Previous reviews are immutable. Keep the original capture time when a
	// stored copy supplies evidence during an outage or on an unsupported board.
	if status != "Closed" && dir != "" && formIdentity(raw) != "" {
		hist, err := pipelineHistory(dir, in.JobID)
		if err != nil {
			return postingSnapshot{}, err
		}
		for _, run := range hist {
			old := run.Report.Posting
			if old != nil && old.Text != "" && formIdentity(old.URL) == formIdentity(raw) {
				return postingSnapshot{Origin: old.Origin, Cached: true, URL: raw, ReadAt: old.ReadAt, Title: old.Title, Text: old.Text, Note: note}, nil
			}
		}
	}
	return postingSnapshot{Origin: "Saved tracker fields", URL: raw, Note: note}, nil
}

// Only section names identify qualifications. Preserve alternatives together
// and omit employer benefits and policies from the individual review rows.
var postingHeading = regexp.MustCompile(`(?i)^(?:(?:basic|minimum|required|essential|preferred|desired|additional|professional|technical|key|core|primary|main)\s+)*(?:qualifications?|requirements?|responsibilities|skills?(?: and experience)?|duties)(?: and (?:qualifications|responsibilities|requirements|skills|duties|experience))?$`)

func sectionCategory(line string) string {
	h := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(strings.TrimLeft(line, "# ")), ":")))
	h = strings.ReplaceAll(h, "’", "'")
	switch h {
	case "what you'll do", "what you will do", "what you'll be doing", "what you will be doing", "what you'll work on", "your role", "your impact", "what you'll own", "the work":
		return "Responsibility"
	case "what you'll bring", "what you bring", "what we're looking for", "what we are looking for", "what you'll need", "what you need", "who you are", "what makes you a good fit":
		return "Published qualification"
	case "nice to have", "nice to haves", "nice-to-have", "bonus points", "bonus points if", "bonus points for", "preferred", "a plus":
		return "Published preference"
	}
	if postingHeading.MatchString(h) {
		if strings.Contains(h, "preferred") || strings.Contains(h, "desired") {
			return "Published preference"
		}
		if strings.Contains(h, "responsibilities") || strings.Contains(h, "duties") {
			return "Responsibility"
		}
		return "Published qualification"
	}
	return ""
}

func isPostingBoundary(line string) bool {
	h := strings.ToLower(line)
	if len(strings.Fields(h)) > 10 || strings.HasPrefix(h, "-") || strings.HasPrefix(h, "•") {
		return false
	}
	switch {
	case h == "how we work with ai", h == "benefits", h == "perks", h == "compensation", h == "salary", h == "equal opportunity", h == "how to apply",
		strings.HasPrefix(h, "about "), strings.HasPrefix(h, "what we offer"), strings.HasPrefix(h, "our benefits"), strings.HasPrefix(h, "why join"), strings.HasPrefix(h, "compensation and"), strings.HasPrefix(h, "our hiring process"):
		return true
	}
	return false
}
