package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type websiteBackupTree uint8

const (
	websiteBackupPublicTree websiteBackupTree = iota
	websiteBackupPrivateTree
	websiteBackupOperationsTree
)

type websiteBackupFileReport struct {
	Files   int
	Bytes   int64
	Skipped int
}

func (report websiteBackupFileReport) warnings() []string {
	if report.Skipped == 0 {
		return nil
	}
	return []string{fmt.Sprintf("%d file or folder entries were unavailable or outside the archive scope.", report.Skipped)}
}

func (report *websiteBackupFileReport) add(other websiteBackupFileReport) {
	report.Files += other.Files
	report.Bytes += other.Bytes
	report.Skipped += other.Skipped
}

func zipHostingWebsitePublicFiles(ctx context.Context, site Site, destination string) (websiteBackupFileReport, error) {
	return zipScopedWebsiteBackupTree(ctx, site.Root, destination, "public_html", site.RuntimeUID, site.ID, websiteBackupPublicTree)
}

func zipWebsiteBackupHome(ctx context.Context, home, destination string, hostingUID int) (websiteBackupFileReport, error) {
	return zipScopedWebsiteBackupTree(ctx, home, destination, "home", hostingUID, "", websiteBackupPrivateTree)
}

func zipWebsiteBackupOperations(ctx context.Context, home, destination string, hostingUID int, siteID ...string) (websiteBackupFileReport, error) {
	var id string
	if len(siteID) != 0 {
		id = siteID[0]
	}
	return zipScopedWebsiteBackupTree(ctx, home, destination, "operations", hostingUID, id, websiteBackupOperationsTree)
}

func zipScopedWebsiteBackupTree(ctx context.Context, root, destination, prefix string, hostingUID int, siteID string, kind websiteBackupTree) (report websiteBackupFileReport, resultErr error) {
	base, err := openWebsiteBackupRoot(root)
	if err != nil {
		return report, err
	}
	defer base.Close()
	if hostingUID > 0 {
		info, err := base.Stat()
		if err != nil {
			return report, err
		}
		if kind == websiteBackupPublicTree && !websiteBackupOwned(info, hostingUID) ||
			kind != websiteBackupPublicTree && (!websiteBackupOwned(info, 0) || info.Mode().Perm()&0022 != 0) {
			return report, errors.New("website backup source ownership could not be verified")
		}
	}
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return report, err
	}
	defer func() {
		if err := output.Close(); resultErr == nil {
			resultErr = err
		}
		if resultErr != nil {
			_ = os.Remove(destination)
		}
	}()
	arch := zip.NewWriter(output)
	tree := websiteBackupWalker{ctx: ctx, kind: kind, hostingUID: hostingUID, siteID: siteID, stage: filepath.Dir(destination), report: &report, archive: arch, prefix: prefix}
	err = tree.walk(base, nil)
	closeErr := arch.Close()
	if err != nil {
		return report, err
	}
	return report, closeErr
}

type websiteBackupWalker struct {
	ctx        context.Context
	kind       websiteBackupTree
	hostingUID int
	siteID     string
	stage      string
	report     *websiteBackupFileReport
	archive    *zip.Writer
	prefix     string
	entries    int
}

