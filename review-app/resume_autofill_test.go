//go:build !js

package main

import (
	"strings"
	"testing"
)

func TestCompareObservedContact(t *testing.T) {
	const resume = "Zoë Mason\nEngineer\nDover, DE | zoe+jobs@example.test | +1 202-555-0197 ext. 12\nSUMMARY\nBuilds tools."
	for _, tc := range []struct{ field, value, code, status string }{
		{"email", "ZOE+JOBS@example.test", "", "match"}, {"email", "zoe@example.test", "", "different"},
		{"name", "  Zoë   Mason ", "", "match"}, {"name", "Zoe Mason", "", "different"}, {"name", "Zoe\u0308 Mason", "", "match"},
		{"phone", "+1 (202) 555-0197 x12", "", "match"}, {"phone", "202-555-0197 x12", "", "verify_country"},
		{"phone", "2025550197 ext. 12", "+1", "match"}, {"phone", "2025550197 x12", "+44", "different"},
		{"phone", "2025550197", "+1", "different"}, {"phone", "", "", "empty"},
	} {
		result, err := compareAutofill(resume, autofillInput{Field: tc.field, Value: tc.value, CallingCode: tc.code})
		if err != nil || result.Status != tc.status {
			t.Errorf("%s %q selector %s: %s %v", tc.field, tc.value, tc.code, result.Status, err)
		}
	}
	if got, _ := compareAutofill(strings.Replace(resume, "zoe+jobs@example.test", "", 1), autofillInput{Field: "email", Value: "a@b.test"}); got.Status != "no_reference" {
		t.Fatal(got)
	}
	if _, err := compareAutofill(resume, autofillInput{Field: "email", CallingCode: "+1"}); err == nil {
		t.Fatal("accepted phone selector for email")
	}
}

func TestNameAutofillExplainsEncodingWithoutEchoingTheName(t *testing.T) {
	const text = "Joëlle D’Arcy\njoelle@example.test\nEXPERIENCE\nAnalyst"
	for _, tc := range []struct{ observed, message string }{
		{"JoÃ«lle Dâ\u0080\u0099Arcy", "Text conversion"},
		{"Jo&#235;lle D&#x2019;Arcy", "escaped character"},
	} {
		r, err := compareAutofill(text, autofillInput{Field: "name", Value: tc.observed})
		if err != nil || r.Status != "different" || !strings.Contains(r.Message, tc.message) || strings.Contains(r.Message, "Arcy") {
			t.Fatal(r, err)
		}
	}
}

func TestPhoneCallingCodesAndTrunkPrefixes(t *testing.T) {
	for _, tc := range []struct{ source, observed, selector, status string }{
		{"+44 20 7946 0018", "020 7946 0018", "+44", "match"},
		{"+44 20 7946 0018", "020 7946 0018", "", "verify_country"},
		{"+39 02 12345678", "02 12345678", "+39", "match"},
		{"+39 02 12345678", "2 12345678", "+39", "different"},
		{"202-555-0197", "2025550197", "", "match"},
		{"202-555-0197", "2025550197", "+1", "verify_country"},
		{"+1 202-555-0197", "+1 202-555-0197", "+44", "different"},
		{"+1 202-555-0197", "202-555-0198", "+1", "different"},
	} {
		if got := checkPhoneAutofill(tc.source, tc.observed, tc.selector); got.Status != tc.status {
			t.Errorf("%q %q %q: %s", tc.source, tc.observed, tc.selector, got.Status)
		}
	}
}
