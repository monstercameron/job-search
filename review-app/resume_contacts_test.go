package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReviewedContactsFollowProfile(t *testing.T) {
	s, draft := pipelineFixture()
	p := s.Profile
	p.F["name"] = "Renée Rivera"
	p.F["email"] = "renee+jobs@new.example.test"
	p.F["phone"] = "+1 312-555-0148 ext. 7"
	p.F["linkedin"] = "https://linkedin.com/in/profile-only-example"
	base := "Alex Rivers\nEngineer\nCedar City, UT | Email: old@old.example.test | Tel: +1 202-555-0132 ext. 19 | https://portfolio.example.test/2025550132\nEXPERIENCE\nEngineer, Pine Works | 2021 - Present\n- Built Go services for warehouse teams."
	s = buildPipelineSource(p, base, s.Brief.Posting, nil)
	raw, _ := composeDraft(s, draft)
	for _, want := range []string{"Renée Rivera", "Cedar City, UT", "renee+jobs@new.example.test", "+1 312-555-0148 ext. 7", "https://portfolio.example.test/2025550132"} {
		if !strings.Contains(raw, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, old := range []string{"Alex Rivers", "old@old.example.test", "+1 202-555-0132", "ext. 19", "profile-only-example"} {
		if strings.Contains(raw, old) {
			t.Errorf("unexpected %q", old)
		}
	}
	brief, _ := json.Marshal(s.Brief)
	if strings.Contains(string(brief), "renee+jobs") {
		t.Fatal("profile email reached the writing brief")
	}
}

func TestReplySelectionAndPrivacy(t *testing.T) {
	s, _ := pipelineFixture()
	p := s.Profile
	p.F["name"] = "Jamie Current"
	p.F["email"] = "jamie+jobs@fresh.test"
	p.F["phone"] = "+1 312-555-0148 x7"
	const url = "https://portfolio.example.test/2025550132?ref=old@host.test"
	const old = "Alex Rivers\nEngineer\nEmail: old@host.test | Alternate email: older@host.test | " + url
	s = buildPipelineSource(p, old+"\nEXPERIENCE\nEngineer, Pine Works", s.Brief.Posting, []string{"ALEX RIVERS also uses " + url})
	header := strings.Join(s.Header, "\n")
	if strings.Count(header, p.F["email"]) != 1 || strings.Contains(header, p.F["phone"]) || !strings.Contains(header, url) || strings.Contains(header, "Alternate email") {
		t.Fatal(header)
	}
	brief, _ := json.Marshal(s.Brief)
	if strings.Contains(strings.ToLower(string(brief)), "alex rivers") || strings.Contains(string(brief), url) || strings.Contains(string(brief), "old@host.test") {
		t.Fatal("obsolete contacts reached a reviewer")
	}
	s.selectSavedContacts()
	if !s.usedSavedContacts || strings.Join(s.Header, "\n") != strings.Replace(old, "Engineer\n", "", 1) {
		t.Fatal("failed to retain the saved identity", s.Header)
	}
	s = buildPipelineSource(p, "Alex Rivers\nEngineer\n"+url, s.Brief.Posting, nil)
	if strings.Count(strings.Join(s.Header, " "), p.F["email"]) != 1 || strings.Contains(strings.Join(s.Header, " "), p.F["phone"]) {
		t.Fatal(s.Header)
	}
	p.F["name"] = "Invalid\nName"
	p.F["phone"] = "broken"
	p.F["email"] = "new@example.test\nSecret"
	s = buildPipelineSource(p, "Alex Rivers\nold@host.test | +1 312-555-0148 x7", s.Brief.Posting, nil)
	if len(s.contactChanges) != 0 || s.Header[0] != "Alex Rivers" {
		t.Fatal("invalid profile overwrote saved identity", s.Header)
	}
	s = buildPipelineSource(p, "", s.Brief.Posting, nil)
	if s.Header[0] != "" || strings.Contains(strings.Join(s.Header, " "), "Secret") {
		t.Fatal("invalid profile-only header", s.Header)
	}
}

func TestReplyFieldsIgnoreWebsiteValues(t *testing.T) {
	const url = "https://example.test/2025550132?to=someone@host.test"
	if spans := replySpans(url); len(spans) != 0 {
		t.Fatal("website mistaken for reply details", spans)
	}
	if !sameReplyValue("phone", "+1 (312) 555-0148 ext. 7", "+1 312-555-0148 x7") || sameReplyValue("phone", "+1 312-555-0148 ext. 7", "+1 312-555-0148 ext. 17") {
		t.Fatal("extension comparison")
	}
}
