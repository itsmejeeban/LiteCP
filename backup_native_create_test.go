package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestNativeBackupCreationIncludesPrivateFilesAndAllDatabaseDumps(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("native backup creation requires Linux directory-descriptor checks")
	}
	home := t.TempDir()
	public := filepath.Join(home, "public_html")
	privateData := bytes.Repeat([]byte("private application data that must be restored\n"), 180000)
	fixtures := map[string][]byte{
		"public_html/index.php":                  []byte("<?php echo 'public';"),
		"application/.env":                       []byte("APP_ENV=testing"),
		"application/storage/campaigns/data.bin": privateData,
		"backups/scheduled/old.tar.gz":           []byte("retained old backup"),
	}
	var expectedFiles int64
	for name, data := range fixtures {
		path := filepath.Join(home, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(name, "backups/") {
			expectedFiles += int64(len(data))
		}
	}
	site := Site{ID: "fixture", Domain: "fixture.example", Root: public, Database: "primary_db"}
	databases := []ManagedDatabase{{SiteID: site.ID, Name: "primary_db"}, {SiteID: site.ID, Name: "secondary_db"}, {SiteID: "other", Name: "unrelated_db"}}
	var dumped []string
	var expectedSQL int64
	dump := func(_ context.Context, name, destination string) error {
		dumped = append(dumped, name)
		data := []byte("-- verified dump for " + name + "\nCREATE TABLE fixture (id INT);\n")
		expectedSQL += int64(len(data))
		return os.WriteFile(destination, data, 0600)
	}
	path := filepath.Join(t.TempDir(), "backup.tar.gz")
	backup, err := publishNativeWebsiteBackup(context.Background(), site, databases, Backup{Path: path}, home, dump)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(dumped, []string{"primary_db", "secondary_db"}) || backup.Status != "complete" || backup.Scope != "website-home" || backup.FileBytes == nil || *backup.FileBytes != expectedFiles || backup.DatabaseDumpBytes == nil || *backup.DatabaseDumpBytes != expectedSQL {
		t.Fatalf("incomplete creation: %+v, databases=%v", backup, dumped)
	}
	if backup.Size >= expectedFiles/10 {
		t.Fatal("fixture should demonstrate large compression without data loss", backup.Size, expectedFiles)
	}
	input, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	stage := t.TempDir()
	preview, err := stageNativeBackup(context.Background(), input, stage, 32<<20, func(context.Context, string) (int64, error) { return 2 << 30, nil })
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(preview.Databases, []string{"databases/primary_db.sql", "databases/secondary_db.sql"}) {
		t.Fatal(preview.Databases)
	}
	for source, data := range fixtures {
		if strings.HasPrefix(source, "backups/") {
			continue
		}
		relative := "home/" + source
		if strings.HasPrefix(source, "public_html/") {
			relative = source
		}
		restored, err := os.ReadFile(filepath.Join(stage, "files", filepath.FromSlash(relative)))
		if err != nil || sha256.Sum256(restored) != sha256.Sum256(data) {
			t.Fatalf("file differs after restore staging: %s (%v)", source, err)
		}
	}
	for _, name := range dumped {
		if _, err := os.Stat(filepath.Join(stage, "files", "databases", name+".sql")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNativeBackupDumpFailureNeverPublishesCompleteArchive(t *testing.T) {
	public := t.TempDir()
	if err := os.WriteFile(filepath.Join(public, "index.html"), []byte("keep website"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "failed-backup.tar.gz")
	result, err := publishNativeWebsiteBackup(context.Background(), Site{ID: "fixture", Root: public, Database: "primary_db"}, nil, Backup{Path: path}, "", func(_ context.Context, _ string, destination string) error {
		if err := os.WriteFile(destination, []byte("partial SQL"), 0600); err != nil {
			return err
		}
		return errors.New("export failed")
	})
	if err == nil || result.Status == "complete" {
		t.Fatal("failed dump reported complete", result, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("partial archive was published", err)
	}
	data, err := os.ReadFile(filepath.Join(public, "index.html"))
	if err != nil || string(data) != "keep website" {
		t.Fatal("source website changed", err)
	}
}

// Arm the mutation when the walk selects the file. The next cancellation
// check is in migrationContextReader, after the archive header has been sized.
type nativeBackupReadContext struct {
	context.Context
	beforeRead func()
}

func (c *nativeBackupReadContext) Err() error {
	if change := c.beforeRead; change != nil {
		c.beforeRead = nil
		change()
	}
	return c.Context.Err()
}

func captureChangingBackupFile(t *testing.T, home, dest, name string, change func(string) error) (int64, error) {
	t.Helper()
	ctx := &nativeBackupReadContext{Context: context.Background()}
	changed := false
	size, err := writeNativeBackupTree(ctx, home, dest, func(relative string) bool {
		if relative == name {
			ctx.beforeRead = func() {
				if err := change(filepath.Join(home, filepath.FromSlash(name))); err != nil {
					t.Fatal(err)
				}
				changed = true
			}
		}
		return excludedNativeHomeCapturePath(relative)
	})
	if !changed {
		t.Fatalf("did not exercise a concurrent change to %s: %v", name, err)
	}
	return size, err
}

func appendBackupLogLine(path string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	if _, err := f.WriteString("next job\n"); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func TestNativeBackupRejectsOtherConcurrentChanges(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(string) error
	}{
		{"app/.env", appendBackupLogLine},
		{"app/storage/logs/data.sqlite", appendBackupLogLine},
		{"app/exports/records.log", appendBackupLogLine},
		{"app/storage/logs/truncated.log", func(path string) error { return os.Truncate(path, 1) }},
		{"app/storage/logs/rewritten.log", func(path string) error {
			if err := os.WriteFile(path, []byte("new"), 0600); err != nil {
				return err
			}
			at := time.Unix(1600000000, 0)
			return os.Chtimes(path, at, at)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			path := filepath.Join(home, filepath.FromSlash(test.name))
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			_, err := captureChangingBackupFile(t, home, filepath.Join(t.TempDir(), "home.tar.gz"), test.name, test.change)
			if err == nil || !strings.Contains(err.Error(), test.name) {
				t.Fatalf("unsafe change was not reported: %v", err)
			}
		})
	}
}

func TestNativeBackupRoundTripShowsActualFileCoverage(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	public := filepath.Join(home, "public_html")
	parts := t.TempDir()
	body := strings.Repeat("compressible website data\n", 8192)
	private := "private application settings"
	const logPath = "application/storage/logs/scheduler.log"
	const originalLog = "finished job\n"
	for path, data := range map[string]string{
		logPath:                                  originalLog,
		"public_html/index.php":                  body,
		"application/config.ini":                 private,
		"backups/scheduled/previous.tar.gz":      "previous archive",
		".auto-migration-abc-previous/index.php": "previous restore",
		".litecp-write-abcdef1234567890/part":    "partial upload",
		".trash/old.txt":                         "trash",
		"logs/large.log":                         "log",
	} {
		destination := filepath.Join(home, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(destination, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	files, err := writeNativeBackupTree(ctx, public, filepath.Join(parts, "website.tar.gz"), nil)
	if err != nil {
		t.Fatal(err)
	}
	extras, err := captureChangingBackupFile(t, home, filepath.Join(parts, "home.tar.gz"), logPath, appendBackupLogLine)
	if err != nil || files != int64(len(body)) || extras != int64(len(private)+len(originalLog)) {
		t.Fatalf("source counts are wrong: %d + %d, %v", files, extras, err)
	}
	if data, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(logPath))); err != nil || string(data) != originalLog+"next job\n" {
		t.Fatalf("source log lost an appended line: %q, %v", data, err)
	}
	sqlDir := filepath.Join(parts, "databases")
	if err := os.Mkdir(sqlDir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"primary.sql", "secondary.sql"} {
		if err := os.WriteFile(filepath.Join(sqlDir, name), []byte("SELECT 1;"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	archivePath := filepath.Join(t.TempDir(), "backup.tar.gz")
	if _, err := writeNativeBackupTree(ctx, parts, archivePath, nil); err != nil {
		t.Fatal(err)
	}
	input, err := os.Open(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || info.Size() >= files+extras {
		t.Fatalf("expected a smaller compressed archive, %v", err)
	}
	stage := t.TempDir()
	preview, err := stageNativeBackup(ctx, input, stage, 1<<20, func(context.Context, string) (int64, error) {
		return 2 << 30, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(preview.Databases, []string{"databases/primary.sql", "databases/secondary.sql"}) ||
		!reflect.DeepEqual(preview.Roots, []string{"public_html"}) || !preview.HasPrivateFiles || preview.Bytes != files+extras+18 {
		t.Fatalf("incorrect restore contents: %+v", preview)
	}
	for path, want := range map[string]string{"public_html/index.php": body, "home/application/config.ini": private, "home/" + logPath: originalLog} {
		data, err := os.ReadFile(filepath.Join(stage, "files", filepath.FromSlash(path)))
		if err != nil || string(data) != want {
			t.Fatalf("staged file %s differs: %v", path, err)
		}
	}
}

func TestNativeBackupDatabaseNamesIncludeOnlyLinkedSchemas(t *testing.T) {
	site := Site{ID: "fixture", Database: "first_db"}
	names, err := backupDatabaseNames(site, []ManagedDatabase{
		{SiteID: "fixture", Name: "first_db"},
		{SiteID: "fixture", Name: "second_db"},
		{SiteID: "other", Name: "outside_db"},
	})
	if err != nil || !reflect.DeepEqual(names, []string{"first_db", "second_db"}) {
		t.Fatalf("wrong backup scope: %v, %v", names, err)
	}
}
