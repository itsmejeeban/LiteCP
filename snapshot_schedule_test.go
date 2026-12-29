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
	saved := BackupDestination{
		ID: "storage", Name: "Saved storage", Protocol: "ftps", Host: "backup.example.test",
		Port: 21, Username: "snapshot", RemotePath: "/backups", PasswordCipher: "private-ciphertext",
	}
	a.store.cfg.BackupDestinations = []BackupDestination{saved}
	read := func(want string) {
		t.Helper()
		w := httptest.NewRecorder()
		a.snapshotSettingsAPI(w, httptest.NewRequest("GET", "/api/system-snapshots/settings", nil))
		var cfg snapshotSettings
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &cfg) != nil || cfg.ScheduleStorage != want || strings.Contains(w.Body.String(), saved.PasswordCipher) {
			t.Fatalf("expected %s schedule, got %d: %s", want, w.Code, w.Body.String())
		}
	}
	read("local")
	for _, mode := range []string{"remote", "remote-only", "other"} {
		postSnapshotSchedule(t, a, `{"enabled":true,"cron":"0 2 * * *","scheduleStorage":"`+mode+`"}`, 400)
	}
	postSnapshotSchedule(t, a, `{"enabled":false,"scheduleStorage":"other"}`, 400)
	postSnapshotSchedule(t, a, `{"enabled":true,"cron":"0 2 * * *","scheduleStorage":"local"}`, 200)
	postSnapshotSchedule(t, a, `{"useSavedDestination":"storage"}`, 200)
	read("local")
	// The pre-upgrade schedule kept both copies when it had a destination.
	old := `{"enabled":true,"cron":"0 2 * * *","destination":{"host":"old.example.test"}}`
	if err := os.WriteFile(filepath.Join(a.system.dataDir, "snapshot-settings.json"), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	read("remote")
	postSnapshotSchedule(t, a, `{"useSavedDestination":"storage"}`, 200)
	read("remote")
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
			if _, err := os.Stat(local); (tc.wantLocal && err != nil) || (!tc.wantLocal && !os.IsNotExist(err)) {
				t.Fatalf("expected local copy=%v, stat: %v", tc.wantLocal, err)
			}
		})
	}
}
