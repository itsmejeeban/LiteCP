package main

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

var hostingUsageSlots = make(chan struct{}, 2)

func (a *App) hostingSiteSizes(w http.ResponseWriter, r *http.Request, siteID string) {
	requestedID := r.URL.Query().Get("siteId")
	if requestedID != "" && requestedID != siteID {
		writeError(w, http.StatusNotFound, "Website not found.")
		return
	}
	site := a.hostingFileSite(r, siteID)
	if site == nil {
		writeError(w, http.StatusNotFound, "Website not found.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	select {
	case hostingUsageSlots <- struct{}{}:
		defer func() { <-hostingUsageSlots }()
	default:
		writeError(w, http.StatusServiceUnavailable, "Website usage is busy. Try again shortly.")
		return
	}

	sizes := make(map[string]int64)
	databaseSizes := make(map[string]int64)
	backupSizes := make(map[string]int64)
	unavailable := make([]string, 0, 1)

	filesContext, cancelFiles := context.WithTimeout(r.Context(), 8*time.Second)
	fileBytes, err := hostingPublicFileBytes(filesContext, managedSiteRoot(*site))
	cancelFiles()
	if err != nil {
		unavailable = append(unavailable, siteID)
	} else {
		sizes[siteID] = fileBytes
	}

	dbContext, cancelDB := context.WithTimeout(r.Context(), 4*time.Second)
	if bytes, ok := a.hostingDatabaseUsage(dbContext, *site); ok {
		databaseSizes[siteID] = bytes
	}
	cancelDB()

	backupContext, cancelBackups := context.WithTimeout(r.Context(), 2*time.Second)
	if bytes, ok := a.system.hostingBackupUsage(backupContext, *site); ok {
		backupSizes[siteID] = bytes
	}
	cancelBackups()

	writeJSON(w, http.StatusOK, map[string]any{
		"sizes": sizes, "databaseSizes": databaseSizes, "backupSizes": backupSizes, "unavailable": unavailable,
	})
}

// Read directory entries in batches and resolve each child through the same
// no-symlink filesystem boundary as the hosting account file manager.
func hostingPublicFileBytes(ctx context.Context, root string) (int64, error) {
	var total int64
	visited := 0
	var visit func(string, int) error
	visit = func(relative string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		visited++
		if visited > 250000 || depth > 128 {
			return errors.New("website file scan limit reached")
		}
		file, err := secureOpenManaged(root, relative, os.O_RDONLY, 0)
		if err != nil {
			return err
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() && relative != "" {
			if info.Size() > math.MaxInt64-total {
				return errors.New("website size exceeds supported range")
			}
			total += info.Size()
			return nil
		}
		if !info.IsDir() {
			return errors.New("website document root is unavailable")
		}
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			entries, err := file.ReadDir(128)
			for _, entry := range entries {
				if entry.IsDir() || entry.Type().IsRegular() {
					if err := visit(filepath.Join(relative, entry.Name()), depth+1); err != nil {
						return err
					}
				}
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
		}
	}
	err := visit("", 0)
	return total, err
}

func (a *App) hostingDatabaseUsage(ctx context.Context, site Site) (int64, bool) {
	a.store.mu.RLock()
	sites := append([]Site(nil), a.store.cfg.Sites...)
	databases := append([]ManagedDatabase(nil), a.store.cfg.Databases...)
	a.store.mu.RUnlock()

	// Use the same site and schema ownership rules as hosted database actions.
	var owned []ManagedDatabase
	primaryListed := false
	for _, db := range databases {
		if db.SiteID == site.ID {
			owned = append(owned, db)
			primaryListed = primaryListed || db.Name == site.Database && db.Username == site.DBUser
		}
	}
	if site.Database != "" && !primaryListed {
		owned = append(owned, ManagedDatabase{SiteID: site.ID, Name: site.Database, Username: site.DBUser})
	}
	names := make([]string, 0, len(owned))
	for _, db := range owned {
		if err := verifyHostingDatabaseRecord(site, db, sites, databases); err != nil {
			return 0, false
		}
		names = append(names, db.Name)
	}
	return sumWebsiteDatabaseSizes(site, owned, a.schemaDatabaseSizesForNames(ctx, names))
}

func (s *System) hostingBackupUsage(ctx context.Context, site Site) (int64, bool) {
	root := s.websiteBackupsRoot(site)
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return 0, true
	} else if err != nil || (!s.demo && !hostingWebsiteBackupRootVerified(root)) {
		return 0, false
	}
	directory, err := os.Open(root)
	if err != nil {
		return 0, false
	}
	defer directory.Close()
	var total int64
	for {
		if ctx.Err() != nil {
			return 0, false
		}
		entries, err := directory.ReadDir(128)
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			item, err := loadWebsiteZIPBackup(root, entry.Name(), site.ID)
			if err == nil && item.availableToHosting() {
				if item.Size > math.MaxInt64-total {
					return 0, false
				}
				total += item.Size
			}
		}
		if errors.Is(err, io.EOF) {
			return total, true
		}
		if err != nil {
			return 0, false
		}
	}
}
