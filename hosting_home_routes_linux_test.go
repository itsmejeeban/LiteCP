//go:build linux

package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHostingHomeFileManagerRoutes(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("website home fixture requires Linux root")
	}
	if _, err := os.Stat(siteStorageBase); os.IsNotExist(err) {
		t.Skip("website home fixture requires the managed home parent")
	}
	home, err := os.MkdirTemp(siteStorageBase, "litecp-fmfixture-*.test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(home); err != nil {
			t.Error(err)
		}
	})
	site := Site{ID: "home-fixture", Domain: filepath.Base(home), Root: filepath.Join(home, "public_html"),
		RuntimeUID: siteRuntimeID("home-fixture"), RuntimeGID: siteRuntimeID("home-fixture")}
	for _, directory := range []string{site.Root, filepath.Join(home, "ssl")} {
		if err := os.Mkdir(directory, 0750); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(directory, site.RuntimeUID, site.RuntimeGID); err != nil {
			t.Fatal(err)
		}
	}
	app := apiTestApp(t)
	app.system.dataDir = t.TempDir()
	account := HostingAccount{ID: "hosting-fixture", SiteID: site.ID, Enabled: true, Revision: "initial"}
	app.store.cfg.Sites = []Site{site}
	app.store.cfg.HostingAccounts = []HostingAccount{account}
	if err := os.MkdirAll(filepath.Dir(app.system.hostingBoundaryPath(site)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(app.system.hostingBoundaryPath(site), []byte(hostingBoundaryIdentity(site)), 0600); err != nil {
		t.Fatal(err)
	}
	token := hostingSessionPrefix + "home-fixture"
	app.sessions[token] = session{HostingAccountID: account.ID, HostingRevision: account.Revision, Expires: time.Now().Add(time.Minute)}
	handler := app.routes()
	request := func(method, endpoint, body string, headers map[string]string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://panel.example/api/files"+endpoint, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://panel.example")
		r.AddCookie(&http.Cookie{Name: "litecp_session", Value: token})
		for name, value := range headers {
			r.Header.Set(name, value)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s returned %d (want %d): %s", method, endpoint, w.Code, status, w.Body)
		}
		return w
	}
	const scope = "?scope=home"
	const query = scope + "&siteId=home-fixture"

	request("POST", "/directory"+scope, "{\"siteId\":\"home-fixture\",\"path\":\"\",\"name\":\"private\"}", nil, http.StatusCreated)
	upload := func(dir, name, body string, status int) {
		t.Helper()
		request("POST", "/upload"+scope, body, map[string]string{
			"Content-Type": "application/octet-stream", "X-LiteCP-Site": site.ID,
			"X-LiteCP-Directory": url.PathEscape(dir), "X-LiteCP-Filename": url.PathEscape(name),
		}, status)
	}
	upload("private", "settings.txt", "initial", http.StatusCreated)
	upload("private", "settings.txt", "duplicate", http.StatusConflict)
	upload("public_html", "index.txt", "public", http.StatusCreated)
	upload("ssl", "blocked.txt", "blocked", http.StatusBadRequest)
	request("GET", scope+"&siteId=another-website", "", nil, http.StatusNotFound)

	root := request("GET", query, "", nil, http.StatusOK)
	var listing FileListing
	if err := json.Unmarshal(root.Body.Bytes(), &listing); err != nil || listing.Home != home || !listing.HostingHome || listing.PublicPath != "public_html" ||
		!strings.Contains(root.Body.String(), "\"path\":\"private\"") || strings.Contains(root.Body.String(), "\"path\":\"ssl\"") {
		t.Fatalf("unexpected home listing: %s", root.Body)
	}
	request("PUT", "/content"+scope, "{\"siteId\":\"home-fixture\",\"path\":\"private/settings.txt\",\"content\":\"updated\"}", nil, http.StatusOK)
	content := request("GET", "/content"+query+"&path=private/settings.txt", "", nil, http.StatusOK)
	if !strings.Contains(content.Body.String(), "\"content\":\"updated\"") || content.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected private editor response: %s", content.Body)
	}
	search := request("GET", "/search"+query+"&query=settings", "", nil, http.StatusOK)
	if !strings.Contains(search.Body.String(), "\"path\":\"private/settings.txt\"") {
		t.Fatalf("private file missing from search: %s", search.Body)
	}
	download := request("GET", "/download"+query+"&path=private/settings.txt&preview=1", "", nil, http.StatusOK)
	if download.Body.String() != "updated" || download.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("unexpected private preview: %s", download.Body)
	}
	privatePermissions := func(relative, mode string, status int) {
		t.Helper()
		body, err := json.Marshal(map[string]string{"siteId": site.ID, "path": relative, "mode": mode})
		if err != nil {
			t.Fatal(err)
		}
		request("PUT", "/permissions"+scope, string(body), nil, status)
	}
	privatePermissions("private/settings.txt", "0000", http.StatusOK)
	request("GET", "/content"+query+"&path=private/settings.txt", "", nil, http.StatusBadRequest)
	locked := request("GET", query+"&path=private", "", nil, http.StatusOK)
	if !strings.Contains(locked.Body.String(), `"mode":"0000"`) {
		t.Fatalf("locked file is unavailable for permissions recovery: %s", locked.Body)
	}
	privatePermissions("private/settings.txt", "0640", http.StatusOK)
	request("GET", "/content"+query+"&path=private/settings.txt", "", nil, http.StatusOK)
	privatePermissions("private", "0000", http.StatusOK)
	request("GET", query+"&path=private", "", nil, http.StatusNotFound)
	locked = request("GET", query, "", nil, http.StatusOK)
	if !strings.Contains(locked.Body.String(), `"mode":"0000"`) {
		t.Fatalf("locked folder is unavailable for permissions recovery: %s", locked.Body)
	}
	privatePermissions("private", "0750", http.StatusOK)
	privatePermissions("private/settings.txt", "0666", http.StatusBadRequest)
	privatePermissions("private/settings.txt", "04755", http.StatusBadRequest)
	privatePermissions("public_html", "0750", http.StatusBadRequest)
	privatePermissions("ssl", "0750", http.StatusBadRequest)
	request("PUT", "/permissions"+scope, `{"siteId":"another-website","path":"private/settings.txt","mode":"0640"}`, nil, http.StatusNotFound)

	selected := request("GET", "/download-selected"+query+"&paths=private/settings.txt&paths=public_html/index.txt", "", nil, http.StatusOK)
	zipped, err := zip.NewReader(bytes.NewReader(selected.Body.Bytes()), int64(selected.Body.Len()))
	if err != nil || len(zipped.File) != 2 || zipped.File[0].Name != "private/settings.txt" {
		t.Fatalf("unexpected selection ZIP: %v", err)
	}

	request("POST", "/rename"+scope, `{"siteId":"home-fixture","path":"private/settings.txt","destination":"private/renamed.txt"}`, nil, http.StatusOK)
	request("POST", "/rename"+scope, `{"siteId":"home-fixture","path":"public_html","destination":"new-root"}`, nil, http.StatusBadRequest)
	request("POST", "/rename"+scope, `{"siteId":"home-fixture","path":"private/renamed.txt","destination":"ssl/restricted.txt"}`, nil, http.StatusBadRequest)
	request("POST", "/directory"+scope, `{"siteId":"home-fixture","path":"","name":"moved"}`, nil, http.StatusCreated)
	upload("public_html", "move-also.txt", "public content for the mixed move", http.StatusCreated)
	request("POST", "/transfer"+scope, `{"siteId":"home-fixture","operation":"move","paths":["private/renamed.txt","public_html/move-also.txt"],"destination":"moved"}`, nil, http.StatusOK)
	request("GET", "/content"+query+"&path=moved/renamed.txt", "", nil, http.StatusOK)
	request("GET", "/content"+query+"&path=moved/move-also.txt", "", nil, http.StatusOK)
	request("POST", "/archive"+scope, `{"siteId":"home-fixture","paths":["moved","public_html/index.txt"],"destination":"home-copy.zip"}`, nil, http.StatusCreated)
	archive := request("GET", "/download"+query+"&path=home-copy.zip", "", nil, http.StatusOK)
	backup, err := zip.NewReader(bytes.NewReader(archive.Body.Bytes()), int64(archive.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	members := map[string]bool{}
	for _, entry := range backup.File {
		members[entry.Name] = true
	}
	for _, expected := range []string{"moved/renamed.txt", "moved/move-also.txt", "public_html/index.txt"} {
		if !members[expected] {
			t.Errorf("private archive is missing %q: %v", expected, members)
		}
	}

	request("POST", "/transfer"+scope, `{"siteId":"home-fixture","operation":"copy","paths":["moved/renamed.txt"],"destination":"private"}`, nil, http.StatusOK)
	request("GET", "/content"+query+"&path=private/renamed.txt", "", nil, http.StatusOK)
	request("GET", "/content"+query+"&path=moved/renamed.txt", "", nil, http.StatusOK)
	request("POST", "/transfer"+scope, `{"siteId":"home-fixture","operation":"copy","paths":["moved/renamed.txt"],"destination":"ssl"}`, nil, http.StatusBadRequest)
	request("POST", "/transfer"+scope, `{"siteId":"another-website","operation":"copy","paths":["moved/renamed.txt"],"destination":"private"}`, nil, http.StatusNotFound)
	request("POST", "/directory"+scope, `{"siteId":"home-fixture","path":"private","name":"unpacked"}`, nil, http.StatusCreated)
	request("POST", "/extract"+scope, `{"siteId":"home-fixture","path":"home-copy.zip","destination":"private/unpacked"}`, nil, http.StatusOK)
	extracted := request("GET", "/download"+query+"&path=private/unpacked/moved/renamed.txt", "", nil, http.StatusOK)
	if extracted.Body.String() != "updated" {
		t.Fatalf("unexpected private extracted content: %s", extracted.Body)
	}
	request("POST", "/extract"+scope, `{"siteId":"home-fixture","path":"home-copy.zip","destination":"private/unpacked","overwriteConfirmed":true}`, nil, http.StatusBadRequest)
	request("POST", "/extract"+scope, `{"siteId":"home-fixture","path":"home-copy.zip","destination":"ssl"}`, nil, http.StatusBadRequest)
	request("POST", "/extract"+scope, `{"siteId":"another-website","path":"home-copy.zip","destination":"private"}`, nil, http.StatusNotFound)

	// Public-to-public extraction still supports the existing overwrite confirmation.
	request("POST", "/archive", `{"siteId":"home-fixture","paths":["index.txt"],"destination":"public-copy.zip"}`, nil, http.StatusCreated)
	conflict := request("POST", "/extract"+scope, `{"siteId":"home-fixture","path":"public_html/public-copy.zip","destination":"public_html"}`, nil, http.StatusBadRequest)
	if !strings.Contains(conflict.Body.String(), "Replacement confirmation required.") {
		t.Fatalf("expected public extraction confirmation: %s", conflict.Body)
	}
	request("POST", "/extract"+scope, `{"siteId":"home-fixture","path":"public_html/public-copy.zip","destination":"public_html","overwriteConfirmed":true}`, nil, http.StatusOK)

	request("DELETE", scope, `{"siteId":"home-fixture","path":"ssl"}`, nil, http.StatusBadRequest)
	request("DELETE", scope, `{"siteId":"another-website","path":"moved"}`, nil, http.StatusNotFound)
	privateRemove := request("DELETE", scope, `{"siteId":"home-fixture","path":"moved/renamed.txt"}`, nil, http.StatusOK)
	var privateItem TrashEntry
	if err := json.Unmarshal(privateRemove.Body.Bytes(), &privateItem); err != nil || !isHostingHomeTrashID(privateItem.ID) || privateItem.OriginalPath != "moved/renamed.txt" {
		t.Fatalf("unexpected private Trash item: %s (%v)", privateRemove.Body, err)
	}
	// A public file trashed using the original API remains restorable in the home view.
	removed := request("DELETE", "", "{\"siteId\":\"home-fixture\",\"path\":\"index.txt\"}", nil, http.StatusOK)
	var item TrashEntry
	if err := json.Unmarshal(removed.Body.Bytes(), &item); err != nil {
		t.Fatal(err)
	}
	trash := request("GET", "/trash"+query, "", nil, http.StatusOK)
	if !strings.Contains(trash.Body.String(), `"originalPath":"public_html/index.txt"`) ||
		!strings.Contains(trash.Body.String(), `"originalPath":"moved/renamed.txt"`) {
		t.Fatalf("unexpected Trash listing: %s", trash.Body)
	}
	privatePayload, err := json.Marshal(map[string]string{"siteId": site.ID, "id": privateItem.ID, "destination": "private/restored.txt"})
	if err != nil {
		t.Fatal(err)
	}
	request("POST", "/trash"+scope, string(privatePayload), nil, http.StatusOK)
	request("GET", "/download"+query+"&path=private/restored.txt", "", nil, http.StatusOK)
	payload, err := json.Marshal(map[string]string{"siteId": site.ID, "id": item.ID, "destination": "public_html/new-index.txt"})
	if err != nil {
		t.Fatal(err)
	}
	request("POST", "/trash"+scope, string(payload), nil, http.StatusOK)
	request("GET", "/download"+query+"&path=public_html/new-index.txt", "", nil, http.StatusOK)
}
