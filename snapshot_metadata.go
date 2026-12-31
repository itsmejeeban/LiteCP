package main

import (
	"archive/zip"
	"encoding/json"
	"io"
	"net"
	"os"
	"regexp"
	"strings"
	"time"
)

const snapshotStemLayout = "litecp-system-20060102-150405"
const snapshotNameTimeLayout = snapshotStemLayout + ".zip" // Legacy manual names.

// Keep filenames portable and leave room for transfer suffixes. Linux hostnames
// are at most 64 bytes. Never interpolate arbitrary host text into remote paths.
const snapshotHostPattern = `[A-Za-z0-9_][A-Za-z0-9._-]{0,127}`

var snapshotHost = regexp.MustCompile(`^` + snapshotHostPattern + `$`)
var snapshotFilename = regexp.MustCompile(`^(litecp-system-[0-9]{8}-[0-9]{6})(-host-(` + snapshotHostPattern + `?)-ip-([a-f0-9._]{2,39}|unknown))?(-auto-[A-Za-z0-9_-]{12})?\.zip$`)

func snapshotHostLabel(host string) string {
	host = strings.TrimSuffix(host, ".")
	if !snapshotHost.MatchString(host) || strings.Contains(host, "..") || strings.HasSuffix(host, ".") {
		return "unknown-host"
	}
	return host
}

func snapshotIPLabel(ip net.IP) string {
	if !ip.IsGlobalUnicast() {
		return "unknown"
	}
	return strings.ReplaceAll(ip.String(), ":", "_")
}

func snapshotNameFor(now time.Time, host string, ip net.IP) string {
	return now.UTC().Format(snapshotStemLayout) + "-host-" + snapshotHostLabel(host) + "-ip-" + snapshotIPLabel(ip) + ".zip"
}

func newSnapshotName(now time.Time) string {
	host, _ := os.Hostname()
	ip := net.ParseIP(primaryIP())
	// primaryIP prefers IPv4 and returns loopback on IPv6-only hosts.
	if !ip.IsGlobalUnicast() {
		addresses, _ := net.InterfaceAddrs()
		for _, address := range addresses {
			if candidate, _, err := net.ParseCIDR(address.String()); err == nil && candidate.IsGlobalUnicast() {
				ip = candidate
				break
			}
		}
	}
	return snapshotNameFor(now, host, ip)
}

// Give each scheduled job a distinct name, even if two servers write to the
// same destination in the same second. A name alone never authorizes pruning.
func scheduledSnapshotName(now time.Time) (string, error) {
	id, err := randomToken(9)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(newSnapshotName(now), ".zip") + "-auto-" + id + ".zip", nil
}

// History, retention and remote deletion must agree on both filename formats.
func parseSnapshotName(name string) (stamp time.Time, automatic, valid bool) {
	parts := snapshotFilename.FindStringSubmatch(name)
	if parts == nil {
		return time.Time{}, false, false
	}
	if host, address := parts[3], parts[4]; host != "" {
		ip := net.ParseIP(strings.ReplaceAll(address, "_", ":"))
		if snapshotHostLabel(host) != host || snapshotIPLabel(ip) != address {
			return time.Time{}, false, false
		}
	}
	t, err := time.Parse(snapshotStemLayout, parts[1])
	if err != nil {
		return time.Time{}, false, false
	}
	return t, parts[5] != "", true
}

func generatedSnapshotTime(name string) (time.Time, bool) {
	stamp, _, valid := parseSnapshotName(name)
	return stamp, valid
}

func scheduledSnapshot(name string) bool {
	_, automatic, _ := parseSnapshotName(name)
	return automatic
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
