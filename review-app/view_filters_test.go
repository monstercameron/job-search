package main

import (
	"context"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLeadFiltersAgreeAcrossViews(t *testing.T) {
	db := workflowDB(t)
	f := nextFilter{Facets: leadFilter{Source: "Board", MinScore: "70"}, Sort: "title"}
	page, err := f.page(db, "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || page.Job.Title != "Editor" || !strings.Contains(page.PrevURL, "min_score=70") || !strings.Contains(page.Self, "sort=title") {
		t.Fatalf("unexpected second queue item %s %s", page.Job.Title, page.Self)
	}
	jobs, err := query(db, httptest.NewRequest("GET", "/?"+f.Facets.values().Encode()+"&sort=title", nil))
	if err != nil || jobs.Count != 2 || jobs.Jobs[0].Title != "Designer" {
		t.Fatalf("filtered leads %d %v", jobs.Count, err)
	}
	workflow := workflowPage{View: "queue", Next: f}
	if err = loadWorkflow(context.Background(), db, &workflow); err != nil || len(workflow.Queue) != 2 || workflow.Queue[0].Title != "Designer" {
		t.Fatal("filtered readiness queue", err)
	}
	if _, err = db.Exec(`INSERT INTO applications(job_id,status,applied_date) VALUES(1,'Applied','2030-04-01'),(3,'Interviewing','2030-04-01');
 INSERT INTO communications(application_id,direction,channel) SELECT id,'Received','Email' FROM applications WHERE job_id=3`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		filter                leadFilter
		leads, applied, heard string
	}{
		{f.Facets, "2", "1", "0 of 1"}, {leadFilter{MinScore: "unscored"}, "1", "1", "1 of 1"}, {leadFilter{Source: "Missing source"}, "0", "0", "0 of 0"},
	} {
		p, err := metricsFor(db, time.Now(), tc.filter)
		if err != nil {
			t.Fatal(err)
		}
		if p.Tiles[0].Value != tc.leads || p.Tiles[2].Value != tc.applied || p.Tiles[3].Value != tc.heard {
			t.Fatalf("filtered tiles %+v", p.Tiles)
		}
	}
}

func TestFlatApplicationOrderAndFollowupFilter(t *testing.T) {
	seedApps(t)
	page := nextRequest("/tracker?layout=list&sort=score&follow=none", false)
	if got := appTitles(page.Body.String()); !reflect.DeepEqual(got, []string{"Backend Engineer", "Data Engineer", "Site Reliability", "Frontend Engineer"}) {
		t.Fatalf("global sort %v", got)
	}
	f := parseAppFilter(url.Values{"layout": {"list"}, "follow": {"week"}, "source": {"Referral"}})
	if !strings.Contains(f.URL(), "follow=week") || !strings.Contains(f.URL(), "layout=list") || !strings.Contains(f.URL(), "source=Referral") {
		t.Fatal(f.URL())
	}
	for _, c := range []struct {
		date, status string
		match        bool
	}{{"2030-04-01", "Applied", false}, {"2030-04-02", "Applied", true}, {"2030-04-08", "Applied", true}, {"2030-04-09", "Applied", false}, {"2030-04-02", "Rejected", false}} {
		if f.matchesFollowup(TrackerJob{Followup: c.date, Status: c.status}, "2030-04-01", "2030-04-08") != c.match {
			t.Fatal(c)
		}
	}
}
