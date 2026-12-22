//go:build !linux

package main

import (
	"context"
	"errors"
)

func extractHostingHomeArchive(_ context.Context, _ Site, _, _, _ string) error {
	return errors.New("hosting account filesystem isolation requires Linux")
}
