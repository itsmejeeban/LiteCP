package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWebsiteZIPCleanupKeepsRestorableArchive(t *testing.T) {
	dir := t.TempDir()
	parts := map[string]string{}
	for name, files := range map[string]map[string]string{
		"public_html.zip":      {"public_html/index.html": "hello"},
		"databases.zip":        {"sample.sql": "-- fixture"},
		"home_directories.zip": {"home/app/.env": "EXAMPLE=value"},
	} {
		parts[name] = filepath.Join(dir, name)
		manualZIPFixture(t, parts[name], files)
	}
	for _, name := range []string{"manifest.json", "job.json", "sample.sql", "unrelated.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	archive := filepath.Join(dir, "website.zip")
	if err := zipBackupParts(archive, parts); err != nil {
		t.Fatal(err)
	}
	if err := verifyWebsiteZIPParts(dir, parts); err != nil {
		t.Fatal(err)
	}
	if err := cleanupWebsiteZIPParts(dir, parts, map[string]string{"sample.sql": filepath.Join(dir, "sample.sql")}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 4 {
		t.Fatalf("unexpected files %v, %v", entries, err)
	}
	for _, name := range []string{"manifest.json", "job.json", "website.zip", "unrelated.txt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	stage := t.TempDir()
	preview, err := inspectManualBackup(context.Background(), archive, stage, fixtureBackupFreeBytes, folderMigrationExtractLimit)
	if err != nil || !containsBackupRoot(preview.Roots, "home") || len(preview.Databases) != 1 {
		t.Fatalf("final ZIP missing data: %v, %v", preview, err)
	}
	for _, name := range []string{"website.zip", "job.json", "manifest.json", "../other.sql"} {
		if cleanupWebsiteZIPParts(dir, map[string]string{name: filepath.Join(dir, name)}) == nil {
			t.Fatalf("cleanup accepted %s", name)
		}
	}
}
func TestWebsiteZIPVerificationRejectsIncompleteArchive(t *testing.T) {
	dir := t.TempDir()
	original := filepath.Join(dir, "databases.zip")
	manualZIPFixture(t, original, map[string]string{"sample.sql": "original"})
	parts := map[string]string{"databases.zip": original}
	if err := zipBackupParts(filepath.Join(dir, "website.zip"), parts); err != nil {
		t.Fatal(err)
	}
	parts["public_html.zip"] = filepath.Join(dir, "public_html.zip")
	if verifyWebsiteZIPParts(dir, parts) == nil {
		t.Fatal("incomplete archive accepted")
	}
	if _, err := os.Stat(original); err != nil {
		t.Fatal("lost original on error", err)
	}
}
func TestRetainedInspectionOwnerIsSeparate(t *testing.T) {
	a := apiTestApp(t)
	current := Site{ID: "current", Domain: "example.test"}
	previous := Site{ID: "previous", Domain: current.Domain}
	a.store.cfg.Sites = []Site{current}
	a.sessions["customer"] = session{Expires: time.Now().Add(time.Hour), HostingAccountID: "account"}
	a.sessions["operator"] = session{Expires: time.Now().Add(time.Hour), OperatorID: "operator"}
	for _, test := range []struct {
		token, id, domain string
		allowed           bool
	}{
		{"test-session", "previous", "example.test", true},
		{"test-session", "previous", "other.test", false},
		{"test-session", "current", "example.test", false},
		{"customer", "previous", "example.test", false},
		{"operator", "previous", "example.test", false},
		{"", "previous", "example.test", false},
	} {
		r := httptest.NewRequest("POST", "https://panel.example/api/website-backups/restore", nil)
		r.AddCookie(&http.Cookie{Name: "litecp_session", Value: test.token})
		active := current
		active.Domain = test.domain
		got, ok := a.retainedInspectionOwner(r, active, test.id, func(id string) (Site, error) { return previous, nil })
		if ok != test.allowed || (ok && got.ID != previous.ID) {
			t.Errorf("unexpected owner match for %+v", test)
		}
	}
}
func TestOlderScheduledBackupPreviewShowsPrivateTree(t *testing.T) {
	a := apiTestApp(t)
	a.system.dataDir = t.TempDir()
	root := filepath.Join(a.system.dataDir, "migrations", "fixture")
	if err := os.MkdirAll(filepath.Join(root, "files", "home"), 0700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(MigrationPreview{ID: "fixture", Platform: "LiteCP scheduled backup", Roots: []string{"public_html"}})
	if err := os.WriteFile(filepath.Join(root, "manifest.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	p, _, err := a.loadMigration("fixture")
	if err != nil || !p.HasPrivateFiles || len(p.Roots) != 1 {
		t.Fatal(p, err)
	}
}
