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
	"time"
)

func TestWebsiteBackupMailExportRequiresOwnerSession(t *testing.T) {
	app := apiTestApp(t)
	app.system.dataDir = t.TempDir()
	site := Site{
		ID: "backup-example", Domain: "example.test", Root: defaultSiteRoot("example.test"),
		RuntimeUID: siteRuntimeID("backup-example"), RuntimeGID: siteRuntimeID("backup-example"),
	}
	other := Site{
		ID: "backup-blog", Domain: "blog.example.test", Root: defaultSiteRoot("blog.example.test"),
		RuntimeUID: siteRuntimeID("backup-blog"), RuntimeGID: siteRuntimeID("backup-blog"),
	}
	app.store.cfg.Sites = []Site{site, other}
	app.store.cfg.Operators = []PanelOperator{{ID: "site-admin", Role: "websites", Enabled: true, Revision: "rev"}}
	app.sessions["operator-session"] = session{Expires: time.Now().Add(time.Hour), OperatorID: "site-admin", OperatorRevision: "rev"}
	account := HostingAccount{ID: "hosting-backup", SiteID: site.ID, Enabled: true, Revision: "rev"}
	app.store.cfg.HostingAccounts = []HostingAccount{account}
	siteBoundary := app.system.hostingBoundaryPath(site)
	if err := os.MkdirAll(filepath.Dir(siteBoundary), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(siteBoundary, []byte(hostingBoundaryIdentity(site)), 0600); err != nil {
		t.Fatal(err)
	}
	hostingSession := hostingSessionPrefix + "backup-grant"
	app.sessions[hostingSession] = session{Expires: time.Now().Add(time.Hour), HostingAccountID: account.ID, HostingRevision: account.Revision}
	handler := app.routes()
	checkPost := func(path, token, origin, body string, expected int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "https://panel.example"+path, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "litecp_session", Value: token})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != expected {
			t.Fatalf("%s returned %d with session %q, want %d: %s", path, w.Code, token, expected, w.Body.String())
		}
	}
	const path = "/api/website-backups/mail-export"
	const origin = "https://panel.example"
	const enable = `{"siteId":"backup-example","enabled":true}`
	const disable = `{"siteId":"backup-example","enabled":false}`
	checkPost(path, "", origin, enable, http.StatusUnauthorized)
	checkPost(path, "test-session", "https://other.example", enable, http.StatusForbidden)
	checkPost(path, "operator-session", origin, enable, http.StatusForbidden)
	checkPost(path, hostingSession, origin, enable, http.StatusForbidden)
	if app.store.SiteByID(site.ID).HostingBackupMailExport {
		t.Fatal("a rejected session enabled mailbox exports")
	}
	checkPost(path, "test-session", origin, enable, http.StatusOK)
	item := websiteZIPBackup{SiteID: site.ID, Hosting: true, MailDomain: site.Domain}
	if !app.hostingZIPBackupAvailable(site, item) || app.hostingMailBackupAllowed(site, other.Domain) ||
		app.hostingMailBackupAllowed(other, other.Domain) {
		t.Fatal("mail export does not match the exact granted website domain")
	}
	for _, service := range []string{"mail", "dns", "cron"} {
		checkPost("/api/website-backups/restore?siteId="+site.ID, hostingSession, origin,
			`{"action":"`+service+`","targetSiteId":"`+site.ID+`","confirm":true}`, http.StatusForbidden)
	}
	checkPost(path, "test-session", origin, disable, http.StatusOK)
	if app.hostingZIPBackupAvailable(site, item) {
		t.Fatal("revoked mail export still permitted access to an older hosting ZIP")
	}
	checkPost(path, "test-session", origin, enable, http.StatusOK)
	if err := app.store.UpdateSiteDomain(site.ID, "moved.example.test", defaultSiteRoot("moved.example.test")); err != nil {
		t.Fatal(err)
	}
	moved := app.store.SiteByID(site.ID)
	if moved.HostingBackupMailExport || app.hostingZIPBackupAvailable(*moved, item) {
		t.Fatal("domain rename carried forward export permission or exposed old-domain mail")
	}
}

