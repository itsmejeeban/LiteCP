package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func whmcsConversionFixture(t *testing.T) (*App, Site) {
	t.Helper()
	app, _, site := cronFixture(t)
	site.PHPVersion, site.Database, site.DBUser, site.SSL = "7.4", "billing", "billing_user", true
	if err := app.store.UpdateSite(site.ID, func(value *Site) { *value = site }); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(site.Root, "crons"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"configuration.php", "crons/cron.php"} {
		if err := os.WriteFile(filepath.Join(site.Root, name), []byte("<?php\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return app, site
}

func requestWHMCSConversion(app *App, site Site) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	app.convertWebsiteWHMCS(response, httptest.NewRequest("POST", "/api/sites/convert-whmcs",
		strings.NewReader(`{"id":"`+site.ID+`","enableCron":true}`)))
	return response
}

func TestWHMCSConversionPreservesPHPAndAdoptsTheExistingSchedule(t *testing.T) {
	app, site := whmcsConversionFixture(t)
	defaultJob := cronJob(site, "whmcs-cron", true)
	defaultJob.Command = app.system.phpBinary("8.3") + " -q " + cronShellQuote(filepath.Join(site.Root, "crons", "cron.php"))
	other := cronJob(site, "whmcs-other", true)
	other.Command = "php -q crons/cron.php all"
	if err := app.system.saveWebsiteCron(site, []WebsiteCronJob{defaultJob, other}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if response := requestWHMCSConversion(app, site); response.Code != 200 {
			t.Fatal(response.Body.String())
		}
	}
	store, err := OpenStore(app.system.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	converted := store.SiteByID(site.ID)
	if converted.AppType != "whmcs" || !converted.AdoptedWHMCS || converted.AppVersion != "" || !converted.Cron ||
		converted.PHPVersion != "7.4" || converted.Root != site.Root || converted.RuntimeUID != site.RuntimeUID ||
		converted.Database != site.Database || converted.DBUser != site.DBUser || !converted.SSL {
		t.Fatalf("unexpected converted website: %+v", converted)
	}
	jobs, err := app.system.websiteCronJobs(site.ID)
	if err != nil || len(jobs) != 2 || jobs[0].Enabled || jobs[0].Command != defaultJob.Command || !jobs[1].Enabled {
		t.Fatalf("unexpected converted jobs: %+v, %v", jobs, err)
	}
	response := cronRequest(t, app, "GET", site.ID, nil)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"available":true`) ||
		!strings.Contains(response.Body.String(), `"enabled":true,"name":"WHMCS"`) {
		t.Fatal(response.Body.String())
	}
}

func TestWHMCSConversionRequiresCronAndRollsBackOnStoreFailure(t *testing.T) {
	app, site := whmcsConversionFixture(t)
	cron := filepath.Join(site.Root, "crons", "cron.php")
	if err := os.Remove(cron); err != nil {
		t.Fatal(err)
	}
	if response := requestWHMCSConversion(app, site); response.Code != 400 {
		t.Fatal(response.Body.String())
	}
	if err := os.WriteFile(cron, nil, 0600); err != nil {
		t.Fatal(err)
	}
	job := cronJob(site, "whmcs-cron", true)
	job.Command = "php -q 'crons/cron.php'"
	if err := app.system.saveWebsiteCron(site, []WebsiteCronJob{job}); err != nil {
		t.Fatal(err)
	}
	app.store.path = filepath.Join(t.TempDir(), "missing", "config.json")
	if response := requestWHMCSConversion(app, site); response.Code != 502 {
		t.Fatal(response.Body.String())
	}
	saved := app.store.SiteByID(site.ID)
	jobs, err := app.system.websiteCronJobs(site.ID)
	if saved.AppType != "regular" || saved.Cron || err != nil || len(jobs) != 1 || !jobs[0].Enabled {
		t.Fatalf("conversion rollback lost website or job state: %+v, %+v, %v", saved, jobs, err)
	}
}

func TestAdoptedWHMCSProtectsLiveRoutingWithoutReplacingIt(t *testing.T) {
	site := Site{Domain: "billing.example.test"}
	const fixture = `server {
    listen 80;
    server_name billing.example.test;
    return 301 https://$host$request_uri;
}
server {
    listen 443 ssl;
    server_name billing.example.test;
    ssl_certificate /example/fullchain.pem;
    location ^~ /apiglobal/ { alias /migration/api/; }
    location ~ \.php$ { fastcgi_pass unix:/php74.sock; }
}
server { server_name unrelated.example.test; return 404; }
`
	protected, err := protectAdoptedWHMCSNginx(fixture, site)
	if err != nil || strings.Count(protected, adoptedWHMCSGuard) != 2 || strings.ReplaceAll(protected, adoptedWHMCSGuard, "") != fixture {
		t.Fatalf("conversion changed existing routing: %s, %v", protected, err)
	}
	if retried, err := protectAdoptedWHMCSNginx(protected, site); err != nil || retried != protected {
		t.Fatalf("conversion is not idempotent: %v", err)
	}
	if _, err := protectAdoptedWHMCSNginx(fixture, Site{Domain: "other.example.test"}); err == nil {
		t.Fatal("unmatched hostname was not rejected")
	}
}
