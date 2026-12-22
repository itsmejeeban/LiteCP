//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

type websiteBackupTrashRecord struct {
	namespace string
	entry     TrashEntry
}

func restoreWebsiteBackupTrash(ctx context.Context, site Site, source string, manifest websiteBackupManifest, hosting bool) (int, error) {
	sourceRoot, err := openWebsiteBackupRoot(source)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer sourceRoot.Close()
	if !hostingSiteIDPattern.MatchString(manifest.SiteID) || !domainPattern.MatchString(manifest.Domain) ||
		site.RuntimeUID < 1000 || site.RuntimeGID <= 0 || checkHostingHomeParents(site) != nil ||
		hosting && (!manifest.Hosting || manifest.SiteID != site.ID || manifest.Domain != site.Domain) {
		return 0, errors.New("invalid website ownership for Trash restore")
	}
	records, err := inspectWebsiteBackupTrash(ctx, sourceRoot, manifest, hosting)
	if err != nil {
		return 0, err
	}
	if len(records) == 0 {
		return 0, nil
	}
	home, err := openSecureRoot(siteHome(site))
	if err != nil {
		return 0, err
	}
	defer unix.Close(home)
	var homeInfo unix.Stat_t
	if err := unix.Fstat(home, &homeInfo); err != nil {
		return 0, err
	}
	if homeInfo.Uid != 0 || homeInfo.Mode&0022 != 0 {
		return 0, errors.New("website home is not protected")
	}
	destination, err := openHostingHomeTrashDirectory(home, ".trash", true)
	if err != nil {
		return 0, err
	}
	defer unix.Close(destination)
	count := 0
	for _, record := range records {
		if err := ctx.Err(); err != nil {
			return count, err
		}
		restored, err := restoreWebsiteBackupTrashRecord(ctx, sourceRoot, destination, site, record)
		if restored {
			count++
		}
		if err != nil {
			return count, fmt.Errorf("restore Trash item %s: %w", record.entry.ID, err)
		}
	}
	return count, nil
}

func inspectWebsiteBackupTrash(ctx context.Context, source *os.File, manifest websiteBackupManifest, hosting bool) ([]websiteBackupTrashRecord, error) {
	direct, err := source.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	records := make([]websiteBackupTrashRecord, 0, len(direct))
	for _, entry := range direct {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		switch entry.Name() {
		case "hosting-files", "hosting-home":
			folder, _, err := openWebsiteBackupChild(source, entry.Name())
			if err != nil {
				return nil, err
			}
			items, readErr := folder.ReadDir(-1)
			if readErr == nil {
				for _, item := range items {
					record, inspectErr := inspectWebsiteBackupTrashItem(ctx, folder, manifest, entry.Name(), item.Name())
					if inspectErr != nil {
						readErr = inspectErr
						break
					}
					records = append(records, record)
				}
			}
			folder.Close()
			if readErr != nil {
				return nil, readErr
			}
		default:
			if hosting {
				return nil, errors.New("administrator Trash is outside the hosting account backup scope")
			}
			record, err := inspectWebsiteBackupTrashItem(ctx, source, manifest, "", entry.Name())
			if err != nil {
				return nil, err
			}
			records = append(records, record)
		}
	}
	return records, nil
}