func (walker *websiteBackupWalker) walk(base *os.File, parents []string) error {
	for {
		batch, readErr := base.ReadDir(128)
		for _, entry := range batch {
			if err := walker.ctx.Err(); err != nil {
				return err
			}
			parts := append(parents, entry.Name())
			relative := strings.Join(parts, "/")
			if !walker.included(parts, relative) {
				continue
			}
			if clean, err := safeArchiveName(relative); err != nil || clean != relative {
				return fmt.Errorf("unsupported backup path %q", relative)
			}
			walker.entries++
			if walker.entries > maxBackupMembers || len(parts) > 256 {
				return errors.New("website backup exceeds supported file count or depth")
			}
			if err := walker.capture(base, parts, relative); err != nil {
				return fmt.Errorf("capture %s: %w", relative, err)
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func (walker *websiteBackupWalker) included(parts []string, relative string) bool {
	switch walker.kind {
	case websiteBackupPrivateTree:
		if excludedNativeHomeCapturePath(relative) {
			return false
		}
		return walker.hostingUID <= 0 || (hostingPrivateEntryAllowed(parts[0]) && !strings.HasPrefix(parts[len(parts)-1], ".litecp-"))
	case websiteBackupOperationsTree:
		if parts[0] != "logs" && parts[0] != "tmp" && parts[0] != ".trash" {
			return false
		}
		// Don't nest complete backup archives inside subsequent website backups.
		if parts[0] == ".trash" && len(parts) > 1 && (strings.HasPrefix(parts[1], manualBackupTrashPrefix) || strings.HasPrefix(parts[len(parts)-1], ".litecp-restore-")) {
			return false
		}
		if walker.hostingUID <= 0 || parts[0] != ".trash" || len(parts) == 1 {
			return true
		}
		if parts[1] != "hosting-files" && parts[1] != "hosting-home" {
			return false
		}
		return len(parts) <= 3 || parts[3] == "payload" || (len(parts) == 4 && parts[3] == "metadata.json")
	}
	return true
}

func (walker *websiteBackupWalker) authorized(parts []string, info os.FileInfo) bool {
	if walker.hostingUID <= 0 {
		return true
	}
	switch {
	case walker.kind == websiteBackupOperationsTree && parts[0] == "logs":
		if info.IsDir() {
			return websiteBackupOwned(info, 0) && info.Mode().Perm()&0022 == 0
		}
		return len(parts) > 1
	case walker.kind == websiteBackupOperationsTree && parts[0] == ".trash" &&
		(len(parts) <= 3 || parts[3] == "metadata.json"):
		return websiteBackupOwned(info, 0) && info.Mode().Perm()&0077 == 0
	default:
		return websiteBackupOwned(info, walker.hostingUID)
	}
}

func (walker *websiteBackupWalker) capture(base *os.File, parts []string, relative string) error {
	file, info, err := openWebsiteBackupChild(base, parts[len(parts)-1])
	if err != nil {
		if errors.Is(err, errWebsiteBackupSpecialFile) || errors.Is(err, os.ErrNotExist) || errors.Is(err, errWebsiteBackupCrossMount) {
			walker.report.Skipped++
			return nil
		}
		return err
	}
	defer file.Close()
	if walker.kind == websiteBackupOperationsTree && len(parts) == 1 && !info.IsDir() || !walker.authorized(parts, info) {
		walker.report.Skipped++
		return nil
	}
	if walker.hostingUID > 0 && walker.kind == websiteBackupOperationsTree && parts[0] == ".trash" &&
		len(parts) == 3 && (!info.IsDir() || !walker.validHostingTrashItem(file, parts)) {
		walker.report.Skipped++
		return nil
	}
	if info.IsDir() {
		if err := walker.write(relative, info, nil); err != nil {
			return err
		}
		return walker.walk(file, parts)
	}
	if walker.kind == websiteBackupOperationsTree && parts[0] == "tmp" {
		return walker.captureTemporaryFile(relative, file, info)
	}
	return walker.write(relative, info, file)
}

func (walker *websiteBackupWalker) validHostingTrashItem(directory *os.File, parts []string) bool {
	if walker.siteID == "" || (parts[1] == "hosting-home" && !isHostingHomeTrashID(parts[2])) || safeSiteID(parts[2]) != parts[2] {
		return false
	}
	metadata, stat, err := openWebsiteBackupChild(directory, "metadata.json")
	if err != nil {
		return false
	}
	defer metadata.Close()
	if !stat.Mode().IsRegular() || !websiteBackupOwned(stat, 0) || stat.Mode().Perm()&0077 != 0 || stat.Size() > 65536 {
		return false
	}
	var entry TrashEntry
	if json.NewDecoder(io.LimitReader(metadata, 65536)).Decode(&entry) != nil || entry.ID != parts[2] || entry.SiteID != walker.siteID {
		return false
	}
	payload, stat, err := openWebsiteBackupChild(directory, "payload")
	if err != nil {
		return false
	}
	defer payload.Close()
	return websiteBackupOwned(stat, walker.hostingUID) && ((entry.Type == "directory" && stat.IsDir()) || (entry.Type == "file" && stat.Mode().IsRegular()))
}

func (walker *websiteBackupWalker) captureTemporaryFile(relative string, file *os.File, initial os.FileInfo) error {
	if initial.Size() < 0 || initial.Size() > folderMigrationExtractLimit-walker.report.Bytes {
		return errors.New("website backup exceeds supported size accounting")
	}
	staged, err := os.CreateTemp(walker.stage, ".website-backup-tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = staged.Close(); _ = os.Remove(staged.Name()) }()
	if _, err = io.CopyN(staged, migrationContextReader{walker.ctx, file}, initial.Size()); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	after, statErr := file.Stat()
	if err != nil || statErr != nil || after.Size() != initial.Size() || !after.ModTime().Equal(initial.ModTime()) {
		walker.report.Skipped++
		return nil
	}
	if _, err := staged.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return walker.write(relative, initial, staged)
}

func (walker *websiteBackupWalker) write(relative string, info os.FileInfo, source io.Reader) error {
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name = walker.prefix + "/" + relative
	if info.IsDir() {
		header.Name += "/"
		_, err = walker.archive.CreateHeader(header)
		return err
	}
	if info.Size() < 0 || info.Size() > folderMigrationExtractLimit-walker.report.Bytes {
		return errors.New("website backup exceeds supported size accounting")
	}
	header.Method = zip.Deflate
	target, err := walker.archive.CreateHeader(header)
	if err != nil {
		return err
	}
	// A pinned regular file may grow while read. Only capture the size observed at open.
	if _, err = io.CopyN(target, migrationContextReader{walker.ctx, source}, info.Size()); err != nil {
		return err
	}
	walker.report.Files++
	walker.report.Bytes += info.Size()
	return nil
}

var (
	errWebsiteBackupSpecialFile = errors.New("link or special file is outside backup scope")
	errWebsiteBackupCrossMount  = errors.New("mount is outside backup scope")
)
