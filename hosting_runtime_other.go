//go:build !linux

package main

import (
	"context"
	"errors"
	"io"
	"os"
)

func hostingHardlinksProtected() bool { return false }

func checkHostingHomeParents(_ Site) error {
	return errors.New("hosting account filesystem isolation requires Linux")
}

func openHostingHomeEntry(_ string, _ string, _ int) (*os.File, error) {
	return nil, errors.New("hosting account filesystem isolation requires Linux")
}

func openHostingHomeMetadata(home, relative string, uid int) (*os.File, error) {
	return openHostingHomeEntry(home, relative, uid)
}

func chmodHostingHomePath(_ string, _ string, _ int, _ string) error {
	return errors.New("hosting account filesystem isolation requires Linux")
}

func uploadHostingHomeFile(_ string, _ string, _, _ int, _ io.Reader, _ int64) (int64, error) {
	return 0, errors.New("hosting account filesystem isolation requires Linux")
}

func writeHostingHomeFile(_ string, _ string, _ int, _ io.Reader, _ int64) error {
	return errors.New("hosting account filesystem isolation requires Linux")
}

func createHostingHomeDirectory(_ string, _ string, _, _ int) error {
	return errors.New("hosting account filesystem isolation requires Linux")
}

func checkHostingFilesystem(_ context.Context, _ Site) error {
	return errors.New("hosting account filesystem isolation requires Linux")
}

func hostingTerminalPrivateEntries(_ context.Context, _ string, _ int) ([]string, error) {
	return nil, errors.New("hosting account filesystem isolation requires Linux")
}
