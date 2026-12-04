//go:build !js

package main

import (
	"errors"
	"html"
	"regexp"
	"strconv"
	"strings"

	"github.com/nyaruka/phonenumbers/v2"
	"golang.org/x/text/unicode/norm"
)

var callingCodeForm = regexp.MustCompile(`^\+?[1-9][0-9]{0,2}$`)
var phoneDigits = regexp.MustCompile(`^[0-9]+$`)

func phoneParts(value string) (digits, extension string, international bool) {
	value = strings.TrimSpace(value)
	if loc := replyExtension.FindStringSubmatchIndex(value); loc != nil {
		extension = value[loc[2]:loc[3]]
		value = value[:loc[0]]
	}
	international = strings.HasPrefix(value, "+")
	digits = phoneSeparators.Replace(strings.TrimPrefix(value, "+"))
	if !phoneDigits.MatchString(digits) {
		digits = ""
	}
	return
}

func checkPhoneAutofill(reference, observed, selector string) autofillResult {
	want, ext, international := phoneParts(reference)
	got, gotExt, explicit := phoneParts(observed)
	match := autofillResult{"match", "The form contains the number and extension printed on this résumé."}
	wrong := autofillResult{"different", "The form’s phone details differ from this résumé. Check the number, calling code and extension."}
	confirm := autofillResult{"verify_country", "The national number matches. Confirm the country calling code on the employer form."}
	if got == "" || want == "" || ext != gotExt {
		return wrong
	}
	code, _ := strconv.Atoi(strings.TrimPrefix(selector, "+"))
	if !international && !explicit && code == 0 {
		if want == got {
			return match
		}
		return wrong
	}
	// A country present on either side supplies a comparison region. Only an
	// explicit country on both sides can verify the country of a national number.
	region := phonenumbers.GetRegionCodeForCountryCode(code)
	internationalNumber := ""
	if international {
		internationalNumber = "+" + want
	} else if explicit {
		internationalNumber = "+" + got
	}
	if internationalNumber != "" {
		number, err := phonenumbers.Parse(internationalNumber, "ZZ")
		if err != nil {
			return wrong
		}
		cc := int(number.GetCountryCode())
		if code != 0 && code != cc {
			return wrong
		}
		region = phonenumbers.GetRegionCodeForCountryCode(cc)
	}
	if international {
		want = "+" + want
	}
	if explicit {
		got = "+" + got
	}
	original, err := phonenumbers.Parse(want, region)
	if err != nil {
		return wrong
	}
	parsed, err := phonenumbers.Parse(got, region)
	if err != nil || phonenumbers.Format(original, phonenumbers.E164) != phonenumbers.Format(parsed, phonenumbers.E164) {
		return wrong
	}
	if international && (explicit || code != 0 || strings.TrimPrefix(want, "+") == got) {
		return match
	}
	return confirm
}

func compareAutofill(text string, in autofillInput) (autofillResult, error) {
	if in.Field != "name" && in.Field != "email" && in.Field != "phone" {
		return autofillResult{}, errors.New("choose name, email or phone")
	}
	in.CallingCode = strings.TrimSpace(in.CallingCode)
	if in.CallingCode != "" && (in.Field != "phone" || !callingCodeForm.MatchString(in.CallingCode)) {
		return autofillResult{}, errors.New("supply a one- to three-digit country calling code for a phone field")
	}
	var expected string
header:
	for _, l := range parseResume(text) {
		switch l.Kind {
		case "heading":
			break header
		case "name":
			if in.Field == "name" {
				expected = l.Text
			}
		case "contact":
			for _, span := range replySpans(l.Text) {
				if span.kind == in.Field {
					expected = l.Text[span.start:span.end]
					break
				}
			}
		}
		if expected != "" {
			break
		}
	}
	if expected == "" {
		return autofillResult{"no_reference", "This résumé has no comparable value for that field."}, nil
	}
	observed := strings.TrimSpace(in.Value)
	if observed == "" {
		return autofillResult{"empty", "The form left a field blank that is present on the résumé."}, nil
	}
	if in.Field == "phone" {
		return checkPhoneAutofill(strings.TrimSpace(expected), observed, in.CallingCode), nil
	}
	if in.Field == "name" {
		expected = strings.Join(strings.Fields(norm.NFC.String(expected)), " ")
		observed = strings.Join(strings.Fields(norm.NFC.String(observed)), " ")
		if incorrectlyDecodedField(expected, observed) {
			return autofillResult{"different", "Text conversion changed the spelling of the name. Copy it from the approved résumé and check the form again."}, nil
		}
		if observed != expected && html.UnescapeString(observed) == expected {
			return autofillResult{"different", "The name contains an escaped character. Copy the spelling from the approved résumé and check again."}, nil
		}
	}
	if strings.EqualFold(strings.Join(strings.Fields(expected), " "), strings.Join(strings.Fields(observed), " ")) {
		return autofillResult{"match", "The observed field matches this résumé."}, nil
	}
	return autofillResult{"different", "The observed field differs from this résumé. Check it on the employer form."}, nil
}

func checkReviewedAutofill(dir string, in autofillInput) (autofillResult, error) {
	_, text, err := pipelineFile(dir, in.JobID, in.RunID, "txt")
	if err != nil {
		return autofillResult{}, err
	}
	return compareAutofill(string(text), in)
}
