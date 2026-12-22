//go:build !linux

package main

import (
	"os"
	"path/filepath"
)

func openWebsiteBackupRoot(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errWebsiteBackupSpecialFile
	}
	return os.Open(path)
}

func openWebsiteBackupChild(parent *os.File, name string) (*os.File, os.FileInfo, error) {
	path := filepath.Join(parent.Name(), name)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return nil, nil, errWebsiteBackupSpecialFile
	}
	child, err := os.Open(path)
	return child, info, err
}

func websiteBackupOwned(_ os.FileInfo, _ int) bool { return false }
