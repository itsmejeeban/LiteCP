package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManualLocalHistorySurvivesRestartWithoutRemoteTransfer(t *testing.T) {
	a := snapshotScheduleApp(t)
	const name = "litecp-system-20261230-120000.zip"
	d := snapshotDeleteDestination()
	cfg := snapshotSettings{Destination: d, Enabled: true, Cron: "0 2 * * *", ScheduleStorage: "remote-only", LocalCapture: name, Pending: name, LocalRetention: 1}
	if err := a.writeSnapshotSettings(cfg); err != nil {
		t.Fatal(err)
	}
	disk, err := os.ReadFile(filepath.Join(a.system.dataDir, "snapshot-settings.json"))
	if err != nil || strings.Contains(string(disk), `"pending":`) {
		t.Fatal("local run must not look like a remote upload to a previous panel version")
	}
	read := func() snapshotSettings {
		t.Helper()
		v, e := a.readSnapshotSettings()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	history := func() []snapshotRun {
		t.Helper()
		w := httptest.NewRecorder()
		a.snapshotSettingsAPI(w, httptest.NewRequest("GET", "/api/system-snapshots/settings?history=1", nil))
		var data struct{ Items []snapshotRun }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil || strings.Contains(w.Body.String(), d.PasswordCipher) || strings.Contains(w.Body.String(), d.Host) {
			t.Fatal("history should return only the run data")
		}
		return data.Items
	}
	if rows := history(); len(rows) != 1 || rows[0].State != "running" || rows[0].Storage != "local" {
		t.Fatalf("active local run missing %+v", rows)
	}
	local := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(local, []byte("ZIP"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg = read()
	snapshotSettingsMu.Lock()
	a.uploadPendingSnapshotLocked(cfg, local, func(context.Context, BackupDestination, string, int64) (string, error) {
		t.Error("unexpected upload")
		return "", nil
	})
	snapshotSettingsMu.Unlock()
	rows := history()
	if len(rows) != 1 || rows[0].State != "complete" || rows[0].Size != 3 || rows[0].Automatic || rows[0].Started.IsZero() {
		t.Fatalf("incorrect local history %+v", rows)
	}
	if cfg = read(); cfg.Pending != "" || cfg.LocalCapture != "" || cfg.ScheduleStorage != "remote-only" {
		t.Fatal("finished run changed schedule or retained pending state")
	}
	if _, err := os.Stat(local); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotHistoryBoundedAndRedacted(t *testing.T) {
	cfg := snapshotSettings{Pending: "litecp-system-20261230-120000.zip", Destination: snapshotDeleteDestination()}
	run := cfg.snapshotRun()
	for i := 0; i < snapshotHistoryLimit+5; i++ {
		cfg.recordSnapshot(run, "complete", "Saved", int64(i))
	}
	cfg.finishSnapshot(run, 12, nil, errors.New("raw-secret"), nil, false)
	cfg.finishSnapshot(run, 14, nil, nil, nil, true)
	if len(cfg.History) != snapshotHistoryLimit || cfg.History[0].State != "warning" || cfg.History[1].State != "failed" || cfg.History[2].Size != snapshotHistoryLimit+4 {
		t.Fatal("unexpected order or limit")
	}
	data, _ := json.Marshal(cfg.History)
	if strings.Contains(string(data), "raw-secret") || strings.Contains(string(data), "passwordCipher") {
		t.Fatal("history exposed private details")
	}
}

func TestLocalHistoryDeleteRequiresMatchingRecordedCopy(t *testing.T) {
	file := filepath.Join(t.TempDir(), remoteDeleteName)
	if err := os.WriteFile(file, []byte("ZIP"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := snapshotSettings{History: []snapshotRun{{Name: remoteDeleteName, State: "complete", Size: 3, Storage: "remote"}}}
	if !cfg.localHistoryCopyMatches(file, 3) || cfg.localHistoryCopyMatches(file, 4) {
		t.Fatal("wrong size check")
	}
	cfg.History[0].Storage = "remote-only"
	if cfg.localHistoryCopyMatches(file, 3) {
		t.Fatal("remote-only run matched local file")
	}
	cfg.History[0].Storage = "local"
	cfg.History[0].State = "failed"
	if cfg.localHistoryCopyMatches(file, 3) {
		t.Fatal("failed record allowed deletion")
	}
	cfg.History[0].State = "warning"
	if err := os.WriteFile(file, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if cfg.localHistoryCopyMatches(file, 3) {
		t.Fatal("changed local file allowed deletion")
	}
}

func TestDeleteFromHistoryVerifiesRemoteCopyAndPreservesDefault(t *testing.T) {
	for _, tc := range []struct {
		scenario string
		code     int
	}{
		{"success", 204}, {"different destination", 409}, {"size changed", 409}, {"failed run", 409}, {"missing", 404}, {"delete failed", 502},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			a := snapshotScheduleApp(t)
			primary := snapshotDeleteDestination()
			second := primary
			second.RemotePath = "/other"
			id := snapshotRemoteDestinationID(second)
			cfg := snapshotSettings{Destination: primary, Additional: []BackupDestination{second}, Pending: remoteDeleteName, PendingTarget: id, ScheduleStorage: "remote-only", Cron: "0 2 * * *", Enabled: true}
			run := cfg.snapshotRun()
			cfg.Pending, cfg.PendingTarget = "", ""
			cfg.recordSnapshot(run, "complete", "Saved", 3)
			if tc.scenario == "failed run" {
				cfg.History[0].State = "failed"
			}
			if err := a.writeSnapshotSettings(cfg); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, run.Name), []byte("ZIP"), 0600); err != nil {
				t.Fatal(err)
			}
			if item := cfg.historyItems(dir)[0]; tc.scenario != "failed run" && (item.Source != "local" || item.DeleteRemoteLocation != snapshotRemoteLocation(second)) {
				t.Fatalf("dual-storage actions missing: %+v", item)
			}
			if tc.scenario == "different destination" {
				id = snapshotRemoteDestinationID(primary)
			}
			body := `{"name":"` + run.Name + `","destinationID":"` + id + `","historySize":3,"confirm":true}`
			perform := func() int {
				w := httptest.NewRecorder()
				verified := false
				a.deleteRemoteSnapshot(w, httptest.NewRequest("DELETE", remoteDeleteRoute, strings.NewReader(body)),
					func(context.Context) (bool, error) { return false, nil },
					func(_ context.Context, d BackupDestination) ([]string, error) {
						if d != second {
							t.Fatal("wrong remote folder")
						}
						if tc.scenario == "missing" {
							return nil, nil
						}
						return []string{run.Name}, nil
					},
					func(_ context.Context, d *BackupDestination, b Backup, op, local string) error {
						if *d != second || b.Path != run.Name || b.Size != 3 || local != "" {
							t.Fatal("wrong remote object")
						}
						if op == "stat" {
							if tc.scenario == "size changed" {
								return errors.New("wrong size")
							}
							verified = true
							return nil
						}
						if !verified || op != "remove" {
							t.Fatal("deleted without verifying size")
						}
						if tc.scenario == "delete failed" {
							return errors.New("offline")
						}
						return nil
					})
				return w.Code
			}
			if code := perform(); code != tc.code {
				t.Fatalf("got %d want %d", code, tc.code)
			}
			after, err := a.readSnapshotSettings()
			if err != nil || after.Destination != primary || after.Additional[0] != second || !after.Enabled || after.Cron != cfg.Cron || len(after.History) != 1 || after.History[0].RemoteRemoved != (tc.code == 204) {
				t.Fatal("unexpected change to schedule or history", err)
			}
			if tc.code == 204 {
				item := after.historyItems(dir)[0]
				if item.Source != "local" || item.DeleteRemoteLocation != "" || perform() != 409 {
					t.Fatal("deleted remote was offered again or local copy lost")
				}
			}
		})
	}
}
