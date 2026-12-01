//go:build linux
// +build linux

package main

import (
 "os"
 "golang.org/x/sys/unix"
)

func nativeBackupReclaim(file *os.File, offset, length int64) error {
 return unix.Fallocate(int(file.Fd()), unix.FALLOC_FL_PUNCH_HOLE|unix.FALLOC_FL_KEEP_SIZE, offset, length)
}

func nativeBackupCanReclaim(directory string) bool {
 probe, err := os.CreateTemp(directory, ".reclaim-probe-")
 if err != nil { return false }
 defer os.Remove(probe.Name())
 defer probe.Close()
 if _, err := probe.Write(make([]byte, 4096)); err != nil { return false }
 return nativeBackupReclaim(probe, 0, 4096) == nil
}