func newExpandedWebsiteBackupFixture(t *testing.T, manifest *websiteBackupManifest, operations, services map[string]string) string {
	t.Helper()
	root := t.TempDir()
	parts := make(map[string]string)
	addZIP := func(name string, items map[string]string) {
		t.Helper()
		path := filepath.Join(root, name)
		manualZIPFixture(t, path, items)
		parts[name] = path
	}
	addZIP("public_html.zip", map[string]string{"public_html/index.php": "public"})
	addZIP("databases.zip", map[string]string{"site_db.sql": "CREATE TABLE post(id INT);"})
	addZIP("home_directories.zip", map[string]string{"home/.env": "APP_NAME=Example", "home/laravel/artisan": "fixture"})
	if operations != nil {
		addZIP(websiteBackupOperationsName, operations)
	}
	if services != nil {
		addZIP(websiteBackupServicesName, services)
	}
	if manifest != nil {
		if err := writeWebsiteBackupManifest(root, *manifest); err != nil {
			t.Fatal(err)
		}
		parts[websiteBackupManifestName] = filepath.Join(root, websiteBackupManifestName)
	}
	archive := filepath.Join(root, "website.zip")
	if err := zipBackupParts(archive, parts); err != nil {
		t.Fatal(err)
	}
	return archive
}

func TestWebsiteBackupInspectionLimitsAndFreeSpace(t *testing.T) {
	root := t.TempDir()
	public := filepath.Join(root, "public_html.zip")
	databases := filepath.Join(root, "databases.zip")
	archive := filepath.Join(root, "website.zip")
	manualZIPFixture(t, public, map[string]string{"public_html/index.php": strings.Repeat("example", 8192)})
	manualZIPFixture(t, databases, map[string]string{"README.txt": "no database"})
	if err := zipBackupParts(archive, map[string]string{"public_html.zip": public, "databases.zip": databases}); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if _, err := inspectManualBackup(ctx, archive, t.TempDir(), fixtureBackupFreeBytes, 16<<10); err == nil || !strings.Contains(err.Error(), "combined extraction limit") {
		t.Fatalf("expected bounded upload inspection, got %v", err)
	}
	preview, err := inspectManualBackup(ctx, archive, t.TempDir(), fixtureBackupFreeBytes, folderMigrationExtractLimit)
	if err != nil || preview.Files != 2 {
		t.Fatalf("expected successful server-saved backup inspection, got %d files and %v", preview.Files, err)
	}
	lowSpace := func(context.Context, string) (int64, error) { return 128 << 20, nil }
	if _, err := inspectManualBackup(ctx, archive, t.TempDir(), lowSpace, folderMigrationExtractLimit); err == nil || !strings.Contains(err.Error(), "insufficient free space") {
		t.Fatalf("expected a staging space check for server-saved backups, got %v", err)
	}
}

