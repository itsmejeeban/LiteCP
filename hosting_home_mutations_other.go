//go:build !linux

package main

import "errors"

var errHostingHomeMutationUnavailable = errors.New("hosting file management requires Linux")

func renameHostingHomePath(_, _, _ string, _ int) error {
	return errHostingHomeMutationUnavailable
}
func moveHostingHomePaths(_ string, _ []string, _ string, _ int) error {
	return errHostingHomeMutationUnavailable
}
func trashHostingHomePath(_ string, _ Site, _ string) (TrashEntry, error) {
	return TrashEntry{}, errHostingHomeMutationUnavailable
}
func listHostingHomeTrash(_ string, _ Site) ([]TrashEntry, error) {
	return nil, errHostingHomeMutationUnavailable
}
func restoreHostingHomeTrash(_ string, _ Site, _, _ string) (string, error) {
	return "", errHostingHomeMutationUnavailable
}
func purgeHostingHomeTrash(_ string, _ Site, _ string) error {
	return errHostingHomeMutationUnavailable
}
