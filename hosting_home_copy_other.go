//go:build !linux

package main

import (
	"context"
	"errors"
)

func copyHostingHomePaths(_ context.Context, _ string, _ Site, _ []string, _ string) error {
	return errors.New("hosting file management requires Linux")
}
