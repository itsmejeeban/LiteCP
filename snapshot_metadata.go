package main

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"time"
)

const snapshotNameTimeLayout = "litecp-system-20060102-150405.zip"

func snapshotListCreatedAt(root, name string, size int64) *time.Time {
	file, err := secureOpenManaged(root, name, os.O_RDONLY, 0)
	if err == nil {
		defer file.Close()
		if archive, err := zip.NewReader(file, size); err == nil {
			// LiteCP writes the manifest after the archive contents.
			for i := len(archive.File) - 1; i >= 0; i-- {
				entry := archive.File[i]
				if entry.Name != "manifest.json" || !entry.Mode().IsRegular() {
					continue
				}
				if input, err := entry.Open(); err == nil {
					created := snapshotManifestCreatedAt(input)
					_ = input.Close()
					if !created.IsZero() {
						return &created
					}
				}
				break
			}
		}
	}
	// The panel's generated filenames contain the UTC creation request time.
	if created, err := time.Parse(snapshotNameTimeLayout, name); err == nil {
		return &created
	}
	return nil
}

func snapshotManifestCreatedAt(input io.Reader) time.Time {
	// Only read the manifest header. The file inventory that follows it can
	// be large and is validated separately when inspecting the snapshot.
	decoder := json.NewDecoder(io.LimitReader(input, 64<<10))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return time.Time{}
	}
	var format string
	var schema int
	var created time.Time
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			break
		}
		var destination any
		switch key {
		case "format":
			destination = &format
		case "schema":
			destination = &schema
		case "createdAt":
			destination = &created
		default:
			var ignored json.RawMessage
			destination = &ignored
		}
		if err := decoder.Decode(destination); err != nil {
			break
		}
		if format == "litecp-system-snapshot" && schema == 1 && !created.IsZero() {
			return created.UTC()
		}
	}
	return time.Time{}
}
