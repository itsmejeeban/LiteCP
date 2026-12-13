package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHostingAccountLoginScopeAndRevocation(t *testing.T) {
	app := twoFactorTestApp(t)
	app.system.demo = true
	own := Site{ID: "own", Domain: "own.example", Root: defaultSiteRoot("own.example"), PHPVersion: "8.3",
		RuntimeUID: siteRuntimeID("own"), RuntimeGID: siteRuntimeID("own")}
	other := Site{ID: "foreign", Domain: "foreign.example", Root: defaultSiteRoot("foreign.example"), PHPVersion: "8.3",
		RuntimeUID: siteRuntimeID("foreign"), RuntimeGID: siteRuntimeID("foreign")}
	app.store.cfg.Sites = []Site{own, other}
	app.store.cfg.Databases = []ManagedDatabase{
		{ID: "own-db", SiteID: own.ID, Name: "own_database", Username: "own_user"},
		{ID: "foreign-db", SiteID: other.ID, Name: "foreign_database", Username: "foreign_user"},
		{ID: "standalone", Name: "standalone_database"},
	}
	app.traffic = &trafficService{bandwidth: map[string]map[string]websiteBandwidth{own.ID: {}, other.ID: {}}}
	handler := app.routes()
	admin := &http.Cookie{Name: "litecp_session", Value: "test-administrator-session"}
	app.rememberSession(admin.Value, time.Now().Add(time.Hour))

	makeRequest := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://panel.example"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = "192.0.2.50:1024"
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	assertCode := func(w *httptest.ResponseRecorder, want int) {
		t.Helper()
		if w.Code != want {
			t.Fatalf("HTTP %d, want %d: %s", w.Code, want, w.Body.String())
		}
	}
	sharedHost := httptest.NewRequest(http.MethodPost, "https://own.example:4321/api/hosting-accounts",
		strings.NewReader(`{"action":"create","siteId":"own","username":"site-customer"}`))
	sharedHost.AddCookie(admin)
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, sharedHost)
	assertCode(out, http.StatusConflict)
	created := makeRequest("POST", "/api/hosting-accounts",
		`{"action":"create","siteId":"own","username":"site-customer","password":"first-hosting-password"}`, admin)
	assertCode(created, http.StatusCreated)
	list := makeRequest("GET", "/api/hosting-accounts", "", admin)
	assertCode(list, http.StatusOK)
	var accounts struct{ Items []hostingAccountSummary }
	if err := json.Unmarshal(list.Body.Bytes(), &accounts); err != nil || len(accounts.Items) != 1 {
		t.Fatalf("hosting accounts = %s, %v", list.Body, err)
	}
	if bytes.Contains(list.Body.Bytes(), []byte("passwordHash")) || bytes.Contains(list.Body.Bytes(), []byte("first-hosting-password")) {
		t.Fatal("hosting account list exposed credential material")
	}
	duplicate := makeRequest("POST", "/api/hosting-accounts", `{"action":"create","siteId":"foreign","username":"SITE-CUSTOMER"}`, admin)
	assertCode(duplicate, http.StatusConflict)

	login := func(password string, want int) *http.Cookie {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"username": "site-customer", "password": password})
		response := makeRequest("POST", "/api/login", string(body), nil)
		assertCode(response, want)
		for _, cookie := range response.Result().Cookies() {
			if cookie.Name == "litecp_session" && strings.HasPrefix(cookie.Value, hostingSessionPrefix) {
				return cookie
			}
		}
		if want == http.StatusOK {
			t.Fatal("hosting sign-in did not issue a scoped session")
		}
		return nil
	}
	customer := login("first-hosting-password", http.StatusOK)
	if app.validSession(customer.Value) {
		t.Fatal("hosting cookie also validated as a regular administrator/operator session")
	}
	sharedHost = httptest.NewRequest(http.MethodGet, "https://own.example:4321/api/state", nil)
	sharedHost.AddCookie(admin)
	out = httptest.NewRecorder()
	handler.ServeHTTP(out, sharedHost)
	assertCode(out, http.StatusForbidden)
	state := makeRequest("GET", "/api/state", "", customer)
	assertCode(state, http.StatusOK)
	for _, blocked := range []string{other.Domain, "foreign_database", "standalone_database", own.Root, "\"system\"", "backupDestinations"} {
		if strings.Contains(state.Body.String(), blocked) {
			t.Fatalf("hosting state exposed %q", blocked)
		}
	}
	for _, allowed := range []string{`"accessRole":"hosting"`, own.Domain, "own_database"} {
		if !strings.Contains(state.Body.String(), allowed) {
			t.Fatalf("hosting state is missing %q: %s", allowed, state.Body)
		}
	}
	stats := makeRequest("GET", "/api/sites/traffic?view=bandwidth", "", customer)
	assertCode(stats, http.StatusOK)
	if strings.Contains(stats.Body.String(), other.ID) || !strings.Contains(stats.Body.String(), own.ID) {
		t.Fatalf("bandwidth escaped site scope: %s", stats.Body)
	}
	for _, route := range []string{"/api/hosting-accounts", "/api/overview/metrics", "/api/operators", "/api/system-snapshots", "/api/terminal/session"} {
		assertCode(makeRequest("GET", route, "", customer), http.StatusForbidden)
	}
	for _, route := range []string{"/api/files?siteId=foreign", "/api/files?siteId=server-explorer", "/api/files/trash?siteId=foreign", "/api/sites/traffic?siteId=foreign"} {
		assertCode(makeRequest("GET", route, "", customer), http.StatusNotFound)
	}
	assertCode(makeRequest("PUT", "/api/files/content", `{"siteId":"foreign","path":"index.php","content":"test"}`, customer), http.StatusNotFound)
	assertCode(makeRequest("POST", "/api/files/upload-url", `{"siteId":"own"}`, customer), http.StatusForbidden)
	assertCode(makeRequest("DELETE", "/api/databases/foreign-db", "", customer), http.StatusNotFound)

	resetBody, _ := json.Marshal(map[string]string{"action": "reset-password", "id": accounts.Items[0].ID, "password": "second-hosting-password"})
	assertCode(makeRequest("POST", "/api/hosting-accounts", string(resetBody), admin), http.StatusOK)
	assertCode(makeRequest("GET", "/api/state", "", customer), http.StatusUnauthorized)
	login("first-hosting-password", http.StatusUnauthorized)
	customer = login("second-hosting-password", http.StatusOK)
	disableBody, _ := json.Marshal(map[string]any{"action": "set-enabled", "id": accounts.Items[0].ID, "enabled": false})
	assertCode(makeRequest("POST", "/api/hosting-accounts", string(disableBody), admin), http.StatusOK)
	assertCode(makeRequest("GET", "/api/state", "", customer), http.StatusUnauthorized)
	assertCode(makeRequest("GET", "/api/hosting-accounts", "", admin), http.StatusOK)
	if err := app.store.RemoveSite(own.ID); err != nil || len(app.store.cfg.HostingAccounts) != 0 {
		t.Fatalf("website removal left its hosting account behind: %v", err)
	}
}

func TestHostingFileScopeUsesOnlyDocumentRoot(t *testing.T) {
	site := Site{ID: "tenant", Domain: "tenant.example", Root: defaultSiteRoot("tenant.example")}
	system := NewSystem(t.TempDir())
	adminTrash := system.siteTrashRoot(site)
	site.hostingPublicFiles = true
	if managedSiteRoot(site) != site.Root || sitePublicPath(site) != "" || system.siteTrashRoot(site) == adminTrash {
		t.Fatal("hosting files or trash are not scoped separately from the administrator website home")
	}
}
