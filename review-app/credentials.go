package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Credentials stay out of normal tracker downloads and are never stored in
// source files. Passwords are protected by the current Windows user account.
func migrateCredentials(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS generated_credentials (
 id INTEGER PRIMARY KEY, site_origin TEXT NOT NULL, username TEXT NOT NULL,
 site_name TEXT NOT NULL DEFAULT '', job_id INTEGER REFERENCES jobs(id),
 password_protected BLOB NOT NULL, notes TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 UNIQUE(site_origin, username))`)
	return err
}

type credentialInput struct {
	SiteURL  string `json:"site_url" jsonschema:"HTTPS site URL; only its origin is stored"`
	SiteName string `json:"site_name,omitempty"`
	Username string `json:"username"`
	Password string `json:"password" jsonschema:"Password generated for this account; do not include one-time codes"`
	JobID    int64  `json:"job_id,omitempty"`
	Notes    string `json:"notes,omitempty" jsonschema:"Non-secret site notes only"`
}
type credentialKey struct {
	SiteURL  string `json:"site_url"`
	Username string `json:"username"`
}

func credentialOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("site_url must be an HTTPS URL without credentials, query, or fragment")
	}
	return "https://" + strings.ToLower(u.Host), nil
}

func addCredentialTools(s *mcp.Server, db *sql.DB) {
	mcp.AddTool(s, &mcp.Tool{Name: "save_generated_credential", Description: "Store a generated password protected by the local Windows user account with site metadata. Never store one-time codes. Returns no password."}, func(ctx context.Context, _ *mcp.CallToolRequest, in credentialInput) (*mcp.CallToolResult, map[string]any, error) {
		origin, err := credentialOrigin(in.SiteURL)
		if err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(in.Username) == "" || in.Password == "" {
			return nil, nil, fmt.Errorf("username and password are required")
		}
		protected, err := protectCredential([]byte(in.Password))
		if err != nil {
			return nil, nil, err
		}
		var job any
		if in.JobID > 0 {
			job = in.JobID
		}
		_, err = db.ExecContext(ctx, `INSERT INTO generated_credentials(site_origin,username,site_name,job_id,password_protected,notes) VALUES(?,?,?,?,?,?) ON CONFLICT(site_origin,username) DO UPDATE SET site_name=excluded.site_name,job_id=excluded.job_id,password_protected=excluded.password_protected,notes=excluded.notes,updated_at=CURRENT_TIMESTAMP`, origin, in.Username, in.SiteName, job, protected, in.Notes)
		if err != nil {
			return nil, nil, err
		}
		return nil, map[string]any{"saved": true, "site_origin": origin}, nil
	})
	mcp.AddTool(s, &mcp.Tool{Name: "list_generated_credentials", Description: "List saved credential site metadata without passwords."}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, map[string]any, error) {
		rows, err := db.QueryContext(ctx, `SELECT id,site_origin,username,site_name,job_id,notes,created_at,updated_at FROM generated_credentials ORDER BY site_origin,username`)
		if err != nil {
			return nil, nil, err
		}
		items, err := rowsAsMaps(rows)
		return nil, map[string]any{"credentials": items}, err
	})
	mcp.AddTool(s, &mcp.Tool{Name: "get_generated_credential", Description: "Recover a generated password for an explicitly authorized sign-in; never disclose or log the returned secret."}, func(ctx context.Context, _ *mcp.CallToolRequest, in credentialKey) (*mcp.CallToolResult, map[string]any, error) {
		origin, err := credentialOrigin(in.SiteURL)
		if err != nil {
			return nil, nil, err
		}
		var protected []byte
		if err = db.QueryRowContext(ctx, `SELECT password_protected FROM generated_credentials WHERE site_origin=? AND username=?`, origin, in.Username).Scan(&protected); err != nil {
			return nil, nil, err
		}
		secret, err := unprotectCredential(protected)
		if err != nil {
			return nil, nil, err
		}
		return nil, map[string]any{"site_origin": origin, "username": in.Username, "password": string(secret)}, nil
	})
}
