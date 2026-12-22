//go:build linux

package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestHostingHomeBrowserListsEligibleFiles(t *testing.T) {
	home := t.TempDir()
	for _, dir := range []string{"private", "public_html", "ssl", "backups", "etc", ".trash", ".auto-migration-copy", ".litecp-staging"} {
		target := filepath.Join(home, dir)
		if err := os.Mkdir(target, 0750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, "fixture.txt"), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".env"), []byte("fixture=value"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("private", filepath.Join(home, "linked")); err != nil {
		t.Fatal(err)
	}
	hardSource := filepath.Join(home, "private", "hard-source")
	if err := os.WriteFile(hardSource, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(hardSource, filepath.Join(home, "hard-link")); err != nil {
		t.Fatal(err)
	}

	open := func(path string) (*os.File, error) {
		return openHostingHomeEntry(home, path, os.Getuid())
	}
	listing, err := listFileDirectory(FileListing{Home: home}, open)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, entry := range listing.Entries {
		paths = append(paths, entry.Path)
	}
	if want := []string{"private", "public_html", ".env"}; !slices.Equal(paths, want) {
		t.Fatalf("listing = %v, want %v", paths, want)
	}
	file, err := open("private/fixture.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if content, err := io.ReadAll(file); err != nil || string(content) != "fixture" {
		t.Fatalf("private file content = %q, %v", content, err)
	}
	if file, err := openHostingHomeEntry(home, "private", os.Getuid()+1); err == nil {
		file.Close()
		t.Fatal("private directory was opened by a different site UID")
	}
	for _, path := range []string{"ssl/fixture.txt", "backups/fixture.txt", "linked/fixture.txt", "hard-link"} {
		if file, err := open(path); err == nil {
			file.Close()
			t.Errorf("opened excluded path %q", path)
		}
	}
}
