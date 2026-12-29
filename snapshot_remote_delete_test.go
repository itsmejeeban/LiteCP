package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

const remoteDeleteRoute = "/api/system-snapshots/remote"
const remoteDeleteName = "litecp-system-20261107-133425.zip"

func TestSnapshotFTPDirectoryMatchesUpload(t *testing.T) {
	d := BackupDestination{Host: "remote.test", Protocol: "ftp", Port: 21}
	for folder, expected := range map[string]string{
		"/":                      "ftp://remote.test:21/",
		"/nightly/":              "ftp://remote.test:21/nightly/",
		"/backup folder//panel/": "ftp://remote.test:21/backup%20folder/panel/",
	} {
		d.RemotePath = folder
		if got := backupFTPDirectoryURL(d); got != expected {
			t.Fatalf("folder %q: got %q, want %q", folder, got, expected)
		}
	}
}

func snapshotDeleteDestination() BackupDestination {
	return BackupDestination{Name: "Snapshot server", Protocol: "sftp", Host: "remote.test", Port: 22, Username: "user",
		HostKeySHA256: "SHA256:" + strings.Repeat("B", 43), RemotePath: "/vault/snapshots", PasswordCipher: "encrypted-fixture"}
}

func TestRemoteSnapshotDeletionPermissions(t *testing.T) {
	w := httptest.NewRecorder()
	(&App{}).routes().ServeHTTP(w, httptest.NewRequest("DELETE", remoteDeleteRoute, nil))
	if w.Code != 401 || hostingRouteAllowed("DELETE", remoteDeleteRoute) {
		t.Fatal("remote deletion must require an administrator session")
	}
	for _, role := range []string{"backups", "viewer", "websites", "email"} {
		if operatorRouteAllowed(role, "DELETE", remoteDeleteRoute) {
			t.Fatal("limited operator has remote deletion access", role)
		}
	}
}

func TestSnapshotRemoteInventoryLimitsDeletion(t *testing.T) {
	d := snapshotDeleteDestination()
	names := []string{remoteDeleteName, "../" + remoteDeleteName, "litecp-system-20260230-133425.zip", "other.zip", "*.zip"}
	inventory := remoteSnapshotInventory(d, names)
	wire, err := json.Marshal(inventory)
	if err != nil || strings.Contains(string(wire), d.PasswordCipher) || len(inventory["items"].([]string)) != len(names) {
		t.Fatal("remote inventory lost ZIPs or returned credentials")
	}
	if got := inventory["deletable"].([]string); len(got) != 1 || got[0] != remoteDeleteName {
		t.Fatalf("unexpected remote deletion candidates: %v", got)
	}
	for _, mutate := range []func(*BackupDestination){
		func(d *BackupDestination) { d.Host = "changed.test" },
		func(d *BackupDestination) { d.Port++ },
		func(d *BackupDestination) { d.Username = "another" },
		func(d *BackupDestination) { d.RemotePath += "/changed" },
		func(d *BackupDestination) { d.HostKeySHA256 = "SHA256:" + strings.Repeat("C", 43) },
		func(d *BackupDestination) { d.Protocol = "ftps" },
	} {
		other := d
		mutate(&other)
		if snapshotRemoteDestinationID(other) == inventory["destinationID"] {
			t.Fatal("destination selection survived a change of target")
		}
	}
	d.RemotePath = "/vault/*/snapshots"
	if len(remoteSnapshotInventory(d, names)["deletable"].([]string)) != 0 {
		t.Fatal("wildcard path allowed")
	}
}

func TestDeleteRemoteSnapshot(t *testing.T) {
	d := snapshotDeleteDestination()
	id := snapshotRemoteDestinationID(d)
	body := `{"name":"` + remoteDeleteName + `","destinationID":"` + id + `","confirm":true}`
	for _, tc := range []struct {
		name, request string
		code          int
	}{
		{"ok", body, 204},
		{"confirmation", strings.Replace(body, "true", "false", 1), 400},
		{"unrelated", strings.Replace(body, remoteDeleteName, "billing.zip", 1), 400},
		{"traversal", strings.Replace(body, remoteDeleteName, "../"+remoteDeleteName, 1), 400},
		{"stale", strings.Replace(body, id, "old", 1), 409},
		{"pending", body, 409},
		{"busy", body, 409},
		{"unknown", body, 503},
		{"missing", body, 404},
		{"scan error", body, 502},
		{"remove error", body, 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			store, err := OpenStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			a := &App{system: &System{dataDir: dir}, store: store}
			cfg := snapshotSettings{Destination: d}
			if tc.name == "pending" {
				cfg.Pending = remoteDeleteName
			}
			if err := a.writeSnapshotSettings(cfg); err != nil {
				t.Fatal(err)
			}
			active := func(context.Context) (bool, error) {
				if tc.name == "unknown" {
					return false, errors.New("systemd unavailable")
				}
				return tc.name == "busy", nil
			}
			scan := func(ctx context.Context, got BackupDestination) ([]string, error) {
				if _, ok := ctx.Deadline(); !ok || got != d {
					t.Fatal("scan missing a deadline or targeting a different destination")
				}
				switch tc.name {
				case "missing":
					return []string{"other.zip"}, nil
				case "scan error":
					return nil, errors.New(d.PasswordCipher)
				}
				return []string{"other.zip", remoteDeleteName}, nil
			}
			removed := 0
			operation := func(_ context.Context, target *BackupDestination, record Backup, op, local string) error {
				removed++
				if *target != d || op != "remove" || local != "" || record.Path != remoteDeleteName ||
					record.RemotePath != "sftp://remote.test:22/vault/snapshots/"+remoteDeleteName {
					t.Fatal("wrong remote snapshot selected")
				}
				if tc.name == "remove error" {
					return errors.New(d.PasswordCipher)
				}
				return nil
			}
			w := httptest.NewRecorder()
			a.deleteRemoteSnapshot(w, httptest.NewRequest("DELETE", remoteDeleteRoute, strings.NewReader(tc.request)), active, scan, operation)
			want := 0
			if tc.name == "ok" || tc.name == "remove error" {
				want = 1
			}
			if w.Code != tc.code || removed != want || strings.Contains(w.Body.String(), d.PasswordCipher) {
				t.Fatalf("status %d, removals %d", w.Code, removed)
			}
			logged := len(store.cfg.Activities) > 0 && strings.Contains(store.cfg.Activities[0].Detail, remoteDeleteName)
			if logged != (tc.code == 204) {
				t.Fatal("incorrect successful deletion activity")
			}
		})
	}
}
