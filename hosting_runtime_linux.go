//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

func hostingHardlinksProtected() bool {
	setting, err := os.ReadFile("/proc/sys/fs/protected_hardlinks")
	return err == nil && strings.TrimSpace(string(setting)) == "1"
}

func checkHostingHomeParents(site Site) error {
	for _, dir := range []string{filepath.Dir(siteStorageBase), siteStorageBase, siteHome(site)} {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || !updateCredentialRootOwned(info) || info.Mode().Perm()&0022 != 0 {
			return errors.New("managed website home requires root-owned parent directories without group or world write access")
		}
	}
	return nil
}

func checkHostingFilesystem(ctx context.Context, site Site) error {
	if !hostingHardlinksProtected() {
		return errors.New("hosting accounts require Linux fs.protected_hardlinks=1")
	}
	if err := checkHostingHomeParents(site); err != nil {
		return err
	}
	info, err := os.Lstat(site.Root)
	if err != nil {
		return fmt.Errorf("inspect website document root: %w", err)
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || owner.Uid != uint32(site.RuntimeUID) || info.Mode().Perm()&0022 != 0 {
		return errors.New("website document root must be owned by its runtime user without group or world write access")
	}
	return checkHostingFileTree(ctx, site.Root)
}

func checkHostingFileTree(ctx context.Context, root string) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || !info.Mode().IsRegular() || stat.Nlink != 1 {
			relative, _ := filepath.Rel(root, path)
			return fmt.Errorf("review non-regular or hard-linked content in the website files: %q", relative)
		}
		return nil
	})
}

// The hosting filesystem check must verify the root-owned site home before
// these direct children can be selected as bind mount sources.
func hostingTerminalPrivateEntries(ctx context.Context, home string, uid int) ([]string, error) {
	entries, err := os.ReadDir(home)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := entry.Name()
		if !hostingPrivateEntryAllowed(name) {
			continue
		}
		// Keep path components literal in Podman's comma-delimited mount options.
		if validateFileName(name) != nil || !utf8.ValidString(name) || name != strings.TrimSpace(name) ||
			strings.ContainsAny(name, ",\"") || strings.ContainsFunc(name, unicode.IsControl) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		owner, ok := info.Sys().(*syscall.Stat_t)
		if !ok || owner.Uid != uint32(uid) || info.Mode().Perm()&0002 != 0 ||
			(!info.IsDir() && !info.Mode().IsRegular()) {
			continue
		}
		if err := checkHostingFileTree(ctx, filepath.Join(home, name)); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// An unsafe private tree must not prevent use of the public files.
			continue
		}
		if len(names) == 128 {
			return nil, errors.New("too many private website paths to mount in the hosting terminal")
		}
		names = append(names, name)
	}
	return names, ctx.Err()
}
