package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

type directBackupRestoreContext struct{}

func (a *App) directBackupRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		job, err := a.loadLiveJob(r.URL.Query().Get("id"))
		if err != nil || job.Source.Platform != "backup" {
			writeError(w, 404, "Restore job not found")
			return
		}
		writeJSON(w, 200, job)
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, 405, "Method not allowed")
		return
	}
	var input struct {
		ID, SiteID, Kind, ConfirmDomain string
		Confirm                         bool
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	site := a.store.SiteByID(input.SiteID)
	sourceMissing := site == nil
	if site == nil {
		if retained, e := retainedWebsite(input.SiteID); e == nil {
			site = &retained
		} else if input.Kind == "history" {
			for _, b := range a.store.PublicState().Backups {
				if b.ID == input.ID && b.SiteID == input.SiteID && domainPattern.MatchString(b.Domain) {
					site = &Site{ID: b.SiteID, Domain: b.Domain}
					break
				}
			}
		}
	}
	if site == nil || !input.Confirm || input.ConfirmDomain != site.Domain {
		writeError(w, 400, "Confirm replacement of the selected website before restoring")
		return
	}
	if input.Kind != "history" && input.Kind != "website-zip" {
		writeError(w, 400, "Unsupported backup type")
		return
	}
	if !sourceMissing && site.Application != nil && site.Application.Enabled {
		writeError(w, 409, "Disable the application runtime before restoring")
		return
	}
	if input.Kind == "history" {
		found := false
		for _, b := range a.store.PublicState().Backups {
			if b.ID == input.ID && b.SiteID == site.ID && !backupInProgress(b.Status) {
				found = true
			}
		}
		if !found {
			writeError(w, 404, "Backup not found for this website")
			return
		}
	} else {
		if _, err := loadWebsiteZIPBackup(a.restoreManualBackupRoot(*site), input.ID, site.ID); err != nil {
			writeError(w, 404, "Complete website backup not found")
			return
		}
	}
	id, err := randomToken(18)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	job := directRestoreJob(safeSiteID(id), *site)
	if err = a.initializeBackupRestoreJob(&job); err != nil {
		writeError(w, 500, err.Error())
		return
	}
	go func(job LiveMigrationJob) {
		a.mutationMu.Lock()
		defer a.mutationMu.Unlock()
		fail := func(err error) {
			setLiveJobStage(&job, "restore", "restore-review", "Restore stopped: "+err.Error()+". Existing data and recovery files were retained.")
			_ = a.saveLiveJob(&job)
		}
		ctx, cancel := context.WithTimeout(context.WithValue(context.Background(), directBackupRestoreContext{}, true), 2*time.Hour)
		defer cancel()
		next, release, slotErr := enterMemoryJob(ctx)
		if slotErr != nil {
			fail(slotErr)
			return
		}
		ctx = next

		setLiveJobStage(&job, "verify", "running", "Retrieving and inspecting the backup...")
		_ = a.saveLiveJob(&job)
		defer release()
		var preview MigrationPreview
		var err error
		if input.Kind == "history" {
			for _, b := range a.store.PublicState().Backups {
				if b.ID == input.ID {
					preview, err = a.prepareHistoryBackup(ctx, b)
					break
				}
			}
		} else {
			var archive string
			var cleanup func()
			archive, cleanup, err = a.websiteBackupArchive(ctx, a.restoreManualBackupRoot(*site), input.ID, site.ID)
			if err == nil {
				preview, err = a.prepareManualBackupStage(ctx, *site, archive, folderMigrationExtractLimit)
				cleanup()
			}
		}
		if err != nil {
			fail(err)
			return
		}
		_, root, err := a.loadMigration(preview.ID)
		if err != nil {
			fail(err)
			return
		}
		if input.Kind == "history" {
			free, spaceErr := a.system.manualBackupFreeBytes(ctx, filepath.Dir(root))
			if spaceErr != nil || free <= folderMigrationReserve || preview.Bytes-preview.BackupComponentBytes > free-folderMigrationReserve {
				fail(fmt.Errorf("insufficient free space to prepare the restore copy"))
				return
			}
		}
		// Each restore owns a fresh stage so concurrent requests never share mutable files.
		target := filepath.Join(a.system.dataDir, "migrations", job.ID)
		if err = os.Mkdir(target, 0700); err != nil {
			fail(err)
			return
		}
		if err = copyRestoreStage(ctx, root, target); err != nil {
			fail(err)
			return
		}
		preview.ID = job.ID
		preview.Bytes -= preview.BackupComponentBytes
		preview.BackupComponentBytes = 0
		// The automatic restore adapter handles one website root and the saved home tree.
		preview.Roots = []string{"public_html"}
		for _, config := range []struct{ name, app string }{{"wp-config.php", "wordpress"}, {"configuration.php", "whmcs"}} {
			content, e := os.ReadFile(filepath.Join(target, "files", "public_html", config.name))
			if e != nil {
				continue
			}
			db, e := migrationDBName(string(content), config.app)
			if e != nil {
				fail(e)
				return
			}
			if len(preview.Databases) == 1 && preview.Databases[0] == "database.sql" {
				old := filepath.Join(target, "files", filepath.FromSlash(preview.Databases[0]))
				name := db + ".sql"
				if e = os.Rename(old, filepath.Join(target, "files", name)); e != nil {
					fail(e)
					return
				}
				preview.Databases = []string{name}
			}
			break
		}
		data, _ := json.Marshal(preview)
		if err = writeAtomic(filepath.Join(target, "manifest.json"), data, 0600); err != nil {
			fail(err)
			return
		}
		job.Preview = &preview
		job.Status = "review"
		_ = a.saveLiveJob(&job)
		a.performAutoMigrationContext(ctx, &job, true)
	}(job)
	writeJSON(w, http.StatusAccepted, job)
}

