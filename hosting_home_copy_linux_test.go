//go:build linux

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestHostingHomeCopyPrivateAndPublic(t *testing.T) {
	home := newHostingHomeMutationFixture(t)
	site := Site{RuntimeUID: hostingHomeFixtureUID, RuntimeGID: hostingHomeFixtureGID}
	if err := createHostingHomeDirectory(home, "private/nested", site.RuntimeUID, site.RuntimeGID); err != nil {
		t.Fatal(err)
	}
	sources := map[string]string{"private/nested/config.ini": "private configuration", "public_html/logo.txt": "public data"}
	for name, contents := range sources {
		if _, err := uploadHostingHomeFile(home, name, site.RuntimeUID, site.RuntimeGID, strings.NewReader(contents), 1024); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(home, "private/nested/config.ini"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := copyHostingHomePaths(context.Background(), home, site, []string{"private/nested", "public_html/logo.txt"}, ""); err != nil {
		t.Fatal(err)
	}
	for name, contents := range sources {
		original, err := os.ReadFile(filepath.Join(home, name))
		if err != nil || string(original) != contents {
			t.Fatalf("original %s: contents %q, error %v", name, original, err)
		}
	}
	for _, expected := range []struct {
		path, contents string
		mode           os.FileMode
	}{
		{"nested/config.ini", sources["private/nested/config.ini"], 0600},
		{"logo.txt", sources["public_html/logo.txt"], 0640},
	} {
		path := filepath.Join(home, expected.path)
		copied, err := os.ReadFile(path)
		if err != nil || string(copied) != expected.contents {
			t.Fatalf("copy %s: contents %q, error %v", expected.path, copied, err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		stat := info.Sys().(*syscall.Stat_t)
		if info.Mode().Perm() != expected.mode || stat.Uid != uint32(site.RuntimeUID) || stat.Gid != uint32(site.RuntimeGID) {
			t.Fatalf("copy %s: mode %04o, owner %d:%d", expected.path, info.Mode().Perm(), stat.Uid, stat.Gid)
		}
	}
	if err := copyHostingHomePaths(context.Background(), home, site, []string{"nested"}, "public_html"); err != nil {
		t.Fatal(err)
	}
	copied, err := os.ReadFile(filepath.Join(home, "public_html/nested/config.ini"))
	if err != nil || string(copied) != sources["private/nested/config.ini"] {
		t.Fatalf("private to public copy: contents %q, error %v", copied, err)
	}
}

func TestHostingHomeCopyRejectsUnsafeSelectionsAndKeepsStagePrivate(t *testing.T) {
	home := newHostingHomeMutationFixture(t)
	site := Site{RuntimeUID: hostingHomeFixtureUID, RuntimeGID: hostingHomeFixtureGID}
	if _, err := uploadHostingHomeFile(home, "private/safe.txt", site.RuntimeUID, site.RuntimeGID, strings.NewReader("own file"), 1024); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(home, "private/safe.txt")
	if err := os.Link(own, filepath.Join(home, "private/hardlink.txt")); err != nil {
		t.Fatal(err)
	}
	if err := copyHostingHomePaths(context.Background(), home, site, []string{"private/hardlink.txt"}, ""); err == nil {
		t.Fatal("copied a multiply linked file")
	}
	if err := os.Remove(filepath.Join(home, "private/hardlink.txt")); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(t.TempDir(), "foreign.txt")
	if err := os.WriteFile(foreign, []byte("other owner's data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(foreign, filepath.Join(home, "private/link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(home, "backups"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "private/root-owned.txt"), []byte("root document"), 0600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		paths []string
		dest  string
	}{
		{[]string{"private/safe.txt", "private/root-owned.txt"}, ""},
		{[]string{"private"}, "public_html"},
		{[]string{"private/link.txt"}, ""},
		{[]string{foreign}, ""},
		{[]string{"private/safe.txt"}, "backups"},
		{[]string{"private/safe.txt"}, "../other-website"},
		{[]string{"private"}, "private"},
		{[]string{"public_html"}, "private"},
	}
	for _, attempt := range tests {
		if err := copyHostingHomePaths(context.Background(), home, site, attempt.paths, attempt.dest); err == nil {
			t.Errorf("copied restricted paths %v into %q", attempt.paths, attempt.dest)
		}
	}
	for _, name := range []string{"safe.txt", "root-owned.txt", "link.txt", "public_html/private"} {
		if _, err := os.Lstat(filepath.Join(home, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("failed copy left destination %s: %v", name, err)
		}
	}
	kept := filepath.Join(home, "public_html/safe.txt")
	if err := os.WriteFile(kept, []byte("already here"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := copyHostingHomePaths(context.Background(), home, site, []string{"private/safe.txt"}, "public_html"); err == nil {
		t.Fatal("copied over an existing file")
	}
	contents, err := os.ReadFile(kept)
	if err != nil || string(contents) != "already here" {
		t.Fatalf("existing file changed: %q, %v", contents, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := copyHostingHomePaths(ctx, home, site, []string{"private/safe.txt"}, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled copy returned %v", err)
	}
	stages, err := filepath.Glob(filepath.Join(home, ".litecp-write-*"))
	if err != nil || len(stages) != 0 {
		t.Fatalf("unfinished stages remain: %v, %v", stages, err)
	}
}

type hostingCopyContext struct {
	context.Context
	duringCopy func()
}

func (ctx *hostingCopyContext) Err() error {
	if callback := ctx.duringCopy; callback != nil {
		ctx.duringCopy = nil
		callback()
	}
	return ctx.Context.Err()
}

func TestHostingHomeCopyDoesNotReplaceNewDestination(t *testing.T) {
	home := newHostingHomeMutationFixture(t)
	site := Site{RuntimeUID: hostingHomeFixtureUID, RuntimeGID: hostingHomeFixtureGID}
	if _, err := uploadHostingHomeFile(home, "private/data.txt", site.RuntimeUID, site.RuntimeGID, strings.NewReader("copy source"), 1024); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(home, "public_html/data.txt")
	ctx := &hostingCopyContext{Context: context.Background(), duringCopy: func() {
		if err := os.WriteFile(destination, []byte("added during copy"), 0600); err != nil {
			t.Fatal(err)
		}
	}}
	if err := copyHostingHomePaths(ctx, home, site, []string{"private/data.txt"}, "public_html"); err == nil {
		t.Fatal("copy did not report the newly occupied destination")
	}
	contents, err := os.ReadFile(destination)
	if err != nil || string(contents) != "added during copy" {
		t.Fatalf("destination contents = %q, error %v", contents, err)
	}
	stages, err := filepath.Glob(filepath.Join(home, ".litecp-write-*"))
	if err != nil || len(stages) != 0 {
		t.Fatalf("copy left staging directories: %v, %v", stages, err)
	}
}
