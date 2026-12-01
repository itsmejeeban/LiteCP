//go:build !linux
// +build !linux

package main

import "os"

func nativeBackupReclaim(file *os.File, offset, length int64) error { return nil }
func nativeBackupCanReclaim(directory string) bool { return false }
