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
)

func hostingHardlinksProtected() bool {
	setting, err := os.ReadFile("/proc/sys/fs/protected_hardlinks")
	return err == nil && strings.TrimSpace(string(setting)) == "1"
}

func checkHostingFilesystem(ctx context.Context, site Site) error {
	if !hostingHardlinksProtected() {
		return errors.New("hosting accounts require Linux fs.protected_hardlinks=1")
	}
	for _, dir := range []string{filepath.Dir(siteStorageBase), siteStorageBase, siteHome(site)} {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || !updateCredentialRootOwned(info) || info.Mode().Perm()&0022 != 0 {
			return errors.New("managed website home requires root-owned parent directories without group or world write access")
		}
	}
	info, err := os.Lstat(site.Root)
	if err != nil {
		return fmt.Errorf("inspect website document root: %w", err)
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || owner.Uid != uint32(site.RuntimeUID) || info.Mode().Perm()&0022 != 0 {
		return errors.New("website document root must be owned by its runtime user without group or world write access")
	}
	return filepath.WalkDir(site.Root, func(path string, entry fs.DirEntry, err error) error {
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
			relative, _ := filepath.Rel(site.Root, path)
			return fmt.Errorf("review non-regular or hard-linked content in the website document root: %q", relative)
		}
		return nil
	})
}