func directRestoreJob(id string, site Site) LiveMigrationJob {
	return LiveMigrationJob{
		ID: id, Source: LiveSource{Platform: "backup"}, Account: site.ID,
		Accounts:         []LiveAccount{{ID: site.ID, Domain: site.Domain}},
		SourcePHPVersion: site.PHPVersion, SourceAppVersion: site.AppVersion,
		Status: "running", Stage: "verify", CreatedAt: time.Now().UTC(),
		Message: "Restore requested. Waiting for other server changes to finish.",
	}
}

func copyRestoreStage(ctx context.Context, source, target string) error {
	source = filepath.Join(source, "files")
	target = filepath.Join(target, "files")
	if err := os.Mkdir(target, 0700); err != nil {
		return err
	}
	return filepath.Walk(source, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(source, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if rel == "services" || rel == "operations" {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		dest := filepath.Join(target, rel)
		if info.IsDir() {
			return os.Mkdir(dest, 0700)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported backup stage file")
		}
		src, err := os.Open(p)
		if err != nil {
			return err
		}
		defer src.Close()
		dst, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = io.Copy(dst, migrationContextReader{ctx, src})
		closeErr := dst.Close()
		if err != nil {
			return err
		}
		return closeErr
	})
}

// Restore jobs do not pass through source discovery, which normally creates
// the private job directory before the first atomic status write.
func (a *App) initializeBackupRestoreJob(job *LiveMigrationJob) error {
	root, err := a.liveJobRoot(job.ID)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return fmt.Errorf("create private restore job directory: %w", err)
	}
	return a.saveLiveJob(job)
}

func (a *App) restoreManualBackupRoot(site Site) string {
	retained := filepath.Join(retainedWebsiteDirectory(site.ID), "backups", "manual")
	if info, err := os.Lstat(retained); err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
		return retained
	}
	return a.system.websiteBackupsRoot(site)
}
