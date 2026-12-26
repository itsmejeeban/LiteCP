package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sitePHPFixture(t *testing.T) (*App, Site) {
	t.Helper()
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	site := Site{ID: "managed", Domain: "before.example", Root: defaultSiteRoot("before.example"),
		RuntimeUID: 100001, RuntimeGID: 100001, PHPVersion: "8.4", AppType: "regular"}
	store.cfg.Sites = []Site{site}
	return &App{store: store, system: &System{dataDir: dir, demo: true}}, site
}

func TestChangeSiteDomainKeepsHostingIdentityConsistent(t *testing.T) {
	for _, mode := range []string{"rename", "save failure", "invalid identity"} {
		t.Run(mode, func(t *testing.T) {
			app, site := sitePHPFixture(t)
			if err := app.system.prepareHostingAccount(context.Background(), site, app.store.Sites()); err != nil {
				t.Fatal(err)
			}
			account := HostingAccount{SiteID: site.ID}
			app.store.cfg.HostingAccounts = []HostingAccount{account}
			if issue := app.hostingAccountAccessIssue(&account); issue != "" {
				t.Fatal(issue)
			}
			expected, domain := http.StatusOK, "after.example"
			if mode == "save failure" {
				expected, domain = http.StatusInternalServerError, site.Domain
				app.store.path = filepath.Join(t.TempDir(), "missing", "config.json")
			}
			if mode == "invalid identity" {
				expected, domain = http.StatusConflict, site.Domain
				if err := os.WriteFile(app.system.hostingBoundaryPath(site), []byte("mismatch"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			w := httptest.NewRecorder()
			app.changeSiteDomain(w, httptest.NewRequest(http.MethodPut, "https://panel.example/api/sites/domain",
				strings.NewReader(`{"id":"managed","domain":"after.example"}`)))
			current := app.store.SiteByID(site.ID)
			if w.Code != expected || current.Domain != domain || current.Root != defaultSiteRoot(domain) {
				t.Fatalf("HTTP %d with domain %s and root %s", w.Code, current.Domain, current.Root)
			}
			if issue := app.hostingAccountAccessIssue(&account); (issue != "") != (mode == "invalid identity") {
				t.Fatalf("unexpected hosting access after rename: %q", issue)
			}
		})
	}
}

func TestLegacyPHPChecksEveryLinkedDatabase(t *testing.T) {
	for _, version := range []string{"7.3", "7.4"} {
		for _, firstPrimary := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/firstPrimary=%t", version, firstPrimary), func(t *testing.T) {
				app, site := sitePHPFixture(t)
				app.store.cfg.Sites[0].Database = "primary_db"
				app.store.cfg.Sites[0].DBUser = "primary_user"
				dbs := []ManagedDatabase{
					{SiteID: site.ID, ID: "extra", Name: "extra_db", Username: "extra_user", LegacyAuth: true},
					{SiteID: site.ID, ID: "primary", Name: "primary_db", Username: "primary_user"},
					{SiteID: "other", ID: "foreign", Name: "other_db", Username: "other_user"},
				}
				if firstPrimary {
					dbs[0], dbs[1] = dbs[1], dbs[0]
				}
				app.store.cfg.Databases = dbs
				request := func(passwords string, want int) {
					t.Helper()
					w := httptest.NewRecorder()
					body := fmt.Sprintf(`{"id":"managed","version":"%s",%s}`, version, passwords)
					app.changeSitePHP(w, httptest.NewRequest(http.MethodPost, "/api/sites/php", strings.NewReader(body)))
					if w.Code != want || strings.Contains(w.Body.String(), "fixture") {
						t.Fatalf("unexpected response, HTTP %d, want %d", w.Code, want)
					}
				}
				request(`"databasePasswords":{}`, 400)
				request(`"databasePasswords":{"foreign":"fixture-secret"}`, 400)
				if app.store.SiteByID(site.ID).PHPVersion != site.PHPVersion || app.store.DatabaseByID("primary").LegacyAuth {
					t.Fatal("failed preflight changed the site")
				}
				if firstPrimary {
					request(`"databasePassword":"fixture-secret"`, 200)
				} else {
					request(`"databasePasswords":{"primary":"fixture-secret"}`, 200)
				}
				if app.store.SiteByID(site.ID).PHPVersion != version || !app.store.DatabaseByID("primary").LegacyAuth ||
					!app.store.DatabaseByID("extra").LegacyAuth || app.store.DatabaseByID("foreign").LegacyAuth {
					t.Fatal("incorrect PHP version or cross-site database change")
				}
			})
		}
	}
}

