package main

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestMigrationDatabaseOverwriteCommit(t *testing.T) {
	for _, scenario := range []string{"failed switch", "failed save", "ownership changed", "success"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			s, err := OpenStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			site := Site{ID: "site", Domain: "site.example", PHPVersion: "7.4", Database: "original", DBUser: "owner"}
			old := ManagedDatabase{ID: "old", Name: site.Database, Username: site.DBUser, SiteID: site.ID, Domain: site.Domain, LegacyAuth: true}
			if err := s.AddSiteWithDatabase(site, &old); err != nil {
				t.Fatal(err)
			}
			first := ManagedDatabase{ID: "first", Name: "app", Username: "app_user", SiteID: site.ID, Domain: site.Domain}
			second := ManagedDatabase{ID: "second", Name: "extra", Username: "extra_user", SiteID: site.ID, Domain: site.Domain}
			batch := migrationDatabaseBatch{store: s, overwrite: true}
			for _, db := range []ManagedDatabase{first, second} {
				if err := batch.add(db); err != nil {
					t.Fatal(err)
				}
			}
			if dbs := s.websiteBackupDatabases(site.ID); len(dbs) != 1 || dbs[0] != old {
				t.Fatal("pending databases were exposed to the live site")
			}
			update := func(v *Site) {
				v.PHPVersion, v.Database, v.DBUser = "8.3", first.Name, first.Username
			}
			switch scenario {
			case "failed switch":
				// The runtime activation failed before the website commit.
			case "failed save":
				s.path = filepath.Join(dir, "missing", "config.json")
				if err := batch.commit(site, update); err == nil {
					t.Fatal("expected a failed write")
				}
			case "ownership changed":
				if err := s.UpdateDatabase(second.ID, func(db *ManagedDatabase) {
					db.SiteID, db.Domain = "other", "other.example"
				}); err != nil {
					t.Fatal(err)
				}
				if err := batch.commit(site, update); !errors.Is(err, errDatabaseAssignmentConflict) {
					t.Fatalf("ownership change was not rejected: %v", err)
				}
				second.SiteID, second.Domain = "other", "other.example"
			case "success":
				if err := batch.commit(site, update); err != nil {
					t.Fatal(err)
				}
				update(&site)
			}
			if scenario != "success" {
				first.SiteID, first.Domain = "", ""
				if scenario != "ownership changed" {
					second.SiteID, second.Domain = "", ""
				}
			}
			reopened, err := OpenStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, store := range []*Store{s, reopened} {
				got := store.SiteByID(site.ID)
				if got == nil || got.PHPVersion != site.PHPVersion || got.Database != site.Database || got.DBUser != site.DBUser {
					t.Fatal("incorrect website commit")
				}
				for _, want := range []ManagedDatabase{old, first, second} {
					if got := store.DatabaseByID(want.ID); got == nil || *got != want {
						t.Fatalf("database after migration = %+v, want %+v", got, want)
					}
				}
			}
		})
	}
}
