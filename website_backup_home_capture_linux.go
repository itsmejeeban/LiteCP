//go:build linux

package main

import (
	"errors"
	"os"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

func openWebsiteBackupRoot(path string) (*os.File, error) {
	fd, err := openSecureRoot(path)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

func openWebsiteBackupChild(parent *os.File, name string) (*os.File, os.FileInfo, error) {
	fd, err := openHostingHomeChild(int(parent.Fd()), name)
	if errors.Is(err, unix.EXDEV) || errors.Is(err, unix.EPERM) {
		return nil, nil, errWebsiteBackupCrossMount
	}
	if errors.Is(err, unix.ELOOP) {
		return nil, nil, errWebsiteBackupSpecialFile
	}
	if err != nil {
		return nil, nil, err
	}
	held := os.NewFile(uintptr(fd), name)
	defer held.Close()
	info, err := held.Stat()
	if err != nil {
		return nil, nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || (!info.IsDir() && (!info.Mode().IsRegular() || stat.Nlink != 1)) {
		return nil, nil, errWebsiteBackupSpecialFile
	}
	child, err := os.Open("/proc/self/fd/" + strconv.Itoa(fd))
	if err != nil {
		return nil, nil, err
	}
	return child, info, nil
}

func websiteBackupOwned(info os.FileInfo, uid int) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && uid >= 0 && stat.Uid == uint32(uid)
}
