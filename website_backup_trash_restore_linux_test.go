//go:build linux

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func writeBackupTrashFixture(t *testing.T, root, namespace, id, siteID, domain, body string, directory bool) {
	t.Helper()
	path := filepath.Join(root, namespace, id)
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(path, "payload")
	kind := "file"
	if directory {
		kind = "directory"
		if err := os.Mkdir(payload, 0700); err != nil {
			t.Fatal(err)
		}
		payload = filepath.Join(payload, "file.txt")
	}
	if err := os.WriteFile(payload, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	entry := TrashEntry{ID: id, SiteID: siteID, Domain: domain, Type: kind, OriginalPath: "data.txt", Size: int64(len(body))}
	data, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "metadata.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestWebsiteBackupTrashRestoresHostingEntriesWithoutReplacement(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root to verify restored website ownership")
	}
	ctx := context.Background()
	sourcePath, destinationPath := t.TempDir(), t.TempDir()
	manifest := websiteBackupManifest{SiteID: "source-site", Domain: "example.test", Hosting: true}
	site := Site{ID: "restored-site", Domain: "example.test", RuntimeUID: 1800012345, RuntimeGID: 1800012346}
	ids := map[string]string{"hosting-home": "home_0123456789abcdef", "hosting-files": "legacy123"}
	for ns, id := range ids {
		writeBackupTrashFixture(t, sourcePath, ns, id, manifest.SiteID, "previous.example.test", ns, ns == "hosting-home")
	}
	source, err := openWebsiteBackupRoot(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	destination, err := openSecureRoot(destinationPath)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(destination)
	records, err := inspectWebsiteBackupTrash(ctx, source, manifest, true)
	if err != nil || len(records) != len(ids) {
		t.Fatalf("inspection = %v, %v", records, err)
	}
	for _, record := range records {
		if ok, err := restoreWebsiteBackupTrashRecord(ctx, source, destination, site, record); err != nil || !ok {
			t.Fatalf("restore %s = %v, %v", record.entry.ID, ok, err)
		}
		saved := filepath.Join(destinationPath, record.namespace, record.entry.ID)
		content, err := os.ReadFile(filepath.Join(saved, "metadata.json"))
		var entry TrashEntry
		if err != nil || json.Unmarshal(content, &entry) != nil || entry.SiteID != site.ID || entry.Domain != site.Domain {
			t.Fatalf("restored metadata = %q, %v", content, err)
		}
		payload := filepath.Join(saved, "payload")
		if record.entry.Type == "directory" {
			payload = filepath.Join(payload, "file.txt")
		}
		info, err := os.Stat(payload)
		if err != nil {
			t.Fatal(err)
		}
		stat := info.Sys().(*syscall.Stat_t)
		if stat.Uid != uint32(site.RuntimeUID) || stat.Gid != uint32(site.RuntimeGID) {
			t.Fatalf("restored owner = %d:%d", stat.Uid, stat.Gid)
		}
		if err := os.WriteFile(payload, []byte("existing"), 0600); err != nil {
			t.Fatal(err)
		}
		if ok, err := restoreWebsiteBackupTrashRecord(ctx, source, destination, site, record); err != nil || ok {
			t.Fatalf("repeat restore = %v, %v", ok, err)
		}
		if content, err := os.ReadFile(payload); err != nil || string(content) != "existing" {
			t.Fatalf("existing payload changed to %q, %v", content, err)
		}
	}
}

func TestWebsiteBackupTrashRejectsForeignOrAdministratorEntriesForHosting(t *testing.T) {
	ctx := context.Background()
	manifest := websiteBackupManifest{SiteID: "source-site", Domain: "example.test", Hosting: true}
	for _, tc := range []struct{ name, namespace, id, siteID string }{
		{"administrator", "", "admin123", manifest.SiteID},
		{"foreign", "hosting-files", "legacy123", "different-site"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeBackupTrashFixture(t, dir, tc.namespace, tc.id, tc.siteID, manifest.Domain, "fixture", false)
			source, err := openWebsiteBackupRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer source.Close()
			if _, err := inspectWebsiteBackupTrash(ctx, source, manifest, true); err == nil {
				t.Fatal("accepted an entry outside the hosting backup scope")
			}
		})
	}
}
