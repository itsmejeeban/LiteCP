package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type websiteBackupCronSummary struct {
	Name     string `json:"name"`
	Schedule string `json:"schedule"`
}

func (a *App) describeWebsiteBackup(ctx context.Context, stage string, preview *MigrationPreview) error {
	m := preview.WebsiteBackup
	if m == nil {
		return nil
	}
	services := filepath.Join(stage, "files", "services")
	if m.Mail {
		addresses, err := a.inspectWebsiteBackupMail(ctx, Site{ID: m.SiteID, Domain: m.Domain}, services)
		if err != nil {
			return err
		}
		preview.BackupMailboxes = addresses
	}
	if m.DNS {
		data, err := os.ReadFile(filepath.Join(services, websiteBackupDNSPart))
		if err != nil {
			return err
		}
		zone, err := decodeWebsiteBackupDNS(data)
		if err != nil || zone.Domain != m.Domain || zone.SiteID != m.SiteID {
			return errors.New("website backup DNS definition does not match its manifest")
		}
		records := len(zone.Zone.Records)
		preview.BackupDNSRecords = &records
	}
	if m.Cron {
		data, err := os.ReadFile(filepath.Join(services, websiteBackupCronPart))
		if err != nil {
			return err
		}
		cron, err := decodeWebsiteBackupCron(data)
		if err != nil || cron.Domain != m.Domain || cron.SiteID != m.SiteID {
			return errors.New("website backup cron definition does not match its manifest")
		}
		preview.BackupBuiltInCron = cron.BuiltIn
		for _, job := range cron.Jobs {
			preview.BackupCronJobs = append(preview.BackupCronJobs, websiteBackupCronSummary{Name: job.Name, Schedule: job.Schedule})
		}
	}
	return nil
}

func (a *App) restoreWebsiteBackupComponent(w http.ResponseWriter, r *http.Request, target Site, stage string, m *websiteBackupManifest, action string) {
	if !a.signedInAPIOwner(r) {
		writeError(w, http.StatusForbidden, "A signed-in panel administrator is required to restore website services.")
		return
	}
	if m == nil {
		writeError(w, http.StatusBadRequest, "This backup has no website service manifest.")
		return
	}
	if target.Domain != m.Domain {
		writeError(w, http.StatusConflict, "Restore website services to the exact domain recorded in the backup.")
		return
	}
	dir := filepath.Join(stage, "files", "services")
	var err error
	switch {
	case action == "mail" && m.Mail:
		err = a.restoreWebsiteBackupMail(r.Context(), target, dir)
	case action == "dns" && m.DNS:
		var data []byte
		data, err = os.ReadFile(filepath.Join(dir, websiteBackupDNSPart))
		if err == nil {
			err = a.restoreWebsiteBackupDNS(r.Context(), target, m.SiteID, data)
		}
	case action == "cron" && m.Cron:
		var data []byte
		data, err = os.ReadFile(filepath.Join(dir, websiteBackupCronPart))
		if err == nil {
			_, _, err = a.restoreWebsiteBackupCron(r.Context(), target, m.SiteID, data)
		}
	default:
		err = errors.New("this backup does not contain the selected website service")
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.store.AddActivity("Website service restored", target.Domain+" · "+action, "success")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// Restore files from an already validated backup stage. The managed home stays
// root-owned and each new file is placed through the existing site boundary.
func restoreHostingBackupHome(ctx context.Context, site Site, source string) error {
	home, err := checkedHostingHome(site)
	if err != nil {
		return err
	}
	type entry struct {
		path string
		dir  bool
	}
	var entries []entry
	err = filepath.WalkDir(source, func(current string, info fs.DirEntry, readErr error) error {
		if readErr != nil {
			return readErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		relative, err := filepath.Rel(source, current)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		relative = filepath.ToSlash(relative)
		top, _, _ := strings.Cut(relative, "/")
		if excludedNativeHomeCapturePath(top) || !hostingPrivateEntryAllowed(top) {
			return errors.New("backup contains a protected home path")
		}
		for _, part := range strings.Split(relative, "/") {
			if validateFileName(part) != nil || strings.HasPrefix(part, ".litecp-") {
				return errors.New("backup contains an invalid home path")
			}
		}
		if !info.IsDir() && !info.Type().IsRegular() {
			return errors.New("unsupported home backup member")
		}
		target, err := openHostingHomeEntry(home, relative, site.RuntimeUID)
		if err == nil {
			stat, statErr := target.Stat()
			target.Close()
			if statErr != nil {
				return statErr
			}
			if info.IsDir() && stat.IsDir() {
				return nil
			}
			return fmt.Errorf("restore destination already exists: %s", relative)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		entries = append(entries, entry{relative, info.IsDir()})
		return nil
	})
	if err != nil {
		return err
	}
	for _, item := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if item.dir {
			err = createHostingHomeDirectory(home, item.path, site.RuntimeUID, site.RuntimeGID)
		} else {
			var sourceFile *os.File
			sourceFile, err = secureOpenManaged(source, item.path, os.O_RDONLY, 0)
			if err == nil {
				_, err = uploadHostingHomeFile(home, item.path, site.RuntimeUID, site.RuntimeGID, migrationContextReader{ctx, sourceFile}, folderMigrationExtractLimit)
				sourceFile.Close()
			}
		}
		if err != nil {
			return fmt.Errorf("private restore stopped at %s: %w", item.path, err)
		}
	}
	return nil
}

func containsBackupRoot(roots []string, selected string) bool {
	for _, root := range roots {
		if root == selected {
			return true
		}
	}
	return false
}

func (a *App) applyWebsiteBackupTrash(w http.ResponseWriter, r *http.Request, target Site, stage string, manifest *websiteBackupManifest, hosting bool) {
	account := hostingAccountFromRequest(r)
	if hosting {
		if account == nil || account.SiteID != target.ID {
			writeError(w, http.StatusForbidden, "This Trash belongs to another website.")
			return
		}
	} else if !a.signedInAPIOwner(r) {
		writeError(w, http.StatusForbidden, "A signed-in panel administrator is required to restore administrator Trash.")
		return
	}
	if manifest == nil || !manifest.Operations || manifest.Domain != target.Domain ||
		hosting && (!manifest.Hosting || manifest.SiteID != target.ID) {
		writeError(w, http.StatusBadRequest, "Select a matching website backup with operational files.")
		return
	}
	n, err := restoreWebsiteBackupTrash(r.Context(), target, filepath.Join(stage, "files", "operations", ".trash"), *manifest, hosting)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	a.store.AddActivity("Website Trash restored", target.Domain, "success")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "restored": n})
}
