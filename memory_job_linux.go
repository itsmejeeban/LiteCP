//go:build linux

package main

import (
	"fmt"
	"golang.org/x/sys/unix"
	"os"
)

func lockMemoryJob(path string) (func(), error) {
	fd, err := unix.Open(path, unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, fmt.Errorf("cannot acquire low-memory job slot: %w", err)
	}
	f := os.NewFile(uintptr(fd), path)
	if err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("Low Memory profile permits one backup, restore, scan or application build at a time. Retry after the current operation finishes")
	}
	return func() { _ = unix.Flock(fd, unix.LOCK_UN); _ = f.Close() }, nil
}
