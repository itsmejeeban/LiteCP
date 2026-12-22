//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const hostingHomeTrashDir = "hosting-home"

func renameHostingHomePath(home, source, destination string, uid int) error {
	cleanSource, err := cleanHostingHomeRequestPath(source)
	if err != nil {
		return err
	}
	cleanDestination, err := cleanHostingHomeRequestPath(destination)
	if err != nil {
		return err
	}
	if cleanSource == cleanDestination || strings.HasPrefix(cleanDestination, cleanSource+"/") {
		return errors.New("choose a different destination outside the selected item")
	}
	from, err := openHostingHomeMutation(home, cleanSource, uid)
	if err != nil {
		return err
	}
	defer from.close()
	to, err := openHostingHomeMutation(home, cleanDestination, uid)
	if err != nil {
		return err
	}
	defer to.close()
	info, _, err := inspectHostingHomeTree(from.parent, from.name, uid)
	if err != nil {
		return err
	}
	if err := to.verifyParent(); err != nil {
		return err
	}
	if err := verifyHostingHomeSource(from, info); err != nil {
		return err
	}
	return commitHostingHomeRename(from.parent, from.name, to.parent, to.name)
}

func moveHostingHomePaths(home string, paths []string, destination string, uid int) error {
	if err := validateBulkSelection(paths); err != nil {
		return err
	}
	directory, err := cleanHostingHomeRequestPath(destination)
	if err != nil {
		return err
	}
	// Prepare every pair before moving anything. Reopen and verify held
	// directories before committing each individual move.
	type move struct {
		source, target string
	}
	moves := make([]move, len(paths))
	for index, relative := range paths {
		source, err := cleanHostingHomeRequestPath(relative)
		if err != nil || source == "" {
			return errors.New("move source is invalid")
		}
		target := filepath.ToSlash(filepath.Join(directory, filepath.Base(source)))
		if target == source || strings.HasPrefix(target, source+"/") {
			return errors.New("a directory cannot be moved into itself")
		}
		from, err := openHostingHomeMutation(home, source, uid)
		if err != nil {
			return err
		}
		_, _, err = inspectHostingHomeTree(from.parent, from.name, uid)
		from.close()
		if err != nil {
			return err
		}
		to, err := openHostingHomeMutation(home, target, uid)
		if err != nil {
			return err
		}
		var existing unix.Stat_t
		err = unix.Fstatat(to.parent, to.name, &existing, unix.AT_SYMLINK_NOFOLLOW)
		to.close()
		if err == nil {
			return fmt.Errorf("destination already contains %s", filepath.Base(target))
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		moves[index] = move{source: source, target: target}
	}
	for index, pair := range moves {
		if err := renameHostingHomePath(home, pair.source, pair.target, uid); err != nil {
			return fmt.Errorf("move stopped at %s after %d successful moves; refresh before retrying: %w", pair.source, index, err)
		}
	}
	return nil
}

func commitHostingHomeRename(source int, oldName string, destination int, newName string) error {
	if err := unix.Renameat2(source, oldName, destination, newName, unix.RENAME_NOREPLACE); err != nil {
		if errors.Is(err, unix.EEXIST) {
			return fmt.Errorf("the destination already exists: %w", err)
		}
		return err
	}
	_ = unix.Fsync(source)
	_ = unix.Fsync(destination)
	return nil
}

func verifyHostingHomeSource(source *hostingHomeMutation, expected unix.Stat_t) error {
	if err := source.verifyParent(); err != nil {
		return err
	}
	return verifyHostingHomeTreeItem(source.parent, source.name, expected, true)
}

func verifyHostingHomeTreeItem(parent int, name string, expected unix.Stat_t, compareChangeTime bool) error {
	current, err := openHostingHomeChild(parent, name)
	if err != nil {
		return errHostingHomeEntryChanged
	}
	defer unix.Close(current)
	var actual unix.Stat_t
	if unix.Fstat(current, &actual) != nil || actual.Dev != expected.Dev || actual.Ino != expected.Ino ||
		actual.Uid != expected.Uid || actual.Mode != expected.Mode ||
		(compareChangeTime && actual.Ctim != expected.Ctim) {
		return errHostingHomeEntryChanged
	}
	if actual.Mode&unix.S_IFMT == unix.S_IFREG && actual.Nlink != 1 {
		return errHostingHomeEntryChanged
	}
	return nil
}

func inspectHostingHomeTree(parent int, name string, uid int) (unix.Stat_t, int64, error) {
	count := 0
	return walkHostingHomeTree(parent, name, uid, 0, &count, false)
}

// Walk only ordinary owned entries. Each descent checks the mount and inode
// before reading a directory. The same checks apply when purging a payload.
func walkHostingHomeTree(parent int, name string, uid, depth int, count *int, purge bool) (unix.Stat_t, int64, error) {
	var info unix.Stat_t
	(*count)++
	if depth > 128 || *count > maxArchiveMembers {
		return info, 0, errors.New("selected folder exceeds the file operation limit")
	}
	fd, err := openHostingHomeChild(parent, name)
	if err != nil {
		return info, 0, err
	}
	defer unix.Close(fd)
	if err := unix.Fstat(fd, &info); err != nil {
		return info, 0, err
	}
	if uid <= 0 || info.Uid != uint32(uid) || info.Mode&0400 == 0 || strings.HasPrefix(name, ".litecp-") {
		return info, 0, os.ErrPermission
	}
	switch info.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		if info.Nlink != 1 {
			return info, 0, os.ErrPermission
		}
		if purge {
			if err := verifyHostingHomeTreeItem(parent, name, info, true); err != nil {
				return info, 0, err
			}
			if err := unix.Unlinkat(parent, name, 0); err != nil {
				return info, 0, err
			}
		}
		return info, info.Size, nil
	case unix.S_IFDIR:
		if info.Mode&0100 == 0 {
			return info, 0, os.ErrPermission
		}
	default:
		return info, 0, os.ErrPermission
	}
	dir, err := unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return info, 0, err
	}
	file := os.NewFile(uintptr(dir), name)
	defer file.Close()
	var size int64
	for {
		entries, readErr := file.ReadDir(128)
		for _, entry := range entries {
			_, childSize, err := walkHostingHomeTree(dir, entry.Name(), uid, depth+1, count, purge)
			if err != nil {
				return info, 0, err
			}
			size += childSize
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return info, 0, readErr
		}
	}
	if err := verifyHostingHomeTreeItem(parent, name, info, !purge); err != nil {
		return info, 0, err
	}
	if purge {
		if err := unix.Unlinkat(parent, name, unix.AT_REMOVEDIR); err != nil {
			return info, 0, err
		}
	}
	return info, size, nil
}

