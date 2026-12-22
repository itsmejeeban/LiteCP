//go:build linux

package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestHostingTerminalPrivateEntries(t *testing.T) {
	parent := t.TempDir()
	home := filepath.Join(parent, "assigned.example")
	for _, name := range []string{
		"app", "app with spaces", "private", "tmp",
		"public_html", "backups", "etc", "logs", "ssl", ".trash",
		".auto-migration-fixture", ".litecp-private-restore-fixture",
		"linked-tree", "world-writable", "comma,path",
	} {
		if err := os.MkdirAll(filepath.Join(home, name), 0750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(home, "world-writable"), 0777); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".env", "private/config.ini", "app/bootstrap.php"} {
		if err := os.WriteFile(filepath.Join(home, name), []byte("fixture\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(parent, "other-website-file")
	if err := os.WriteFile(outside, []byte("fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(home, "symlink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(home, "linked-tree", "nested-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(home, "hardlink")); err != nil {
		t.Fatal(err)
	}

	got, err := hostingTerminalPrivateEntries(context.Background(), home, os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".env", "app", "app with spaces", "private", "tmp"}
	if !slices.Equal(got, want) {
		t.Fatalf("private mount entries = %q, want %q", got, want)
	}

	foreignUID := os.Getuid() + 1
	got, err = hostingTerminalPrivateEntries(context.Background(), home, foreignUID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("private mount entries owned by a different UID = %q", got)
	}
}
