package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
)

const (
	manualBackupFolder      = "backups/manual"
	manualBackupTrashPrefix = "manual_backup_"
)

type manualBackupTrashResult struct {
	Moved   int `json:"moved"`
	Skipped int `json:"skipped"`
}

func (a *App) canTrashManualBackups(r *http.Request, site Site) bool {
	return sitePublicPath(site) == "public_html" && hostingAccountFromRequest(r) == nil && a.signedInAPIOwner(r)
}

// Each record moves as a unit, so restoring a Trash item restores both its ZIP
// and the metadata used by the website backup list. Never move the repository.
func (s *System) trashLocalManualBackups(ctx context.Context, site Site) (manualBackupTrashResult, error) {
	var result manualBackupTrashResult
	root := filepath.Join(managedSiteRoot(site), manualBackupFolder)
	trash := s.siteTrashRoot(site)
	if site.hostingPublicFiles || !websiteBackupPathWithoutLinks(root) {
		return result, errors.New("Manual backup storage could not be verified.")
	}
	if !s.demo {
		if root != s.websiteBackupsRoot(site) || !hostingWebsiteBackupRootVerified(root) {
			return result, errors.New("Manual backup storage could not be verified.")
		}
		if !hostingWebsiteBackupRootVerified(trash) {
			return result, errors.New("Website Trash storage could not be verified.")
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return result, errors.New("Unable to read manual backup storage.")
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if !entry.IsDir() || !completedLocalManualBackup(root, entry.Name(), site.ID) {
			result.Skipped++
			continue
		}
		if _, err := s.moveManagedPathToTrash(site, manualBackupFolder+"/"+entry.Name(), manualBackupTrashPrefix); err != nil {
			return result, errors.New("Could not move a backup. Review Trash and the remaining backups before retrying.")
		}
		result.Moved++
	}
	return result, nil
}

func completedLocalManualBackup(root, id, siteID string) bool {
	if !liveJobIDPattern.MatchString(id) {
		return false
	}
	directory := filepath.Join(root, id)
	// A newly allocated job always uses a new directory. Don't hold the
	// global worker lock while inspecting the archive or moving files.
	websiteBackupWorkers.Lock()
	active := websiteBackupWorkers.active[directory]
	websiteBackupWorkers.Unlock()
	if active {
		return false
	}
	// Check metadata before opening it. A saved upload has no job.json, while
	// a background job can publish its ZIP before the remote upload finishes.
	files, err := os.ReadDir(directory)
	if err != nil {
		return false
	}
	for _, file := range files {
		info, err := file.Info()
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
		if (file.Name() == "manifest.json" || file.Name() == "job.json") && info.Size() > websiteBackupManifestLimit {
			return false
		}
		if file.Name() == "job.json" {
			var job websiteBackupJob
			data, err := os.ReadFile(filepath.Join(directory, "job.json"))
			if err != nil || json.Unmarshal(data, &job) != nil || job.ID != id || job.SiteID != siteID || job.Status != "complete" {
				return false
			}
		}
	}
	item, err := loadWebsiteZIPBackup(root, id, siteID)
	return err == nil && domainPattern.MatchString(item.Domain) && !item.RemoteOnly && item.RemotePath == "" && item.DestinationID == ""
}
