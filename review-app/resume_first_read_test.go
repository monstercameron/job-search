package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestFirstReadMustCitePrintedWork(t *testing.T) {
	s, d := pipelineFixture()
	text, printed, issues := composeReviewDraft(s, d)
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	body := strings.Join(strings.Split(text, "\n")[3:], "\n")
	body = d.Lines[0].Text + "\n" + body
	claims, err := claimsForReview(printed, body)
	if err != nil {
		t.Fatal(err)
	}
	for _, ids := range [][]string{nil, {"R1"}, {"C1"}, {"C3", "C3"}, {"C3", "C4", "C5"}, {"C3", "C4"}} {
		calls := 0
		got, err := readWithoutPosting(context.Background(), func(_ context.Context, role string, in, out any) error {
			calls++
			req := in.(map[string]any)
			if calls == 2 && req["correction"] == nil {
				t.Fatal("missing retry guidance")
			}
			data, _ := json.Marshal(req)
			for _, secret := range []string{"Sam Example", "sam@example", "555-010", "API Engineer", "Birch", "Use precise job titles", "Designed a replay tool", "fact_ids", "criterion_id"} {
				if strings.Contains(string(data), secret) {
					t.Errorf("blind reader received %s", secret)
				}
			}
			*out.(*firstReadVote) = firstReadVote{Focus: "Builds warehouse services and a catalog.", ExampleIDs: ids}
			return nil
		}, s, body, claims)
		if len(ids) == 2 && ids[0] != ids[1] {
			if err != nil || calls != 1 || got.Quotes[0] != d.Lines[2].Text || got.Quotes[1] != d.Lines[3].Text || !got.supportedBy(printed.Lines) {
				t.Fatal(got, err)
			}
			got.Quotes[0] = "Unsupported paraphrase."
			if got.supportedBy(printed.Lines) {
				t.Fatal("unprinted quote passed approval")
			}
		} else if err == nil || calls != 2 || got != nil {
			t.Fatal(ids, got, err, calls)
		}
	}
}