func TestWebsiteBackupV2StagesWebsiteOperationsAndServices(t *testing.T) {
	const siteID = "website-backup-fixture"
	const domain = "example.test"
	manifest := &websiteBackupManifest{Version: 2, SiteID: siteID, Domain: domain, Hosting: true, Operations: true, DNS: true, Cron: true}
	dns, err := json.Marshal(websiteBackupDNSDefinition{SiteID: siteID, Domain: domain, Zone: defaultWebsiteDNS(domain, "192.0.2.5")})
	if err != nil {
		t.Fatal(err)
	}
	cron, err := json.Marshal(websiteBackupCronDefinition{
		SiteID: siteID, Domain: domain,
		Jobs: []WebsiteCronJob{{ID: "site-job", SiteID: siteID, Schedule: "0 3 * * *", Command: "php task.php"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	operations := map[string]string{
		"operations/logs/access.log":                      "log content",
		"operations/tmp/cache.txt":                        "temporary content",
		"operations/.trash/hosting-files/fixture/payload": "deleted content",
	}
	services := map[string]string{"services/dns.json": string(dns), "services/cron.json": string(cron)}
	archive := newExpandedWebsiteBackupFixture(t, manifest, operations, services)
	stage := t.TempDir()
	preview, err := inspectManualBackup(context.Background(), archive, stage, fixtureBackupFreeBytes, migrationExtractLimit)
	if err != nil {
		t.Fatal(err)
	}
	if preview.WebsiteBackup == nil || preview.WebsiteBackup.Version != 2 || preview.WebsiteBackup.SiteID != siteID ||
		preview.WebsiteBackup.Domain != domain || !preview.WebsiteBackup.Operations || !preview.WebsiteBackup.DNS ||
		!preview.WebsiteBackup.Cron || !preview.WebsiteBackup.Hosting || !containsBackupRoot(preview.Roots, "home") ||
		len(preview.Databases) != 1 || preview.Databases[0] != "databases/site_db.sql" {
		t.Fatalf("unexpected v2 backup preview: %+v", preview)
	}
	files := map[string]string{"home/.env": "APP_NAME=Example", "public_html/index.php": "public"}
	for name, expected := range operations {
		files[name] = expected
	}
	for name, expected := range services {
		files[name] = expected
	}
	for name, expected := range files {
		data, err := os.ReadFile(filepath.Join(stage, "files", filepath.FromSlash(name)))
		if err != nil || string(data) != expected {
			t.Errorf("unexpected content for %s: %q, %v", name, data, err)
		}
	}
}

func TestWebsiteBackupV2RejectsUnlistedAndMissingComponents(t *testing.T) {
	base := websiteBackupManifest{Version: 2, SiteID: "backup-example", Domain: "example.test", Hosting: true}
	operational := base
	operational.Operations = true
	service := base
	service.DNS, service.Cron = true, true
	tests := []struct {
		name                 string
		manifest             *websiteBackupManifest
		operations, services map[string]string
	}{
		{name: "operations-without-manifest", operations: map[string]string{"operations/logs/access.log": "log"}},
		{name: "operations-not-listed", manifest: &base, operations: map[string]string{"operations/logs/access.log": "log"}},
		{name: "listed-operations-missing", manifest: &operational},
		{name: "unsupported-operations-member", manifest: &operational, operations: map[string]string{"operations/config.json": "unlisted"}},
		{name: "listed-services-missing", manifest: &service},
		{name: "listed-definition-missing", manifest: &service, services: map[string]string{"services/dns.json": "{}"}},
		{name: "unexpected-mailbox-content", manifest: &service, services: map[string]string{
			"services/dns.json": "{}", "services/cron.json": "{}", "services/mailboxes/fixture": "unexpected",
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			archive := newExpandedWebsiteBackupFixture(t, tc.manifest, tc.operations, tc.services)
			if _, err := inspectManualBackup(context.Background(), archive, t.TempDir(), fixtureBackupFreeBytes, migrationExtractLimit); err == nil {
				t.Fatal("inconsistent or unlisted v2 archive was accepted")
			}
		})
	}
}

func TestExpandedNativeWebsiteBackupRoundTrip(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	site := Site{ID: "native-v2-fixture", Domain: "native.example.test", Root: filepath.Join(home, "public_html")}
	for name, content := range map[string]string{"public_html/index.php": "public", ".env": "private", "logs/access.log": "site log", "tmp/cache.txt": "cache", ".trash/fixture/payload": "deleted", "backups/manual/older.zip": "repeat"} {
		target := filepath.Join(home, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	parts := t.TempDir()
	if _, _, _, err := createNativeBackupParts(ctx, site, nil, parts, home, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := zipWebsiteBackupOperations(ctx, home, filepath.Join(parts, websiteBackupOperationsName), 0, site.ID); err != nil {
		t.Fatal(err)
	}
	manifest := websiteBackupManifest{Version: 2, SiteID: site.ID, Domain: site.Domain, Operations: true, Cron: true}
	manualZIPFixture(t, filepath.Join(parts, websiteBackupServicesName), map[string]string{"services/cron.json": "archive definition"})
	if err := writeWebsiteBackupManifest(parts, manifest); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "backup.tar.gz")
	if _, err := writeNativeBackupTree(ctx, parts, archive, nil); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	stage := t.TempDir()
	view, err := stageNativeBackup(ctx, f, stage, 1<<20, fixtureBackupFreeBytes)
	if err != nil {
		t.Fatal(err)
	}
	if view.WebsiteBackup == nil || !view.WebsiteBackup.Operations || !view.WebsiteBackup.Cron || view.BackupComponentBytes == 0 {
		t.Fatalf("expanded native manifest was lost: %+v", view)
	}
	for name, expected := range map[string]string{"public_html/index.php": "public", "home/.env": "private", "operations/logs/access.log": "site log", "operations/tmp/cache.txt": "cache", "operations/.trash/fixture/payload": "deleted", "services/cron.json": "archive definition"} {
		data, e := os.ReadFile(filepath.Join(stage, "files", filepath.FromSlash(name)))
		if e != nil || string(data) != expected {
			t.Fatalf("%s: %q, %v", name, data, e)
		}
	}
	for _, name := range []string{"home/backups", "home/logs", "home/tmp", "home/.trash"} {
		if _, err := os.Stat(filepath.Join(stage, "files", filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Fatalf("%s should stay outside the live home restore, got %v", name, err)
		}
	}
	to := t.TempDir()
	if err := copyRestoreStage(ctx, stage, to); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"operations", "services"} {
		if _, err := os.Stat(filepath.Join(to, "files", name)); !os.IsNotExist(err) {
			t.Fatalf("routine restore copied %s: %v", name, err)
		}
	}
}
