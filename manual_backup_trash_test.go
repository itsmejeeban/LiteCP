package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeManualTrashBackup(t *testing.T, site Site, tag, status string) websiteZIPDeleteFixture {
	t.Helper()
	id := "manual-backup-fixture-" + tag
	dir := filepath.Join(managedSiteRoot(site), manualBackupFolder, id)
	writeWebsiteBackupCaptureFixture(t, dir, "website.zip", "archive")
	f := websiteZIPDeleteFixture{site: site, directory: dir, item: websiteZIPBackup{ID: id, SiteID: site.ID, Domain: site.Domain, Size: 7}}
	f.save(t)
	if status != "" {
		data, err := json.Marshal(websiteBackupJob{ID: id, SiteID: site.ID, Status: status})
		if err != nil {
			t.Fatal(err)
		}
		writeWebsiteBackupCaptureFixture(t, dir, "job.json", string(data))
	}
	return f
}

func TestManualBackupTrashLifecycle(t *testing.T) {
	s, site := featureSite(t)
	root := filepath.Join(site.Root, manualBackupFolder)
	complete := writeManualTrashBackup(t, site, "finished", "complete")
	upload := writeManualTrashBackup(t, site, "uploaded", "")
	remote := writeManualTrashBackup(t, site, "both", "complete")
	remote.item.DestinationID, remote.item.RemotePath = "offsite", "/storage/archive.zip"
	remote.save(t)
	writeWebsiteBackupCaptureFixture(t, root, "notes.txt", "keep")
	scheduled := writeWebsiteBackupCaptureFixture(t, site.Root, "backups/scheduled/website.zip", "keep")
	before, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{2, 0} {
		result, err := s.trashLocalManualBackups(context.Background(), site)
		if err != nil || result.Moved != want || result.Skipped != 2 {
			t.Fatalf("move result %+v, %v", result, err)
		}
	}
	if after, err := os.Stat(root); err != nil || !os.SameFile(before, after) {
		t.Fatal("manual directory replaced or missing")
	}
	for _, path := range []string{scheduled, filepath.Join(root, "notes.txt"), filepath.Join(remote.directory, "website.zip")} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := s.ListTrash(site)
	if err != nil || len(entries) != 2 {
		t.Fatalf("trash = %+v, %v", entries, err)
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.ID, manualBackupTrashPrefix) || !strings.HasPrefix(entry.Name, "Manual backup ") {
			t.Fatalf("unmarked backup: %+v", entry)
		}
		if entry.OriginalPath == manualBackupFolder+"/"+upload.item.ID {
			if err := s.DeleteTrashEntry(site, entry.ID); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if entry.OriginalPath != manualBackupFolder+"/"+complete.item.ID {
			t.Fatalf("unexpected trash item %+v", entry)
		}
		if _, err := s.RestoreTrashEntry(site, entry.ID, "public_html/export"); err == nil {
			t.Fatal("allowed redirecting a private backup")
		}
		if err := os.Mkdir(complete.directory, 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := s.RestoreTrashEntry(site, entry.ID, ""); err == nil {
			t.Fatal("restored over an existing directory")
		}
		if err := os.Remove(complete.directory); err != nil {
			t.Fatal(err)
		}
		if _, err := s.RestoreTrashEntry(site, entry.ID, ""); err != nil {
			t.Fatal(err)
		}
	}
	if !completedLocalManualBackup(root, complete.item.ID, site.ID) {
		t.Fatal("restored backup missing from website backup records")
	}
	if data, err := os.ReadFile(filepath.Join(complete.directory, "job.json")); err != nil || !strings.Contains(string(data), "complete") {
		t.Fatal("restore lost the job metadata")
	}
	if entries, err := s.ListTrash(site); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected remaining items %+v, %v", entries, err)
	}
}

