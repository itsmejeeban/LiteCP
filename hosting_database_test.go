package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHostingDatabaseScopesMutationsToAssignedSite(t *testing.T) {
	dataDir := t.TempDir()
	store, err := OpenStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	store.cfg.Sites = []Site{{ID: "owned", Domain: "owned.example"}, {ID: "other", Domain: "other.example"}}
	store.cfg.Databases = []ManagedDatabase{
		{ID: "foreign", Name: "foreign_db", Username: "foreign_user", SiteID: "other"},
		{ID: "standalone", Name: "standalone_db", Username: "standalone_user"},
	}
	system := NewSystem(dataDir)
	system.demo = true
	app := &App{store: store, system: system}
	account := &HostingAccount{SiteID: "owned"}
	request := func(method, route, body string, handler http.HandlerFunc, status int) {
		t.Helper()
		r := httptest.NewRequest(method, route, strings.NewReader(body))
		r = r.WithContext(context.WithValue(r.Context(), hostingAccountContextKey{}, account))
		response := httptest.NewRecorder()
		handler(response, r)
		if response.Code != status {
			t.Fatalf("%s %s = %d, want %d: %s", method, route, response.Code, status, response.Body.String())
		}
	}
	request(http.MethodPost, "/api/databases", `{"siteId":"other","name":"new_db","username":"owner_user"}`, app.createManagedDatabase, http.StatusNotFound)
	request(http.MethodPost, "/api/databases", `{"name":"new_db","username":"owner_user"}`, app.createManagedDatabase, http.StatusNotFound)
	request(http.MethodPost, "/api/databases", `{"siteId":"owned","name":"mysql","username":"owner_user"}`, app.createManagedDatabase, http.StatusConflict)
	request(http.MethodPost, "/api/databases", `{"siteId":"owned","name":"new_db","username":"foreign_user"}`, app.createManagedDatabase, http.StatusConflict)
	request(http.MethodPut, "/api/databases/password", `{"id":"foreign"}`, app.resetManagedDatabasePassword, http.StatusNotFound)
	request(http.MethodDelete, "/api/databases/foreign", "", app.deleteManagedDatabase, http.StatusNotFound)
	request(http.MethodDelete, "/api/databases/standalone", "", app.deleteManagedDatabase, http.StatusNotFound)
	request(http.MethodPost, "/api/databases", `{"siteId":"owned","name":"owned_db","username":"owner_user"}`, app.createManagedDatabase, http.StatusCreated)
	created := app.store.DatabaseBySiteID("owned")
	if created == nil || created.Domain != "owned.example" || created.Name != "owned_db" {
		t.Fatalf("database not linked to hosting site: %+v", created)
	}
	request(http.MethodPut, "/api/databases/password", `{"id":"`+created.ID+`"}`, app.resetManagedDatabasePassword, http.StatusOK)
	request(http.MethodDelete, "/api/databases/"+created.ID, "", app.deleteManagedDatabase, http.StatusOK)
	if app.store.DatabaseByID("foreign") == nil || app.store.DatabaseByID("standalone") == nil {
		t.Fatal("a database outside the website was modified")
	}
}

func TestHostingDatabaseGrantScope(t *testing.T) {
	const name = "site_schema"
	const username = "site_user"
	const account = " TO `site_user`@`localhost`"
	const usage = "GRANT USAGE ON *.*" + account + "\n"
	literal := "GRANT ALL PRIVILEGES ON `site\\_schema`.*" + account
	legacy := "GRANT ALL PRIVILEGES ON `site_schema`.*" + account
	pattern, err := databaseGrantPattern(name, "partial_revokes\tOFF")
	if err != nil || pattern != "site\\_schema" {
		t.Fatalf("unsafe GRANT wildcard pattern: %s %v", pattern, err)
	}
	enabled, err := databaseGrantPattern(name, "partial_revokes\tON")
	if err != nil || enabled != name {
		t.Fatalf("unexpected GRANT identifier with partial revokes: %s %v", enabled, err)
	}
	if wildcard, err := classifyHostingDatabaseGrants(usage+literal, name, enabled, username); err != nil || wildcard {
		t.Fatalf("escaped identifier should stay literal after enabling partial revokes: %v %v", wildcard, err)
	}
	for _, fixture := range []struct {
		name, grants string
		wildcard     bool
		wantErr      bool
	}{
		{"scoped", usage + literal, false, false},
		{"legacy", usage + legacy, true, false},
		{"repair interrupted", usage + legacy + "\n" + literal, true, false},
		{"foreign", usage + literal + "\nGRANT SELECT ON `outside`.*" + account, false, true},
		{"global", "GRANT SELECT ON *.*" + account + "\n" + literal, false, true},
		{"role", usage + literal + "\nGRANT `role`@`localhost`" + account, false, true},
		{"delegated", usage + literal + " WITH GRANT OPTION", false, true},
		{"missing schema", usage, false, true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			got, err := classifyHostingDatabaseGrants(fixture.grants, name, pattern, username)
			if (err != nil) != fixture.wantErr || err == nil && got != fixture.wildcard {
				t.Fatalf("classified grant as wildcard=%v, err=%v", got, err)
			}
		})
	}
}

func TestHostingDatabaseActivationChecksLegacyPrimary(t *testing.T) {
	dataDir := t.TempDir()
	store, err := OpenStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	site := Site{ID: "site", Database: "own_schema", DBUser: "own_user"}
	store.cfg.Sites = []Site{site}
	system := NewSystem(dataDir)
	system.demo = true
	app := &App{store: store, system: system}
	if err := app.validateHostingDatabaseIsolation(context.Background(), site); err != nil {
		t.Fatalf("exclusive legacy primary should be eligible: %v", err)
	}
	store.cfg.Databases = []ManagedDatabase{{ID: "shared", SiteID: "other", Name: "other_schema", Username: "own_user"}}
	if err := app.validateHostingDatabaseIsolation(context.Background(), site); err == nil {
		t.Fatal("legacy primary user shared by another website was allowed")
	}
}
