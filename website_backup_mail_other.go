//go:build !linux

package main

import (
	"os"
	"path/filepath"
)

func openWebsiteMailBackupRoot(root string) (*os.File, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, os.ErrPermission
	}
	return os.Open(root)
}

func openWebsiteMailBackupEntry(parent *os.File, name string, uid int) (*os.File, error) {
	if err := validateFileName(name); err != nil {
		return nil, err
	}
	filename := filepath.Join(parent.Name(), name)
	info, err := os.Lstat(filename)
	if err != nil {
		return nil, err
	}
	if (!info.IsDir() && !info.Mode().IsRegular()) || uid >= 0 {
		return nil, os.ErrPermission
	}
	return os.Open(filename)
}
