//go:build !linux

package main

import (
	"context"
	"errors"
)

func hostingHardlinksProtected() bool { return false }

func checkHostingFilesystem(_ context.Context, _ Site) error {
	return errors.New("hosting account filesystem isolation requires Linux")
}
