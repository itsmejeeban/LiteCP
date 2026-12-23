package main

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPHPMyAdminRequiresPanelAuthentication(t *testing.T) {
	app := &App{}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		response := httptest.NewRecorder()
		app.routes().ServeHTTP(response, httptest.NewRequest(method, "/api/phpmyadmin/index.php", nil))
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("%s phpMyAdmin returned %d", method, response.Code)
		}
	}
}

func TestPHPMyAdminTicketOneUseAndSessionBinding(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = store.AddDatabase(ManagedDatabase{ID: "db", Name: "example_db", Username: "example_user"}); err != nil {
		t.Fatal(err)
	}
	app := &App{store: store, sessions: map[string]session{"active": {Expires: time.Now().Add(time.Hour)}}}
	launch := pmaLaunch{DatabaseID: "db", Database: "example_db", Username: "lpma_test", Password: "private", Session: "active", Expires: time.Now().Add(time.Minute)}
	pmaTicketMu.Lock()
	pmaTickets["once"] = launch
	pmaTicketMu.Unlock()
	consume := func(forwarded bool) int {
		request := httptest.NewRequest("POST", "http://127.0.0.1:9090/internal/phpmyadmin-ticket", strings.NewReader(`{"ticket":"once"}`))
		request.RemoteAddr = "127.0.0.1:12345"
		if forwarded {
			request.Header.Set("X-Forwarded-For", "203.0.113.1")
		}
		response := httptest.NewRecorder()
		app.consumePMATicket(response, request)
		return response.Code
	}
	if consume(true) != 403 {
		t.Fatal("public proxy request reached ticket redemption")
	}
	if consume(false) != 200 {
		t.Fatal("valid local ticket rejected")
	}
	if consume(false) != 403 {
		t.Fatal("ticket could be replayed")
	}
	launch.Session = "expired"
	pmaTicketMu.Lock()
	pmaTickets["once"] = launch
	pmaTicketMu.Unlock()
	if consume(false) != 403 {
		t.Fatal("expired panel session accepted")
	}
	launch.Session = "active"
	launch.Expires = time.Now().Add(-time.Second)
	pmaTicketMu.Lock()
	pmaTickets["once"] = launch
	pmaTicketMu.Unlock()
	if consume(false) != 403 {
		t.Fatal("expired launch ticket accepted")
	}
}

func TestPHPMyAdminTrustedBrowserTicket(t *testing.T) {
	t.Setenv("LITECP_BIND", "[::1]:19091")
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = store.AddDatabase(ManagedDatabase{ID: "trusted-db", Name: "example_db", Username: "example_user"}); err != nil {
		t.Fatal(err)
	}
	app := &App{store: store, system: &System{dataDir: t.TempDir()}}
	state := developerSettings{Enabled: true, Browsers: map[string]trustedBrowser{trustHash("pma-trusted"): {Expires: time.Now().Add(time.Hour), Credential: app.credentialStamp()}}}
	if err = app.developerWrite(state); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "https://panel/api/databases/phpmyadmin", nil)
	request.AddCookie(&http.Cookie{Name: "litecp_session", Value: "stale"})
	request.AddCookie(&http.Cookie{Name: "litecp_trusted", Value: "pma-trusted"})
	token, err := app.webmailSession(httptest.NewRecorder(), request)
	if err != nil {
		t.Fatal(err)
	}
	pmaTicketMu.Lock()
	pmaTickets["trusted-launch"] = pmaLaunch{DatabaseID: "trusted-db", Session: token, Expires: time.Now().Add(time.Minute)}
	pmaTicketMu.Unlock()
	redeem := httptest.NewRequest("POST", "http://[::1]:19091/internal/phpmyadmin-ticket", strings.NewReader(`{"ticket":"trusted-launch"}`))
	redeem.RemoteAddr = "[::1]:12345"
	response := httptest.NewRecorder()
	app.consumePMATicket(response, redeem)
	if response.Code != 200 {
		t.Fatalf("renewed database session rejected: %d", response.Code)
	}
}

