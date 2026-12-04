package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

var boardSlug = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)
var boardNumber = regexp.MustCompile(`^[0-9]{1,16}$`)
var boardUUID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type publicPosting struct{ Provider, Endpoint, ID string }

func publicBoard(raw string) publicPosting {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return publicPosting{}
	}
	p := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(p) < 2 || !boardSlug.MatchString(p[0]) {
		return publicPosting{}
	}
	switch strings.ToLower(u.Host) {
	case "boards.greenhouse.io", "job-boards.greenhouse.io":
		if len(p) == 3 && p[1] == "jobs" && boardNumber.MatchString(p[2]) {
			return publicPosting{"Greenhouse", "https://boards-api.greenhouse.io/v1/boards/" + p[0] + "/jobs/" + p[2], p[2]}
		}
	case "jobs.lever.co", "jobs.eu.lever.co", "jobs.ashbyhq.com":
		if (len(p) != 2 && !(len(p) == 3 && (p[2] == "apply" || p[2] == "application"))) || !boardUUID.MatchString(p[1]) {
			break
		}
		if strings.EqualFold(u.Host, "jobs.ashbyhq.com") {
			return publicPosting{"Ashby", "https://api.ashbyhq.com/posting-api/job-board/" + p[0], strings.ToLower(p[1])}
		}
		api := "api.lever.co"
		if strings.EqualFold(u.Host, "jobs.eu.lever.co") {
			api = "api.eu.lever.co"
		}
		return publicPosting{"Lever", "https://" + api + "/v0/postings/" + p[0] + "/" + p[1], strings.ToLower(p[1])}
	}
	return publicPosting{}
}

// Only discard known attribution fields. Other query parameters can identify different jobs.
func formIdentity(raw string) string {
	if p := publicBoard(raw); p.Provider != "" {
		return p.Endpoint + "#" + p.ID
	}
	if !validWebURL(raw) {
		return ""
	}
	u, _ := url.Parse(raw)
	u.Host = strings.ToLower(u.Host)
	q := u.Query()
	for k := range q {
		if strings.HasPrefix(strings.ToLower(k), "utm_") || k == "gh_src" || k == "lever-source" {
			q.Del(k)
		}
	}
	u.RawQuery = q.Encode()
	u.Path = strings.TrimSuffix(u.Path, "/")
	return u.String()
}

func duplicateForms(ctx context.Context, db *sql.DB) (map[int64][]int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT j.id,j.url,coalesce(f.form_url,'') FROM jobs j LEFT JOIN form_progress f ON f.job_id=j.id ORDER BY j.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := map[string][]int64{}
	for rows.Next() {
		var id int64
		var posting, form string
		if err = rows.Scan(&id, &posting, &form); err != nil {
			return nil, err
		}
		first, second := formIdentity(posting), formIdentity(form)
		if first != "" {
			groups[first] = append(groups[first], id)
		}
		if second != "" && first != second {
			groups[second] = append(groups[second], id)
		}
	}
	result := map[int64][]int64{}
	for _, ids := range groups {
		if len(ids) < 2 {
			continue
		}
		for _, id := range ids {
			for _, other := range ids {
				if other != id && !slices.Contains(result[id], other) {
					result[id] = append(result[id], other)
				}
			}
		}
	}
	for _, ids := range result {
		slices.Sort(ids)
	}
	return result, rows.Err()
}

var boardHTTP = &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func inspectPosting(ctx context.Context, client *http.Client, raw string) (string, string) {
	status, evidence, _ := readBoardPosting(ctx, client, raw)
	return status, evidence
}

func readBoardPosting(ctx context.Context, client *http.Client, raw string) (string, string, boardJob) {
	p := publicBoard(raw)
	if p.Provider == "" {
		return "Unverified", "Open the employer posting and record what you see.", boardJob{}
	}
	req, err := http.NewRequestWithContext(ctx, "GET", p.Endpoint, nil)
	if err != nil {
		return "Unverified", "Invalid board address.", boardJob{}
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "Unverified", p.Provider + " could not be reached.", boardJob{}
	}
	defer resp.Body.Close()
	evidence := fmt.Sprintf("%s public board · HTTP %d", p.Provider, resp.StatusCode)
	if resp.StatusCode == 404 || resp.StatusCode == 410 {
		if p.Provider != "Ashby" {
			return "Closed", evidence + " · posting no longer published", boardJob{}
		}
	}
	if resp.StatusCode != 200 {
		return "Unverified", evidence, boardJob{}
	}
	var record struct {
		boardJob
		Jobs *[]boardJob
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 12<<20)).Decode(&record) != nil {
		return "Unverified", evidence + " · unexpected response", boardJob{}
	}
	if p.Provider == "Ashby" && record.Jobs != nil {
		for _, job := range *record.Jobs {
			if other := publicBoard(job.JobURL); other == p {
				return "Open", evidence, job
			}
		}
		return "Unverified", evidence + " · absent from public list; verify the direct link", boardJob{}
	}
	if p.Provider != "Ashby" && strings.EqualFold(strings.Trim(string(record.ID), "\""), p.ID) && (record.Title != "" || record.Text != "") {
		return "Open", evidence, record.boardJob
	}
	return "Unverified", evidence + " · requisition identity unconfirmed", boardJob{}
}

func recordPosting(ctx context.Context, db *sql.DB, id int64, result, note string) error {
	var raw string
	if err := db.QueryRowContext(ctx, "SELECT url FROM jobs WHERE id=?", id).Scan(&raw); err != nil {
		return err
	}
	if result == "Check" {
		result, note = inspectPosting(ctx, boardHTTP, raw)
	} else {
		if (result != "Open" && result != "Closed" && result != "Unverified") || strings.TrimSpace(note) == "" {
			return errors.New("Choose the posting status and enter the evidence you saw.")
		}
		note = "Browser check · " + strings.TrimSpace(note)
	}
	return checkedUpdate(db.ExecContext(ctx, `INSERT INTO posting_checks(job_id,posting_url,result,evidence)
 SELECT id,url,?,? FROM jobs WHERE id=? AND url=?`, result, note, id, raw))
}
