//go:build !linux

package main

import (
	"context"
	"errors"
	"os"
)

func restoreWebsiteBackupTrash(_ context.Context, _ Site, source string, _ websiteBackupManifest, _ bool) (int, error) {
	if _, err := os.Lstat(source); errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	return 0, errors.New("protected website Trash restore requires Linux")
}
