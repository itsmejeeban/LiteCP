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

func hostingWebsiteBackupRequest(siteID, method, target, body string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	return r.WithContext(context.WithValue(r.Context(), hostingAccountContextKey{}, &HostingAccount{SiteID: siteID}))
}

func TestHostingWebsiteBackupScope(t *testing.T) {
	f := newWebsiteZIPDeleteFixture(t)
	other := Site{ID: "other-site", Domain: "other.example.test"}
	f.app.store.cfg.Sites = append(f.app.store.cfg.Sites, other)
	own := "/api/website-backups?siteId=" + f.site.ID
	foreign := "/api/website-backups?siteId=" + other.ID

	check := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		f.app.websiteBackups(w, hostingWebsiteBackupRequest(f.site.ID, method, path, body))
		if w.Code != want {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}

	deleteBody := `{"id":"` + f.item.ID + `","confirm":true}`
	check(http.MethodGet, foreign, "", 404)
	check(http.MethodPost, foreign, `{"storage":"local"}`, 404)
	check(http.MethodDelete, foreign, deleteBody, 404)
	check(http.MethodPost, own, `{"storage":"both","destinationId":"admin-remote"}`, 403)
	check(http.MethodDelete, own, `{"id":"`+f.item.ID+`","confirm":true,"removeRemote":true}`, 403)
	if _, err := os.Stat(f.app.system.websiteBackupsRoot(other)); !os.IsNotExist(err) {
		t.Fatal("foreign backup repository was accessed")
	}

	download := own + "&id=" + f.item.ID
	check(http.MethodGet, download, "", 404)
	check(http.MethodDelete, own, deleteBody, 404)
	f.item.Hosting = true
	f.item.DestinationID = "admin-remote"
	f.item.RemotePath = "private-remote-path"
	f.save(t)
	check(http.MethodGet, download, "", 404)
	list := check(http.MethodGet, own, "", 200)
	if strings.Contains(list.Body.String(), f.item.ID) || strings.Contains(list.Body.String(), f.item.RemotePath) {
		t.Fatal("administrator's remote backup was exposed")
	}

	f.item.DestinationID, f.item.RemotePath = "", ""
	f.save(t)
	if w := check(http.MethodGet, own, "", 200); !strings.Contains(w.Body.String(), f.item.ID) {
		t.Fatal("local hosting backup missing from the list")
	}
	if w := check(http.MethodGet, download, "", 200); w.Body.String() != "archive" {
		t.Fatalf("unexpected download %q", w.Body.String())
	}
	check(http.MethodDelete, own, deleteBody, 200)
	if _, err := os.Stat(f.directory); !os.IsNotExist(err) {
		t.Fatal("hosting backup was not removed")
	}
}

func TestHostingWebsiteRestoreScope(t *testing.T) {
	f := newWebsiteZIPDeleteFixture(t)
	f.app.system.manualBackupSpaceProbe = fixtureBackupFreeBytes
	f.app.store.cfg.Sites = append(f.app.store.cfg.Sites, Site{ID: "foreign", Domain: "foreign.example.test"})
	f.app.store.cfg.Databases = []ManagedDatabase{{ID: "database-foreign", SiteID: "foreign"}}
	path := "/api/website-backups/restore?siteId="
	check := func(siteID, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		f.app.websiteBackupRestore(response, hostingWebsiteBackupRequest(f.site.ID, http.MethodPost, path+siteID, body))
		if response.Code != want {
			t.Fatalf("%s returned %d, want %d: %s", body, response.Code, want, response.Body.String())
		}
		return response
	}
	id := f.item.ID
	inspect := `{"action":"inspect","id":"` + id + `"}`
	check("foreign", inspect, 404)
	check(f.site.ID, inspect, 404)
	check(f.site.ID, `{"action":"files","stageId":"`+id+`","targetSiteId":"foreign","confirm":true}`, 404)
	check(f.site.ID, `{"action":"database","stageId":"`+id+`","databaseId":"database-foreign","confirm":true}`, 404)
	check(f.site.ID, `{"action":"home","stageId":"`+id+`","targetSiteId":"`+f.site.ID+`","confirm":true}`, 404)
	for _, service := range []string{"mail", "dns", "cron"} {
		body, _ := json.Marshal(map[string]any{"action": service, "stageId": id, "targetSiteId": f.site.ID, "confirm": true})
		check(f.site.ID, string(body), 403)
	}

	parts := t.TempDir()
	public := filepath.Join(parts, "public_html.zip")
	db := filepath.Join(parts, "databases.zip")
	archive := filepath.Join(f.directory, "website.zip")
	manualZIPFixture(t, public, map[string]string{"public_html/index.php": "public"})
	manualZIPFixture(t, db, map[string]string{"README.txt": "no database"})
	if err := os.Remove(archive); err != nil {
		t.Fatal(err)
	}
	if err := zipBackupParts(archive, map[string]string{"public_html.zip": public, "databases.zip": db}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(archive)
	if err != nil {
		t.Fatal(err)
	}
	f.item.Hosting = true
	f.item.Size = info.Size()
	f.save(t)
	preview := check(f.site.ID, inspect, 200)
	var decoded MigrationPreview
	if err := json.Unmarshal(preview.Body.Bytes(), &decoded); err != nil || decoded.ID != id || len(decoded.Roots) != 1 || decoded.Roots[0] != "public_html" {
		t.Fatalf("unexpected restore preview %s: %v", preview.Body, err)
	}
	entries, err := os.ReadDir(filepath.Join(f.app.system.dataDir, "migrations"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("temporary restore files remain: %v, %v", entries, err)
	}
}
