package main

import (
	"slices"
	"strings"
)

// Metadata is searchable for explaining a mention. Its text never appears in
// a skill citation or in the metadata labels returned to the caller.
type resumeSkillPassages struct {
	professional []evidenceLine
	metadata     []evidenceLine
}

func (s *resumeSkillPassages) context(field, text string) {
	if text = strings.TrimSpace(text); text != "" {
		s.metadata = append(s.metadata, evidenceLine{field, normalizeWording(text)})
	}
}

func skillContextField(kind string) string {
	switch kind {
	case "name":
		return "candidate name"
	case "contact":
		return "contact details"
	case "workHeading":
		return "work heading"
	case "roleEmployer":
		return "employer"
	case "roleDates", "educationDates":
		return "dates"
	case "projectTitle":
		return "project name"
	case "projectDetails":
		return "project details"
	case "educationSchool":
		return "school"
	case "heading":
		return "section heading"
	}
	return ""
}

// Keep dotted technology names and stack notation such as ASP.NET/C# and
// Node.js/Express. Only explicit links or recognizable bare hosts are addresses.
func skillLineParts(line string) (string, string) {
	var refs []string
	remove := func(value string) string { refs = append(refs, value); return " " }
	plain := resumeLink.ReplaceAllStringFunc(line, remove)
	plain = emailRe.ReplaceAllStringFunc(plain, remove)
	for _, link := range slices.Backward(resumeWebLinks(plain)) {
		value := plain[link.start:link.end]
		host, _, _ := strings.Cut(strings.ToLower(value), "/")
		host, _, _ = strings.Cut(host, "?")
		host, _, _ = strings.Cut(host, "#")
		if dottedTechnology(host) || host == "socket.io" || host == "draw.io" || strings.HasSuffix(host, ".js") {
			continue
		}
		if strings.ContainsAny(value, "/?#") || strings.Count(host, ".") > 1 || strings.HasSuffix(host, ".com") || strings.HasSuffix(host, ".org") || strings.HasSuffix(host, ".test") {
			refs = append(refs, value)
			plain = plain[:link.start] + " " + plain[link.end:]
		}
	}
	return normalizeWording(plain), strings.Join(refs, " ")
}

func (s *resumeSkillPassages) mentionsOnlyIn(terms []string) []string {
	var fields []string
	for _, term := range terms {
		for _, ev := range matchRequirement(s.metadata, term).Lines {
			if !slices.Contains(fields, ev.Line) {
				fields = append(fields, ev.Line)
			}
		}
	}
	return fields
}

func structuredSkillInput(lines []resumeLine, p ProfilePage) bool {
	// Pasted excerpts are valid inputs. Their first sentence is evidence,
	// even though the full-document parser initially calls that line a name.
	for i, l := range lines {
		if l.Kind == "heading" && standardHeadings[l.Text] {
			return true
		}
		if l.Kind == "name" && (equalResumeText(l.Text, strings.TrimSpace(p.F["name"])) || (i+1 < len(lines) && lines[i+1].Kind == "contact" && len(strings.Fields(l.Text)) <= 4 && !strings.ContainsAny(l.Text, ".!?;:"))) {
			return true
		}
	}
	return false
}

func resumeSkillEvidence(text string, p ProfilePage, omitSummary bool) resumeSkillPassages {
	var result resumeSkillPassages
	var general []evidenceLine
	lines := parseResumeWithProfile(text, p)
	structured := structuredSkillInput(lines, p)
	section, credentialScope := "", ""
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if !structured {
			// Without a document header, keep whole narrative snippets and
			// scrub the address portion of an inline link or email below.
			l.Kind = "text"
		}
		if l.Kind == "name" && structured && !equalResumeText(l.Text, strings.TrimSpace(p.F["name"])) {
			if _, marked := sourceBullet(l.Text); marked || equalResumeText(l.Text, p.F["headline"]) || slices.ContainsFunc(p.Experience, func(e ProfileEntry) bool { return equalResumeText(l.Text, e.Title) }) {
				l.Kind = "headline"
			}
		}
		if l.Kind == "heading" {
			section = pipelineSection(l.Text)
			credentialScope = ""
			if limitedCredentialHeading.MatchString(l.Text) {
				credentialScope = l.Text
			}
		}
		if omitSummary && section == "SUMMARY" {
			continue
		}
		if section == "EXPERIENCE" {
			if title, org, dates, end := dateBetweenEmploymentFields(lines, i, p.Experience); end > i {
				if org != "" {
					result.context("employer", org)
					result.context("dates", dates)
					l = resumeLine{"roleTitle", title}
				} else {
					for _, item := range lines[i : end+1] {
						result.context("work heading", item.Text)
					}
					i = end
					continue
				}
				i = end
			}
		}
		switch {
		case section == "PROJECTS" && (l.Kind == "text" || l.Kind == "role"):
			title, details := projectFields(l.Text)
			result.context("project name", title)
			result.context("project details", details)
			continue
		case section == "EXPERIENCE" && (l.Kind == "role" || l.Kind == "text" || l.Kind == "roleTitle" || l.Kind == "roleEmployer"):
			parts := skillEmploymentFields(l, p.Experience)
			for _, f := range parts[1:] {
				result.context(skillContextField(f.Kind), f.Text)
			}
			l = parts[0]
		case l.Kind == "headline" && equalResumeText(l.Text, strings.TrimSpace(p.F["location"])):
			result.context("contact details", l.Text)
			continue
		case section == "EDUCATION" && l.Kind == "text" && schoolWord.MatchString(l.Text) && !programWord.MatchString(l.Text):
			result.context("school", l.Text)
			continue
		}
		if label := skillContextField(l.Kind); label != "" {
			result.context(label, l.Text)
			continue
		}
		if l.Kind == "blank" {
			continue
		}
		wording, addresses := skillLineParts(l.Text)
		result.context("link or email", addresses)
		if wording == "" {
			continue
		}
		item := evidenceLine{l.Text, wording}
		if credentialScope != "" {
			item = evidenceLine{credentialScope + "\n" + l.Text, normalizeWording(credentialScope) + ": " + wording}
		}
		if l.Kind == "bullet" {
			result.professional = append(result.professional, item)
		} else {
			general = append(general, item)
		}
	}
	result.professional = append(result.professional, general...)
	return result
}

func skillEmploymentFields(line resumeLine, entries []ProfileEntry) []resumeLine {
	label, value, labelled := strings.Cut(line.Text, ": ")
	if labelled {
		switch strings.ToLower(label) {
		case "company", "employer":
			return []resumeLine{{"roleEmployer", value}}
		case "title", "job title":
			return []resumeLine{{"roleTitle", value}}
		}
	}
	if line.Kind == "roleEmployer" || line.Kind == "roleTitle" {
		return []resumeLine{line}
	}
	identity, _, _ := strings.Cut(line.Text, " | ")
	for _, e := range entries {
		if e.Org == "" {
			continue
		}
		if equalResumeText(identity, e.Org) {
			return []resumeLine{{"roleEmployer", line.Text}}
		}
		if equalResumeText(identity, e.Title+", "+e.Org) || qualifiedTitleAtEmployer(normalizeWording(identity), normalizeWording(e.Title), normalizeWording(e.Org)) {
			if fields := splitEmploymentHeading(line.Text, e.Org); len(fields) > 0 {
				return fields
			}
		}
	}
	if line.Kind == "role" {
		if fields := splitEmploymentHeading(line.Text, ""); len(fields) > 0 {
			return fields
		}
		return []resumeLine{{"workHeading", line.Text}}
	}
	return []resumeLine{line}
}
