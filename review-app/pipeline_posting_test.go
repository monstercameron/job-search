package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func fixtureBoard(code int, body string) *http.Client {
	return &http.Client{Transport: boardTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
}

func TestEmployerPostingSourceIncludesSections(t *testing.T) {
	const id = "11111111-0000-0000-0000-111111111111"
	const ashby = "https://jobs.ashbyhq.com/example/" + id
	cases := []struct {
		name, url, body string
		want, avoid     []string
	}{
		{"Greenhouse", "https://job-boards.greenhouse.io/example/jobs/123", `{"id":123,"title":"Engineer","content":"&lt;h2&gt;Responsibilities&lt;/h2&gt;&lt;ul&gt;&lt;li&gt;&lt;p&gt;Build &lt;strong&gt;R&amp;amp;D&lt;/strong&gt; tools&lt;/p&gt;&lt;/li&gt;&lt;/ul&gt;&lt;h2&gt;Benefits&lt;/h2&gt;&lt;p&gt;Dental insurance&lt;/p&gt;&lt;script&gt;hidden()&lt;/script&gt;"}`, []string{"## Responsibilities\n- Build R&D tools", "## Benefits\nDental insurance"}, []string{"hidden()", "&lt;"}},
		{"Lever", "https://jobs.lever.co/example/" + id, `{"id":"` + id + `","text":"Engineer","descriptionPlain":"Build a better editor.","lists":[{"text":"Qualifications","content":"<ul><li>Go, Rust, or C++</li></ul>"},{"text":"Perks","content":"<li>Dental insurance</li>"}],"additionalPlain":"Apply online."}`, []string{"Build a better editor.", "## Qualifications\n- Go, Rust, or C++", "Apply online."}, nil},
		{"Ashby", ashby, `{"jobs":[{"title":"Other job","jobUrl":"https://jobs.ashbyhq.com/other/` + id + `","descriptionPlain":"Foreign company"},{"title":"Engineer","jobUrl":"` + ashby + `","descriptionHtml":"<h3>Nice to Have</h3><li>PostgreSQL</li>","descriptionPlain":"Duplicate plaintext"}]}`, []string{"## Nice to Have\n- PostgreSQL"}, []string{"Foreign company", "Duplicate plaintext"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := resolvePosting(context.Background(), fixtureBoard(200, tc.body), tc.url, generationInput{JobID: 1}, "")
			if err != nil || s.Title != "Engineer" || s.Origin != tc.name+" public listing" || s.ReadAt == "" || s.Cached {
				t.Fatalf("%+v %v", s, err)
			}
			for _, term := range tc.want {
				if !strings.Contains(s.Text, term) {
					t.Errorf("missing %q from %q", term, s.Text)
				}
			}
			for _, term := range tc.avoid {
				if strings.Contains(s.Text, term) {
					t.Errorf("unexpected %q", term)
				}
			}
			rows := (pipelineSource{}).postingCriteria(map[string]string{"description": s.Text, "skills_required": "SQL"}, nil)
			if len(rows) != 1 || rows[0].Text == "SQL" || strings.Contains(rows[0].Text, "insurance") {
				t.Fatalf("unexpected criteria %+v", rows)
			}
		})
	}
}

func TestSavedPostingUsesSameJobAndOriginalCaptureDate(t *testing.T) {
	dir := t.TempDir()
	const raw = "https://job-boards.greenhouse.io/example/jobs/123"
	const captured = "2026-01-02T03:04:05Z"
	old := postingSnapshot{Origin: "Provided posting text", URL: raw, ReadAt: captured, Text: "Requirements\nWrite Go."}
	rec := pipelineRecord{ID: "20260102T030405Z-1111111111111111", JobID: 1, Report: pipelineReport{Status: "needs_revision", Posting: &old}}
	if err := storePipelineRecord(dir, &rec, reviewedResume{}, ""); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, tc := range []struct {
		url    string
		id     int64
		code   int
		cached bool
	}{
		{raw + "?gh_src=tracker", 1, 429, true}, {raw, 1, 404, false}, {raw + "4", 1, 403, false}, {raw, 2, 503, false},
	} {
		got, err := resolvePosting(ctx, fixtureBoard(tc.code, ""), tc.url, generationInput{JobID: tc.id}, dir)
		if err != nil || got.Cached != tc.cached || got.Note == "" {
			t.Fatalf("%+v %+v %v", tc, got, err)
		}
		if tc.cached && (got.ReadAt != captured || got.Text != old.Text || got.Origin != old.Origin) {
			t.Fatal(got)
		}
		if !tc.cached && (got.Text != "" || got.Origin != "Saved tracker fields") {
			t.Fatal(got)
		}
	}
	fresh := generationInput{JobID: 1, PostingText: "Updated qualifications", PostingURL: raw}
	if got, err := resolvePosting(ctx, nil, raw, fresh, dir); err != nil || got.Text != fresh.PostingText || got.Cached {
		t.Fatal(got, err)
	}
	for _, invalid := range []generationInput{{PostingText: "Other job", PostingURL: raw + "4"}, {PostingText: "Missing URL"}, {PostingText: strings.Repeat("x", postingTextLimit+1), PostingURL: raw}} {
		if _, err := resolvePosting(ctx, nil, raw, invalid, dir); err == nil {
			t.Fatal("accepted mismatched or oversized posting")
		}
	}
}

func TestPublishedQualifiersSurviveNestedHeadingsAndColons(t *testing.T) {
	markup := "Overview: &lt;h2&gt;Responsibilities&lt;/h2&gt;&lt;div&gt;&lt;strong&gt;Platform development&lt;/strong&gt;&lt;/div&gt;&lt;li&gt;Build systems, specifically:&lt;/li&gt;&lt;li&gt;Deploy reliable APIs.&lt;/li&gt;&lt;p&gt;&lt;b&gt;Preferred Qualifications&lt;/b&gt;&lt;/p&gt;&lt;li&gt;Go or Rust&lt;/li&gt;&lt;h2&gt;Benefits&lt;/h2&gt;&lt;li&gt;Lunch&lt;/li&gt;"
	body := postingHTML(markup)
	rows := (pipelineSource{}).postingCriteria(map[string]string{"description": body}, nil)
	if len(rows) != 3 || rows[0].Text != "Build systems, specifically:" || rows[1].Category != "Responsibility" || rows[2].Category != "Published preference" {
		t.Fatalf("%s => %+v", body, rows)
	}
}

func TestPastedQualificationAlternativesAndBenefits(t *testing.T) {
	const body = "What you’ll do\n• Ship an editor.\nQualifications:\n- A degree or equivalent experience\nNice to have\nSchema design\nBenefits\nDental insurance\n## Working here\nTravel is reimbursed."
	rows := (pipelineSource{}).postingCriteria(map[string]string{"description": body}, nil)
	if len(rows) != 3 || rows[0].Category != "Responsibility" || rows[1].Text != "A degree or equivalent experience" || rows[2].Category != "Published preference" {
		t.Fatalf("%+v", rows)
	}
}

func TestProsePostingReachesEveryIndependentPass(t *testing.T) {
	s, d := pipelineFixture()
	const prose = "Our warehouse team needs a Go engineer to build reliable inventory services for operators."
	s.Brief.Posting = map[string]string{"title": "Engineer", "description": prose}
	s.Brief.Criteria = s.postingCriteria(s.Brief.Posting, nil)
	if len(s.Brief.Criteria) != 0 {
		t.Fatal("inferred hard requirements from unlabelled prose")
	}
	s.Snapshot = &postingSnapshot{Origin: "Provided posting text", Text: prose}
	seen := map[string]bool{}
	run, err := runWithIdenticalFirstDrafts(context.Background(), s, nil, nil, func(_ context.Context, role string, in, out any) error {
		request := in.(map[string]any)
		seen[role] = true
		if role == "posting_reader" {
			if len(request) != 1 {
				t.Fatal("candidate evidence reached the posting reader")
			}
			*out.(*postingReading) = postingReading{Additional: []passageSelection{{1, 1, "Responsibility"}}}
			return nil
		}
		if role == "opening_editor" {
			if request["posting"].(map[string]string)["description"] != prose {
				t.Fatal("editor missed prose")
			}
			*out.(*openingDecision) = openingDecision{Choice: "headline_only", Reason: "The work is clear."}
			return nil
		}
		if request["brief"].(writingBrief).Posting["description"] != prose {
			t.Fatal(role, "missed employer description")
		}
		if role == "writer" {
			*out.(*authoredDraft) = d
			return nil
		}
		v := blindVerdict{Decision: "approve", Gaps: []string{}, Findings: []reviewFinding{}}
		if role == "hiring_reviewer" {
			v.Criteria = []criterionAssessment{{ID: "R1", Status: "not_shown", Explanation: "Fixture verdict."}}
		}
		*out.(*blindVerdict) = v
		return nil
	})
	if err != nil || run.Report.Status != "approved" || len(seen) != 5 || run.Report.Posting.Text != prose {
		t.Fatalf("roles %v, status %s, error %v", seen, run.Report.Status, err)
	}
}