func TestManualBackupTrashSkipsUnsafeAndActiveRecords(t *testing.T) {
	s, site := featureSite(t)
	for _, status := range []string{"running", "failed", "interrupted", "unknown"} {
		writeManualTrashBackup(t, site, status, status)
	}
	for name, edit := range map[string]func(*websiteZIPBackup){
		"foreign":     func(b *websiteZIPBackup) { b.SiteID = "other-site" },
		"mismatch":    func(b *websiteZIPBackup) { b.ID += "wrong" },
		"truncated":   func(b *websiteZIPBackup) { b.Size++ },
		"remote-only": func(b *websiteZIPBackup) { b.RemoteOnly = true },
		"destination": func(b *websiteZIPBackup) { b.DestinationID = "elsewhere" },
		"remote-path": func(b *websiteZIPBackup) { b.RemotePath = "remote.zip" },
	} {
		f := writeManualTrashBackup(t, site, name, "complete")
		edit(&f.item)
		f.save(t)
	}
	broken := writeManualTrashBackup(t, site, "broken", "complete")
	writeWebsiteBackupCaptureFixture(t, broken.directory, "job.json", "{")
	missing := writeManualTrashBackup(t, site, "missing", "complete")
	if err := os.Remove(filepath.Join(missing.directory, "manifest.json")); err != nil {
		t.Fatal(err)
	}
	active := writeManualTrashBackup(t, site, "active", "complete")
	websiteBackupWorkers.Lock()
	websiteBackupWorkers.active[active.directory] = true
	websiteBackupWorkers.Unlock()
	t.Cleanup(func() {
		websiteBackupWorkers.Lock()
		delete(websiteBackupWorkers.active, active.directory)
		websiteBackupWorkers.Unlock()
	})
	result, err := s.trashLocalManualBackups(context.Background(), site)
	if err != nil || result.Moved != 0 || result.Skipped != 13 {
		t.Fatalf("unexpected result %+v, %v", result, err)
	}
}

func TestManualBackupTrashRejectsLinkedRecords(t *testing.T) {
	s, site := featureSite(t)
	f := writeManualTrashBackup(t, site, "linked", "complete")
	path := filepath.Join(f.directory, "manifest.json")
	target := filepath.Join(t.TempDir(), "target.json")
	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skip("symlinks unavailable")
	}
	if result, err := s.trashLocalManualBackups(context.Background(), site); err != nil || result.Moved != 0 || result.Skipped != 1 {
		t.Fatalf("linked manifest: %+v, %v", result, err)
	}
}

func TestManualBackupTrashOwnerAndPathRequired(t *testing.T) {
	a := apiTestApp(t)
	site := Site{ID: "one", Domain: "one.example.test", Root: defaultSiteRoot("one.example.test")}
	a.store.cfg.Sites = []Site{site, {ID: "legacy", Root: t.TempDir()}}
	const body = `{"siteId":"one","path":"backups/manual","trashLocalBackups":true}`
	request := func(payload string) *http.Request {
		r := httptest.NewRequest("DELETE", "/api/files", strings.NewReader(payload))
		r.AddCookie(&http.Cookie{Name: "litecp_session", Value: "test-session"})
		return r
	}
	if !a.canTrashManualBackups(request(body), site) {
		t.Fatal("signed-in owner cannot clear manual backups")
	}
	external := request(body)
	external = external.WithContext(context.WithValue(external.Context(), externalAPIGrantKey{}, externalAPIGrant{Path: "/api/files", Method: "DELETE"}))
	operator := a.sessions["test-session"]
	operator.OperatorID = "limited"
	a.sessions["operator"] = operator
	limited := httptest.NewRequest("DELETE", "/api/files", strings.NewReader(body))
	limited.AddCookie(&http.Cookie{Name: "litecp_session", Value: "operator"})
	for _, r := range []*http.Request{
		httptest.NewRequest("DELETE", "/api/files", strings.NewReader(body)),
		hostingWebsiteBackupRequest("one", "DELETE", "/api/files?scope=home", body),
		external, limited, request(strings.Replace(body, "one", "legacy", 1)),
		request(strings.Replace(body, "backups/manual", "backups/scheduled", 1)),
		request(strings.Replace(body, "backups/manual", "public_html/backups/manual", 1)),
	} {
		w := httptest.NewRecorder()
		a.files(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("expected denial, got %d %s", w.Code, w.Body)
		}
	}
	w := httptest.NewRecorder()
	a.files(w, request(`{"siteId":"one","path":"backups/manual"}`))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "managed website folders") {
		t.Fatalf("ordinary delete lost managed folder protection: %d %s", w.Code, w.Body)
	}
}
