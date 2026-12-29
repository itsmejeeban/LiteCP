package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type restorableBackup struct {
	ID               string    `json:"id"`
	SiteID           string    `json:"siteId"`
	Domain           string    `json:"domain"`
	Name             string    `json:"name"`
	Kind             string    `json:"kind"`
	Size             int64     `json:"size"`
	CreatedAt        time.Time `json:"createdAt"`
	Local            bool      `json:"local"`
	Remote           bool      `json:"remote"`
	RemoteRecorded   bool      `json:"remoteRecorded"`
	Destination      string    `json:"destination"`
	DestinationID    string    `json:"destinationId,omitempty"`
	LocalPath        string    `json:"localPath,omitempty"`
	RemoteLocation   string    `json:"remoteLocation,omitempty"`
	WebsiteExists    bool      `json:"websiteExists"`
	InspectionSiteID string    `json:"inspectionSiteId,omitempty"`
}

// Show the recorded object, including its run folder, even if a destination
// has since been renamed. Never display credentials or B2 version queries.
func (b *restorableBackup) setLocations(owner bool, local, remote, destinationID string) {
	if b.RemoteRecorded {
		b.DestinationID = destinationID
	}
	if !owner {
		return
	}
	if b.Local {
		b.LocalPath = local
	}
	if !b.RemoteRecorded {
		return
	}
	u, err := url.Parse(remote)
	if err != nil || u.Hostname() == "" {
		return
	}
	switch u.Scheme {
	case "ftp", "ftps", "sftp", "https":
		b.RemoteLocation = (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
	}
}

func availableHistoryLocal(b Backup) bool {
	if !validScheduledBackupPath(b.Path) {
		return false
	}
	resolved, err := filepath.EvalSymlinks(b.Path)
	if err != nil || filepath.Clean(resolved) != filepath.Clean(b.Path) {
		return false
	}
	info, err := os.Lstat(b.Path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0 && info.Size() == b.Size
}
func (a *App) backupRestoreInventory(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	state := a.store.PublicState()
	owner := a.signedInAPIOwner(r)
	items := []restorableBackup{}
	warnings := []string{}
	sites := append([]Site{}, state.Sites...)
	if entries, err := os.ReadDir(retainedWebsiteBackupRoot); err == nil {
		for _, entry := range entries {
			if site, e := retainedWebsite(entry.Name()); e == nil {
				sites = append(sites, site)
			}
		}
	}
	seenManual := map[string]bool{}
	for _, site := range sites {
		root := a.system.websiteBackupsRoot(site)
		if _, err := os.Stat(filepath.Join(retainedWebsiteDirectory(site.ID), "backups", "manual")); err == nil {
			root = filepath.Join(retainedWebsiteDirectory(site.ID), "backups", "manual")
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				warnings = append(warnings, "Cannot read local website backups for "+site.Domain)
			}
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			b, err := loadWebsiteZIPBackup(root, entry.Name(), site.ID)
			if err != nil {
				continue
			}
			if seenManual[b.ID] {
				continue
			}
			seenManual[b.ID] = true
			item := restorableBackup{ID: b.ID, SiteID: b.SiteID, Domain: site.Domain, Name: site.Domain + "-" + b.ID + ".zip", Kind: "website-zip", Size: b.Size, CreatedAt: b.CreatedAt, Local: !b.RemoteOnly, Remote: b.RemotePath != "", RemoteRecorded: b.RemotePath != "", Destination: b.DestinationID}
			item.setLocations(owner, filepath.Join(root, b.ID, "website.zip"), b.RemotePath, b.DestinationID)
			if current := a.store.SiteByDomain(site.Domain); current != nil {
				item.WebsiteExists = true
				if current.ID != b.SiteID {
					// Never change the owner ID used for lookup, deletion or full restore.
					item.InspectionSiteID = current.ID
				}
			}
			items = append(items, item)
		}
	}
	var mu sync.Mutex
	queue := make(chan Backup)
	var workers sync.WaitGroup
	for i := 0; i < 4; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for b := range queue {
				if backupInProgress(b.Status) || b.Size <= 0 {
					continue
				}
				item := restorableBackup{ID: b.ID, SiteID: b.SiteID, Domain: b.Domain, Name: filepath.Base(b.Path), Kind: "history", Size: b.Size, CreatedAt: b.CreatedAt, Local: availableHistoryLocal(b), RemoteRecorded: b.RemotePath != "", Destination: b.DestinationName, WebsiteExists: a.store.SiteByID(b.SiteID) != nil}
				item.setLocations(owner, b.Path, b.RemotePath, b.DestinationID)
				var warning string
				if b.RemotePath != "" {
					if destination := a.store.BackupDestinationByID(b.DestinationID); destination != nil {
						if err := a.system.historyRemoteOperation(ctx, destination, b, "stat", ""); err == nil {
							item.Remote = true
						} else {
							warning = "Remote backup unavailable for " + b.Domain + " (" + b.DestinationName + "): " + err.Error()
						}
					} else {
						warning = "Remote destination is no longer attached for " + b.Domain
					}
				}
				mu.Lock()
				if item.Local || item.Remote {
					items = append(items, item)
				}
				if warning != "" {
					warnings = append(warnings, warning)
				}
				mu.Unlock()
			}
		}()
	}
	for _, b := range state.Backups {
		select {
		case queue <- b:
		case <-ctx.Done():
		}
	}
	close(queue)
	workers.Wait()
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	writeJSON(w, 200, map[string]any{"items": items, "warnings": warnings, "checkedAt": time.Now().UTC()})
}
