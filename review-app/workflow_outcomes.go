package main

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

type outcomeGroup struct {
	Dimension, Label          string
	Sent, Replies, Interviews int
}

func (g outcomeGroup) Rate(n int) string {
	return fmt.Sprintf("%.0f%%", 100*float64(n)/float64(g.Sent))
}
func workflowOutcomes(ctx context.Context, db *sql.DB) ([]outcomeGroup, error) {
	apps, err := loadApps(db)
	if err != nil {
		return nil, err
	}
	byID := map[int64]appRec{}
	for _, a := range apps {
		byID[a.JobID] = a
	}
	rows, err := db.QueryContext(ctx, `SELECT j.id,coalesce(nullif(trim(j.source),''),'Unknown'),coalesce(nullif(trim(j.category),''),'Unknown'),
 CASE WHEN j.score_total IS NULL OR trim(j.score_total)='' THEN 'Unscored' WHEN j.score_total>=80 THEN '80 and above' WHEN j.score_total>=60 THEN '60–79' ELSE 'Below 60' END,
 EXISTS(SELECT 1 FROM employer_messages m WHERE m.job_id=j.id AND m.kind IN ('Recruiter reply','Interview')),
 EXISTS(SELECT 1 FROM employer_messages m WHERE m.job_id=j.id),
 EXISTS(SELECT 1 FROM submission_history h WHERE h.job_id=j.id)
 FROM jobs j JOIN applications a ON a.job_id=j.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := map[[2]string]*outcomeGroup{}
	for rows.Next() {
		var id int64
		var source, category, band string
		var reply, hasMail, hasSubmission bool
		if err = rows.Scan(&id, &source, &category, &band, &reply, &hasMail, &hasSubmission); err != nil {
			return nil, err
		}
		a := byID[id]
		if !a.Applied && !hasMail && !hasSubmission {
			continue
		}
		for _, v := range [][2]string{{"Lead source", source}, {"Role type", category}, {"Fit score", band}} {
			key := [2]string{v[0], strings.ToLower(v[1])}
			g := groups[key]
			if g == nil {
				g = &outcomeGroup{Dimension: v[0], Label: v[1]}
				groups[key] = g
			}
			g.Sent++
			if reply {
				g.Replies++
			}
			if a.Reached >= rankInterview {
				g.Interviews++
			}
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	var out []outcomeGroup
	for _, g := range groups {
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Dimension != b.Dimension {
			return a.Dimension < b.Dimension
		}
		if a.Sent != b.Sent {
			return a.Sent > b.Sent
		}
		return a.Label < b.Label
	})
	return out, nil
}
