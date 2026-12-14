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

func TestHostingSiteSizesOnlyIncludesAssignedWebsite(t *testing.T) {
	home := t.TempDir()
	site := Site{ID: "assigned", Root: filepath.Join(home, "public_html")}
	foreign := Site{ID: "foreign", Root: t.TempDir()}
	if err := os.MkdirAll(filepath.Join(site.Root, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		filepath.Join(site.Root, "main.txt"):            "123",
		filepath.Join(site.Root, "nested", "data.txt"):  "12345",
		filepath.Join(home, "private.txt"):              "private contents",
		filepath.Join(foreign.Root, "foreign-data.txt"): "unrelated website",
	}
	for name, contents := range files {
		if err := os.WriteFile(name, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(foreign.Root, filepath.Join(site.Root, "external")); err != nil {
		t.Logf("symlink fixture unavailable: %v", err)
	}
	system := &System{dataDir: t.TempDir(), demo: true}
	app := &App{store: &Store{cfg: Config{Sites: []Site{site, foreign}, Databases: []ManagedDatabase{
		{ID: "foreign-db", SiteID: foreign.ID, Name: "other_db", Username: "other_user"},
	}}}, system: system}
	backupRoot := system.websiteBackupsRoot(site)
	backups := []websiteZIPBackup{
		{ID: "customer-archive-1", SiteID: site.ID, Hosting: true, Size: 17},
		{ID: "operator-archive-2", SiteID: site.ID, Hosting: false, Size: 25},
		{ID: "unrelated-archive-3", SiteID: foreign.ID, Hosting: true, Size: 30},
		{ID: "remote-archive-4", SiteID: site.ID, Hosting: true, Size: 44, RemoteOnly: true, RemotePath: "remote", DestinationID: "destination"},
	}
	for _, item := range backups {
		dir := filepath.Join(backupRoot, item.ID)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		manifest, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "manifest.json"), manifest, 0600); err != nil {
			t.Fatal(err)
		}
		if !item.RemoteOnly {
			if err := os.WriteFile(filepath.Join(dir, "website.zip"), make([]byte, item.Size), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}

	for _, query := range []string{"", "?siteId=assigned", "?siteId=foreign"} {
		r := httptest.NewRequest(http.MethodGet, "/api/sites/sizes"+query, nil)
		r = r.WithContext(context.WithValue(r.Context(), hostingAccountContextKey{}, &HostingAccount{SiteID: site.ID}))
		w := httptest.NewRecorder()
		app.siteSizes(w, r)
		if strings.Contains(w.Body.String(), home) || strings.Contains(w.Body.String(), "foreign") {
			t.Fatalf("response leaked a backing path or foreign website: %s", w.Body)
		}
		if query == "?siteId=foreign" {
			if w.Code != http.StatusNotFound {
				t.Fatalf("foreign selector returned %d", w.Code)
			}
			continue
		}
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected usage response: %d, %s", w.Code, w.Body)
		}
		var data struct {
			Sizes, DatabaseSizes, BackupSizes map[string]int64
			Unavailable                       []string
		}
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		if len(data.Sizes) != 1 || data.Sizes[site.ID] != 8 || len(data.DatabaseSizes) != 1 || data.DatabaseSizes[site.ID] != 0 ||
			len(data.BackupSizes) != 1 || data.BackupSizes[site.ID] != 17 || len(data.Unavailable) != 0 {
			t.Fatalf("unexpected scoped usage: %+v", data)
		}
	}
}
