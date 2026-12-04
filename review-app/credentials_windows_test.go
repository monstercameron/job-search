//go:build windows

package main

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
)

func TestCredentialProtectionAndExport(t *testing.T) {
	const secret = "synthetic-secret-for-protection-test"
	protected, err := protectCredential([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(protected, []byte(secret)) {
		t.Fatal("protected data contains plaintext")
	}
	recovered, err := unprotectCredential(protected)
	if err != nil || string(recovered) != secret {
		t.Fatalf("credential round trip failed: %v", err)
	}
	db := freshDB(t, fileDSN(filepath.Join(t.TempDir(), "test.sqlite3"), true))
	if _, err = db.Exec(`INSERT INTO generated_credentials(site_origin, username, password_protected) VALUES(?,?,?)`, "https://example.test", "test-user", protected); err != nil {
		t.Fatal(err)
	}
	data, err := exportForDownload(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, protected) || bytes.Contains(data, []byte(secret)) || bytes.Contains(data, []byte("test-user")) {
		t.Fatal("export contains credential data")
	}
	var count int
	if err = db.QueryRow(`SELECT count(*) FROM generated_credentials`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("export changed local credentials: count=%d err=%v", count, err)
	}
}
