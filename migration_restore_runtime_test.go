package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirectRestoreLaravelPrivateMapping(t *testing.T) {
	const index = "<?php require __DIR__ . '/../app/vendor/autoload.php'; return require __DIR__ . '/../app/bootstrap/app.php';"
	const env = "APP_NAME=Example\nDB_CONNECTION=mysql\nDB_DATABASE=sample\nDB_USERNAME=original\nDB_PASSWORD=before\nDB_HOST=localhost\n"
	for _, kind := range []string{"history", "website-zip"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			source := t.TempDir()
			var preview MigrationPreview
			var err error
			if kind == "history" {
				archive := folderMigrationTarFixture(t, map[string][]byte{
					"website.tar.gz":       folderMigrationTarFixture(t, map[string][]byte{"index.php": []byte(index)}),
					"home.tar.gz":          folderMigrationTarFixture(t, map[string][]byte{"app/.env": []byte(env)}),
					"databases/sample.sql": []byte("-- fixture"),
				})
				preview, err = stageNativeBackup(ctx, bytes.NewReader(archive), source, 1<<20, fixtureBackupFreeBytes)
			} else {
				parts := map[string]string{}
				for name, files := range map[string]map[string]string{
					"public_html.zip":      {"public_html/index.php": index},
					"home_directories.zip": {"home/app/.env": env},
					"databases.zip":        {"sample.sql": "-- fixture"},
				} {
					parts[name] = filepath.Join(t.TempDir(), name)
					manualZIPFixture(t, parts[name], files)
				}
				archive := filepath.Join(t.TempDir(), "website.zip")
				if err := zipBackupParts(archive, parts); err != nil {
					t.Fatal(err)
				}
				preview, err = inspectManualBackup(ctx, archive, source, fixtureBackupFreeBytes, folderMigrationExtractLimit)
			}
			if err != nil {
				t.Fatal(err)
			}
			dataDir := t.TempDir()
			store, err := OpenStore(dataDir)
			if err != nil {
				t.Fatal(err)
			}
			a := &App{system: &System{dataDir: dataDir, demo: true}, store: store}
			job := directRestoreJob("private_laravel_restore", Site{ID: "source", Domain: "mapping.example"})
			if err := a.initializeBackupRestoreJob(&job); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(dataDir, "migrations", job.ID)
			if err := os.MkdirAll(target, 0700); err != nil {
				t.Fatal(err)
			}
			if err := copyRestoreStage(ctx, source, target); err != nil {
				t.Fatal(err)
			}
			public, private := filepath.Join(target, "files", "public_html"), migrationPrivateSource(target, "backup")
			plans, dbs, err := planGenericMigrationDatabases(public, private, preview.Databases, false)
			if err != nil || len(plans) != 1 || !plans[0].Private || filepath.ToSlash(plans[0].Path) != "app/.env" || dbs["sample"] != "databases/sample.sql" {
				t.Fatalf("private mapping failed: %d plans, %d databases, %v", len(plans), len(dbs), err)
			}
			changed := rewriteGenericMigrationConfig(plans[0], DBCredentials{Name: "new_database", Username: "replacement", Password: "after"})
			if !strings.Contains(changed, "APP_NAME=Example") || !strings.Contains(changed, "new_database") || strings.Contains(changed, "before") {
				t.Fatal("private configuration rewrite did not preserve application values and replace credentials")
			}
			// Exercise the actual restore preflight with an unmatched dump.
			// It should stop at the private connection, before site creation.
			preview.ID, preview.Roots, preview.Databases = job.ID, []string{"public_html"}, []string{"databases/other.sql"}
			manifest, err := json.Marshal(preview)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(target, "manifest.json"), manifest, 0600); err != nil {
				t.Fatal(err)
			}
			a.performAutoMigration(&job, true)
			if job.Status != "restore-review" || !strings.Contains(job.Message, "home/app/.env") || !strings.Contains(job.Message, errMigrationDatabaseDumpMissing.Error()) || len(store.Sites()) != 0 {
				t.Fatalf("unmatched private connection was not caught in preflight: %s", job.Message)
			}
		})
	}
}

