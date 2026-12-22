//go:build !linux

package main

import (
	"context"
	"errors"
)

func archiveHostingHomePaths(_ context.Context, _ Site, _ string, _ []string, _ string) (FileEntry, error) {
	return FileEntry{}, errors.New("hosting account filesystem isolation requires Linux")
}