func TestHostingPHPMyAdminKeepsUpstreamCookiesInThePanelSession(t *testing.T) {
	newAccess := func() *hostingPMASession {
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		return &hostingPMASession{cookies: jar}
	}
	request := func(method, path string) *http.Request {
		r := httptest.NewRequest(method, "https://panel.test"+path, nil)
		r.AddCookie(&http.Cookie{Name: "LiteCPSignon", Value: "earlier-admin"})
		r.AddCookie(&http.Cookie{Name: "phpMyAdmin", Value: "foreign-php-session"})
		r.AddCookie(&http.Cookie{Name: "litecp_session", Value: "panel-secret"})
		r.Header.Set("Authorization", "Basic foreign-credentials")
		return r
	}
	access := newAccess()
	signOn := request(http.MethodPost, pmaSignonPath)
	established := false
	proxy := newPHPMyAdminProxy(signOn, access, func() { established = true })
	upstream := signOn.Clone(signOn.Context())
	proxy.Director(upstream)
	if upstream.URL.Path != "/sign-on.php" || upstream.Header.Get("Cookie") != "" || upstream.Header.Get("Authorization") != "" {
		t.Fatalf("unexpected sign-on proxy request: %s", upstream.URL.Path)
	}
	missingCookie := &http.Response{StatusCode: http.StatusSeeOther, Header: make(http.Header)}
	if err := proxy.ModifyResponse(missingCookie); err == nil || established {
		t.Fatal("a redirect without an upstream sign-on cookie established hosting access")
	}
	reply := &http.Response{StatusCode: http.StatusSeeOther, Header: make(http.Header)}
	reply.Header.Add("Set-Cookie", "LiteCPSignon=owned-php-sign-on; Path=/api/phpmyadmin/; Secure; HttpOnly")
	reply.Header.Add("Set-Cookie", "phpMyAdmin=owned-php-session; Path=/api/phpmyadmin/; Secure; HttpOnly")
	reply.Header.Add("Set-Cookie", "litecp_session=unrelated; Path=/")
	if err := proxy.ModifyResponse(reply); err != nil || !established || len(reply.Header.Values("Set-Cookie")) != 0 {
		t.Fatalf("hosting sign-on did not establish a private upstream session: %v", err)
	}

	page := request(http.MethodGet, pmaPath+"index.php")
	upstream = page.Clone(page.Context())
	newPHPMyAdminProxy(page, access, nil).Director(upstream)
	for name, value := range map[string]string{"LiteCPSignon": "owned-php-sign-on", "phpMyAdmin": "owned-php-session"} {
		cookie, err := upstream.Cookie(name)
		if err != nil || cookie.Value != value {
			t.Fatalf("%s did not come from the current hosting session", name)
		}
	}
	if len(upstream.Cookies()) != 2 {
		t.Fatal("a cookie outside the hosting phpMyAdmin session reached the upstream")
	}
	anotherHostingSession := page.Clone(page.Context())
	newPHPMyAdminProxy(page, newAccess(), nil).Director(anotherHostingSession)
	if len(anotherHostingSession.Cookies()) != 0 {
		t.Fatal("another hosting session inherited phpMyAdmin cookies")
	}
	admin := page.Clone(page.Context())
	newPHPMyAdminProxy(page, nil, nil).Director(admin)
	if cookie, err := admin.Cookie("LiteCPSignon"); err != nil || cookie.Value != "earlier-admin" || len(admin.Cookies()) != 2 {
		t.Fatal("existing admin proxy cookie rules changed")
	}
}

func TestHostingPHPMyAdminRejectsForeignDatabasesAndStaleSessions(t *testing.T) {
	app := apiTestApp(t)
	app.store.cfg.Sites = []Site{{ID: "owned"}, {ID: "foreign"}}
	app.store.cfg.Databases = []ManagedDatabase{
		{ID: "one", Name: "one_db", Username: "one_user", SiteID: "owned"},
		{ID: "two", Name: "two_db", Username: "two_user", SiteID: "foreign"},
		{ID: "standalone", Name: "standalone_db", Username: "standalone_user"},
	}
	account := &HostingAccount{ID: "account", SiteID: "owned"}
	request := func(method, path, form string, status int) {
		t.Helper()
		r := httptest.NewRequest(method, "https://panel.test"+path, strings.NewReader(form))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: "litecp_session", Value: "hosting-session"})
		r.AddCookie(&http.Cookie{Name: "LiteCPSignon", Value: "earlier-admin"})
		r = r.WithContext(context.WithValue(r.Context(), hostingAccountContextKey{}, account))
		response := httptest.NewRecorder()
		app.hostingPHPMyAdmin(response, r, account)
		if response.Code != status {
			t.Fatalf("%s %s returned %d instead of %d: %s", method, path, response.Code, status, response.Body.String())
		}
	}
	request(http.MethodGet, pmaPath+"index.php", "", http.StatusForbidden)
	request(http.MethodPost, pmaSignonPath, "id=two", http.StatusNotFound)
	request(http.MethodPost, pmaSignonPath, "id=standalone", http.StatusNotFound)
	request(http.MethodPost, pmaSignonPath, "ticket=earlier-admin", http.StatusNotFound)
	request(http.MethodPost, pmaSignonPath, "id="+strings.Repeat("x", 1024), http.StatusBadRequest)

	active := &hostingPMASession{siteID: "owned", databaseID: "one", databaseName: "one_db"}
	app.sessions["hosting-session"] = session{HostingPMA: active}
	if _, err := app.store.AssignDatabaseWebsite(active.databaseID, "foreign"); err != nil {
		t.Fatal(err)
	}
	request(http.MethodGet, pmaPath+"index.php", "", http.StatusForbidden)
	request(http.MethodPost, pmaPath+"index.php", "db=one_db", http.StatusForbidden)
	if hostingRouteAllowed(http.MethodPost, "/api/databases/phpmyadmin") ||
		hostingRouteAllowed(http.MethodPost, "/internal/phpmyadmin-ticket") ||
		hostingRouteAllowed(http.MethodPatch, pmaPath+"index.php") {
		t.Fatal("hosting phpMyAdmin unexpectedly broadened the authorization rules")
	}
}
