//go:build linux

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostingHomePrivateRenameAndMove(t *testing.T) {
	home := newHostingHomeMutationFixture(t)
	for _, relative := range []string{"private/notes.txt", "private/new.txt", "public_html/new.txt"} {
		if _, err := uploadHostingHomeFile(home, relative, hostingHomeFixtureUID, hostingHomeFixtureGID, strings.NewReader(relative), 128); err != nil {
			t.Fatal(err)
		}
	}
	if err := renameHostingHomePath(home, "private/notes.txt", "private/renamed.txt", hostingHomeFixtureUID); err != nil {
		t.Fatal(err)
	}
	if err := moveHostingHomePaths(home, []string{"private/renamed.txt", "private/new.txt"}, "public_html", hostingHomeFixtureUID); err == nil {
		t.Fatal("move overwrote an existing file")
	}
	if _, err := os.Stat(filepath.Join(home, "private", "renamed.txt")); err != nil {
		t.Fatalf("preflight failure moved an earlier source: %v", err)
	}
	if err := moveHostingHomePaths(home, []string{"private/renamed.txt"}, "public_html", hostingHomeFixtureUID); err != nil {
		t.Fatal(err)
	}
	if err := moveHostingHomePaths(home, []string{"public_html/renamed.txt"}, "", hostingHomeFixtureUID); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(home, "renamed.txt")); err != nil || string(data) != "private/notes.txt" {
		t.Fatalf("moved content = %q, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(home, "public_html", "new.txt")); err != nil || string(data) != "public_html/new.txt" {
		t.Fatalf("existing content = %q, %v", data, err)
	}
	if err := renameHostingHomePath(home, "private", "new-private", hostingHomeFixtureUID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "new-private", "new.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestHostingHomePrivateTrashLifecycle(t *testing.T) {
	home := newHostingHomeMutationFixture(t)
	site := Site{ID: "site-fixture", RuntimeUID: hostingHomeFixtureUID, RuntimeGID: hostingHomeFixtureGID}
	if err := purgeHostingHomeTrash(home, site, ""); err != nil {
		t.Fatalf("clear missing Trash: %v", err)
	}
	if _, err := uploadHostingHomeFile(home, "private/config.txt", site.RuntimeUID, site.RuntimeGID, strings.NewReader("settings"), 64); err != nil {
		t.Fatal(err)
	}
	entry, err := trashHostingHomePath(home, site, "private")
	if err != nil || entry.Type != "directory" || entry.Size != 8 || entry.OriginalPath != "private" {
		t.Fatalf("trash = %+v, %v", entry, err)
	}
	if _, err := os.Stat(filepath.Join(home, "private")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("original directory remained: %v", err)
	}
	if entries, err := listHostingHomeTrash(home, site); err != nil || len(entries) != 1 || entries[0].ID != entry.ID {
		t.Fatalf("list = %+v, %v", entries, err)
	}
	if _, err := restoreHostingHomeTrash(home, Site{ID: "other", RuntimeUID: site.RuntimeUID}, entry.ID, "wrong"); err == nil {
		t.Fatal("restored a different site's entry")
	}
	if _, err := restoreHostingHomeTrash(home, site, entry.ID, "public_html"); err == nil {
		t.Fatal("restored over a managed folder")
	}
	if restored, err := restoreHostingHomeTrash(home, site, entry.ID, ""); err != nil || restored != "private" {
		t.Fatalf("restore = %q, %v", restored, err)
	}
	if data, err := os.ReadFile(filepath.Join(home, "private", "config.txt")); err != nil || string(data) != "settings" {
		t.Fatalf("restored content = %q, %v", data, err)
	}
	entry, err = trashHostingHomePath(home, site, "private/config.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := purgeHostingHomeTrash(home, site, entry.ID); err != nil {
		t.Fatal(err)
	}
	if entries, err := listHostingHomeTrash(home, site); err != nil || len(entries) != 0 {
		t.Fatalf("remaining Trash = %+v, %v", entries, err)
	}
}

func TestHostingHomePrivateMutationsRejectProtectedEntries(t *testing.T) {
	home := newHostingHomeMutationFixture(t)
	site := Site{ID: "site-fixture", RuntimeUID: hostingHomeFixtureUID, RuntimeGID: hostingHomeFixtureGID}
	protected := filepath.Join(home, "protected")
	if err := os.WriteFile(protected, []byte("protected"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(protected, filepath.Join(home, "private", "root-owned")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"protected", "private", "public_html", "../outside"} {
		if err := renameHostingHomePath(home, path, "renamed", site.RuntimeUID); err == nil {
			t.Errorf("renamed %q", path)
		}
		if _, err := trashHostingHomePath(home, site, path); err == nil {
			t.Errorf("trashed %q", path)
		}
	}
	if data, err := os.ReadFile(protected); err != nil || string(data) != "protected" {
		t.Fatalf("protected content = %q, %v", data, err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(home, ".trash")); err != nil {
		t.Fatal(err)
	}
	if _, err := uploadHostingHomeFile(home, "candidate.txt", site.RuntimeUID, site.RuntimeGID, strings.NewReader("private"), 64); err != nil {
		t.Fatal(err)
	}
	if _, err := trashHostingHomePath(home, site, "candidate.txt"); err == nil {
		t.Fatal("followed an unsafe Trash directory")
	}
	if _, err := os.Stat(filepath.Join(home, "candidate.txt")); err != nil {
		t.Fatalf("failed trash altered source: %v", err)
	}
}
