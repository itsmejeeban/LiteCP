package main

import (
	"archive/zip"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSnapshotListUsesCreationTimeFromArchivedManifest(t *testing.T) {
	root := t.TempDir()
	name := "uploaded-and-renamed.zip"
	file, err := os.Create(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	manifest, err := archive.Create("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.WriteString(manifest, `{"format":"litecp-system-snapshot","schema":1,"createdAt":"2026-12-18T21:07:50.123456+00:00","files":{"large":"`+strings.Repeat("x", 128<<10)+`"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := file.Stat()
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, time.December, 18, 21, 7, 50, 123456000, time.UTC)
	if got := snapshotListCreatedAt(root, name, info.Size()); got == nil || !got.Equal(want) {
		t.Fatalf("creation time = %v, want %s", got, want)
	}
}

func TestSnapshotListCreationTimestampFallback(t *testing.T) {
	root := t.TempDir()
	want := time.Date(2026, time.December, 19, 10, 6, 9, 0, time.UTC)
	name := want.Format(snapshotNameTimeLayout)
	if got := snapshotListCreatedAt(root, name, 0); got == nil || !got.Equal(want) {
		t.Fatalf("filename timestamp = %v, want %s", got, want)
	}
	if got := snapshotListCreatedAt(root, "undated.zip", 0); got != nil {
		t.Fatalf("undated file showed a creation time: %v", got)
	}
}

func TestPendingSnapshotClearsOnlyWhenJobHasStopped(t *testing.T) {
	status := snapshotJobStatus{State: "running", Action: "create"}
	if ready, failure := pendingSnapshotUpload(status, "wanted.zip", false, true, nil); ready || failure != "" {
		t.Fatal("active snapshot was interrupted")
	}
	if ready, failure := pendingSnapshotUpload(status, "wanted.zip", false, false, errors.New("systemd unavailable")); ready || failure != "" {
		t.Fatal("systemd error cleared the pending snapshot")
	}
	if ready, failure := pendingSnapshotUpload(status, "wanted.zip", false, false, nil); ready || failure != snapshotInterrupted {
		t.Fatal("orphaned snapshot was left pending")
	}
	status.State, status.Result.Path = "complete", "wanted.zip"
	if ready, failure := pendingSnapshotUpload(status, "wanted.zip", true, false, nil); !ready || failure != "" {
		t.Fatal("completed snapshot was not selected for upload")
	}
}

func TestSystemSnapshotsRequireAuthentication(t *testing.T) {
	a := &App{}
	for _, path := range []string{"/api/system-snapshots/settings", "/api/system-snapshots/remote", "/api/system-snapshots", "/api/system-snapshots/upload", "/api/system-snapshots/inspect", "/api/system-snapshots/restore"} {
		w := httptest.NewRecorder()
		a.routes().ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if w.Code != 401 {
			t.Fatalf("%s got %d", path, w.Code)
		}
	}
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, httptest.NewRequest("DELETE", "/api/system-snapshots", nil))
	if w.Code != 401 {
		t.Fatalf("snapshot deletion without a session returned %d", w.Code)
	}
}

func TestSnapshotDeletionRequiresConfirmationAndSafeName(t *testing.T) {
	for _, body := range []string{`{"name":"snapshot.zip"}`, `{"name":"../snapshot.zip","confirm":true}`} {
		w := httptest.NewRecorder()
		(&App{}).deleteLocalSystemSnapshot(w, httptest.NewRequest("DELETE", "/api/system-snapshots", strings.NewReader(body)))
		if w.Code != 400 {
			t.Fatalf("invalid request returned %d: %s", w.Code, body)
		}
	}
}

func TestSnapshotDeletionRejectsPendingUpload(t *testing.T) {
	a := &App{system: &System{dataDir: t.TempDir()}}
	if err := a.writeSnapshotSettings(snapshotSettings{Pending: "snapshot.zip"}); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	a.deleteLocalSystemSnapshot(w, httptest.NewRequest("DELETE", "/api/system-snapshots", strings.NewReader(`{"name":"snapshot.zip","confirm":true}`)))
	if w.Code != 409 {
		t.Fatalf("pending upload returned %d: %s", w.Code, w.Body.String())
	}
}

func TestRemoveLocalSnapshotFileOnlyRemovesRegularFile(t *testing.T) {
	root := t.TempDir()
	chosen := filepath.Join(root, "chosen.zip")
	keep := filepath.Join(root, "keep.zip")
	for _, path := range []string{chosen, keep} {
		if err := os.WriteFile(path, []byte("snapshot fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := removeLocalSnapshotFile(chosen); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(chosen); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("selected snapshot still exists: %v", err)
	}
	if err := removeLocalSnapshotFile(chosen); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing snapshot returned %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal(err)
	}

	directory := filepath.Join(root, "directory.zip")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := removeLocalSnapshotFile(directory); !errors.Is(err, errSnapshotNotRegular) {
		t.Fatalf("snapshot directory returned %v", err)
	}

	t.Run("symlink", func(t *testing.T) {
		link := filepath.Join(root, "link.zip")
		if err := os.Symlink(keep, link); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if err := removeLocalSnapshotFile(link); !errors.Is(err, errSnapshotNotRegular) {
			t.Fatalf("snapshot symlink returned %v", err)
		}
		if _, err := os.Stat(keep); err != nil {
			t.Fatal(err)
		}
	})
}
func TestSnapshotPathsCannotEscape(t *testing.T) {
	for _, name := range []string{"../x.zip", "/etc/secret.zip", "x\\y.zip", "", "x.tar", "x.zip\n"} {
		if _, err := snapshotPath(name); err == nil {
			t.Fatalf("accepted %q", name)
		}
	}
	if _, err := snapshotPath("uploaded-abc.zip"); err != nil {
		t.Fatal(err)
	}
}