func openHostingHomeTrash(home string, create bool) (int, error) {
	root, err := openSecureRoot(home)
	if err != nil {
		return -1, err
	}
	defer unix.Close(root)
	var info unix.Stat_t
	if err := unix.Fstat(root, &info); err != nil {
		return -1, err
	}
	if info.Uid != 0 || info.Mode&0022 != 0 {
		return -1, os.ErrPermission
	}
	trash, err := openHostingHomeTrashDirectory(root, ".trash", create)
	if err != nil {
		return -1, err
	}
	defer unix.Close(trash)
	return openHostingHomeTrashDirectory(trash, hostingHomeTrashDir, create)
}

func openHostingHomeTrashDirectory(parent int, name string, create bool) (int, error) {
	if create {
		if err := unix.Mkdirat(parent, name, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return -1, err
		}
	}
	fd, err := openHostingHomeChild(parent, name)
	if err != nil {
		return -1, err
	}
	defer unix.Close(fd)
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil {
		return -1, err
	}
	if info.Uid != 0 || info.Mode&unix.S_IFMT != unix.S_IFDIR || info.Mode&0077 != 0 {
		return -1, os.ErrPermission
	}
	return unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
}

func trashHostingHomePath(home string, site Site, relative string) (TrashEntry, error) {
	clean, err := cleanHostingHomeRequestPath(relative)
	if err != nil {
		return TrashEntry{}, err
	}
	source, err := openHostingHomeMutation(home, clean, site.RuntimeUID)
	if err != nil {
		return TrashEntry{}, err
	}
	defer source.close()
	info, size, err := inspectHostingHomeTree(source.parent, source.name, site.RuntimeUID)
	if err != nil {
		return TrashEntry{}, err
	}
	trash, err := openHostingHomeTrash(home, true)
	if err != nil {
		return TrashEntry{}, err
	}
	defer unix.Close(trash)
	token, err := randomToken(12)
	if err != nil {
		return TrashEntry{}, err
	}
	id := hostingHomeTrashPrefix + safeSiteID(token)
	// Require a newly allocated item before writing metadata.
	if err := unix.Mkdirat(trash, id, 0700); err != nil {
		return TrashEntry{}, err
	}
	item, err := openHostingHomeTrashDirectory(trash, id, false)
	if err != nil {
		_ = unix.Unlinkat(trash, id, unix.AT_REMOVEDIR)
		return TrashEntry{}, err
	}
	defer unix.Close(item)
	keep := false
	defer func() {
		if !keep {
			_ = unix.Unlinkat(item, "metadata.json", 0)
			_ = unix.Unlinkat(trash, id, unix.AT_REMOVEDIR)
		}
	}()
	entry := TrashEntry{ID: id, SiteID: site.ID, Domain: site.Domain, OriginalPath: clean, Name: source.name,
		Type: "file", Size: size, DeletedAt: time.Now().UTC()}
	if info.Mode&unix.S_IFMT == unix.S_IFDIR {
		entry.Type = "directory"
	}
	if err := writeHostingHomeTrashMetadata(item, entry); err != nil {
		return TrashEntry{}, err
	}
	if err := verifyHostingHomeSource(source, info); err != nil {
		return TrashEntry{}, err
	}
	if err := commitHostingHomeRename(source.parent, source.name, item, "payload"); err != nil {
		return TrashEntry{}, err
	}
	keep = true
	_ = unix.Fsync(trash)
	return entry, nil
}

