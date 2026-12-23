package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func newPHPHealthTemplateTestApp(t *testing.T, sites ...Site) *App {
	t.Helper()
	app := apiTestApp(t)
	app.system.demo = false
	app.system.dataDir = t.TempDir()
	app.store.cfg.Sites = sites
	return app
}

func phpHealthTemplateTestSite(id, domain string, uid int) Site {
	return Site{ID: id, Domain: domain, Root: defaultSiteRoot(domain), PHPVersion: "8.3", RuntimeUID: uid, RuntimeGID: uid}
}

func phpHealthTemplateRequest(t *testing.T, handler http.Handler, method, path, identity, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, "https://panel.example"+path, strings.NewReader(body))
	request.Header.Set("Origin", "https://panel.example")
	switch identity {
	case "":
	case "owner":
		request.AddCookie(&http.Cookie{Name: "litecp_session", Value: "test-session"})
	default:
		request = request.WithContext(context.WithValue(request.Context(), hostingAccountContextKey{}, &HostingAccount{SiteID: identity}))
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != status {
		t.Fatalf("%s %s as %q returned %d, want %d: %s", method, path, identity, response.Code, status, response.Body)
	}
	return response
}

func TestPHPHealthTemplateRouteAuthorization(t *testing.T) {
	first := phpHealthTemplateTestSite("health-template-a", "php-health-template-a.test", 100061)
	second := phpHealthTemplateTestSite("health-template-b", "php-health-template-b.test", 100062)
	app := newPHPHealthTemplateTestApp(t, first, second)
	catalog := http.HandlerFunc(app.phpHealthTemplates)
	registration := http.HandlerFunc(app.phpHealthTemplateRegistration)
	ownCatalog := phpHealthTemplatesRoute + "?siteId=" + first.ID
	ownRegistration := phpHealthRegisterRoute + "?siteId=" + first.ID
	otherRegistration := phpHealthRegisterRoute + "?siteId=" + second.ID

	phpHealthTemplateRequest(t, app.routes(), http.MethodGet, ownCatalog, "", "", http.StatusUnauthorized)
	phpHealthTemplateRequest(t, app.routes(), http.MethodPost, ownRegistration, "", `{"id":"template-id"}`, http.StatusUnauthorized)
	for _, route := range []struct {
		method, path string
		allowed      bool
	}{
		{http.MethodGet, phpHealthTemplatesRoute, true},
		{http.MethodPut, phpHealthTemplatesRoute, false},
		{http.MethodDelete, phpHealthTemplatesRoute, false},
		{http.MethodPost, phpHealthRegisterRoute, true},
		{http.MethodDelete, phpHealthRegisterRoute, true},
	} {
		if hostingRouteAllowed(route.method, route.path) != route.allowed {
			t.Errorf("unexpected hosting authorization for %s %s", route.method, route.path)
		}
	}
	phpHealthTemplateRequest(t, catalog, http.MethodGet, phpHealthTemplatesRoute+"?siteId="+second.ID, first.ID, "", http.StatusNotFound)
	phpHealthTemplateRequest(t, registration, http.MethodPost, otherRegistration, first.ID, `{"id":"template-id"}`, http.StatusNotFound)
	phpHealthTemplateRequest(t, registration, http.MethodDelete, otherRegistration+"&id=local-id", first.ID, "", http.StatusNotFound)
	phpHealthTemplateRequest(t, catalog, http.MethodPut, ownCatalog, first.ID, `{"id":"source-id","name":"Health check"}`, http.StatusForbidden)
	phpHealthTemplateRequest(t, catalog, http.MethodDelete, ownCatalog+"&id=template-id", first.ID, "", http.StatusForbidden)

	for _, value := range []string{
		`{}`,
		`{"id":"template-id","executable":"different"}`,
		`{"id":"template-id","arguments":["different"]}`,
		`{"id":"template-id","input":"different"}`,
		`{"id":"template-id","siteId":"health-template-b"}`,
	} {
		phpHealthTemplateRequest(t, registration, http.MethodPost, ownRegistration, first.ID, value, http.StatusBadRequest)
	}
	phpHealthTemplateRequest(t, registration, http.MethodPost, ownRegistration, first.ID, `{"id":"unknown-id"}`, http.StatusNotFound)
}

func TestPHPHealthTemplateListAndRevocation(t *testing.T) {
	site := phpHealthTemplateTestSite("health-template", "php-health-template.test", 100063)
	app := newPHPHealthTemplateTestApp(t, site)
	_, storage, err := app.system.loadPHPHealthTemplates()
	if err != nil {
		t.Fatal(err)
	}
	catalog := http.HandlerFunc(app.phpHealthTemplates)
	registration := http.HandlerFunc(app.phpHealthTemplateRegistration)
	run := http.HandlerFunc(app.runPHPHealthCheck)
	ownCatalog := phpHealthTemplatesRoute + "?siteId=" + site.ID
	ownRegistration := phpHealthRegisterRoute + "?siteId=" + site.ID
	template := phpHealthRecord{ID: "template-id", Name: "Approved check", Sealed: "test-ciphertext-hidden-from-hosting"}
	if err := savePHPHealthRecords(storage, []phpHealthRecord{template}); err != nil {
		t.Fatal(err)
	}
	_, siteStorage, err := app.system.loadPHPHealth(site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := savePHPHealthRecords(siteStorage, []phpHealthRecord{
		{ID: "registered-id", Name: template.Name, TemplateID: template.ID},
		{ID: "direct-id", Name: "Panel owner check"},
	}); err != nil {
		t.Fatal(err)
	}
	response := phpHealthTemplateRequest(t, catalog, http.MethodGet, ownCatalog, site.ID, "", http.StatusOK)
	var views []map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &views); err != nil || !reflect.DeepEqual(views, []map[string]string{
		{"id": template.ID, "name": template.Name},
	}) {
		t.Fatalf("catalog did not return safe approved check metadata: %s", response.Body)
	}
	phpHealthTemplateRequest(t, registration, http.MethodPost, ownRegistration, site.ID, `{"id":"template-id"}`, http.StatusConflict)
	phpHealthTemplateRequest(t, registration, http.MethodDelete, ownRegistration+"&id=direct-id", site.ID, "", http.StatusNotFound)
	phpHealthTemplateRequest(t, catalog, http.MethodDelete, phpHealthTemplatesRoute+"?id=template-id", "owner", "", http.StatusOK)
	phpHealthTemplateRequest(t, run, http.MethodPost, phpHealthRunRoute+"?siteId="+site.ID, site.ID, `{"id":"registered-id"}`, http.StatusConflict)
	phpHealthTemplateRequest(t, registration, http.MethodPost, ownRegistration, site.ID, `{"id":"template-id"}`, http.StatusNotFound)
	phpHealthTemplateRequest(t, registration, http.MethodDelete, ownRegistration+"&id=registered-id", site.ID, "", http.StatusOK)
	remaining, _, err := app.system.loadPHPHealth(site.ID)
	if err != nil || len(remaining) != 1 || remaining[0].ID != "direct-id" {
		t.Fatalf("removing a registration changed the owner check: %v, %v", remaining, err)
	}
}
