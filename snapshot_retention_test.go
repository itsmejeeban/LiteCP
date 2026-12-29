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

func TestSnapshotRetentionSettings(t *testing.T) {
	a := snapshotScheduleApp(t)
	check := func(local, remote int) {
		t.Helper()
		w := httptest.NewRecorder()
		a.snapshotSettingsAPI(w, httptest.NewRequest("GET", "/api/system-snapshots/settings", nil))
		var cfg struct{ LocalRetention, RemoteRetention *int }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &cfg) != nil || cfg.LocalRetention == nil || cfg.RemoteRetention == nil || *cfg.LocalRetention != local || *cfg.RemoteRetention != remote {
			t.Fatalf("want retention %d/%d, got %s", local, remote, w.Body.String())
		}
	}
	check(0, 0)
	postSnapshotSchedule(t, a, `{"localRetention":2,"remoteRetention":7,"scheduleStorage":"local"}`, 200)
	postSnapshotSchedule(t, a, `{"enabled":true,"cron":"0 2 * * *"}`, 200)
	check(2, 7)
	for _, body := range []string{`{"localRetention":-1}`, `{"remoteRetention":10001}`, `{"localRetention":1.5}`, `{"remoteRetention":"2"}`} {
		postSnapshotSchedule(t, a, body, 400)
	}
	check(2, 7)
	postSnapshotSchedule(t, a, `{"remoteRetention":0}`, 200)
	check(2, 0)
}