func writeHostingHomeTrashMetadata(item int, entry TrashEntry) error {
	fd, err := unix.Openat(item, "metadata.json", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), "metadata.json")
	defer file.Close()
	if err := json.NewEncoder(file).Encode(entry); err != nil {
		return err
	}
	return file.Sync()
}

func openHostingHomeTrashEntry(trash int, site Site, id string) (entry TrashEntry, item int, err error) {
	if !isHostingHomeTrashID(id) {
		return entry, -1, errors.New("invalid trash entry")
	}
	item, err = openHostingHomeTrashDirectory(trash, id, false)
	if err != nil {
		return entry, -1, err
	}
	defer func() {
		if err != nil {
			_ = unix.Close(item)
			item = -1
		}
	}()
	fd, err := openHostingHomeChild(item, "metadata.json")
	if err != nil {
		return entry, item, err
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return entry, item, err
	}
	if stat.Uid != 0 || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Mode&0077 != 0 || stat.Nlink != 1 || stat.Size > 65536 {
		return entry, item, errors.New("invalid trash entry metadata")
	}
	file, err := os.Open(fmt.Sprintf("/proc/self/fd/%d", fd))
	if err != nil {
		return entry, item, err
	}
	defer file.Close()
	if json.NewDecoder(io.LimitReader(file, 65536)).Decode(&entry) != nil || entry.ID != id || entry.SiteID != site.ID {
		return entry, item, errors.New("invalid trash entry metadata")
	}
	var payload unix.Stat_t
	if err := unix.Fstatat(item, "payload", &payload, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return entry, item, err
	}
	if payload.Uid != uint32(site.RuntimeUID) ||
		(payload.Mode&unix.S_IFMT != unix.S_IFDIR && (payload.Mode&unix.S_IFMT != unix.S_IFREG || payload.Nlink != 1)) {
		return entry, item, os.ErrPermission
	}
	return entry, item, nil
}

