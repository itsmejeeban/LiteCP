package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotHistoryCopySelection(t *testing.T) {
	root := t.TempDir()
	d := snapshotDeleteDestination()
	other := d
	other.RemotePath = "/another"
	cfg := snapshotSettings{Destination: d, Additional: []BackupDestination{other}, Pending: remoteDeleteName, PendingTarget: snapshotRemoteDestinationID(other), PendingRemoteOnly: true}
	run := cfg.snapshotRun()
	if run.DestinationID != cfg.PendingTarget {
		t.Fatal("did not capture the selected destination")
	}
	cfg.Pending = ""
	cfg.recordSnapshot(run, "complete", "Saved", 3)
	if err := os.WriteFile(filepath.Join(root, run.Name), []byte("zip"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(source string) {
		t.Helper()
		got := cfg.historyItems(root)[0]
		if got.Source != source || (source == "remote" && got.DestinationID != cfg.PendingTarget) {
			t.Fatalf("expected %q, got %+v", source, got)
		}
	}
	check("remote") // Never substitute a same-named local file for remote-only.
	cfg.History[0].Storage = "remote"
	check("local")
	cfg.History[0].Size = 5
	check("remote")
	cfg.History[0].Storage = "local"
	check("")
	cfg.History[0].Storage = "remote-only"
	cfg.Additional = nil
	check("") // Same label but a different folder.
	cfg.History[0].DestinationID = ""
	cfg.Additional = []BackupDestination{other}
	check("") // Ambiguous legacy record.
	cfg.Destination = other
	cfg.Additional = nil
	check("remote")
	cfg.History[0].State = "failed"
	check("")
}

func TestSnapshotDownloadIsTemporary(t *testing.T) {
	d := snapshotDeleteDestination()
	for _, tc := range []struct {
		scenario, name string
		code           int
	}{
		{"ok", remoteDeleteName, 200}, {"missing", "absent.zip", 404}, {"transfer", remoteDeleteName, 502},
		{"stale", remoteDeleteName, 409}, {"glob", "*.zip", 400}, {"escape", "../a.zip", 400},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			dir := t.TempDir()
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", remoteDeleteRoute+"?size=3", nil)
			serveRemoteSnapshot(w, r, dir, d, tc.name, func(context.Context, BackupDestination) ([]string, error) {
				return []string{remoteDeleteName}, nil
			}, func(_ context.Context, target *BackupDestination, b Backup, op, local string) error {
				if op != "download" || b.Path != remoteDeleteName || target.RemotePath != d.RemotePath || filepath.Ext(local) == ".zip" {
					t.Fatal("wrong transfer")
				}
				content := "ZIP"
				if tc.scenario == "stale" {
					content = "wrong"
				}
				if err := os.WriteFile(local, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
				if tc.scenario == "transfer" {
					return errors.New("secret diagnostic")
				}
				return nil
			})
			if w.Code != tc.code || strings.Contains(w.Body.String(), "secret") {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			if tc.code == 200 && (w.Body.String() != "ZIP" || !strings.Contains(w.Header().Get("Content-Disposition"), remoteDeleteName) || w.Header().Get("Content-Type") != "application/zip") {
				t.Fatal("incorrect download")
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
				t.Fatal("temporary data left behind", files, err)
			}
		})
	}
}

func TestSnapshotDownloadAccess(t *testing.T) {
	if hostingRouteAllowed("GET", remoteDeleteRoute) {
		t.Fatal("hosting account can download system snapshots")
	}
	for _, role := range []string{"viewer", "backups", "websites", "email"} {
		if operatorRouteAllowed(role, "GET", remoteDeleteRoute) {
			t.Fatal("unexpected remote access for", role)
		}
	}
	a := snapshotScheduleApp(t)
	d := snapshotDeleteDestination()
	if err := a.writeSnapshotSettings(snapshotSettings{Destination: d}); err != nil {
		t.Fatal(err)
	}
	id := snapshotRemoteDestinationID(d)
	for _, tc := range []struct {
		id       string
		external bool
		code     int
	}{
		{"missing", false, 409}, {"", false, 403}, {id, true, 403},
	} {
		r := httptest.NewRequest("GET", remoteDeleteRoute+"?download="+remoteDeleteName+"&destinationID="+tc.id, nil)
		if tc.external {
			r = r.WithContext(context.WithValue(r.Context(), externalAPIGrantKey{}, externalAPIGrant{Path: remoteDeleteRoute, Method: "GET"}))
		}
		w := httptest.NewRecorder()
		a.snapshotRemoteAPI(w, r)
		if w.Code != tc.code {
			t.Fatalf("unexpected access: %d %s", w.Code, w.Body.String())
		}
	}
}
