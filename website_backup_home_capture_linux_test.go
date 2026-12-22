//go:build linux

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestHostingWebsiteBackupCapturesOnlyAssignedPrivateAndOperationalFiles(t *testing.T) {
	home := newHostingHomeMutationFixture(t)
	uid, gid := hostingHomeFixtureUID, hostingHomeFixtureGID
	makeOwned := func(relative string) string {
		t.Helper()
		name := writeWebsiteBackupCaptureFixture(t, home, relative, "fixture")
		if err := os.Chown(name, uid, gid); err != nil {
			t.Fatal(err)
		}
		return name
	}
	makeOwned(".env")
	makeOwned("public_html/index.php")
	makeOwned("public_ftp/document.txt")
	makeOwned("tmp/session")
	makeOwned("private/settings.php")
	makeOwned("ssl/private.key")
	for _, relative := range []string{"tmp", "public_ftp"} {
		if err := os.Chown(filepath.Join(home, relative), uid, gid); err != nil {
			t.Fatal(err)
		}
	}
	writeWebsiteBackupCaptureFixture(t, home, "private/foreign-owner.txt", "another owner")
	writeWebsiteBackupCaptureFixture(t, home, "logs/access.log", "request")
	writeWebsiteBackupCaptureFixture(t, home, ".trash/admin-entry/payload", "administrative entry")
	if err := os.Symlink(filepath.Join(home, "ssl", "private.key"), filepath.Join(home, "private", "linked.key")); err != nil {
		t.Fatal(err)
	}
	for id, siteID := range map[string]string{"included": "site-1", "different-site": "site-2"} {
		item := TrashEntry{ID: id, SiteID: siteID, Type: "file", OriginalPath: "private/deleted.txt"}
		wire, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		writeWebsiteBackupCaptureFixture(t, home, ".trash/hosting-files/"+id+"/metadata.json", string(wire))
		makeOwned(".trash/hosting-files/" + id + "/payload")
	}
	destination := t.TempDir()
	privateArchive := filepath.Join(destination, "home.zip")
	opsArchive := filepath.Join(destination, "operations.zip")
	private, err := zipWebsiteBackupHome(context.Background(), home, privateArchive, uid)
	if err != nil || private.Skipped != 2 {
		t.Fatalf("private capture %+v, %v", private, err)
	}
	operations, err := zipWebsiteBackupOperations(context.Background(), home, opsArchive, uid, "site-1")
	if err != nil || operations.Skipped != 1 {
		t.Fatalf("operations capture %+v, %v", operations, err)
	}
	assertWebsiteBackupZIPFiles(t, privateArchive, []string{"home/.env", "home/public_ftp/document.txt", "home/private/settings.php"})
	assertWebsiteBackupZIPFiles(t, opsArchive, []string{"operations/logs/access.log", "operations/tmp/session", "operations/.trash/hosting-files/included/metadata.json", "operations/.trash/hosting-files/included/payload"})
}
