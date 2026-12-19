package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebsiteBackupsMovedOutsideRemovedHome(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "website")
	source := filepath.Join(home, "backups")
	target := filepath.Join(root, "retained", "backups")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "backup.zip"), []byte("preserve backup bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := moveWebsiteBackupsToSafety(source, target); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(target, "backup.zip"))
	if err != nil || string(data) != "preserve backup bytes" {
		t.Fatal("backup was not preserved", err)
	}
	if _, err = os.Stat(source); !os.IsNotExist(err) {
		t.Fatal("backup source was not moved")
	}
}
func TestWebsiteBackupsMergeIntoRetainedFolderAndCanRetry(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	target := filepath.Join(root, "retained")
	for _, dir := range []string{source, target} {
		if err := os.MkdirAll(filepath.Join(dir, "scheduled"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		filepath.Join(source, "scheduled", "new.tar.gz"):  "new backup",
		filepath.Join(target, "scheduled", "old.tar.gz"):  "already retained",
		filepath.Join(source, "scheduled", "same.tar.gz"): "verified duplicate",
		filepath.Join(target, "scheduled", "same.tar.gz"): "verified duplicate",
	} {
		if err := os.WriteFile(name, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := moveWebsiteBackupsToSafety(source, target); err != nil {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	for name, want := range map[string]string{"new.tar.gz": "new backup", "old.tar.gz": "already retained", "same.tar.gz": "verified duplicate"} {
		bytes, err := os.ReadFile(filepath.Join(target, "scheduled", name))
		if err != nil || string(bytes) != want {
			t.Fatalf("retained %s: %q, %v", name, bytes, err)
		}
	}
	if _, err := os.Stat(filepath.Join(source, "scheduled", "new.tar.gz")); err != nil {
		t.Fatal("source backup was removed before website termination", err)
	}
}

func TestWebsiteBackupsKeepBothFilesWhenSamePathHasDifferentBytes(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	target := filepath.Join(root, "retained")
	const backup = "backup.tar.gz"
	for dir, content := range map[string]string{source: "current", target: "archive"} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, backup), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := moveWebsiteBackupsToSafety(source, target); err == nil || !strings.Contains(err.Error(), backup) {
		t.Fatalf("conflicting backup failed to report the path: %v", err)
	}
	for dir, want := range map[string]string{source: "current", target: "archive"} {
		contents, err := os.ReadFile(filepath.Join(dir, backup))
		if err != nil || string(contents) != want {
			t.Fatalf("backup data changed: %q, %v", contents, err)
		}
	}
}

func TestWebsiteBackupMergeRejectsLinkedRetainedSubdirectory(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	target := filepath.Join(root, "retained")
	outside := filepath.Join(root, "outside")
	for _, directory := range []string{filepath.Join(source, "manual"), target, outside} {
		if err := os.MkdirAll(directory, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(target, "manual")); err != nil {
		t.Skip("symlinks unavailable")
	}
	if err := os.WriteFile(filepath.Join(source, "manual", "backup.zip"), []byte("backup"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := moveWebsiteBackupsToSafety(source, target); err == nil {
		t.Fatal("existing retained symlink was accepted")
	}
	if _, err := os.Stat(filepath.Join(outside, "backup.zip")); !os.IsNotExist(err) {
		t.Fatalf("backup was copied through a symlink: %v", err)
	}
}

func TestWebsiteBackupHistoryRecoversAfterDirectoryWasMoved(t *testing.T) {
	root := t.TempDir()
	store, err := OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(root, "missing-source")
	target := filepath.Join(root, "retained")
	retained := filepath.Join(target, "scheduled", "backup.tar.gz")
	if err := os.MkdirAll(filepath.Dir(retained), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(retained, []byte("backup"), 0600); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(source, "scheduled", "backup.tar.gz")
	store.cfg.Backups = []Backup{
		{ID: "mine", SiteID: "site", Path: original, Size: 6, RemotePath: "/remote/backup.tar.gz"},
		{ID: "other", SiteID: "another-site", Path: original},
	}
	app := &App{store: store}
	if err := app.retainWebsiteBackupRepository("site", source, target); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	saved := reopened.PublicState().Backups
	if len(saved) != 2 || saved[0].Path != retained || saved[0].RemotePath != "/remote/backup.tar.gz" || saved[1].Path != original {
		t.Fatalf("unexpected saved backup paths: %+v", saved)
	}
}
func TestRetainedScheduledBackupPaths(t *testing.T) {
	if !validScheduledBackupPath("/var/backups/litecp/retained-websites/site-123/backups/scheduled/backup.tar.gz") {
		t.Fatal("retained path rejected")
	}
	if validScheduledBackupPath("/var/backups/litecp/retained-websites/site-123/public_html/backup.tar.gz") {
		t.Fatal("unmanaged path accepted")
	}
}

func TestCrossFilesystemBackupCopyPreservesSource(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	target := filepath.Join(root, "target")
	if err := os.MkdirAll(filepath.Join(source, "manual"), 0700); err != nil {
		t.Fatal(err)
	}
	original := []byte("verified backup content")
	if err := os.WriteFile(filepath.Join(source, "manual", "backup.zip"), original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := copyRetainedBackupTree(source, target); err != nil {
		t.Fatal(err)
	}
	for _, base := range []string{source, target} {
		data, err := os.ReadFile(filepath.Join(base, "manual", "backup.zip"))
		if err != nil || string(data) != string(original) {
			t.Fatal("backup not preserved", err)
		}
	}
	if err := copyRetainedBackupTree(source, target); err == nil {
		t.Fatal("existing target overwritten")
	}
}
func TestCrossFilesystemBackupCopyRejectsSymlinks(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, filepath.Join(source, "link")); err != nil {
		t.Skip("symlinks unavailable")
	}
	if err := copyRetainedBackupTree(source, filepath.Join(root, "target")); err == nil {
		t.Fatal("symlink followed")
	}
}
