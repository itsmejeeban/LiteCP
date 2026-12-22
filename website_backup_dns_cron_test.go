package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func backupDefinitionFixture(t *testing.T) (*App, Site) {
	t.Helper()
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	app := &App{store: store, system: &System{dataDir: dir, demo: true}}
	site := Site{
		ID: "destination-site", Domain: "example.test", Root: filepath.Join(dir, "public_html"),
		AppType: "wordpress", RuntimeUID: 1001, RuntimeGID: 1001,
	}
	if err := store.AddSite(site); err != nil {
		t.Fatal(err)
	}
	return app, site
}

func TestWebsiteBackupServiceDefinitionsExport(t *testing.T) {
	app, site := backupDefinitionFixture(t)
	site.DNSZone = new(WebsiteDNSZone)
	*site.DNSZone = defaultWebsiteDNS(site.Domain, "192.0.2.15")
	site.Cron = true
	job := WebsiteCronJob{ID: "site-task", SiteID: site.ID, Name: "daily", Schedule: "0 3 * * *", Command: "php task.php", Enabled: true}
	if err := app.system.saveWebsiteCron(site, []WebsiteCronJob{job}); err != nil {
		t.Fatal(err)
	}
	other := site
	other.ID, other.Domain = "another-site", "another.test"
	otherJob := job
	otherJob.ID, otherJob.SiteID, otherJob.Command = "unrelated", other.ID, "printf unrelated"
	if err := app.system.saveWebsiteCron(other, []WebsiteCronJob{otherJob}); err != nil {
		t.Fatal(err)
	}

	parts, err := app.system.exportWebsiteBackupServiceDefinitions(context.Background(), site, true)
	if err != nil {
		t.Fatal(err)
	}
	dns, err := decodeWebsiteBackupDNS(parts[websiteBackupDNSPart])
	if err != nil || dns.SiteID != site.ID || dns.Zone.Domain != site.Domain || len(dns.Zone.Records) == 0 {
		t.Fatalf("DNS export = %+v, %v", dns, err)
	}
	cron, err := decodeWebsiteBackupCron(parts[websiteBackupCronPart])
	if err != nil || len(cron.Jobs) != 1 || cron.Jobs[0] != job || cron.BuiltIn == nil ||
		cron.BuiltIn.AppType != site.AppType || !cron.BuiltIn.Enabled {
		t.Fatalf("cron export = %+v, %v", cron, err)
	}
	hosting, err := app.system.exportWebsiteBackupServiceDefinitions(context.Background(), site, false)
	if err != nil || len(hosting) != 1 || len(hosting[websiteBackupDNSPart]) > 0 {
		t.Fatalf("hosting export included a protected zone: %v, %v", hosting, err)
	}
	empty := Site{ID: "empty-site", Domain: "empty.test", AppType: "regular"}
	emptyParts, err := app.system.exportWebsiteBackupServiceDefinitions(context.Background(), empty, true)
	if err != nil || len(emptyParts) != 0 {
		t.Fatalf("no services should produce no components: %v, %v", emptyParts, err)
	}
}

func TestWebsiteBackupDNSRestoreRequiresExactWebsite(t *testing.T) {
	app, target := backupDefinitionFixture(t)
	ctx := context.Background()
	definition := websiteBackupDNSDefinition{SiteID: "source-site", Domain: target.Domain, Zone: defaultWebsiteDNS(target.Domain, "192.0.2.20")}
	data, err := marshalWebsiteBackupDefinition(definition)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.restoreWebsiteBackupDNS(ctx, target, "unrelated-site", data); err == nil {
		t.Fatal("DNS data from another manifest was accepted")
	}
	different := target
	different.Domain = "parent.example.test"
	if err := app.restoreWebsiteBackupDNS(ctx, different, definition.SiteID, data); err == nil {
		t.Fatal("DNS data was accepted for a different domain")
	}
	if app.store.SiteByID(target.ID).DNSZone != nil {
		t.Fatal("rejected restore altered saved DNS")
	}
	if err := app.restoreWebsiteBackupDNS(ctx, target, definition.SiteID, data); err != nil {
		t.Fatal(err)
	}
	saved := app.store.SiteByID(target.ID).DNSZone
	if saved == nil || saved.Domain != definition.Domain || saved.Serial <= definition.Zone.Serial ||
		!strings.Contains(renderWebsiteDNS(*saved), "192.0.2.20") {
		t.Fatalf("restored DNS = %+v", saved)
	}
}

func TestWebsiteBackupCronRestorePreservesExistingAndDisablesImports(t *testing.T) {
	app, target := backupDefinitionFixture(t)
	ctx := context.Background()
	existing := WebsiteCronJob{ID: "existing", SiteID: target.ID, Name: "local", Schedule: "*/5 * * * *", Command: "php local.php", Enabled: true}
	if err := app.system.saveWebsiteCron(target, []WebsiteCronJob{existing}); err != nil {
		t.Fatal(err)
	}
	definition := websiteBackupCronDefinition{SiteID: "source-site", Domain: target.Domain,
		BuiltIn: &websiteBackupApplicationCron{AppType: target.AppType, Enabled: true},
		Jobs: []WebsiteCronJob{
			{ID: existing.ID, SiteID: "source-site", Name: "source conflict", Schedule: "0 0 * * *", Command: "php conflict.php", Enabled: true},
			{ID: "duplicate", SiteID: "source-site", Schedule: existing.Schedule, Command: existing.Command, Enabled: true},
			{ID: "from-backup", SiteID: "source-site", Name: "source", Schedule: "0 2 * * *", Command: "php backup.php", Enabled: true},
		},
	}
	data, err := marshalWebsiteBackupDefinition(definition)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := app.restoreWebsiteBackupCron(ctx, target, "unrelated-site", data); err == nil {
		t.Fatal("cron data from another manifest was accepted")
	}
	added, kept, err := app.restoreWebsiteBackupCron(ctx, target, definition.SiteID, data)
	if err != nil || added != 1 || kept != 2 {
		t.Fatalf("restore = %d added, %d kept, %v", added, kept, err)
	}
	jobs, err := app.system.websiteCronJobs(target.ID)
	if err != nil || len(jobs) != 2 || jobs[0] != existing || jobs[1].ID != "from-backup" ||
		jobs[1].SiteID != target.ID || jobs[1].Enabled {
		t.Fatalf("restored jobs = %+v, %v", jobs, err)
	}
	cronFile, err := os.ReadFile(app.system.websiteCronPath(target.ID))
	if err != nil || strings.Contains(string(cronFile), "from-backup") || !strings.Contains(string(cronFile), existing.ID) {
		t.Fatalf("active schedule = %q, %v", cronFile, err)
	}
	if !app.store.SiteByID(target.ID).Cron {
		t.Fatal("built-in cron state was not restored")
	}
	if added, kept, err := app.restoreWebsiteBackupCron(ctx, target, definition.SiteID, data); err != nil || added != 0 || kept != 3 {
		t.Fatalf("repeat restore = %d added, %d kept, %v", added, kept, err)
	}
}

func TestWebsiteBackupCronRejectsInvalidDefinitions(t *testing.T) {
	data := []byte(`{"siteId":"source-site","domain":"example.test","jobs":[{"id":"invalid","siteId":"foreign-site","name":"daily","schedule":"0 2 * * *","command":"php task.php","enabled":true}]}`)
	if _, err := decodeWebsiteBackupCron(data); err == nil {
		t.Fatal("accepted cron job owned by another website")
	}
	if _, err := decodeWebsiteBackupCron(append(data, []byte(" {}")...)); err == nil {
		t.Fatal("accepted a second JSON value")
	}
}
