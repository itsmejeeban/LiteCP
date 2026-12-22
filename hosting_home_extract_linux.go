//go:build linux

package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

type hostingExtractionPlan struct {
	files       []hostingExtractedFile
	directories []string
	topLevel    []string
	size        int64
}

type hostingExtractedFile struct {
	member *zip.File
	name   string
}

func extractHostingHomeArchive(ctx context.Context, site Site, home, archiveRelative, destinationRelative string) (result error) {
	archiveName, err := cleanHostingHomeRequestPath(archiveRelative)
	if err != nil || archiveName == "" || hostingExtractionReservedPath(archiveName) {
		return errors.New("choose an archive inside the website home")
	}
	archiveName, err = cleanHostingHomePath(archiveName)
	if err != nil {
		return err
	}
	destination, err := cleanHostingHomeRequestPath(destinationRelative)
	if err != nil || hostingExtractionReservedPath(destination) {
		return errors.New("choose an available website directory")
	}
	// This helper checks and pins the destination parent without opening or
	// creating the final component. Here that parent is the extraction folder.
	target, err := openHostingHomeMutation(home, path.Join(destination, "archive-entry"), site.RuntimeUID)
	if err != nil {
		return fmt.Errorf("choose an existing website folder: %w", err)
	}
	defer target.close()
	archiveFD, archiveInfo, err := openHostingHomePath(target.root, archiveName, site.RuntimeUID, false)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer unix.Close(archiveFD)
	if archiveInfo.Mode&unix.S_IFMT != unix.S_IFREG {
		return errors.New("archive must be a regular file")
	}
	archive, err := os.Open("/proc/self/fd/" + strconv.Itoa(archiveFD))
	if err != nil {
		return err
	}
	defer archive.Close()
	staging, cleanup, err := target.stagingDirectory()
	if err != nil {
		return err
	}
	defer cleanup()
	defer func() {
		if err := cleanHostingHomeStage(staging); err != nil {
			if result != nil {
				result = fmt.Errorf("%v; remove extraction staging files: %w", result, err)
			} else {
				result = fmt.Errorf("remove extraction staging files: %w", err)
			}
		}
	}()
	return stageHostingHomeArchive(ctx, archive, archiveName, archiveInfo.Size, destination, staging, target, site)
}

func stageHostingHomeArchive(ctx context.Context, archive *os.File, archiveName string, size int64, destination string, staging int, target *hostingHomeMutation, site Site) error {
	// The protected staging directory also confines the temporary ZIP used for TAR formats.
	stagePath := "/proc/self/fd/" + strconv.Itoa(staging)
	reader, cleanup, err := openManagedArchiveReaderWithValidation(ctx, archive, size, archiveName, stagePath, func(name string) error {
		_, err := cleanHostingHomeRequestPath(name)
		return err
	})
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer cleanup()
	startFileWork(ctx, "checking", 0)
	plan, err := planHostingHomeExtraction(ctx, reader.File, destination, target.parent)
	if err != nil {
		return err
	}
	if err := plan.stage(ctx, staging, site); err != nil {
		return err
	}
	startFileWork(ctx, "finalizing", 0)
	// Nothing is exposed until the complete selection has been validated and staged.
	for index, name := range plan.topLevel {
		if err := publishHostingHomeArchiveEntry(ctx, staging, target, name); err != nil {
			return fmt.Errorf("extraction stopped after %d of %d entries were placed: %w", index, len(plan.topLevel), err)
		}
	}
	return nil
}

func publishHostingHomeArchiveEntry(ctx context.Context, staging int, target *hostingHomeMutation, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := target.verifyParent(); err != nil {
		return err
	}
	if err := commitHostingHomeRename(staging, name, target.parent, name); err != nil {
		return fmt.Errorf("place archive entry %q: %w", name, err)
	}
	return nil
}