func TestLegacyPHPDatabaseChangesAreScopedAndRollback(t *testing.T) {
	app, site := sitePHPFixture(t)
	app.store.cfg.Databases = []ManagedDatabase{
		{SiteID: site.ID, ID: "a", Name: "firstdb", Username: "firstuser"},
		{SiteID: site.ID, ID: "b", Name: "seconddb", Username: "seconduser"},
		{SiteID: site.ID, ID: "c", Name: "thirddb", Username: "thirduser"},
	}
	passwords := map[string]string{"a": "fixture-secret-a", "b": "fixture-secret-b", "c": "fixture-secret-c"}
	if _, err := app.store.planLegacyPHPDatabases(site, passwords["a"], nil); err == nil {
		t.Fatal("accepted a single password for multiple accounts")
	}
	changes, err := app.store.planLegacyPHPDatabases(site, "", passwords)
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	_, err = applyPHPDatabaseChanges(context.Background(), changes, func(_ context.Context, db ManagedDatabase, password string) error {
		if passwords[db.ID] != password {
			t.Fatal("used another database's password")
		}
		calls = append(calls, fmt.Sprint(db.ID, "=", db.LegacyAuth))
		if db.ID == "c" {
			return errors.New("simulated failure")
		}
		return nil
	})
	if err == nil || strings.Join(calls, ",") != "a=true,b=true,c=true,b=false,a=false" {
		t.Fatalf("partial conversion did not roll back in reverse order: %v", calls)
	}
	app.store.path = filepath.Join(t.TempDir(), "missing", "config.json")
	if err := app.store.saveSitePHPVersion(site, "7.3", changes); err == nil {
		t.Fatal("expected a disk write failure")
	}
	if app.store.SiteByID(site.ID).PHPVersion != site.PHPVersion {
		t.Fatal("failed write retained new PHP version")
	}
	for id := range passwords {
		if app.store.DatabaseByID(id).LegacyAuth {
			t.Fatal("failed write retained new database authentication")
		}
	}
}

func TestLegacyPHPPasswordPreflightUsesScopedAccount(t *testing.T) {
	change := phpDatabaseChange{ManagedDatabase{Name: "firstdb", Username: "firstuser"}, `fixture"secret\value`}
	for _, response := range []string{"firstuser@localhost", "other@localhost", ""} {
		var temporary string
		ok := checkPHPDatabaseAccount(change, func(args ...string) ([]byte, error) {
			options := strings.Join(args, " ")
			if strings.Contains(options, "fixture") || !strings.Contains(options, "--user=firstuser --protocol=socket") ||
				!strings.Contains(options, "--database=firstdb") || !strings.HasPrefix(args[0], "--defaults-extra-file=") {
				t.Fatal("credentials were exposed or account selection was incorrect")
			}
			temporary = strings.TrimPrefix(args[0], "--defaults-extra-file=")
			data, err := os.ReadFile(temporary)
			if err != nil || string(data) != "[client]\npassword=\"fixture\\\"secret\\\\value\"\n" {
				t.Fatal("invalid temporary client settings")
			}
			if response == "" {
				return nil, errors.New("verification failed")
			}
			return []byte(response + "\n"), nil
		})
		if ok != (response == "firstuser@localhost") || temporary == "" {
			t.Fatal("preflight returned the wrong result")
		}
		if _, err := os.Stat(temporary); !os.IsNotExist(err) {
			t.Fatal("temporary client credentials were retained")
		}
	}
}

func TestPHPMemoryLimitResetAndRoutineTuning(t *testing.T) {
	app, site := sitePHPFixture(t)
	site.PHPSettings = map[string]string{"memory_limit": "512M"}
	existing := strings.Replace(app.system.phpPoolConfig(site), "pm = ondemand", "pm = dynamic", 1)
	next := site
	next.PHPSettings = map[string]string{}
	if got := app.system.phpPoolConfigWithTuning(next, existing); got != existing {
		t.Fatal("routine reconciliation changed custom tuning")
	}
	reset := app.system.phpPoolConfigForUpdate(next, existing, site.PHPSettings)
	want := strings.Replace(app.system.phpPoolConfig(next), "pm = ondemand", "pm = dynamic", 1)
	if reset != want || strings.Contains(reset, "php_admin_value[memory_limit] = 512M") {
		t.Fatal("explicit reset kept the old value or changed unrelated tuning")
	}
}

func TestPHPInheritedUploadAndPostLimits(t *testing.T) {
	app, site := sitePHPFixture(t)
	for _, file := range []string{"deploy/php-litecp.ini", "deploy/php73/php-litecp.ini"} {
		ini, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"post_max_size", "upload_max_filesize"} {
			if !strings.Contains(strings.ReplaceAll(string(ini), "\r\n", "\n"), key+" = "+phpSettingDefaults[key]+"\n") {
				t.Fatalf("%s %s fallback differs from shipped value", file, key)
			}
		}
	}
	for _, step := range []struct {
		body   string
		status int
	}{
		{`{"settings":{"post_max_size":"96M"}}`, 200},
		{`{"settings":{"upload_max_filesize":"96M"}}`, 400},
	} {
		w := httptest.NewRecorder()
		app.sitePHPSettings(w, httptest.NewRequest(http.MethodPut, "/api/sites/php-settings?siteId=managed", strings.NewReader(step.body)))
		if w.Code != step.status || app.store.SiteByID(site.ID).PHPSettings["post_max_size"] != "96M" {
			t.Fatalf("unexpected validation or last valid settings lost: %d", w.Code)
		}
	}
	for _, step := range []struct {
		post  string
		valid bool
	}{
		{"1G", true}, {"1g", true}, {"0", true}, {"100663296", true}, {"98304K", true}, {"65536K", false}, {"unknown", false},
	} {
		override := map[string]string{"upload_max_filesize": "96M"}
		err := validatePHPSettingsWithDefaults(override, map[string]string{"post_max_size": step.post})
		if (err == nil) != step.valid {
			t.Fatalf("inherited POST %q failed: %v", step.post, err)
		}
		if step.valid && !strings.Contains(phpPoolSettings(override), "php_admin_value[upload_max_filesize] = 96M") {
			t.Fatal("rendering discarded an override validated against the real runtime")
		}
	}
}