func inspectWebsiteBackupTrashItem(ctx context.Context, namespace *os.File, manifest websiteBackupManifest, kind, id string) (websiteBackupTrashRecord, error) {
	record := websiteBackupTrashRecord{namespace: kind}
	if err := ctx.Err(); err != nil {
		return record, err
	}
	if id == "" || safeSiteID(id) != id || kind == "hosting-home" && !isHostingHomeTrashID(id) {
		return record, errors.New("invalid Trash entry identifier")
	}
	directory, _, err := openWebsiteBackupChild(namespace, id)
	if err != nil {
		return record, err
	}
	defer directory.Close()
	parts, err := directory.ReadDir(3)
	if err != nil && !errors.Is(err, io.EOF) {
		return record, err
	}
	if len(parts) != 2 {
		return record, errors.New("Trash entry requires metadata and a payload")
	}
	metadata, info, err := openWebsiteBackupChild(directory, "metadata.json")
	if err != nil {
		return record, err
	}
	defer metadata.Close()
	if !info.Mode().IsRegular() || info.Size() > 65536 {
		return record, errors.New("invalid Trash entry metadata")
	}
	decoder := json.NewDecoder(io.LimitReader(metadata, 65536))
	entry := &record.entry
	// The site ID remains stable if its domain was renamed after deletion.
	if decoder.Decode(entry) != nil || decoder.Decode(new(any)) != io.EOF || entry.ID != id ||
		entry.SiteID != manifest.SiteID || !domainPattern.MatchString(entry.Domain) || entry.Size < 0 {
		return record, errors.New("Trash entry does not match its source website")
	}
	clean, err := cleanHostingHomeRequestPath(entry.OriginalPath)
	if err != nil || clean == "" || clean != entry.OriginalPath {
		return record, errors.New("invalid original Trash path")
	}
	if kind == "hosting-home" {
		if _, err := cleanHostingHomePath(clean); err != nil {
			return record, errors.New("invalid scoped Trash path")
		}
	}
	switch clean {
	case "public_html", "public_ftp", "tmp", "backups", "logs", "ssl", "etc":
		if kind != "hosting-files" {
			return record, errors.New("managed website directory cannot be restored from Trash")
		}
	}
	if clean == ".trash" || strings.HasPrefix(clean, ".trash/") {
		return record, errors.New("nested Trash cannot be restored")
	}
	entry.Name = filepath.Base(clean)
	payload, info, err := openWebsiteBackupChild(directory, "payload")
	if err != nil {
		return record, err
	}
	defer payload.Close()
	if info.IsDir() && entry.Type != "directory" || !info.IsDir() && entry.Type != "file" {
		return record, errors.New("Trash metadata and payload type do not match")
	}
	return record, nil
}

func restoreWebsiteBackupTrashRecord(ctx context.Context, source *os.File, destination int, site Site, record websiteBackupTrashRecord) (bool, error) {
	if record.namespace != "" {
		input, _, err := openWebsiteBackupChild(source, record.namespace)
		if err != nil {
			return false, err
		}
		defer input.Close()
		source = input
		namespace, err := openHostingHomeTrashDirectory(destination, record.namespace, true)
		if err != nil {
			return false, err
		}
		defer unix.Close(namespace)
		destination = namespace
	}
	var exists unix.Stat_t
	err := unix.Fstatat(destination, record.entry.ID, &exists, unix.AT_SYMLINK_NOFOLLOW)
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	input, _, err := openWebsiteBackupChild(source, record.entry.ID)
	if err != nil {
		return false, err
	}
	defer input.Close()
	token, err := randomToken(12)
	if err != nil {
		return false, err
	}
	name := ".litecp-restore-" + safeSiteID(token)
	if err := unix.Mkdirat(destination, name, 0700); err != nil {
		return false, err
	}
	stage, err := openHostingHomeTrashDirectory(destination, name, false)
	if err != nil {
		_ = unix.Unlinkat(destination, name, unix.AT_REMOVEDIR)
		return false, err
	}
	defer unix.Close(stage)
	published := false
	defer func() {
		if !published {
			_ = cleanHostingHomeStage(stage)
			_ = unix.Unlinkat(destination, name, unix.AT_REMOVEDIR)
		}
	}()
	if err := copyWebsiteBackupTrashPayload(ctx, input, stage, site, "payload", 0); err != nil {
		return false, err
	}
	entry := record.entry
	entry.SiteID = site.ID
	entry.Domain = site.Domain
	if err := writeHostingHomeTrashMetadata(stage, entry); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := commitHostingHomeRename(destination, name, destination, entry.ID); err != nil {
		if errors.Is(err, os.ErrExist) {
			return false, nil
		}
		return false, err
	}
	published = true
	return true, nil
}

func copyWebsiteBackupTrashPayload(ctx context.Context, source *os.File, destination int, site Site, name string, depth int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if depth > 256 {
		return errors.New("Trash restore exceeds supported directory depth")
	}
	input, info, err := openWebsiteBackupChild(source, name)
	if err != nil {
		return err
	}
	defer input.Close()
	if !info.IsDir() {
		_, err := secureWriteManagedAt(destination, destination, name, migrationContextReader{ctx, input}, info.Size(), 0640, site.RuntimeUID, site.RuntimeGID, true, nil)
		return err
	}
	if err := unix.Mkdirat(destination, name, 0750); err != nil {
		return err
	}
	fd, err := openHostingHomeChild(destination, name)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	folder, err := unix.Open("/proc/self/fd/"+strconv.Itoa(fd), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(folder)
	if err := unix.Fchown(folder, site.RuntimeUID, site.RuntimeGID); err != nil {
		return err
	}
	for {
		batch, readErr := input.ReadDir(128)
		for _, item := range batch {
			if err := copyWebsiteBackupTrashPayload(ctx, input, folder, site, item.Name(), depth+1); err != nil {
				return err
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
