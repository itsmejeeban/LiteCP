package main

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
)

const snapshotNameTimeLayout = "litecp-system-20060102-150405.zip"

// Give each scheduled job a distinct name, even if two servers write to the
// same destination in the same second. A name alone never authorizes pruning.
var scheduledSnapshotSuffix = regexp.MustCompile(`-auto-[A-Za-z0-9_-]{12}\.zip$`)

func scheduledSnapshotName(now time.Time) (string, error) {
	id, err := randomToken(9)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(now.UTC().Format(snapshotNameTimeLayout), ".zip") + "-auto-" + id + ".zip", nil
}

func generatedSnapshotTime(name string) (time.Time, bool) {
	base := scheduledSnapshotSuffix.ReplaceAllString(name, ".zip")
	stamp, err := time.Parse(snapshotNameTimeLayout, base)
	return stamp, err == nil && stamp.Format(snapshotNameTimeLayout) == base
}

func scheduledSnapshot(name string) bool {
	return scheduledSnapshotSuffix.MatchString(name) && generatedSnapshotName(name)
}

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
	if created, ok := generatedSnapshotTime(name); ok {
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