func newRetentionCopy(t *testing.T, dir string) scheduledSnapshotCopy {
	t.Helper()
	// Same timestamp for all runs, so ordering must use successful completion.
	name, err := scheduledSnapshotName(time.Date(2026, 12, 30, 1, 2, 3, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("ZIP"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return scheduledSnapshotCopy{name, info.Size(), info.ModTime().UTC()}
}

func TestSnapshotRetentionLocalOnlyPrunesTrackedCopies(t *testing.T) {
	dir := t.TempDir()
	add := func(limit, want int) string {
		t.Helper()
		item := newRetentionCopy(t, dir)
		if n, err := retainLocalSnapshots(dir, item, limit); err != nil || n != want {
			t.Fatalf("removed %d, want %d: %v", n, want, err)
		}
		return filepath.Join(dir, item.Name)
	}
	expired := add(0, 0)
	keep := add(0, 0)
	missing := add(0, 0)
	changed := add(0, 0)
	if err := os.Remove(missing); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(changed, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, newRetentionCopy(t, dir).Name)
	latest := add(2, 1)
	if _, err := os.Lstat(expired); !os.IsNotExist(err) {
		t.Fatalf("expired copy still present: %v", err)
	}
	for _, path := range []string{keep, changed, other, latest} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSnapshotRetentionExcludesManualAndFailedTransfers(t *testing.T) {
	a := snapshotScheduleApp(t)
	dir := t.TempDir()
	first := newRetentionCopy(t, dir)
	if _, err := retainLocalSnapshots(dir, first, 0); err != nil {
		t.Fatal(err)
	}
	manual := time.Now().UTC().Format(snapshotNameTimeLayout)
	if err := os.WriteFile(filepath.Join(dir, manual), []byte("ZIP"), 0600); err != nil {
		t.Fatal(err)
	}
	failed := newRetentionCopy(t, dir).Name
	run := func(mode, name string, transferErr error) {
		t.Helper()
		cfg := snapshotSettings{ScheduleStorage: mode, Pending: name, LocalRetention: 1, RemoteRetention: 1, Destination: snapshotDeleteDestination()}
		called := false
		snapshotSettingsMu.Lock()
		defer snapshotSettingsMu.Unlock()
		a.uploadPendingSnapshotLocked(cfg, filepath.Join(dir, name), func(context.Context, BackupDestination, string, int64) (string, error) {
			called = true
			return "", transferErr
		})
		if called != (name == manual || mode == "remote") {
			t.Fatalf("unexpected transfer state for %s", name)
		}
	}
	// Manual remote uploads are independent of the local-only schedule.
	run("local", manual, nil)
	run("remote", failed, errors.New("verification failed"))
	if _, err := os.Stat(filepath.Join(dir, first.Name)); err != nil {
		t.Fatal(err)
	}
	latest := newRetentionCopy(t, dir)
	run("local", latest.Name, nil)
	if _, err := os.Stat(filepath.Join(dir, first.Name)); !os.IsNotExist(err) {
		t.Fatal("expected earlier scheduled copy to expire")
	}
	for _, name := range []string{manual, failed, latest.Name} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSnapshotRetentionRejectsCorruptOrUnsafeHistory(t *testing.T) {
	dir := t.TempDir()
	latest := newRetentionCopy(t, dir)
	manual := time.Now().UTC().Format(snapshotNameTimeLayout)
	if err := os.WriteFile(filepath.Join(dir, manual), []byte("ZIP"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{manual, "../" + latest.Name, "upload-123.zip", "litecp-system-20261399-900000-auto-123456789012.zip"} {
		bad := latest
		bad.Name = name
		raw, err := json.Marshal([]scheduledSnapshotCopy{bad})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".scheduled-local.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
		if n, err := retainLocalSnapshots(dir, latest, 1); err == nil || n != 0 {
			t.Fatalf("accepted %q: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, manual)); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotRetentionOldestFirstOnInterruption(t *testing.T) {
	copies := []scheduledSnapshotCopy{{Name: "latest"}, {Name: "missing"}, {Name: "keep"}, {Name: "old"}, {Name: "oldest"}}
	var attempts []string
	_, removed, err := pruneScheduledCopies(copies, 2, func(item scheduledSnapshotCopy) (bool, error) {
		return item.Name != "missing", nil
	}, func(item scheduledSnapshotCopy) error {
		attempts = append(attempts, item.Name)
		if item.Name == "old" {
			return context.DeadlineExceeded
		}
		return nil
	})
	if removed != 1 || !errors.Is(err, context.DeadlineExceeded) || strings.Join(attempts, ",") != "oldest,old" {
		t.Fatalf("removed %d, attempts %v, err %v", removed, attempts, err)
	}
}

func TestSnapshotRetentionRemoteScopeAndRetry(t *testing.T) {
	dir := t.TempDir()
	d := snapshotDeleteDestination()
	other := d
	other.RemotePath += "/archive"
	first, second, latest, foreign := newRetentionCopy(t, dir), newRetentionCopy(t, dir), newRetentionCopy(t, dir), newRetentionCopy(t, dir)
	names := []string{first.Name, second.Name, foreign.Name, "litecp-system-20261220-020000.zip"}
	var scanned int
	scan := func(_ context.Context, dest BackupDestination) ([]string, error) {
		scanned++
		if dest.RemotePath != d.RemotePath {
			t.Fatal("wrong destination")
		}
		return names, nil
	}
	var calls []string
	failStat := true
	op := func(_ context.Context, dest *BackupDestination, b Backup, action, local string) error {
		if *dest != d || !strings.HasSuffix(b.RemotePath, d.RemotePath+"/"+first.Name) || b.Path != first.Name || b.Size != first.Size || local != "" {
			t.Fatalf("unsafe target: %#v", b)
		}
		calls = append(calls, action)
		if failStat {
			return errors.New("size mismatch")
		}
		return nil
	}
	apply := func(dest BackupDestination, item scheduledSnapshotCopy, limit, want int, fail bool) {
		t.Helper()
		n, err := retainRemoteSnapshots(context.Background(), dir, item, limit, dest, scan, op)
		if n != want || (err != nil) != fail {
			t.Fatalf("removed %d, expected %d, error %v", n, want, err)
		}
	}
	apply(d, first, 0, 0, false)
	apply(d, second, 0, 0, false)
	apply(other, latest, 1, 0, false)
	if scanned != 0 {
		t.Fatal("unexpected remote scan")
	}
	apply(d, latest, 2, 0, true) // The newest ZIP is missing from this listing.
	if len(calls) != 0 {
		t.Fatal("must not delete before latest is visible")
	}
	names = append(names, latest.Name)
	apply(d, latest, 2, 0, true)
	failStat = false
	apply(d, latest, 2, 1, false)
	apply(d, latest, 2, 0, false) // Replaying this job must not consume a second slot.
	if strings.Join(calls, ",") != "stat,stat,remove" {
		t.Fatalf("remote actions %v", calls)
	}
}
