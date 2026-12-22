//go:build linux

package main

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestHostingHomeArchiveOwnFiles(t *testing.T) {
	home := newHostingHomeMutationFixture(t)
	site := Site{RuntimeUID: hostingHomeFixtureUID, RuntimeGID: hostingHomeFixtureGID}
	expected := map[string]string{"private/key.txt": "private fixture", "public_html/index.html": "public fixture"}
	for name, body := range expected {
		if _, err := uploadHostingHomeFile(home, name, site.RuntimeUID, site.RuntimeGID, strings.NewReader(body), 1024); err != nil {
			t.Fatal(err)
		}
	}
	entry, err := archiveHostingHomePaths(context.Background(), site, home,
		[]string{"private", "private/key.txt", "public_html/index.html"}, "bundle")
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(home, "bundle.zip")
	info, err := os.Stat(destination)
	if err != nil {
		t.Fatal(err)
	}
	ownership := info.Sys().(*syscall.Stat_t)
	if entry.Path != "bundle.zip" || entry.Size != info.Size() || info.Mode().Perm() != 0640 ||
		ownership.Uid != uint32(site.RuntimeUID) || ownership.Gid != uint32(site.RuntimeGID) {
		t.Fatalf("archive has wrong metadata: %+v mode=%v uid=%d gid=%d", entry, info.Mode(), ownership.Uid, ownership.Gid)
	}
	reader, err := zip.OpenReader(destination)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for _, member := range reader.File {
		if member.Name == "private/" {
			continue
		}
		body, found := expected[member.Name]
		if !found {
			t.Fatalf("unexpected or duplicate archive member %q", member.Name)
		}
		file, err := member.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(file)
		closeErr := file.Close()
		if err != nil || closeErr != nil || string(content) != body {
			t.Fatalf("read %q = %q, %v, %v", member.Name, content, err, closeErr)
		}
		delete(expected, member.Name)
	}
	if len(expected) != 0 {
		t.Fatalf("archive missed members: %v", expected)
	}
}

func TestHostingHomeArchiveProtectsRestrictedPathsAndConflicts(t *testing.T) {
	home := newHostingHomeMutationFixture(t)
	site := Site{RuntimeUID: hostingHomeFixtureUID, RuntimeGID: hostingHomeFixtureGID}
	if _, err := uploadHostingHomeFile(home, "private/source.txt", site.RuntimeUID, site.RuntimeGID, strings.NewReader("private"), 1024); err != nil {
		t.Fatal(err)
	}
	otherHome := newHostingHomeMutationFixture(t)
	other := filepath.Join(otherHome, "private", "other.txt")
	if err := os.WriteFile(other, []byte("other fixture"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(other, site.RuntimeUID+1, site.RuntimeGID); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(home, "private", "linked.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(home, "ssl"), 0750); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ source, destination string }{
		{"private", "linked.zip"},
		{"private/source.txt", "ssl/denied.zip"},
		{"public_html", "denied.zip"},
		{"private/source.txt", "../outside.zip"},
		{other, "denied.zip"},
	}
	for _, test := range tests {
		if _, err := archiveHostingHomePaths(context.Background(), site, home, []string{test.source}, test.destination); err == nil {
			t.Errorf("archived %q to %q", test.source, test.destination)
		}
		if _, err := os.Lstat(filepath.Join(home, test.destination)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("failed archive left %q: %v", test.destination, err)
		}
	}
	conflicting := filepath.Join(home, "existing.zip")
	ctx := &archiveDestinationContext{Context: context.Background(), onTraversal: func() {
		if err := os.WriteFile(conflicting, []byte("concurrent upload"), 0640); err != nil {
			t.Fatal(err)
		}
	}}
	if _, err := archiveHostingHomePaths(ctx, site, home, []string{"private/source.txt"}, "existing.zip"); err == nil {
		t.Fatal("archive overwrote a concurrent upload")
	}
	if body, err := os.ReadFile(conflicting); err != nil || string(body) != "concurrent upload" {
		t.Fatalf("conflicting file content = %q, %v", body, err)
	}
	if stages, err := filepath.Glob(filepath.Join(home, ".litecp-write-*")); err != nil || len(stages) > 0 {
		t.Fatalf("failed archive left staging directories: %v, %v", stages, err)
	}
}