func TestDirectRestoreRetainedPHPVersions(t *testing.T) {
	a := &App{system: &System{dataDir: t.TempDir(), demo: true}}
	site := Site{ID: "old-site", Domain: "retained.example", PHPVersion: "7.4", AppType: "whmcs", AppVersion: "8.13"}
	job := directRestoreJob("restore-version-test", site)
	if err := a.initializeBackupRestoreJob(&job); err != nil {
		t.Fatal(err)
	}
	saved, err := a.loadLiveJob(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	php, app, useSource, err := migrationPHPVersions(&saved, nil, "whmcs")
	if err != nil || !useSource || php != "7.4" || app != "8.13" {
		t.Fatalf("retained runtime changed: PHP %q, app %q, %v", php, app, err)
	}
	saved.SourcePHPVersion = "7.3"
	if php, _, use, err := migrationPHPVersions(&saved, nil, "regular"); err != nil || !use || php != "7.3" {
		t.Fatalf("regular PHP 7.3 site lost its runtime: %q, %v", php, err)
	}
	existing := &Site{ID: "new-site", PHPVersion: "8.4"}
	if php, _, use, err := migrationPHPVersions(&saved, existing, "regular"); err != nil || use || php != "8.4" {
		t.Fatalf("existing runtime overwritten: %q, %v", php, err)
	}
	for _, version := range []string{"", "invalid"} {
		saved.SourcePHPVersion = version
		if _, _, _, err := migrationPHPVersions(&saved, nil, "regular"); err == nil {
			t.Fatalf("missing or invalid version %q accepted for deleted website", version)
		}
	}
}

func TestMigrationStagingFailurePreservesRuntime(t *testing.T) {
	root := t.TempDir()
	store, err := OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	// A missing parent forces the stage creation to fail on every platform.
	site := Site{ID: "destination", Domain: "staging.example", AppType: "regular", PHPVersion: "8.4", Root: filepath.Join(root, "absent", "public_html")}
	if err := store.AddSiteWithDatabase(site, nil); err != nil {
		t.Fatal(err)
	}
	a := &App{system: &System{dataDir: root, demo: true}, store: store}
	job := LiveMigrationJob{ID: "staging_failure_test", Account: "source", Accounts: []LiveAccount{{ID: "source", Domain: site.Domain}}, Source: LiveSource{Platform: "litecp"}, SourcePHPVersion: "8.2"}
	if err := a.initializeBackupRestoreJob(&job); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(root, "migrations", job.ID)
	web := filepath.Join(stage, "files", "public_html")
	if err := os.MkdirAll(web, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(web, "index.php"), []byte("<?php echo 1;"), 0600); err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(MigrationPreview{ID: job.ID, Roots: []string{"public_html"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "manifest.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	a.performAutoMigration(&job, true)
	if job.Status != "restore-review" || !strings.Contains(job.Message, "absent") || len(store.PublicState().Backups) != 1 {
		t.Fatalf("did not reach staging failure: %s, %s", job.Status, job.Message)
	}
	if got := store.SiteByID(site.ID).PHPVersion; got != site.PHPVersion {
		t.Fatalf("site changed to PHP %s before files were staged", got)
	}
}

func TestMigrationRuntimeRollbackAfterSwitch(t *testing.T) {
	site := Site{ID: "destination", PHPVersion: "8.4", PHPSettings: map[string]string{"memory_limit": "512M"}}
	for _, failRollback := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		current := site.PHPVersion
		restoreErr := errors.New("runtime restore failed")
		undo, err := switchMigrationPHP(ctx, site, "8.2", func(c context.Context, s Site, v string) error {
			if c.Err() != nil || s.ID != site.ID || s.PHPVersion != current || s.PHPSettings["memory_limit"] != "512M" {
				t.Fatal("incorrect runtime switch or cancelled rollback")
			}
			if failRollback && v == site.PHPVersion {
				return restoreErr
			}
			current = v
			return nil
		})
		cancel()
		if err != nil || current != "8.2" {
			t.Fatal("initial switch failed", err)
		}
		cause := errors.New("website commit failed")
		got := undo(cause)
		if !errors.Is(got, cause) || errors.Is(got, restoreErr) != failRollback || (!failRollback && current != site.PHPVersion) {
			t.Fatalf("rollback left PHP %s and reported %v", current, got)
		}
	}
}
