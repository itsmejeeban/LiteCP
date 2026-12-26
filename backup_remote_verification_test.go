package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Exercise publication and cleanup through the shared upload path. A successful
// transfer alone must not authorize deleting the local archive.
func TestRemoteBackupRequiresVerifiedUpload(t *testing.T) {
	system := &System{dataDir: t.TempDir()}
	destination := BackupDestination{
		ID: "fixture", Name: "Test", Protocol: backblazeProtocol, Host: "s3.us-west-004.backblazeb2.com",
		Bucket: "fixture-test", Port: 443, Username: "fixture", RemotePath: "/test",
	}
	var err error
	destination.PasswordCipher, err = system.EncryptSecret("test-secret")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	archive := filepath.Join(dir, "website.zip")
	if err := os.WriteFile(archive, []byte("123456"), 0600); err != nil {
		t.Fatal(err)
	}
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	length := "5"
	http.DefaultTransport = releaseTestTransport(func(req *http.Request) (*http.Response, error) {
		headers := make(http.Header)
		switch req.Method {
		case http.MethodPut:
			headers.Set("x-amz-version-id", "fixture-version")
		case http.MethodHead:
			if req.URL.Query().Get("versionId") != "fixture-version" {
				t.Fatal("verified a different object")
			}
			headers.Set("Content-Length", length)
		default:
			t.Fatalf("unexpected request %s", req.Method)
		}
		return &http.Response{StatusCode: 200, Header: headers, Request: req, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	remote, err := system.uploadVerifiedBackup(context.Background(), destination, archive, 6)
	if err == nil || !strings.Contains(err.Error(), "verification failed") || remote != "" {
		t.Fatalf("unexpected outcome for truncated archive: %q %v", remote, err)
	}
	finishSnapshotUpload(archive, true, err, os.Remove)
	if data, err := os.ReadFile(archive); err != nil || string(data) != "123456" {
		t.Fatalf("lost local copy after truncation: %v", err)
	}
	length = "6"
	remote, err = system.uploadVerifiedBackup(context.Background(), destination, archive, 6)
	if err != nil || remote == "" {
		t.Fatalf("retry with verified upload failed: %q %v", remote, err)
	}
	finishSnapshotUpload(archive, true, err, os.Remove)
	if _, err := os.Stat(archive); !os.IsNotExist(err) {
		t.Fatalf("verified remote-only ZIP was not cleaned up: %v", err)
	}
}

func TestRemoteBackupSizeVerification(t *testing.T) {
	const remote = "/backup folder/daily.zip"
	const size = int64(5 << 30)
	const listing = "-rw-------    1 1001     1001     5368709120 Dec  6 09:30 "
	for _, protocol := range []string{"ftp", "ftps", "sftp"} {
		t.Run(protocol, func(t *testing.T) {
			good := "Last-Modified: Fri, 01 May 2026 20:30:00 GMT\r\nContent-Length: 5368709120\r\nAccept-ranges: bytes\r\n"
			if protocol == "sftp" {
				good = "sftp> ls -ln \"" + remote + "\"\n" + listing + remote + "\n"
			}
			if err := verifyRemoteBackupSize(protocol, remote, good, size); err != nil {
				t.Fatal(err)
			}
			for _, bad := range []string{"", "unavailable", good + good,
				strings.ReplaceAll(good, "5368709120", "5368709119"),
				strings.ReplaceAll(good, "5368709120", "UNKNOWN"),
				strings.ReplaceAll(good, "5368709120", "5368709121")} {
				err := verifyRemoteBackupSize(protocol, remote, bad, size)
				if err == nil {
					t.Fatalf("accepted unverified %s size from %q", protocol, bad)
				}
				status := finishSnapshotUpload("daily.zip", true, err, func(string) error {
					t.Fatal("removed local snapshot after verification error")
					return nil
				})
				if !strings.Contains(status, "retained") {
					t.Fatal(status)
				}
			}
		})
	}
	for _, bad := range []string{listing + "another.zip", "d" + listing[1:] + remote, "l" + listing[1:] + remote} {
		if verifyRemoteBackupSize("sftp", remote, bad, size) == nil {
			t.Fatalf("accepted invalid listing %q", bad)
		}
	}
}

func TestBackupSFTPHostKeyCleanup(t *testing.T) {
	dir := t.TempDir()
	for _, wantErr := range []error{nil, errors.New("connection interrupted")} {
		const key = "synthetic host key"
		_, err := withBackupSFTPHostKey(dir, key, func(filename string) (string, error) {
			data, err := os.ReadFile(filename)
			if err != nil || string(data) != key || filepath.Base(filename) != "known_hosts" {
				t.Fatalf("temporary host key unavailable: %q, %v", data, err)
			}
			return "", wantErr
		})
		if !errors.Is(err, wantErr) {
			t.Fatal(err)
		}
		files, err := os.ReadDir(dir)
		if err != nil || len(files) > 0 {
			t.Fatalf("temporary data remained after operation: %v %v", files, err)
		}
	}
}

func TestScheduledBackupRetentionKeepsRemoteHistory(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	schedule := BackupSchedule{ID: "daily", Keep: 1}
	store.cfg.Backups = []Backup{
		{ID: "remote", ScheduleID: "daily", SiteID: "site", Status: "complete", RemotePath: "/a", Path: "a.tar.gz"},
		{ID: "new", ScheduleID: "daily", SiteID: "site", Status: "complete", Path: "b.tar.gz"},
		{ID: "remote2", ScheduleID: "daily", SiteID: "site", Status: "complete", RemotePath: "/c", Path: "c.tar.gz"},
		{ID: "both", ScheduleID: "daily", SiteID: "site", Status: "complete", RemotePath: "/d", Path: "d.tar.gz"},
		{ID: "old", ScheduleID: "daily", SiteID: "site", Status: "complete", Path: "e.tar.gz"},
		{ID: "other", ScheduleID: "daily", SiteID: "elsewhere", Status: "complete"},
		{ID: "other-schedule", ScheduleID: "weekly", SiteID: "site", Status: "complete"},
		{ID: "retry", ScheduleID: "daily", SiteID: "site", Status: "remote failed"},
	}
	original := append([]Backup{}, store.cfg.Backups...)
	local := func(b Backup) bool { return b.ID != "remote" && b.ID != "remote2" }
	var removed []string
	remove := func(b Backup) error { removed = append(removed, b.ID); return nil }
	if err := store.pruneScheduledLocalBackups(BackupSchedule{ID: "daily"}, "site", local, remove); err != nil || len(removed) != 0 {
		t.Fatalf("unlimited retention pruned files: %v %v", removed, err)
	}
	if err := store.pruneScheduledLocalBackups(schedule, "site", local, remove); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(removed, []string{"both", "old"}) {
		t.Fatal(removed)
	}
	want := append(original[:4], original[5:]...)
	if !reflect.DeepEqual(store.cfg.Backups, want) {
		t.Fatalf("lost remote or unrelated records: %+v", store.cfg.Backups)
	}
}
