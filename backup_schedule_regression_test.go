package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBackupScheduleSteppedDayMatchesCron(t *testing.T) {
	const spec = "0 2 */2 * 1"
	for _, tc := range []struct {
		day int
		due bool
	}{{7, true}, {14, false}, {15, false}} {
		now := time.Date(2026, 12, tc.day, 2, 0, 0, 0, time.UTC)
		if backupScheduleDue(spec, now) != tc.due {
			t.Fatalf("unexpected match for %v", now)
		}
	}
}

func TestBackupScheduleCompletionPreservesEditsAndDeletions(t *testing.T) {
	store := &Store{path: filepath.Join(t.TempDir(), "config.json")}
	initial := BackupSchedule{ID: "scheduled", Name: "Initial", Cron: "* * * * *", Enabled: true}
	if err := store.saveBackupSchedule(initial, false); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	due, err := store.claimBackupSchedules(now)
	if err != nil || len(due) != 1 {
		t.Fatalf("claim failed: %v %v", due, err)
	}
	if duplicate, err := store.claimBackupSchedules(now.Add(time.Minute)); err != nil || len(duplicate) != 0 {
		t.Fatalf("claimed over an existing run: %v %v", duplicate, err)
	}
	initial.Name = "Edited"
	if err := store.saveBackupSchedule(initial, false); err != nil {
		t.Fatal(err)
	}
	if err := store.finishBackupSchedule(initial.ID, now, "Completed"); err != nil {
		t.Fatal(err)
	}
	if got := store.backupSchedulesList()[0]; got.Name != "Edited" || got.Status != "Completed" {
		t.Fatalf("completion overwrote settings: %+v", got)
	}
	if err := store.saveBackupSchedule(initial, true); err != nil {
		t.Fatal(err)
	}
	if err := store.finishBackupSchedule(initial.ID, now, "Completed"); err != nil || len(store.backupSchedulesList()) != 0 {
		t.Fatalf("completion recreated a deleted schedule: %v", err)
	}
}

func TestAllSitesScheduleContinuesAfterFailure(t *testing.T) {
	store := &Store{path: filepath.Join(t.TempDir(), "config.json")}
	store.cfg.Sites = []Site{{ID: "busy", Domain: "busy.example.com"}, {ID: "ready", Domain: "ready.example.com"}}
	store.cfg.Backups = []Backup{{ID: "existing", SiteID: "busy", Status: "queued"}}
	app := &App{store: store, system: &System{demo: true}}
	err := app.runBackupSchedule(BackupSchedule{ID: "all-sites", SiteID: "all"})
	if err == nil || !strings.Contains(err.Error(), "busy.example.com") {
		t.Fatalf("expected the first website failure to be reported: %v", err)
	}
	for _, backup := range store.cfg.Backups {
		if backup.SiteID == "ready" && backup.ScheduleID == "all-sites" && backup.Status == "complete" {
			return
		}
	}
	t.Fatal("the second website was skipped")
}

func TestDatabaseRemovalDetachesPrimaryWebsite(t *testing.T) {
	store := &Store{path: filepath.Join(t.TempDir(), "config.json")}
	store.cfg.Sites = []Site{{ID: "site", Database: "fixture", DBUser: "fixture_user"}}
	store.cfg.Databases = []ManagedDatabase{{ID: "database", Name: "fixture", Username: "fixture_user", SiteID: "site"}}
	if err := store.RemoveDatabase("database"); err != nil {
		t.Fatal(err)
	}
	if site := store.SiteByID("site"); site == nil || site.Database != "" || site.DBUser != "" || store.DatabaseByID("database") != nil {
		t.Fatal("database removal did not detach its website atomically")
	}
}

func TestDatabaseDropDistinguishesUserCleanupFailure(t *testing.T) {
	database := ManagedDatabase{Name: "fixture", Username: "fixture_user"}
	for _, present := range []bool{false, true} {
		var statements []string
		err := dropDatabaseAndUser(context.Background(), database, func(_ context.Context, query string) (string, error) {
			statements = append(statements, query)
			switch {
			case strings.HasPrefix(query, "DROP DATABASE"):
				return "", errors.New("reply lost")
			case strings.HasPrefix(query, "SELECT"):
				if present {
					return database.Name, nil
				}
				return "", nil
			default:
				return "", errors.New("user cleanup rejected")
			}
		})
		var cleanup *databaseUserCleanupError
		if err == nil || errors.As(err, &cleanup) == present || (len(statements) == 3) == present {
			t.Fatalf("schema present %v: %v %v", present, err, statements)
		}
	}
}
