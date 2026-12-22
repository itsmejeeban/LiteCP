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
	"time"

	"golang.org/x/sys/unix"
)

func archiveHostingHomePaths(ctx context.Context, site Site, home string, sources []string, destination string) (FileEntry, error) {
	if len(sources) == 0 {
		return FileEntry{}, errors.New("select at least one file or directory")
	}
	if len(sources) > maxBulkFileOperations {
		return FileEntry{}, errors.New("too many selected paths")
	}
	for _, source := range sources {
		clean, err := cleanHostingHomeRequestPath(source)
		if err != nil {
			return FileEntry{}, err
		}
		switch clean {
		case "", "public_html", "public_ftp", "tmp":
			return FileEntry{}, errors.New("select files or folders inside the website home")
		}
	}
	cleanDestination, err := cleanHostingHomeRequestPath(destination)
	if err != nil {
		return FileEntry{}, err
	}
	if cleanDestination == "" {
		return FileEntry{}, errors.New("enter an archive name")
	}
	format := managedArchiveFormat(cleanDestination)
	if format == "" {
		format = "zip"
		cleanDestination += ".zip"
	}
	destinationPath, err := openHostingHomeMutation(home, cleanDestination, site.RuntimeUID)
	if err != nil {
		return FileEntry{}, err
	}
	defer destinationPath.close()

	var existing unix.Stat_t
	err = unix.Fstatat(destinationPath.parent, destinationPath.name, &existing, unix.AT_SYMLINK_NOFOLLOW)
	if err == nil {
		return FileEntry{}, errors.New("archive destination already exists")
	}
	if !errors.Is(err, unix.ENOENT) {
		return FileEntry{}, fmt.Errorf("inspect archive destination: %w", err)
	}
	staging, cleanup, err := destinationPath.stagingDirectory()
	if err != nil {
		return FileEntry{}, err
	}
	defer cleanup()
	checkDestination := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return destinationPath.verifyParent()
	}
	written, err := commitManagedFileAt(staging, destinationPath.parent, destinationPath.name, 0640, site.RuntimeUID, site.RuntimeGID, true, checkDestination, func(output io.Writer) (int64, error) {
		size, err := writeManagedArchive(ctx, sources, format, output, cleanHostingHomeRequestPath, func(relative string) (*os.File, error) {
			clean, err := cleanHostingHomePath(relative)
			if err != nil {
				return nil, err
			}
			fd, _, err := openHostingHomePath(destinationPath.root, clean, site.RuntimeUID, false)
			if err != nil {
				return nil, err
			}
			defer unix.Close(fd)
			return os.Open("/proc/self/fd/" + strconv.Itoa(fd))
		})
		if err == nil {
			startFileWork(ctx, "saving", 0)
		}
		return size, err
	})
	if errors.Is(err, os.ErrExist) {
		return FileEntry{}, errors.New("archive destination already exists")
	}
	if err != nil {
		return FileEntry{}, fmt.Errorf("create archive: %w", err)
	}
	return FileEntry{
		Name: filepath.Base(cleanDestination), Path: cleanDestination, Type: "file",
		Size: written, Mode: "0640", Modified: time.Now().UTC(),
	}, nil
}