func planHostingHomeExtraction(ctx context.Context, members []*zip.File, destination string, destinationFD int) (hostingExtractionPlan, error) {
	var plan hostingExtractionPlan
	if len(members) > maxArchiveMembers {
		return plan, errors.New("archive contains too many entries")
	}
	entries := make(map[string]bool)
	seen := make(map[string]bool)
	for _, item := range members {
		if err := ctx.Err(); err != nil {
			return plan, err
		}
		name, err := cleanHostingHomeArchiveMember(item.Name, destination)
		if err != nil {
			return plan, err
		}
		if item.UncompressedSize64 > uint64(maxExtractedSize-plan.size) {
			return plan, errors.New("archive expands beyond the 2 GiB safety limit")
		}
		plan.size += int64(item.UncompressedSize64)
		directory := item.Mode().IsDir()
		if !directory && !item.Mode().IsRegular() {
			return plan, fmt.Errorf("archive contains a link or special file: %q", item.Name)
		}
		if seen[name] {
			return plan, fmt.Errorf("archive contains a duplicate path: %q", item.Name)
		}
		seen[name] = true
		if err := addHostingExtractionPath(entries, name, directory); err != nil {
			return plan, err
		}
		if !directory {
			plan.files = append(plan.files, hostingExtractedFile{member: item, name: name})
		}
	}
	for name, directory := range entries {
		if directory {
			plan.directories = append(plan.directories, name)
		}
		if strings.Contains(name, "/") {
			continue
		}
		var info unix.Stat_t
		err := unix.Fstatat(destinationFD, name, &info, unix.AT_SYMLINK_NOFOLLOW)
		if err == nil {
			return plan, fmt.Errorf("destination already contains %q; choose a folder without matching entries", name)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return plan, err
		}
		plan.topLevel = append(plan.topLevel, name)
	}
	// Parent paths sort before children.
	sort.Strings(plan.directories)
	sort.Strings(plan.topLevel)
	return plan, nil
}

func hostingExtractionReservedPath(relative string) bool {
	for _, component := range strings.Split(relative, "/") {
		if strings.HasPrefix(component, ".litecp-") {
			return true
		}
	}
	return false
}

func cleanHostingHomeArchiveMember(value, destination string) (string, error) {
	name, err := cleanHostingHomeRequestPath(value)
	if err != nil || name == "" || len(name) > 4096 || strings.Count(name, "/") >= 128 {
		return "", fmt.Errorf("archive contains an invalid path: %q", value)
	}
	for _, component := range strings.Split(name, "/") {
		if validateFileName(component) != nil || strings.HasPrefix(component, ".litecp-") {
			return "", fmt.Errorf("archive contains a protected or invalid path: %q", value)
		}
	}
	top, _, _ := strings.Cut(name, "/")
	if destination == "" && (top == "public_html" || top == "public_ftp" || top == "tmp" || !hostingPrivateEntryAllowed(top)) {
		return "", fmt.Errorf("archive contains a server-managed path: %q", value)
	}
	return name, nil
}

func addHostingExtractionPath(entries map[string]bool, name string, directory bool) error {
	for name != "." {
		previous, exists := entries[name]
		if exists {
			if previous != directory {
				return fmt.Errorf("archive path is both a file and a directory: %q", name)
			}
			return nil
		}
		if len(entries) >= maxArchiveMembers {
			return errors.New("archive expands into too many paths")
		}
		entries[name] = directory
		name, directory = path.Dir(name), true
	}
	return nil
}

func (plan hostingExtractionPlan) stage(ctx context.Context, staging int, site Site) error {
	startFileWork(ctx, "extracting", plan.size)
	for _, name := range plan.directories {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := stageHostingExtractionDirectory(staging, name, site); err != nil {
			return fmt.Errorf("stage archive directory %q: %w", name, err)
		}
	}
	for _, item := range plan.files {
		if err := stageHostingExtractionFile(ctx, staging, item, site); err != nil {
			return fmt.Errorf("stage archive file %q: %w", item.name, err)
		}
	}
	return nil
}

func stageHostingExtractionDirectory(staging int, name string, site Site) error {
	parent, err := openManagedAtFallback(staging, path.Dir(name), unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer unix.Close(parent)
	base := path.Base(name)
	if err := unix.Mkdirat(parent, base, 0750); err != nil {
		return err
	}
	return unix.Fchownat(parent, base, site.RuntimeUID, site.RuntimeGID, unix.AT_SYMLINK_NOFOLLOW)
}

func stageHostingExtractionFile(ctx context.Context, staging int, item hostingExtractedFile, site Site) error {
	parent, err := openManagedAtFallback(staging, path.Dir(item.name), unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer unix.Close(parent)
	source, err := item.member.Open()
	if err != nil {
		return err
	}
	defer source.Close()
	mode := item.member.Mode().Perm() &^ 0022
	mode |= 0600
	size := int64(item.member.UncompressedSize64)
	written, err := secureWriteManagedAt(parent, parent, path.Base(item.name), fileWorkReader(ctx, source), size, mode, site.RuntimeUID, site.RuntimeGID, true, nil)
	if err != nil {
		return err
	}
	if written != size {
		return errors.New("archive member size does not match its header")
	}
	return nil
}
