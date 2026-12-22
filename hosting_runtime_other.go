//go:build !linux

package main

import (
	"context"
	"errors"
	"os"
)

func hostingHardlinksProtected() bool { return false }

func checkHostingHomeParents(_ Site) error {
	return errors.New("hosting account filesystem isolation requires Linux")
}

func openHostingHomeEntry(_ string, _ string, _ int) (*os.File, error) {
	return nil, errors.New("hosting account filesystem isolation requires Linux")
}

func checkHostingFilesystem(_ context.Context, _ Site) error {
	return errors.New("hosting account filesystem isolation requires Linux")
}

func hostingTerminalPrivateEntries(_ context.Context, _ string, _ int) ([]string, error) {
	return nil, errors.New("hosting account filesystem isolation requires Linux")
}