func listHostingHomeTrash(home string, site Site) ([]TrashEntry, error) {
	trash, err := openHostingHomeTrash(home, false)
	if errors.Is(err, os.ErrNotExist) {
		return []TrashEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(trash), hostingHomeTrashDir)
	defer file.Close()
	items, err := file.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	entries := make([]TrashEntry, 0, len(items))
	for _, directory := range items {
		entry, item, err := openHostingHomeTrashEntry(trash, site, directory.Name())
		if err == nil {
			_ = unix.Close(item)
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

func restoreHostingHomeTrash(home string, site Site, id, destination string) (string, error) {
	trash, err := openHostingHomeTrash(home, false)
	if err != nil {
		return "", err
	}
	defer unix.Close(trash)
	entry, item, err := openHostingHomeTrashEntry(trash, site, id)
	if err != nil {
		return "", err
	}
	defer unix.Close(item)
	if strings.TrimSpace(destination) == "" {
		destination = entry.OriginalPath
	}
	clean, err := cleanHostingHomeRequestPath(destination)
	if err != nil {
		return "", err
	}
	target, err := openHostingHomeMutation(home, clean, site.RuntimeUID)
	if err != nil {
		return "", err
	}
	defer target.close()
	info, _, err := inspectHostingHomeTree(item, "payload", site.RuntimeUID)
	if err != nil {
		return "", err
	}
	if err := target.verifyParent(); err != nil {
		return "", err
	}
	if err := verifyHostingHomeTreeItem(item, "payload", info, true); err != nil {
		return "", err
	}
	if err := commitHostingHomeRename(item, "payload", target.parent, target.name); err != nil {
		return "", err
	}
	_ = unix.Unlinkat(item, "metadata.json", 0)
	_ = unix.Unlinkat(trash, id, unix.AT_REMOVEDIR)
	return clean, nil
}

func purgeHostingHomeTrash(home string, site Site, id string) error {
	trash, err := openHostingHomeTrash(home, false)
	if id == "" && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(trash), hostingHomeTrashDir)
	defer file.Close()
	if id != "" {
		return purgeHostingHomeTrashItem(trash, site, id)
	}
	items, err := file.ReadDir(-1)
	if err != nil {
		return err
	}
	var firstError error
	for _, item := range items {
		if !isHostingHomeTrashID(item.Name()) {
			continue
		}
		if err := purgeHostingHomeTrashItem(trash, site, item.Name()); err != nil && firstError == nil {
			firstError = fmt.Errorf("some Trash entries could not be removed: %w", err)
		}
	}
	return firstError
}

func purgeHostingHomeTrashItem(trash int, site Site, id string) error {
	_, item, err := openHostingHomeTrashEntry(trash, site, id)
	if errors.Is(err, os.ErrNotExist) && isHostingHomeTrashID(id) {
		return removeUncommittedHostingHomeTrashItem(trash, id)
	}
	if err != nil {
		return err
	}
	defer unix.Close(item)
	if _, _, err := inspectHostingHomeTree(item, "payload", site.RuntimeUID); err != nil {
		return err
	}
	count := 0
	if _, _, err := walkHostingHomeTree(item, "payload", site.RuntimeUID, 0, &count, true); err != nil {
		return err
	}
	if err := unix.Unlinkat(item, "metadata.json", 0); err != nil {
		return err
	}
	return unix.Unlinkat(trash, id, unix.AT_REMOVEDIR)
}

// A stopped broker can leave metadata for a rename it never committed.
// Remove this item only when the protected directory holds no payload.
func removeUncommittedHostingHomeTrashItem(trash int, id string) error {
	item, err := openHostingHomeTrashDirectory(trash, id, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer unix.Close(item)
	var info unix.Stat_t
	if err := unix.Fstatat(item, "payload", &info, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		return errors.New("Trash item has a payload without matching metadata")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := unix.Unlinkat(item, "metadata.json", 0); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return unix.Unlinkat(trash, id, unix.AT_REMOVEDIR)
}
