//go:build linux

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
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
	listing, err := listFileDirectory(FileListing{Home: home}, open, open)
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

const hostingHomeFixtureUID = 1900123456
const hostingHomeFixtureGID = 1900123457

func newHostingHomeMutationFixture(t *testing.T) string {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("root-owned website home fixture requires Linux root")
	}
	home := t.TempDir()
	for _, dir := range []string{"private", "public_html"} {
		path := filepath.Join(home, dir)
		if err := os.Mkdir(path, 0750); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(path, hostingHomeFixtureUID, hostingHomeFixtureGID); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func TestHostingHomePrivateFileWrites(t *testing.T) {
	home := newHostingHomeMutationFixture(t)
	const size = 10
	if err := createHostingHomeDirectory(home, "new-private", hostingHomeFixtureUID, hostingHomeFixtureGID); err != nil {
		t.Fatal(err)
	}
	if err := createHostingHomeDirectory(home, "new-private", hostingHomeFixtureUID, hostingHomeFixtureGID); !errors.Is(err, os.ErrExist) {
		t.Fatalf("create existing directory = %v, want existence conflict", err)
	}
	for _, relative := range []string{".env", "new-private/config.php", "public_html/index.php"} {
		n, err := uploadHostingHomeFile(home, relative, hostingHomeFixtureUID, hostingHomeFixtureGID, strings.NewReader("original"), size)
		if err != nil || n != 8 {
			t.Fatalf("upload %q = %d, %v", relative, n, err)
		}
		if _, err := uploadHostingHomeFile(home, relative, hostingHomeFixtureUID, hostingHomeFixtureGID, strings.NewReader("collision"), size); !errors.Is(err, os.ErrExist) {
			t.Fatalf("overwrite %q = %v, want existence conflict", relative, err)
		}
		file := filepath.Join(home, relative)
		const replacementMode = 0700
		if err := os.Chmod(file, replacementMode); err != nil {
			t.Fatal(err)
		}
		if err := writeHostingHomeFile(home, relative, hostingHomeFixtureUID, strings.NewReader("updated"), size); err != nil {
			t.Fatalf("edit %q: %v", relative, err)
		}
		info, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		stat := info.Sys().(*syscall.Stat_t)
		if info.Mode().Perm() != replacementMode || stat.Uid != hostingHomeFixtureUID || stat.Gid != hostingHomeFixtureGID {
			t.Fatalf("edit %q changed owner or permissions: mode=%o uid=%d gid=%d", relative, info.Mode().Perm(), stat.Uid, stat.Gid)
		}
		content, err := os.ReadFile(file)
		if err != nil || string(content) != "updated" {
			t.Fatalf("read %q = %q, %v", relative, content, err)
		}
	}
}

func TestHostingHomeWritesRespectSiteBoundary(t *testing.T) {
	home := newHostingHomeMutationFixture(t)
	for _, dir := range []string{"etc", "ssl", ".trash", "backups", "logs", "other"} {
		if err := os.Mkdir(filepath.Join(home, dir), 0750); err != nil {
			t.Fatal(err)
		}
	}
	outside := t.TempDir()
	externalFile := filepath.Join(outside, "fixture")
	if err := os.WriteFile(externalFile, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(externalFile, hostingHomeFixtureUID, hostingHomeFixtureGID); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(home, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(externalFile, filepath.Join(home, "linked-file")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(externalFile, filepath.Join(home, "hard-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "root-file"), []byte("root owned"), 0600); err != nil {
		t.Fatal(err)
	}

	for _, relative := range []string{"../new", "etc/new", "ssl/new", ".trash/new", "backups/new", "logs/new", "other/new", "linked/new", ".litecp-staging"} {
		if _, err := uploadHostingHomeFile(home, relative, hostingHomeFixtureUID, hostingHomeFixtureGID, strings.NewReader("data"), 100); err == nil {
			t.Errorf("uploaded to restricted path %q", relative)
		}
		if err := createHostingHomeDirectory(home, relative, hostingHomeFixtureUID, hostingHomeFixtureGID); err == nil {
			t.Errorf("created a directory at restricted path %q", relative)
		}
	}
	for _, relative := range []string{"linked/fixture", "linked-file", "hard-link", "root-file"} {
		if err := writeHostingHomeFile(home, relative, hostingHomeFixtureUID, strings.NewReader("changed"), 100); err == nil {
			t.Errorf("edited restricted path %q", relative)
		}
	}
	if content, err := os.ReadFile(externalFile); err != nil || string(content) != "untouched" {
		t.Fatalf("external file = %q, %v", content, err)
	}
}

type hostingHomeFixtureReader func([]byte) (int, error)

func (read hostingHomeFixtureReader) Read(p []byte) (int, error) { return read(p) }

func TestHostingHomeWritesDoNotPublishOnFailure(t *testing.T) {
	home := newHostingHomeMutationFixture(t)
	if _, err := uploadHostingHomeFile(home, ".env", hostingHomeFixtureUID, hostingHomeFixtureGID, strings.NewReader("too large"), 2); err == nil {
		t.Fatal("oversized upload was accepted")
	}
	if _, err := os.Lstat(filepath.Join(home, ".env")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed upload left destination behind: %v", err)
	}

	const path = "private/config.php"
	if _, err := uploadHostingHomeFile(home, path, hostingHomeFixtureUID, hostingHomeFixtureGID, strings.NewReader("original"), 100); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(home, path)
	original := filepath.Join(home, "private", "moved.php")
	read := hostingHomeFixtureReader(func(p []byte) (int, error) {
		if err := os.Rename(target, original); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("replacement"), 0600); err != nil {
			t.Fatal(err)
		}
		return copy(p, "edited"), io.EOF
	})
	if err := writeHostingHomeFile(home, path, hostingHomeFixtureUID, read, 100); !errors.Is(err, errHostingHomeEntryChanged) {
		t.Fatalf("edit concurrent replacement = %v, want conflict", err)
	}
	content, err := os.ReadFile(target)
	if err != nil || string(content) != "replacement" {
		t.Fatalf("replacement = %q, %v", content, err)
	}
	staging, err := filepath.Glob(filepath.Join(home, ".litecp-write-*"))
	if err != nil || len(staging) > 0 {
		t.Fatalf("staging artifacts = %v, %v", staging, err)
	}
}

func TestHostingHomePermissionsRespectOwnershipAndLinks(t *testing.T) {
	home := newHostingHomeMutationFixture(t)
	const name = "private/document.txt"
	if _, err := uploadHostingHomeFile(home, name, hostingHomeFixtureUID, hostingHomeFixtureGID, strings.NewReader("fixture"), 32); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(home, name)
	if err := os.Chmod(filepath.Dir(filePath), 0550); err != nil {
		t.Fatal(err)
	}
	if err := chmodHostingHomePath(home, name, hostingHomeFixtureUID, "0640"); err != nil {
		t.Fatalf("owned item in read-only parent: %v", err)
	}

	linkPath := filepath.Join(home, "linked.txt")
	if err := os.Symlink(filePath, linkPath); err != nil {
		t.Fatal(err)
	}
	if err := chmodHostingHomePath(home, "linked.txt", hostingHomeFixtureUID, "0600"); err == nil {
		t.Error("changed permissions through a symlink")
	}
	hardLinkPath := filepath.Join(home, "hard-link.txt")
	if err := os.Link(filePath, hardLinkPath); err != nil {
		t.Fatal(err)
	}
	if err := chmodHostingHomePath(home, name, hostingHomeFixtureUID, "0600"); err == nil {
		t.Error("changed permissions on a hard-linked inode")
	}
	foreign := filepath.Join(home, "foreign.txt")
	if err := os.WriteFile(foreign, []byte("outside the website runtime UID"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := chmodHostingHomePath(home, "foreign.txt", hostingHomeFixtureUID, "0600"); err == nil {
		t.Error("changed permissions on a different owner's file")
	}
	for _, target := range []string{filePath, foreign} {
		info, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0640 {
			t.Errorf("permissions on %s changed to %04o", target, info.Mode().Perm())
		}
	}
}
