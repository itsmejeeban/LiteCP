//go:build linux

package main

import (
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

func openWebsiteMailBackupRoot(root string) (*os.File, error) {
	fd, err := openSecureRoot(root)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), root), nil
}

func openWebsiteMailBackupEntry(parent *os.File, name string, uid int) (*os.File, error) {
	if err := validateFileName(name); err != nil {
		return nil, err
	}
	fd, err := openHostingHomeChild(int(parent.Fd()), name)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil {
		return nil, err
	}
	switch info.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		if uid >= 0 && info.Uid != uint32(uid) && info.Uid != 0 {
			return nil, os.ErrPermission
		}
		dir, err := unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		// ReadDir may need to inspect entries if the filesystem lacks type data.
		return os.NewFile(uintptr(dir), "/proc/self/fd/"+strconv.Itoa(dir)), nil
	case unix.S_IFREG:
		if info.Nlink != 1 || (uid >= 0 && info.Uid != uint32(uid)) {
			return nil, os.ErrPermission
		}
	default:
		return nil, os.ErrPermission
	}
	return os.Open("/proc/self/fd/" + strconv.Itoa(fd))
}
