//go:build linux

package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestHostingHomeExtractZIPAndTARGzip(t *testing.T) {
	home := newHostingHomeMutationFixture(t)
	site := Site{RuntimeUID: hostingHomeFixtureUID, RuntimeGID: hostingHomeFixtureGID}
	const example = "private archive content"
	zipPayload := hostingExtractFixtureZIP(t, []hostingExtractZIPMember{{name: "nested/settings.txt", body: example}})
	var tarPayload bytes.Buffer
	zippedTar := gzip.NewWriter(&tarPayload)
	writer := tar.NewWriter(zippedTar)
	if err := writer.WriteHeader(&tar.Header{Name: "./nested/settings.txt", Mode: 0777, Size: int64(len(example))}); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte(example)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zippedTar.Close(); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []struct {
		format  string
		payload []byte
	}{{"zip", zipPayload}, {"tar.gz", tarPayload.Bytes()}} {
		destination := "private/output-" + fixture.format
		if err := createHostingHomeDirectory(home, destination, site.RuntimeUID, site.RuntimeGID); err != nil {
			t.Fatal(err)
		}
		name := "private/content." + fixture.format
		putHostingExtractFixture(t, home, site, name, fixture.payload)
		if err := extractHostingHomeArchive(context.Background(), site, home, name, destination); err != nil {
			t.Fatalf("extract %s: %v", fixture.format, err)
		}
		filename := filepath.Join(home, destination, "nested", "settings.txt")
		body, err := os.ReadFile(filename)
		if err != nil || string(body) != example {
			t.Fatalf("read extracted %s: %q, %v", fixture.format, body, err)
		}
		info, err := os.Stat(filename)
		if err != nil {
			t.Fatal(err)
		}
		stat := info.Sys().(*syscall.Stat_t)
		if stat.Uid != uint32(site.RuntimeUID) || stat.Gid != uint32(site.RuntimeGID) || info.Mode().Perm()&0022 != 0 {
			t.Fatalf("incorrect ownership or permissions after extracting %s: %d:%d %04o", fixture.format, stat.Uid, stat.Gid, info.Mode().Perm())
		}
	}
	assertHostingExtractionStageRemoved(t, home)
}

func TestHostingHomeExtractProtectsExistingFilesAndWebsiteBoundary(t *testing.T) {
	home := newHostingHomeMutationFixture(t)
	site := Site{RuntimeUID: hostingHomeFixtureUID, RuntimeGID: hostingHomeFixtureGID}
	archiveName := "private/example.zip"
	putHostingExtractFixture(t, home, site, archiveName, hostingExtractFixtureZIP(t, []hostingExtractZIPMember{
		{name: "created.txt", body: "should only publish on success"},
		{name: "existing.txt", body: "must not replace original"},
	}))
	putHostingExtractFixture(t, home, site, "private/existing.txt", []byte("keep"))
	other := t.TempDir()
	if err := os.Symlink(other, filepath.Join(home, "private", "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(home, "ssl"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, destination := range []string{"private", "private/link", "ssl", other, "private/missing"} {
		if err := extractHostingHomeArchive(context.Background(), site, home, archiveName, destination); err == nil {
			t.Errorf("extract should refuse destination %q", destination)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "private", "created.txt")); !os.IsNotExist(err) {
		t.Fatalf("failed extraction published content: %v", err)
	}
	if body, err := os.ReadFile(filepath.Join(home, "private", "existing.txt")); err != nil || string(body) != "keep" {
		t.Fatalf("existing content changed: %q, %v", body, err)
	}
	entries, err := os.ReadDir(other)
	if err != nil || len(entries) != 0 {
		t.Fatalf("other home changed: %v, %v", entries, err)
	}
	assertHostingExtractionStageRemoved(t, home)
}

func TestHostingHomeExtractRejectsLinksAndManagedPaths(t *testing.T) {
	home := newHostingHomeMutationFixture(t)
	site := Site{RuntimeUID: hostingHomeFixtureUID, RuntimeGID: hostingHomeFixtureGID}
	cases := []hostingExtractZIPMember{
		{name: "settings/alias", body: "example-target", mode: os.ModeSymlink | 0777},
		{name: "ssl/settings.txt", body: "managed path"},
		{name: "nested/.litecp-stage/config.txt", body: "reserved staging path"},
	}
	for i, item := range cases {
		name := "private/archive-" + string(rune('A'+i)) + ".zip"
		putHostingExtractFixture(t, home, site, name, hostingExtractFixtureZIP(t, []hostingExtractZIPMember{
			{name: "valid.txt", body: "never published"}, item,
		}))
		if err := extractHostingHomeArchive(context.Background(), site, home, name, ""); err == nil {
			t.Errorf("accepted protected archive path %q", item.name)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "valid.txt")); !os.IsNotExist(err) {
		t.Fatalf("invalid archive published a file: %v", err)
	}
	assertHostingExtractionStageRemoved(t, home)
}

type hostingExtractZIPMember struct {
	name string
	body string
	mode os.FileMode
}

func hostingExtractFixtureZIP(t *testing.T, items []hostingExtractZIPMember) []byte {
	t.Helper()
	var payload bytes.Buffer
	writer := zip.NewWriter(&payload)
	for _, item := range items {
		header := &zip.FileHeader{Name: item.name}
		mode := item.mode
		if mode == 0 {
			mode = 0644
		}
		header.SetMode(mode)
		entry, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(item.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return payload.Bytes()
}

func putHostingExtractFixture(t *testing.T, home string, site Site, name string, payload []byte) {
	t.Helper()
	if _, err := uploadHostingHomeFile(home, name, site.RuntimeUID, site.RuntimeGID, bytes.NewReader(payload), 64<<10); err != nil {
		t.Fatal(err)
	}
}

func assertHostingExtractionStageRemoved(t *testing.T, home string) {
	t.Helper()
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".litecp-write-") {
			t.Fatalf("staging content left in website home: %q", entry.Name())
		}
	}
}
