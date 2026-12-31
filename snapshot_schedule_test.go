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
	"time"
)

func snapshotScheduleApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	return &App{system: &System{dataDir: dir}, store: store}
}

func postSnapshotSchedule(t *testing.T, a *App, body string, want int) {
	t.Helper()
	w := httptest.NewRecorder()
	a.snapshotSettingsAPI(w, httptest.NewRequest("POST", "/api/system-snapshots/settings", strings.NewReader(body)))
	if w.Code != want {
		t.Fatalf("settings POST: got %d, want %d: %s", w.Code, want, w.Body.String())
	}
}

func TestSnapshotScheduleStorageUpgradeAndValidation(t *testing.T) {
	a := snapshotScheduleApp(t)
	const add = `{"action":"add","destination":{"name":"Remote","protocol":"ftps","host":"storage.example.test","port":21,"username":"snapshot","remotePath":"/snapshots"},"password":"fixture"}`
	read := func(want string) {
		t.Helper()
		w := httptest.NewRecorder()
		a.snapshotSettingsAPI(w, httptest.NewRequest("GET", "/api/system-snapshots/settings", nil))
		var cfg snapshotSettings
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &cfg) != nil || cfg.ScheduleStorage != want || strings.Contains(w.Body.String(), "passwordCipher") {
			t.Fatalf("expected %s schedule, got %d: %s", want, w.Code, w.Body.String())
		}
	}
	read("local")
	for _, mode := range []string{"remote", "remote-only", "other"} {
		postSnapshotSchedule(t, a, `{"enabled":true,"cron":"0 2 * * *","scheduleStorage":"`+mode+`"}`, 400)
	}
	postSnapshotSchedule(t, a, `{"enabled":false,"scheduleStorage":"other"}`, 400)
	postSnapshotSchedule(t, a, `{"enabled":true,"cron":"0 2 * * *","scheduleStorage":"local"}`, 200)
	postSnapshotSchedule(t, a, add, 200)
	read("local")
	// The pre-upgrade schedule kept both copies when it had a destination.
	old := `{"enabled":true,"cron":"0 2 * * *","destination":{"host":"old.example.test","port":21,"protocol":"ftps","name":"Previous","username":"original","remotePath":"/original","passwordCipher":"encrypted"}}`
	if err := os.WriteFile(filepath.Join(a.system.dataDir, "snapshot-settings.json"), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	read("remote")
	postSnapshotSchedule(t, a, add, 200)
	read("remote")
	current, err := a.readSnapshotSettings()
	if err != nil || current.Destination.Host != "old.example.test" || current.Destination.PasswordCipher != "encrypted" || len(current.Additional) != 1 || current.Cron != "0 2 * * *" || !current.Enabled {
		t.Fatal("adding a destination changed the existing schedule")
	}
}

func TestScheduledSnapshotStorageAndCleanup(t *testing.T) {
	now := time.Date(2026, 12, 29, 2, 0, 5, 0, time.FixedZone("server", 19800))
	for _, tc := range []struct {
		mode, outcome string
		wantLocal     bool
		wantStatus    string
	}{
		{"local", "success", true, "Local snapshot created"},
		{"remote", "success", true, "local snapshot retained"},
		{"remote-only", "success", false, "remote server only"},
		{"remote-only", "verification failure", true, "local snapshot retained"},
		{"remote-only", "replaced during transfer", true, "could not be removed"},
		{"remote-only", "startup failure", false, "startup failure"},
	} {
		t.Run(tc.mode+"/"+tc.outcome, func(t *testing.T) {
			a := snapshotScheduleApp(t)
			postSnapshotSchedule(t, a, `{"enabled":true,"cron":"0 2 * * *","scheduleStorage":"`+tc.mode+`",
				"destination":{"name":"Storage","protocol":"ftps","host":"backup.example.test","port":21,"username":"backup","remotePath":"/backups"},"password":"fixture"}`, 200)
			read := func() snapshotSettings {
				t.Helper()
				cfg, err := a.readSnapshotSettings()
				if err != nil || cfg.ScheduleStorage != tc.mode {
					t.Fatalf("reading %s schedule: %v, got %s", tc.mode, err, cfg.ScheduleStorage)
				}
				return cfg
			}
			dir := t.TempDir()
			var name, local string
			starts := 0
			start := func(_ context.Context, action, path, confirm string) error {
				starts++
				name = filepath.Base(path)
				local = filepath.Join(dir, name)
				created, ok := generatedSnapshotTime(name)
				if action != "create" || !scheduledSnapshot(name) || !ok || !created.Equal(now) || confirm != "" {
					t.Fatalf("unexpected job %s %s", action, path)
				}
				claimed := read()
				if claimed.Pending != name || claimed.PendingRemoteOnly != (tc.mode == "remote-only") {
					t.Fatalf("wrong persisted transfer plan: %s, remote only=%v", claimed.Pending, claimed.PendingRemoteOnly)
				}
				if tc.outcome == "startup failure" {
					return errors.New(tc.outcome)
				}
				return os.WriteFile(local, []byte("ZIP"), 0600)
			}
			a.startScheduledSnapshot(read(), now.Add(-time.Minute), start)
			a.startScheduledSnapshot(read(), now, start)
			cfg := read()
			if cfg.Pending != "" {
				postSnapshotSchedule(t, a, `{"scheduleStorage":"local"}`, 409)
				snapshotSettingsMu.Lock()
				a.uploadPendingSnapshotLocked(cfg, local, func(_ context.Context, d BackupDestination, path string, size int64) (string, error) {
					if tc.mode == "local" || d.Host != "backup.example.test" || path != local || size != 3 {
						t.Errorf("wrong transfer %s %s %d", d.Host, path, size)
					}
					switch tc.outcome {
					case "verification failure":
						return "", verifyRemoteBackupSize("ftps", "/backups/"+name, "Content-Length: 2", size)
					case "replaced during transfer":
						if err := os.Rename(local, local+".old"); err != nil {
							return "", err
						}
						if err := os.WriteFile(local, []byte("new"), 0600); err != nil {
							return "", err
						}
					}
					return "/backups/" + name, verifyRemoteBackupSize("ftps", "/backups/"+name, "Content-Length: 3", size)
				})
				snapshotSettingsMu.Unlock()
			}
			a.startScheduledSnapshot(read(), now.Add(30*time.Second), start)
			cfg = read()
			if starts != 1 || cfg.Pending != "" || cfg.PendingRemoteOnly || !cfg.LastRun.Equal(now) || !strings.Contains(cfg.UploadStatus, tc.wantStatus) {
				t.Fatalf("started %d, pending %q, last run %s, status %q", starts, cfg.Pending, cfg.LastRun, cfg.UploadStatus)
			}
			expectedState := map[string]string{"success": "complete", "verification failure": "failed", "replaced during transfer": "warning", "startup failure": "failed"}[tc.outcome]
			if len(cfg.History) != 1 || !cfg.History[0].Automatic || cfg.History[0].Name != name || cfg.History[0].Storage != tc.mode || cfg.History[0].State != expectedState {
				t.Fatalf("incorrect scheduled history: %+v", cfg.History)
			}
			if _, err := os.Stat(local); (tc.wantLocal && err != nil) || (!tc.wantLocal && !os.IsNotExist(err)) {
				t.Fatalf("expected local copy=%v, stat: %v", tc.wantLocal, err)
			}
		})
	}
}

