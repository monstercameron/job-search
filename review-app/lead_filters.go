package main

import (
	"database/sql"
	"net/url"
	"slices"
	"strings"
)

// These facets describe the underlying lead in every view that displays jobs.
type leadFilter struct {
	Source, Category, MinScore string
	Sources, Categories        []string
}

func readLeadFilter(v url.Values) leadFilter {
	f := leadFilter{Source: strings.TrimSpace(v.Get("source")), Category: strings.TrimSpace(v.Get("category"))}
	switch s := v.Get("min_score"); s {
	case "60", "70", "80", "90", "unscored":
		f.MinScore = s
	}
	return f
}
func (f leadFilter) active() bool { return f.Source != "" || f.Category != "" || f.MinScore != "" }
func (f leadFilter) values() url.Values {
	v := url.Values{}
	for key, val := range map[string]string{"source": f.Source, "category": f.Category, "min_score": f.MinScore} {
		if val != "" {
			v.Set(key, val)
		}
	}
	return v
}
func (f *leadFilter) choices(db *sql.DB) error {
	for _, field := range []struct {
		column, selected string
		dest             *[]string
	}{{"source", f.Source, &f.Sources}, {"category", f.Category, &f.Categories}} {
		values, err := distinctValues(db, "SELECT DISTINCT trim("+field.column+") FROM jobs WHERE trim("+field.column+")<>'' ORDER BY 1 COLLATE NOCASE,1")
		if err != nil {
			return err
		}
		if field.selected != "" && !slices.Contains(values, field.selected) {
			values = append(values, field.selected)
		}
		*field.dest = values
	}
	return nil
}

// All callers evaluate this predicate in the jobs table.
func (f leadFilter) predicate() (string, []any) {
	var parts []string
	var args []any
	for _, field := range []struct{ column, value string }{{"source", f.Source}, {"category", f.Category}} {
		if field.value != "" {
			parts = append(parts, "trim("+field.column+") = ?")
			args = append(args, field.value)
		}
	}
	if f.MinScore == "unscored" {
		parts = append(parts, "nullif(trim(score_total),'') IS NULL")
	} else if f.MinScore != "" {
		parts = append(parts, "CAST(nullif(trim(score_total),'') AS INTEGER) >= CAST(? AS INTEGER)")
		args = append(args, f.MinScore)
	}
	if len(parts) == 0 {
		return "1=1", nil
	}
	return strings.Join(parts, " AND "), args
}

const leadFilterHTML = `
{{define "leadfacets"}}<label>Lead source<select name="source"><option value="">All sources</option>{{range .Sources}}<option {{if eq . $.Source}}selected{{end}}>{{.}}</option>{{end}}</select></label>
<label>Role category<select name="category"><option value="">All categories</option>{{range .Categories}}<option {{if eq . $.Category}}selected{{end}}>{{.}}</option>{{end}}</select></label>
<label>Match score<select name="min_score"><option value="">Any score</option>{{range list "60" "70" "80" "90"}}<option value="{{.}}" {{if eq . $.MinScore}}selected{{end}}>{{.}} or higher</option>{{end}}<option value="unscored" {{if eq .MinScore "unscored"}}selected{{end}}>Unscored</option></select></label>{{end}}
{{define "hiddenfacets"}}{{if .Source}}<input type="hidden" name="source" value="{{.Source}}">{{end}}{{if .Category}}<input type="hidden" name="category" value="{{.Category}}">{{end}}{{if .MinScore}}<input type="hidden" name="min_score" value="{{.MinScore}}">{{end}}{{end}}`
