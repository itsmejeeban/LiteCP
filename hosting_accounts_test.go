package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHostingAccountLoginScopeAndRevocation(t *testing.T) {
	app := twoFactorTestApp(t)
	app.system.demo = true
	own := Site{ID: "own", Domain: "own.example", Root: defaultSiteRoot("own.example"), AppType: "regular", PHPVersion: "8.3",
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
	if err := writeAtomic(app.system.hostingBoundaryPath(own), []byte("stale identity\n"), 0600); err != nil {
		t.Fatal(err)
	}
	login("incorrect-hosting-password", http.StatusUnauthorized)
	for attempt := 0; attempt < 6; attempt++ {
		body, _ := json.Marshal(map[string]string{"username": "site-customer", "password": "first-hosting-password"})
		response := makeRequest("POST", "/api/login", string(body), nil)
		assertCode(response, http.StatusConflict)
		if len(response.Result().Cookies()) != 0 || !strings.Contains(response.Body.String(), "administrator to recheck") {
			t.Fatalf("runtime failure should explain the block without issuing a session: %s", response.Body)
		}
	}
	recheck, _ := json.Marshal(map[string]any{"action": "set-enabled", "id": accounts.Items[0].ID, "enabled": true})
	assertCode(makeRequest("POST", "/api/hosting-accounts", string(recheck), admin), http.StatusOK)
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
	for _, blocked := range []string{other.Domain, "foreign_database", "standalone_database", own.Root, "backupDestinations", "\"7.3\"", "\"7.4\""} {
		if strings.Contains(state.Body.String(), blocked) {
			t.Fatalf("hosting state exposed %q", blocked)
		}
	}
	for _, allowed := range []string{`"accessRole":"hosting"`, own.Domain, "own_database", `"phpVersions"`} {
		if !strings.Contains(state.Body.String(), allowed) {
			t.Fatalf("hosting state is missing %q: %s", allowed, state.Body)
		}
	}
	stats := makeRequest("GET", "/api/sites/traffic?view=bandwidth", "", customer)
	assertCode(stats, http.StatusOK)
	if strings.Contains(stats.Body.String(), other.ID) || !strings.Contains(stats.Body.String(), own.ID) {
		t.Fatalf("bandwidth escaped site scope: %s", stats.Body)
	}
	for _, route := range []string{"/api/hosting-accounts", "/api/overview/metrics", "/api/operators", "/api/system-snapshots", "/api/terminal/session", "/api/shell-capabilities"} {
		assertCode(makeRequest("GET", route, "", customer), http.StatusForbidden)
	}
	const hostingCapabilities = "/api/hosting-terminal/capabilities"
	assertCode(makeRequest("GET", hostingCapabilities, "", admin), http.StatusForbidden)
	assertCode(makeRequest("GET", hostingCapabilities, "", customer), http.StatusOK)
	assertCode(makeRequest("POST", hostingTerminalPath, `{"siteId":"foreign"}`, customer), http.StatusBadRequest)
	assertCode(makeRequest("POST", hostingTerminalPath, `{}`, customer), http.StatusServiceUnavailable)
	assertCode(makeRequest("POST", "/api/terminal/session", `{}`, customer), http.StatusForbidden)
	const terminalID = "hosting-terminal-fixture"
	terminalPath := hostingTerminalPath + "?id=" + terminalID
	customerRequest := httptest.NewRequest(http.MethodGet, "https://panel.example"+terminalPath, nil)
	customerRequest.AddCookie(customer)
	terminal := &hostingTerminal{owner: terminalOwner(customerRequest), accountID: accounts.Items[0].ID, identity: hostingBoundaryIdentity(own)}
	if !reserveHostingTerminal(terminalID, terminal) {
		t.Fatal("could not reserve hosting terminal fixture")
	}
	defer closeHostingTerminals(func(id string, _ *hostingTerminal) bool { return id == terminalID })
	assertCode(makeRequest("GET", terminalPath, "", customer), http.StatusOK)
	secondBrowser := login("first-hosting-password", http.StatusOK)
	assertCode(makeRequest("GET", terminalPath, "", secondBrowser), http.StatusNotFound)
	assertCode(makeRequest("GET", terminalPath, "", admin), http.StatusForbidden)
	insecure := httptest.NewRequest(http.MethodGet, "http://panel.example"+terminalPath, nil)
	insecure.AddCookie(customer)
	out = httptest.NewRecorder()
	handler.ServeHTTP(out, insecure)
	assertCode(out, http.StatusForbidden)
	for _, route := range []string{"/api/files?siteId=foreign", "/api/files?siteId=server-explorer", "/api/files/trash?siteId=foreign", "/api/sites/traffic?siteId=foreign"} {
		assertCode(makeRequest("GET", route, "", customer), http.StatusNotFound)
	}
	assertCode(makeRequest("PUT", "/api/files/content", `{"siteId":"foreign","path":"index.php","content":"test"}`, customer), http.StatusNotFound)
	assertCode(makeRequest("POST", "/api/files/upload-url", `{"siteId":"own"}`, customer), http.StatusForbidden)
	assertCode(makeRequest("DELETE", "/api/databases/foreign-db", "", customer), http.StatusNotFound)

	for _, request := range []struct{ method, path, body string }{
		{"GET", "/api/sites/dns?site=foreign", ""},
		{"PUT", "/api/sites/dns?site=foreign", "{}"},
		{"GET", "/api/sites/redis?site=foreign", ""},
		{"POST", "/api/sites/redis?site=foreign", "{}"},
		{"GET", "/api/sites/php-settings?siteId=foreign", ""},
		{"PUT", "/api/sites/php-settings?siteId=foreign", "{}"},
		{"POST", "/api/sites/php", `{"id":"foreign","version":"8.4"}`},
		{"GET", "/api/website-ftp?siteId=foreign", ""},
		{"GET", "/api/files/home?siteId=foreign", ""},
		{"POST", "/api/website-ftp?siteId=foreign", "{}"},
		{"POST", "/api/sites/ssl", `{"id":"foreign","email":"owner@example.net"}`},
	} {
		assertCode(makeRequest(request.method, request.path, request.body, customer), http.StatusNotFound)
	}
	assertCode(makeRequest("GET", "/api/sites/dns?site=own", "", customer), http.StatusOK)
	assertCode(makeRequest("GET", "/api/sites/dns?site=own&export=1", "", customer), http.StatusOK)
	assertCode(makeRequest("GET", "/api/sites/php-settings?siteId=own", "", customer), http.StatusOK)
	assertCode(makeRequest("PUT", "/api/sites/php-settings?siteId=own", `{"settings":{"memory_limit":"160M"}}`, customer), http.StatusOK)
	const phpSettingsPath = "/api/sites/php-settings?siteId=own"
	const tenantWorkers = `{"worker":{"environment":{"PATH":"/usr/local/bin:/usr/bin"},"disabledFunctions":["popen"]}}`
	const ownerWorkers = `{"worker":{"environment":{"APP_ENV":"owner-production"},"disabledFunctions":["proc_open"]}}`
	assertCode(makeRequest("PUT", phpSettingsPath, ownerWorkers, admin), http.StatusOK)
	assertCode(makeRequest("PUT", phpSettingsPath, tenantWorkers, customer), http.StatusOK)
	assertCode(makeRequest("PUT", "/api/sites/php-settings?siteId=foreign", tenantWorkers, customer), http.StatusNotFound)
	assertCode(makeRequest("PUT", phpSettingsPath, `{"worker":{"environment":{"PATH":"/home/litecp/foreign.example/bin"}}}`, customer), http.StatusBadRequest)
	assertCode(makeRequest("PUT", phpSettingsPath, `{"worker":{"environment":{"APP_ENV":"tenant-override"}}}`, customer), http.StatusBadRequest)
	hostingPHP := makeRequest("GET", phpSettingsPath, "", customer)
	assertCode(hostingPHP, http.StatusOK)
	for _, value := range []string{`"workerAccess":"hosting"`, `"PATH":"/usr/local/bin:/usr/bin"`, `"ownerEnvironment":{"APP_ENV":"owner-production"}`, `"ownerDisabledFunctions":["proc_open"]`} {
		if !strings.Contains(hostingPHP.Body.String(), value) {
			t.Fatalf("missing hosting worker setting %s: %s", value, hostingPHP.Body)
		}
	}
	config := phpPoolSettings(app.store.SiteByID("own").PHPSettings)
	if !strings.Contains(config, "php_admin_value[disable_functions] = popen,proc_open") ||
		!strings.Contains(config, "env[APP_ENV] = \"owner-production\"") || strings.Contains(config, "hosting.") {
		t.Fatalf("unexpected combined hosting worker config: %s", config)
	}
	assertCode(makeRequest("PUT", phpSettingsPath, `{"worker":{}}`, customer), http.StatusOK)
	config = phpPoolSettings(app.store.SiteByID("own").PHPSettings)
	if strings.Contains(config, "popen") || strings.Contains(config, "env[PATH]") || !strings.Contains(config, "disable_functions] = proc_open") {
		t.Fatalf("resetting hosting settings changed owner policy: %s", config)
	}
	root := app.system.ftpRoot()
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	ftpEntries := `[{"id":"mine","siteId":"own","username":"document_login","documentRootOnly":true},
		{"id":"admin","siteId":"own","username":"home_login","passwordHash":"fixture-secret"},
		{"id":"another","siteId":"foreign","username":"foreign_login","documentRootOnly":true}]`
	if err := os.WriteFile(filepath.Join(root, "accounts.json"), []byte(ftpEntries), 0600); err != nil {
		t.Fatal(err)
	}
	ftp := makeRequest("GET", "/api/website-ftp?siteId=own", "", customer)
	assertCode(ftp, http.StatusOK)
	var ftpList struct{ Items []ftpAccountView }
	if err := json.Unmarshal(ftp.Body.Bytes(), &ftpList); err != nil || len(ftpList.Items) != 2 {
		t.Fatalf("unexpected delegated FTP account list: %s, %v", ftp.Body, err)
	}
	documentLogin, homeLogin := ftpList.Items[0], ftpList.Items[1]
	if documentLogin.Username != "document_login" || documentLogin.ReadOnly || documentLogin.Directory != own.Root ||
		homeLogin.Username != "home_login" || !homeLogin.ReadOnly || homeLogin.Directory != siteHome(own) {
		t.Fatalf("wrong directory or permissions in FTP account list: %s", ftp.Body)
	}
	if strings.Contains(ftp.Body.String(), "fixture-secret") || strings.Contains(ftp.Body.String(), "passwordHash") {
		t.Fatal("FTP credentials present in account list")
	}
	assertCode(makeRequest("POST", "/api/sites/php", `{"id":"own","version":"7.3"}`, customer), http.StatusBadRequest)
	assertCode(makeRequest("POST", "/api/sites/php", `{"id":"own","version":"8.4"}`, customer), http.StatusOK)
	if err := app.store.UpdateSite(own.ID, func(site *Site) {
		site.Application = &ApplicationHosting{Language: "node", Version: "22", Command: "node index.js", Enabled: true}
	}); err != nil {
		t.Fatal(err)
	}
	assertCode(makeRequest("POST", "/api/sites/ssl", `{"id":"own","email":"owner@example.net"}`, customer), http.StatusOK)
	cert, key := websiteCertificatePaths(own.Domain)
	if application := app.store.SiteByID(own.ID).Application; application.Certificate != cert || application.CertificateKey != key {
		t.Fatal("SSL did not save the running application's certificate paths")
	}
	state = makeRequest("GET", "/api/state", "", customer)
	assertCode(state, http.StatusOK)
	if !strings.Contains(state.Body.String(), `"phpVersion":"8.4"`) || !strings.Contains(state.Body.String(), `"ssl":true`) {
		t.Fatalf("session lost its updated runtime or SSL state: %s", state.Body)
	}

	resetBody, _ := json.Marshal(map[string]string{"action": "reset-password", "id": accounts.Items[0].ID, "password": "second-hosting-password"})
	assertCode(makeRequest("POST", "/api/hosting-accounts", string(resetBody), admin), http.StatusOK)
	hostingTerminals.Lock()
	remainingTerminal := hostingTerminals.items[terminalID]
	hostingTerminals.Unlock()
	if remainingTerminal != nil {
		t.Fatal("password reset left the hosting terminal open")
	}
	assertCode(makeRequest("GET", terminalPath, "", customer), http.StatusUnauthorized)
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
