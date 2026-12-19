package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

const retainedWebsiteBackupRoot = "/var/backups/litecp/retained-websites"

var retainedWebsiteIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func retainedWebsiteDirectory(id string) string {
	return filepath.Join(retainedWebsiteBackupRoot, id)
}
func (a *App) retainWebsiteBackups(site Site) error {
	if !retainedWebsiteIDPattern.MatchString(site.ID) {
		return fmt.Errorf("invalid website ID; removal stopped")
	}
	directory := retainedWebsiteDirectory(site.ID)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	if !websiteBackupPathWithoutLinks(directory) {
		return errors.New("unsafe retained backup location; website removal stopped")
	}
	data, err := json.Marshal(site)
	if err != nil {
		return err
	}
	if err = writeAtomic(filepath.Join(directory, "site.json"), data, 0600); err != nil {
		return err
	}
	return a.retainWebsiteBackupRepository(site.ID, filepath.Join(siteHome(site), "backups"), filepath.Join(directory, "backups"))
}

func (a *App) retainWebsiteBackupRepository(siteID, old, target string) error {
	sourceExists, err := retainedBackupFolderExists(old)
	if err != nil {
		return err
	}
	targetExists, err := retainedBackupFolderExists(target)
	if err != nil {
		return err
	}
	if sourceExists {
		if err = moveWebsiteBackupsToSafety(old, target); err != nil {
			return err
		}
	} else if !targetExists {
		return nil
	}
	// A previous attempt may have moved the directory before saving history.
	a.store.mu.Lock()
	defer a.store.mu.Unlock()
	original := append([]Backup{}, a.store.cfg.Backups...)
	movedPaths := false
	for i := range a.store.cfg.Backups {
		b := &a.store.cfg.Backups[i]
		if b.SiteID == siteID && strings.HasPrefix(b.Path, old+string(filepath.Separator)) {
			b.Path = target + strings.TrimPrefix(b.Path, old)
			movedPaths = true
		}
	}
	if !movedPaths {
		return nil
	}
	if err = a.store.saveLocked(); err != nil {
		a.store.cfg.Backups = original
		var rollback error
		if _, statErr := os.Lstat(old); sourceExists && !targetExists && os.IsNotExist(statErr) {
			rollback = os.Rename(target, old)
		}
		return fmt.Errorf("cannot save retained backup paths: %v (rollback: %v)", err, rollback)
	}
	return nil
}

func retainedBackupFolderExists(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("unsafe backup folder %s; website removal stopped", path)
	}
	return true, nil
}

func moveWebsiteBackupsToSafety(source, target string) error {
	sourceExists, err := retainedBackupFolderExists(source)
	if err != nil {
		return err
	}
	if !sourceExists {
		return os.ErrNotExist
	}
	exists, err := retainedBackupFolderExists(target)
	if err != nil {
		return err
	}
	if exists {
		if err := preserveRetainedBackupTree(source, target, true); err != nil {
			return fmt.Errorf("cannot reconcile retained backups; website removal stopped: %w", err)
		}
		return nil
	}
	if err = os.Rename(source, target); err != nil {
		if !errors.Is(err, syscall.EXDEV) {
			return fmt.Errorf("cannot preserve local backups; website removal stopped: %w", err)
		}
		// Across mounts rename is impossible. Copy and verify every byte first;
		// leave originals intact until the confirmed website deletion removes home.
		if err = copyRetainedBackupTree(source, target); err != nil {
			return fmt.Errorf("cannot verify retained backups; website removal stopped: %w", err)
		}
	}
	return nil
}
func retainedWebsite(id string) (Site, error) {
	var site Site
	if !retainedWebsiteIDPattern.MatchString(id) {
		return site, fmt.Errorf("invalid backup website ID")
	}
	data, err := os.ReadFile(filepath.Join(retainedWebsiteDirectory(id), "site.json"))
	if err != nil {
		return site, err
	}
	err = json.Unmarshal(data, &site)
	if err != nil || site.ID != id || !domainPattern.MatchString(site.Domain) {
		return Site{}, fmt.Errorf("invalid retained website metadata")
	}
	return site, nil
}

func copyRetainedBackupTree(source, target string) error {
	return preserveRetainedBackupTree(source, target, false)
}

// Merge retries may reuse a directory or a verified identical file. Each new
// file is verified before publication, and the source remains intact.
func preserveRetainedBackupTree(source, target string, merge bool) error {
	return filepath.Walk(source, func(name string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, name)
		if err != nil {
			return err
		}
		dest := filepath.Join(target, relative)
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("backup contains a symbolic link: %s", relative)
		}
		if info.IsDir() {
			err := os.Mkdir(dest, 0700)
			if merge && errors.Is(err, os.ErrExist) {
				exists, err := retainedBackupFolderExists(dest)
				if err != nil {
					return err
				}
				if !exists {
					return os.ErrNotExist
				}
				return nil
			}
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("backup contains a special file: %s", relative)
		}
		input, err := secureOpenManaged(source, relative, os.O_RDONLY, 0)
		if err != nil {
			return err
		}
		defer input.Close()
		opened, err := input.Stat()
		if err != nil {
			return err
		}
		if !os.SameFile(info, opened) {
			return fmt.Errorf("backup changed during preservation")
		}
		digest := sha256.New()
		targetInfo, statErr := os.Lstat(dest)
		if statErr == nil {
			if !merge || !targetInfo.Mode().IsRegular() || info.Size() != targetInfo.Size() {
				return retainedBackupConflict(relative)
			}
			if err := copyStableRetainedFile(input, digest, info); err != nil {
				return err
			}
			return verifyRetainedFile(target, relative, digest.Sum(nil))
		}
		if !errors.Is(statErr, os.ErrNotExist) {
			return statErr
		}
		output, err := os.CreateTemp(filepath.Dir(dest), ".retaining-")
		if err != nil {
			return err
		}
		defer os.Remove(output.Name())
		err = copyStableRetainedFile(input, io.MultiWriter(output, digest), info)
		if err == nil {
			err = output.Sync()
		}
		if closeErr := output.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		temporary, err := filepath.Rel(target, output.Name())
		if err != nil {
			return err
		}
		if err := verifyRetainedFile(target, temporary, digest.Sum(nil)); err != nil {
			return err
		}
		return secureMoveBetweenRoots(target, temporary, target, relative)
	})
}

func copyStableRetainedFile(input *os.File, output io.Writer, info os.FileInfo) error {
	n, err := io.Copy(output, input)
	if err != nil {
		return err
	}
	after, err := input.Stat()
	if err != nil {
		return err
	}
	if n != info.Size() || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return errors.New("backup changed during preservation")
	}
	return nil
}

func verifyRetainedFile(root, relative string, digest []byte) error {
	verify, err := secureOpenManaged(root, relative, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer verify.Close()
	info, err := verify.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return retainedBackupConflict(relative)
	}
	check := sha256.New()
	if err := copyStableRetainedFile(verify, check, info); err != nil {
		return err
	}
	if !bytes.Equal(check.Sum(nil), digest) {
		return retainedBackupConflict(relative)
	}
	return nil
}

func retainedBackupConflict(relative string) error {
	return fmt.Errorf("different entries share backup path %q; both copies were kept", filepath.ToSlash(relative))
}
