//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func copyHostingHomePaths(ctx context.Context, home string, site Site, paths []string, destination string) (result error) {
	if err := validateBulkSelection(paths); err != nil {
		return err
	}
	if site.RuntimeGID <= 0 {
		return os.ErrPermission
	}
	directory, err := cleanHostingHomeRequestPath(destination)
	if err != nil {
		return err
	}
	type copyItem struct{ source, name string }
	items := make([]copyItem, 0, len(paths))
	for _, relative := range paths {
		source, err := cleanHostingHomeCopyPath(relative)
		if err != nil {
			return err
		}
		name := filepath.Base(source)
		target := filepath.ToSlash(filepath.Join(directory, name))
		if _, err := cleanHostingHomeCopyPath(target); err != nil {
			return err
		}
		if target == source || strings.HasPrefix(target, source+"/") {
			return errors.New("choose a different destination outside the selected item")
		}
		items = append(items, copyItem{source, name})
	}
	target, err := openHostingHomeMutation(home, filepath.Join(directory, items[0].name), site.RuntimeUID)
	if err != nil {
		return err
	}
	defer target.close()

	checkDestinations := func() error {
		for _, item := range items {
			var existing unix.Stat_t
			err := unix.Fstatat(target.parent, item.name, &existing, unix.AT_SYMLINK_NOFOLLOW)
			if err == nil {
				return fmt.Errorf("destination already contains %s", item.name)
			}
			if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		return nil
	}
	if err := checkDestinations(); err != nil {
		return err
	}
	staging, cleanup, err := target.stagingDirectory()
	if err != nil {
		return err
	}
	defer cleanup()
	defer func() {
		if err := cleanHostingHomeStage(staging); err != nil && result == nil {
			result = fmt.Errorf("clean copy staging directory: %w", err)
		}
	}()

	copier := hostingHomeCopier{site: site, remaining: maxBulkCopySize}
	for _, item := range items {
		fd, _, err := openHostingHomePath(target.root, filepath.Dir(item.source), site.RuntimeUID, true)
		if err != nil {
			return fmt.Errorf("open copy source %s: %w", item.source, err)
		}
		err = copier.copyEntry(ctx, fd, item.name, staging, 0)
		_ = unix.Close(fd)
		if err != nil {
			return fmt.Errorf("copy %s: %w", item.source, err)
		}
	}
	if err := target.verifyParent(); err != nil {
		return err
	}
	if err := checkDestinations(); err != nil {
		return err
	}
	for index, item := range items {
		err := ctx.Err()
		if err == nil {
			err = target.verifyParent()
		}
		if err == nil {
			err = commitHostingHomeRename(staging, item.name, target.parent, item.name)
		}
		if err != nil {
			return fmt.Errorf("copy stopped at %s after %d completed copies: %w", item.source, index, err)
		}
	}
	return nil
}

func cleanHostingHomeCopyPath(relative string) (string, error) {
	clean, err := cleanHostingHomeRequestPath(relative)
	if err != nil {
		return "", err
	}
	switch clean {
	case "", "public_html", "public_ftp", "tmp":
		return "", os.ErrPermission
	}
	for _, component := range strings.Split(clean, "/") {
		if strings.HasPrefix(component, ".litecp-") {
			return "", os.ErrPermission
		}
	}
	return cleanHostingHomePath(clean)
}

type hostingHomeCopier struct {
	site      Site
	remaining int64
	members   int
}

func (copier *hostingHomeCopier) copyEntry(ctx context.Context, sourceParent int, name string, destinationParent, depth int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	copier.members++
	if depth > 128 || copier.members > maxArchiveMembers {
		return errors.New("selected folder exceeds the file operation limit")
	}
	if strings.HasPrefix(name, ".litecp-") {
		return os.ErrPermission
	}
	source, err := openHostingHomeChild(sourceParent, name)
	if err != nil {
		return err
	}
	defer unix.Close(source)
	var info unix.Stat_t
	if err := unix.Fstat(source, &info); err != nil {
		return err
	}
	if info.Uid != uint32(copier.site.RuntimeUID) || info.Mode&0400 == 0 {
		return os.ErrPermission
	}
	switch info.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		if info.Nlink != 1 {
			return os.ErrPermission
		}
		return copier.copyFile(ctx, sourceParent, name, source, destinationParent, info)
	case unix.S_IFDIR:
		if info.Mode&0100 == 0 {
			return os.ErrPermission
		}
		return copier.copyDirectory(ctx, sourceParent, name, source, destinationParent, depth, info)
	default:
		return os.ErrPermission
	}
}

func (copier *hostingHomeCopier) copyFile(ctx context.Context, sourceParent int, name string, source, destinationParent int, info unix.Stat_t) error {
	if info.Size < 0 || info.Size > copier.remaining {
		return errors.New("copy exceeds the 8 GiB safety limit")
	}
	input, err := os.Open("/proc/self/fd/" + strconv.Itoa(source))
	if err != nil {
		return err
	}
	defer input.Close()
	mode := os.FileMode(info.Mode & 0777)
	if info.Mode&07002 != 0 {
		mode = 0640
	}
	verify := func() error {
		return verifyHostingHomeTreeItem(sourceParent, name, info, true)
	}
	n, err := commitManagedFileAt(destinationParent, destinationParent, name, mode,
		copier.site.RuntimeUID, copier.site.RuntimeGID, true, verify, func(output io.Writer) (int64, error) {
			return io.CopyN(output, archiveContextReader{ctx: ctx, source: input}, info.Size)
		})
	copier.remaining -= n
	return err
}

func (copier *hostingHomeCopier) copyDirectory(ctx context.Context, sourceParent int, name string, source, destinationParent, depth int, info unix.Stat_t) error {
	inputFD, err := unix.Openat(source, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	input := os.NewFile(uintptr(inputFD), name)
	defer input.Close()
	if err := unix.Mkdirat(destinationParent, name, 0700); err != nil {
		return err
	}
	target, err := unix.Openat(destinationParent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer unix.Close(target)
	for {
		entries, readErr := input.ReadDir(128)
		for _, entry := range entries {
			if err := copier.copyEntry(ctx, inputFD, entry.Name(), target, depth+1); err != nil {
				return err
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if err := verifyHostingHomeTreeItem(sourceParent, name, info, true); err != nil {
		return err
	}
	if err := unix.Fchown(target, copier.site.RuntimeUID, copier.site.RuntimeGID); err != nil {
		return err
	}
	if err := unix.Fchmod(target, info.Mode&0775); err != nil {
		return err
	}
	_ = unix.Fsync(target)
	return nil
}

// The stage is root-controlled. Keep recursive cleanup within its held
// directory and refuse any mounted subtree.
func cleanHostingHomeStage(parent int) error {
	readFD, err := unix.Openat(parent, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	directory := os.NewFile(uintptr(readFD), "staging directory")
	defer directory.Close()
	for {
		entries, readErr := directory.ReadDir(128)
		for _, entry := range entries {
			name := entry.Name()
			fd, err := openHostingHomeChild(parent, name)
			if err != nil {
				return err
			}
			var info unix.Stat_t
			err = unix.Fstat(fd, &info)
			flags := 0
			if err == nil && info.Mode&unix.S_IFMT == unix.S_IFDIR {
				err = cleanHostingHomeStage(fd)
				flags = unix.AT_REMOVEDIR
			}
			_ = unix.Close(fd)
			if err != nil {
				return err
			}
			if err := unix.Unlinkat(parent, name, flags); err != nil {
				return err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}
