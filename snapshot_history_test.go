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
