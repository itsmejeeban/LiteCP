package main

import (
	"context"
	"fmt"
	"sync"
	"time"
)

var backupRequestWorker sync.Mutex

func backupInProgress(status string) bool {
	return status == "queued" || status == "creating" || status == "uploading"
}

func (s *Store) saveBackupRequest(backup Backup, enqueue bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	original := append([]Backup{}, s.cfg.Backups...)
	if enqueue {
		for _, item := range s.cfg.Backups {
			if item.SiteID == backup.SiteID && backupInProgress(item.Status) {
				return fmt.Errorf("A backup is already queued or running for this website.")
			}
		}
	}
	found := false
	for i := range s.cfg.Backups {
		if s.cfg.Backups[i].ID == backup.ID {
			s.cfg.Backups[i] = backup
			found = true
			break
		}
	}
	if !found {
		s.cfg.Backups = append([]Backup{backup}, s.cfg.Backups...)
	}
	if err := s.saveLocked(); err != nil {
		s.cfg.Backups = original
		return err
	}
	return nil
}

func (a *App) enqueueBackup(site Site, destination *BackupDestination) (Backup, error) {
	return a.enqueueBackupRun(site, destination, time.Now().UTC())
}

func (a *App) enqueueBackupRun(site Site, destination *BackupDestination, started time.Time) (Backup, error) {
	if destination != nil {
		grouped := backupRunDestination(*destination, started)
		destination = &grouped
	}
	id, err := randomToken(16)
	if err != nil {
		return Backup{}, err
	}
	job := Backup{RunFolder: backupRunFolder(started), ID: id, SiteID: site.ID, Domain: site.Domain, CreatedAt: time.Now().UTC(), Status: "queued"}
	if destination != nil {
		job.DestinationID = destination.ID
		job.DestinationName = destination.Name
	}
	if err = a.store.saveBackupRequest(job, true); err != nil {
		return Backup{}, err
	}
	go func(job Backup) {
		backupRequestWorker.Lock()
		defer backupRequestWorker.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
		defer cancel()
		finish := func(status string) bool {
			job.Status = status
			if status == "failed" || status == "remote failed" {
				job.FailedAt = time.Now().UTC()
			}
			if err := a.store.saveBackupRequest(job, false); err != nil {
				a.store.AddActivity("Backup history error", site.Domain+": backup state could not be saved; retained files need review.", "warning")
				return false
			}
			return true
		}
		if !finish("creating") {
			return
		}
		result, err := a.createExpandedWebsiteBackup(ctx, site, a.store.websiteBackupDatabases(site.ID))
		if err != nil {
			job.FailureReason = err.Error()
			finish("failed")
			a.store.AddActivity("Backup failed", site.Domain+": "+err.Error(), "error")
			return
		}
		job.Path = result.Path
		job.Size = result.Size
		job.FileBytes = result.FileBytes
		job.DatabaseDumpBytes = result.DatabaseDumpBytes
		job.Scope = result.Scope
		job.Warnings = result.Warnings
		if destination != nil {
			if !finish("uploading") {
				return
			}
			path, err := a.system.uploadVerifiedBackup(ctx, *destination, job.Path, job.Size)
			if err != nil {
				job.FailureReason = err.Error()
				finish("remote failed")
				a.store.AddActivity("Remote backup failed", site.Domain+": local archive retained.", "warning")
				return
			}
			job.RemotePath = path
		}
		job.Status = "complete"
		if err = a.store.saveBackupRequest(job, false); err != nil {
			a.store.AddActivity("Backup history error", site.Domain+": completed archive retained for review.", "warning")
			return
		}
		if job.RemotePath != "" {
			if err = a.system.RemoveBackupFile(job.Path); err != nil {
				finish("complete - local retained")
			}
		}
		a.store.AddActivity("Backup completed", site.Domain+" files and database saved.", "success")
	}(job)
	return job, nil
}

// A panel restart interrupts in-process workers; never leave a stale running label.
func (s *Store) interruptBackupRequests() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	original := append([]Backup{}, s.cfg.Backups...)
	changed := false
	schedules := append([]BackupSchedule(nil), s.cfg.BackupSchedules...)
	for i := range s.cfg.BackupSchedules {
		if s.cfg.BackupSchedules[i].Status == "Running" {
			s.cfg.BackupSchedules[i].Status = "Interrupted"
			changed = true
		}
	}
	for i := range s.cfg.Backups {
		if backupInProgress(s.cfg.Backups[i].Status) {
			s.cfg.Backups[i].Status = "interrupted"
			changed = true
		}
	}
	if changed {
		if err := s.saveLocked(); err != nil {
			s.cfg.Backups = original
			s.cfg.BackupSchedules = schedules
			return err
		}
	}
	return nil
}
