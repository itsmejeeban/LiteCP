//go:build linux

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestManualBackupTrashOwnerRoutes(t *testing.T) {
	if os.Geteuid() != 0 || !hostingWebsiteBackupRootVerified(siteStorageBase) {
		t.Skip("requires Linux root and an existing, trusted managed home parent")
	}
	home, err := os.MkdirTemp(siteStorageBase, "litecp-trash-*.test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(home); err != nil {
			t.Error(err)
		}
	})
	app := apiTestApp(t)
	app.system.demo = false
	app.system.dataDir = t.TempDir()
	site := Site{ID: "trash-site", Domain: filepath.Base(home), Root: filepath.Join(home, "public_html")}
	app.store.cfg.Sites = []Site{site}
	root := app.system.websiteBackupsRoot(site)
	for _, dir := range []string{site.Root, root, app.system.siteTrashRoot(site)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	const local, remote = "local-backup-12345", "remote-backup-12345"
	for _, id := range []string{local, remote} {
		dir := filepath.Join(root, id)
		writeWebsiteBackupCaptureFixture(t, dir, "website.zip", "archive")
		writeWebsiteBackupCaptureFixture(t, dir, "job.json", `{"id":"`+id+`","siteId":"trash-site","status":"complete"}`)
		item := websiteZIPBackup{ID: id, SiteID: site.ID, Domain: site.Domain, Size: 7, CreatedAt: time.Now().UTC()}
		if id == remote {
			item.DestinationID, item.RemotePath = "remote-store", "remote.zip"
		}
		websiteZIPDeleteFixture{item: item, directory: dir}.save(t)
	}
	handler := app.routes()
	request := func(method, path, body string, result any) {
		t.Helper()
		r := httptest.NewRequest(method, "https://panel.example/api/files"+path, strings.NewReader(body))
		r.Header.Set("Origin", "https://panel.example")
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: "litecp_session", Value: "test-session"})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK || (result != nil && json.Unmarshal(w.Body.Bytes(), result) != nil) {
			t.Fatalf("%s %s returned %d: %s", method, path, w.Code, w.Body)
		}
	}
	var listing FileListing
	request("GET", "?siteId=trash-site&path=backups", "", &listing)
	if len(listing.Entries) != 1 || listing.Entries[0].Path != "backups/manual" || !listing.Entries[0].ManualBackupFolder {
		t.Fatalf("missing manual backup action: %+v", listing)
	}
	var counts struct{ Moved, Skipped int }
	request("DELETE", "", `{"siteId":"trash-site","path":"backups/manual","trashLocalBackups":true}`, &counts)
	left, err := os.ReadDir(root)
	if err != nil || counts.Moved != 1 || counts.Skipped != 1 || len(left) != 1 || left[0].Name() != remote {
		t.Fatalf("unexpected remaining backups: %+v %v %v", counts, left, err)
	}
	var trash struct{ Entries []TrashEntry }
	request("GET", "/trash?siteId=trash-site", "", &trash)
	if len(trash.Entries) != 1 || trash.Entries[0].OriginalPath != "backups/manual/"+local {
		t.Fatalf("unexpected trash entries: %+v", trash)
	}
	request("POST", "/trash", `{"siteId":"trash-site","id":"`+trash.Entries[0].ID+`"}`, nil)
	if _, err := loadWebsiteZIPBackup(root, local, site.ID); err != nil {
		t.Fatalf("restored backup unavailable: %v", err)
	}
}
