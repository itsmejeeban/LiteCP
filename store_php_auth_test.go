package main

import "testing"

func TestOpenStorePreservesDatabaseAuthenticationAcrossRestart(t *testing.T) {
	for _, tc := range []struct {
		php    string
		legacy bool
	}{
		{"7.3", false},
		{"7.4", false},
		{"8.4", true},
	} {
		t.Run(tc.php, func(t *testing.T) {
			dir := t.TempDir()
			store, err := OpenStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			site := Site{ID: "owner", Domain: "restart.example", PHPVersion: tc.php, AppType: "regular", Database: "primary_db", DBUser: "primary_user"}
			store.cfg.Databases = []ManagedDatabase{{ID: "secondary", SiteID: site.ID, Name: "secondary_db", Username: "secondary_user", LegacyAuth: true}}
			primary := ManagedDatabase{ID: "primary", SiteID: site.ID, Name: site.Database, Username: site.DBUser, LegacyAuth: tc.legacy}
			if err := store.AddSiteWithDatabase(site, &primary); err != nil {
				t.Fatal(err)
			}
			// Reopen through both the old schema upgrade and a regular restart.
			for i := 0; i < 2; i++ {
				store, err = OpenStore(dir)
				if err != nil {
					t.Fatal(err)
				}
				if db := store.DatabaseByID(primary.ID); db == nil || db.LegacyAuth != tc.legacy {
					t.Fatalf("reopen %d changed the saved authentication flag", i+1)
				}
				if db := store.DatabaseByID("secondary"); db == nil || !db.LegacyAuth {
					t.Fatal("secondary authentication flag changed")
				}
			}
			// A pending primary conversion must still require its own password.
			_, err = store.planLegacyPHPDatabases(site, "", nil)
			if (err == nil) != tc.legacy {
				t.Fatalf("unexpected conversion preflight after restart: %v", err)
			}
		})
	}
}

func TestOpenStoreInfersAuthenticationForMissingDatabaseRecord(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	site := Site{ID: "older", Domain: "older.example", PHPVersion: "7.4", Database: "old_db", DBUser: "old_user"}
	if err := store.AddSiteWithDatabase(site, nil); err != nil {
		t.Fatal(err)
	}
	store, err = OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if db := store.DatabaseBySiteID(site.ID); db == nil || db.Name != site.Database || !db.LegacyAuth {
		t.Fatal("primary database from an older configuration was not migrated")
	}
}
