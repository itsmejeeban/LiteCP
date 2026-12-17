package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagedDatabaseWebsiteAssignment(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store.cfg.Sites = []Site{{ID: "a", Domain: "a.example.test"}, {
		ID: "b", Domain: "b.example.test", Database: "existing_db", DBUser: "existing_user",
	}}
	store.cfg.Databases = []ManagedDatabase{{ID: "db", Name: "moved_db", Username: "moved_user", LegacyAuth: true}, {
		ID: "existing", SiteID: "b", Domain: "b.example.test", Name: "existing_db", Username: "existing_user",
	}}
	app := &App{store: store, system: &System{demo: true}}
	assign := func(body string, status int) {
		t.Helper()
		response := httptest.NewRecorder()
		app.assignManagedDatabaseWebsite(response, httptest.NewRequest(http.MethodPut, "/api/databases/website", strings.NewReader(body)))
		if response.Code != status {
			t.Fatalf("response = %d, want %d: %s", response.Code, status, response.Body.String())
		}
	}

	assign(`{"id":"db"}`, http.StatusBadRequest)
	assign(`{"id":"unknown","siteId":"a"}`, http.StatusNotFound)
	assign(`{"id":"db","siteId":"unknown"}`, http.StatusNotFound)
	assign(`{"id":"db","siteId":"a"}`, http.StatusOK)
	if db := store.DatabaseByID("db"); db.SiteID != "a" || db.Domain != "a.example.test" || !db.LegacyAuth {
		t.Fatalf("standalone assignment changed the wrong fields: %+v", db)
	}
	if err := store.UpdateSite("a", func(site *Site) { site.Database, site.DBUser = "moved_db", "moved_user" }); err != nil {
		t.Fatal(err)
	}
	assign(`{"id":"db","siteId":"b"}`, http.StatusOK)
	if old := store.SiteByID("a"); old.Database != "" || old.DBUser != "" || len(store.websiteBackupDatabases("a")) != 0 {
		t.Fatalf("the previous site still references its moved primary database: %+v", old)
	}
	if target := store.SiteByID("b"); target.Database != "existing_db" || target.DBUser != "existing_user" || len(store.websiteBackupDatabases("b")) != 2 {
		t.Fatalf("reassignment changed the destination primary database or backup scope: %+v", target)
	}
	assign(`{"id":"db","siteId":""}`, http.StatusOK)
	if db := store.DatabaseByID("db"); db.SiteID != "" || db.Domain != "" || db.Name != "moved_db" || db.Username != "moved_user" || !db.LegacyAuth {
		t.Fatalf("standalone reassignment changed database credentials or authentication: %+v", db)
	}
	if len(store.websiteBackupDatabases("b")) != 1 {
		t.Fatal("the standalone database is still included in the previous website")
	}
}

func TestDatabaseWebsiteAssignmentPreservesStateOnConflictAndSaveFailure(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := Site{ID: "a", Domain: "a.example.test", Database: "moved_db", DBUser: "moved_user"}
	database := ManagedDatabase{ID: "db", SiteID: "a", Domain: old.Domain, Name: old.Database, Username: old.DBUser}
	store.cfg.Sites = []Site{old, {ID: "b", Domain: "b.example.test"}, {ID: "c", Domain: "c.example.test", DBUser: old.DBUser}}
	store.cfg.Databases = []ManagedDatabase{database}
	app := &App{store: store, system: &System{demo: true}}
	assign := func(want int) {
		t.Helper()
		response := httptest.NewRecorder()
		app.assignManagedDatabaseWebsite(response, httptest.NewRequest(http.MethodPut, "/api/databases/website", strings.NewReader(`{"id":"db","siteId":"b"}`)))
		if response.Code != want {
			t.Fatalf("response = %d, want %d: %s", response.Code, want, response.Body.String())
		}
		if db, site := store.DatabaseByID("db"), store.SiteByID("a"); *db != database || site.Database != old.Database || site.DBUser != old.DBUser {
			t.Fatalf("failed reassignment mutated the database or its primary website: %+v %+v", db, site)
		}
		if len(store.PublicState().Activities) != 0 {
			t.Fatal("failure recorded a successful assignment")
		}
	}
	assign(http.StatusConflict)
	store.cfg.Sites = store.cfg.Sites[:2]
	store.path = filepath.Join(t.TempDir(), "missing", "config.json")
	assign(http.StatusInternalServerError)

}

func TestDatabaseWebsiteAssignmentIsPanelOnly(t *testing.T) {
	const route = "/api/databases/website"
	if operation, _, err := brokerOperation((&App{}).routeMux(), route); err != nil || operation != route {
		t.Fatalf("the local panel broker must route this owner-only action: %q, %v", operation, err)
	}
	if hostingRouteAllowed(http.MethodPut, route) || operatorRouteAllowed("websites", http.MethodPut, route) {
		t.Fatal("delegated users must not be able to reassign website databases")
	}
	for _, action := range apiRouteActions {
		if action.Path == route {
			t.Fatal("the external API must not expose database reassignment")
		}
	}
	request := httptest.NewRequest(http.MethodPut, route, nil)
	request = request.WithContext(context.WithValue(request.Context(), externalAPIGrantKey{}, externalAPIGrant{Path: route, Method: http.MethodPut}))
	response := httptest.NewRecorder()
	(&App{}).assignManagedDatabaseWebsite(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("external API grant received %d, want 403", response.Code)
	}
}