func TestSnapshotTargetIsolation(t *testing.T) {
	a := snapshotScheduleApp(t)
	const first = `{"action":"add","destination":{"name":"First","host":"first.example.test","protocol":"ftps","port":21,"username":"snap","remotePath":"/first"},"password":"first-fixture"}`
	const second = `{"action":"add","destination":{"name":"Second","host":"second.example.test","protocol":"ftps","port":21,"username":"snap","remotePath":"/second"},"password":"second-fixture"}`
	postSnapshotSchedule(t, a, first, 200)
	postSnapshotSchedule(t, a, first, 409)
	postSnapshotSchedule(t, a, second, 200)
	read := func() snapshotSettings {
		t.Helper()
		cfg, err := a.readSnapshotSettings()
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	cfg := read()
	choices := cfg.publicDestinations()
	if len(choices) != 2 || choices[0].ID == choices[1].ID {
		t.Fatal("expected two distinct snapshot destinations")
	}
	firstID, secondID := choices[0].ID, choices[1].ID
	w := httptest.NewRecorder()
	a.snapshotSettingsAPI(w, httptest.NewRequest("GET", "/api/system-snapshots/settings", nil))
	if w.Code != 200 || strings.Contains(w.Body.String(), "passwordCipher") || strings.Contains(w.Body.String(), "fixture") || !strings.Contains(w.Body.String(), secondID) {
		t.Fatal("incorrect public destination list")
	}
	postSnapshotSchedule(t, a, `{"action":"schedule","enabled":true,"cron":"0 2 * * *","scheduleStorage":"remote-only","remoteRetention":4,"destinationID":"`+secondID+`"}`, 200)
	postSnapshotSchedule(t, a, `{"action":"delete","destinationID":"`+secondID+`"}`, 409)
	cfg = read()
	if cfg.Destination.Host != "second.example.test" || cfg.RemoteRetention != 4 {
		t.Fatal("wrong scheduled destination")
	}
	edit := `{"action":"edit","destinationID":"` + firstID + `","destination":{"name":"Renamed","host":"first.example.test","protocol":"ftps","port":21,"username":"snap","remotePath":"/updated"}}`
	postSnapshotSchedule(t, a, strings.Replace(edit, "first.example", "changed.example", 1), 400)
	postSnapshotSchedule(t, a, edit, 200)
	postSnapshotSchedule(t, a, edit, 409)
	cfg = read()
	if cfg.selectRemote(firstID) {
		t.Fatal("accepted stale location")
	}
	cfg.PendingTarget = snapshotRemoteDestinationID(cfg.Additional[0])
	cfg.Pending = "litecp-system-20261230-120000.zip"
	local := filepath.Join(t.TempDir(), cfg.Pending)
	if err := os.WriteFile(local, []byte("ZIP"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.writeSnapshotSettings(cfg); err != nil {
		t.Fatal(err)
	}
	postSnapshotSchedule(t, a, second, 409)
	called := false
	snapshotSettingsMu.Lock()
	a.uploadPendingSnapshotLocked(cfg, local, func(_ context.Context, d BackupDestination, path string, size int64) (string, error) {
		called = true
		pw, err := a.system.DecryptSecret(d.PasswordCipher)
		if err != nil || pw != "first-fixture" || d.RemotePath != "/updated" {
			t.Error("manual upload used incorrect target or secret")
		}
		return "", nil
	})
	snapshotSettingsMu.Unlock()
	saved := read()
	if len(saved.History) != 1 || saved.History[0].Automatic || saved.History[0].Destination != "Renamed · first.example.test" || saved.History[0].State != "complete" {
		t.Fatalf("wrong manual upload history: %+v", saved.History)
	}
	if !called || saved.PendingTarget != "" || saved.Destination.Host != "second.example.test" || !saved.Enabled || saved.RemoteRetention != 4 {
		t.Fatal("manual upload changed schedule")
	}
	postSnapshotSchedule(t, a, `{"action":"delete","destinationID":"`+cfg.PendingTarget+`"}`, 200)
	if len(read().publicDestinations()) != 1 {
		t.Fatal("destination not removed")
	}
}
