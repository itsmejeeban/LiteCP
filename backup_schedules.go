package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type BackupSchedule struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	SiteID        string            `json:"siteId"`
	DestinationID string            `json:"destinationId"`
	Cron          string            `json:"cron"`
	WeekdayTimes  map[string]string `json:"weekdayTimes,omitempty"`
	Keep          int               `json:"keep"`
	Enabled       bool              `json:"enabled"`
	LastRun       time.Time         `json:"lastRun"`
	Status        string            `json:"status"`
}

func (s *Store) backupSchedulesList() []BackupSchedule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]BackupSchedule{}, s.cfg.BackupSchedules...)
}
func (s *Store) saveBackupSchedule(value BackupSchedule, remove bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	original := s.cfg.BackupSchedules
	next := []BackupSchedule{}
	found := false
	for _, item := range original {
		if item.ID == value.ID {
			found = true
			if !remove {
				value.LastRun, value.Status = item.LastRun, item.Status
				next = append(next, value)
			}
		} else {
			next = append(next, item)
		}
	}
	if !found && !remove {
		next = append(next, value)
	}
	s.cfg.BackupSchedules = next
	if err := s.saveLocked(); err != nil {
		s.cfg.BackupSchedules = original
		return err
	}
	return nil
}
func (a *App) backupSchedules(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, 200, a.store.backupSchedulesList())
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodPut && r.Method != http.MethodDelete {
		w.Header().Set("Allow", "GET, POST, PUT, DELETE")
		writeError(w, 405, "Method not allowed.")
		return
	}
	var input BackupSchedule
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	var existing *BackupSchedule
	for _, item := range a.store.backupSchedulesList() {
		if item.ID == input.ID {
			copy := item
			existing = &copy
			break
		}
	}
	if r.Method != http.MethodPost && existing == nil {
		writeError(w, 404, "Schedule not found.")
		return
	}
	if r.Method != http.MethodDelete {
		if strings.TrimSpace(input.Name) == "" || len(input.Name) > 80 || input.Keep < 0 || input.Keep > 10000 {
			writeError(w, 400, "Enter a name and retention count from 0 to 10000 (0 keeps all).")
			return
		}
		if err := input.validateTiming(); err != nil {
			writeError(w, 400, err.Error())
			return
		}
		if input.SiteID != "all" && a.store.SiteByID(input.SiteID) == nil {
			writeError(w, 400, "Choose a website or all websites.")
			return
		}
		if input.DestinationID != "" && a.store.BackupDestinationByID(input.DestinationID) == nil {
			writeError(w, 400, "Destination not found.")
			return
		}
		if r.Method == http.MethodPost {
			var err error
			input.ID, err = randomToken(12)
			if err != nil {
				writeError(w, 500, err.Error())
				return
			}
			input.LastRun = time.Time{}
			input.Status = "Not run yet"
		} else {
			input.LastRun = existing.LastRun
			input.Status = existing.Status
		}
	}
	if err := a.store.saveBackupSchedule(input, r.Method == http.MethodDelete); err != nil {
		writeError(w, 500, err.Error())
		return
	}
	a.store.AddActivity("Backup schedule updated", input.Name, "info")
	writeJSON(w, 200, map[string]bool{"ok": true})
}
func (s BackupSchedule) validateTiming() error {
	if len(s.WeekdayTimes) == 0 {
		return validateCronSchedule(s.Cron)
	}
	if s.Cron != "" {
		return fmt.Errorf("choose weekday times or a cron expression")
	}
	for day, clock := range s.WeekdayTimes {
		if len(day) != 1 || day[0] < '0' || day[0] > '6' {
			return fmt.Errorf("invalid weekday")
		}
		parsed, err := time.Parse("15:04", clock)
		if err != nil || parsed.Format("15:04") != clock {
			return fmt.Errorf("enter a valid time for every selected weekday")
		}
	}
	return nil
}

func (s BackupSchedule) due(now time.Time) bool {
	if len(s.WeekdayTimes) != 0 {
		return s.WeekdayTimes[strconv.Itoa(int(now.Weekday()))] == now.Format("15:04")
	}
	return backupScheduleDue(s.Cron, now)
}

func cronFieldMatches(field string, value, min, max int) bool {
	for _, part := range strings.Split(field, ",") {
		segments := strings.Split(part, "/")
		step := 1
		if len(segments) == 2 {
			step, _ = strconv.Atoi(segments[1])
		}
		lo, hi := min, max
		if segments[0] != "*" {
			ends := strings.Split(segments[0], "-")
			lo, _ = strconv.Atoi(ends[0])
			hi = lo
			if len(ends) == 2 {
				hi, _ = strconv.Atoi(ends[1])
			}
		}
		if step > 0 && value >= lo && value <= hi && (value-lo)%step == 0 {
			return true
		}
	}
	return false
}
func backupScheduleDue(cron string, now time.Time) bool {
	if validateCronSchedule(cron) != nil {
		return false
	}
	f := strings.Fields(cron)
	if !cronFieldMatches(f[0], now.Minute(), 0, 59) || !cronFieldMatches(f[1], now.Hour(), 0, 23) || !cronFieldMatches(f[3], int(now.Month()), 1, 12) {
		return false
	}
	day := cronFieldMatches(f[2], now.Day(), 1, 31)
	week := cronFieldMatches(f[4], int(now.Weekday()), 0, 7) || (now.Weekday() == 0 && cronFieldMatches(f[4], 7, 0, 7))
	if !strings.HasPrefix(f[2], "*") && !strings.HasPrefix(f[4], "*") {
		return day || week
	}
	return day && week
}

func (s *Store) claimBackupSchedules(now time.Time) ([]BackupSchedule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var due []BackupSchedule
	original := append([]BackupSchedule(nil), s.cfg.BackupSchedules...)
	for i := range s.cfg.BackupSchedules {
		schedule := &s.cfg.BackupSchedules[i]
		if !schedule.Enabled || schedule.Status == "Running" || schedule.LastRun.Unix()/60 == now.Unix()/60 || !schedule.due(now) {
			continue
		}
		schedule.LastRun, schedule.Status = now, "Running"
		due = append(due, *schedule)
	}
	if len(due) > 0 {
		if err := s.saveLocked(); err != nil {
			s.cfg.BackupSchedules = original
			return nil, err
		}
	}
	return due, nil
}

func (s *Store) finishBackupSchedule(id string, started time.Time, status string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.BackupSchedules {
		item := &s.cfg.BackupSchedules[i]
		if item.ID == id && item.Status == "Running" && item.LastRun.Equal(started) {
			item.Status = status
			if err := s.saveLocked(); err != nil {
				item.Status = "Running"
				return err
			}
			break
		}
	}
	return nil
}

func (a *App) startBackupSchedules() {
	if a.system.demo {
		return
	}
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			now := time.Now()
			if location, err := time.LoadLocation(a.store.Settings().Timezone); err == nil {
				now = now.In(location)
			}
			due, err := a.store.claimBackupSchedules(now)
			if err != nil {
				continue
			}
			for _, schedule := range due {
				go func(schedule BackupSchedule) {
					backupRequestWorker.Lock()
					defer backupRequestWorker.Unlock()
					status := "Completed"
					if err := a.runBackupSchedule(schedule); err != nil {
						status = "Failed: " + err.Error()
					}
					if err := a.store.finishBackupSchedule(schedule.ID, schedule.LastRun, status); err != nil {
						a.store.AddActivity("Backup history error", schedule.Name+": schedule result could not be saved.", "warning")
					}
					a.store.AddActivity("Scheduled backup", schedule.Name+": "+status, "info")
				}(schedule)
			}
		}
	}()
}
func (a *App) runBackupSchedule(schedule BackupSchedule) error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
	defer cancel()
	sites := a.store.Sites()
	if schedule.SiteID != "all" {
		site := a.store.SiteByID(schedule.SiteID)
		if site == nil {
			return fmt.Errorf("website no longer exists")
		}
		sites = []Site{*site}
	}
	if len(sites) == 0 {
		return fmt.Errorf("no websites to back up")
	}
	var destination *BackupDestination
	if schedule.DestinationID != "" {
		destination = a.store.BackupDestinationByID(schedule.DestinationID)
		if destination == nil {
			return fmt.Errorf("destination no longer exists")
		}
	}
	started := time.Now().UTC()
	if destination != nil {
		grouped := backupRunDestination(*destination, started)
		destination = &grouped
	}
	var failures []error
	for _, site := range sites {
		if err := ctx.Err(); err != nil {
			failures = append(failures, err)
			break
		}
		if err := a.runScheduledSiteBackup(ctx, schedule, site, destination, started); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", site.Domain, err))
		}
	}
	return errors.Join(failures...)
}

func (a *App) runScheduledSiteBackup(ctx context.Context, schedule BackupSchedule, site Site, destination *BackupDestination, started time.Time) error {
	id, err := randomToken(16)
	if err != nil {
		return err
	}
	job := Backup{ID: id, SiteID: site.ID, Domain: site.Domain, ScheduleID: schedule.ID,
		RunFolder: backupRunFolder(started), CreatedAt: time.Now().UTC(), Status: "creating"}
	if destination != nil {
		job.DestinationID, job.DestinationName = destination.ID, destination.Name
	}
	// Reserve the same per-site history slot used by manual backups before releasing the panel lock.
	a.mutationMu.Lock()
	current := a.store.SiteByID(site.ID)
	if current == nil {
		a.mutationMu.Unlock()
		return errors.New("website no longer exists")
	}
	job.Domain = current.Domain
	databases := a.store.websiteBackupDatabases(site.ID)
	err = a.store.saveBackupRequest(job, true)
	a.mutationMu.Unlock()
	if err != nil {
		return err
	}
	backup, err := a.createExpandedWebsiteBackup(ctx, *current, databases)
	if err != nil {
		job.Status, job.FailureReason, job.FailedAt = "failed", err.Error(), time.Now().UTC()
		return errors.Join(err, a.store.saveBackupRequest(job, false))
	}
	backup.ID, backup.RunFolder = job.ID, job.RunFolder
	backup.ScheduleID = schedule.ID
	var uploadErr error
	if destination != nil {
		backup.DestinationID, backup.DestinationName = job.DestinationID, job.DestinationName
		backup.Status = "uploading"
		if err = a.store.saveBackupRequest(backup, false); err != nil {
			return err
		}
		backup.RemotePath, uploadErr = a.system.uploadVerifiedBackup(ctx, *destination, backup.Path, backup.Size)
		if uploadErr != nil {
			backup.Status = "remote failed"
			backup.FailureReason = uploadErr.Error()
			backup.FailedAt = time.Now().UTC()
		} else {
			backup.Status = "complete"
		}
	}
	if err = a.store.saveBackupRequest(backup, false); err != nil {
		return err
	}
	if uploadErr != nil {
		return uploadErr
	}
	if backup.RemotePath != "" {
		if err := a.system.RemoveBackupFile(backup.Path); err != nil {
			return err
		}
	}
	return a.store.pruneScheduledLocalBackups(schedule, site.ID, availableHistoryLocal, func(old Backup) error {
		// A previous run may have left a local copy after publishing the remote one.
		if old.RemotePath != "" {
			destination := a.store.BackupDestinationByID(old.DestinationID)
			if err := a.system.historyRemoteOperation(ctx, destination, old, "stat", ""); err != nil {
				return fmt.Errorf("local backup retained because its remote copy could not be verified: %w", err)
			}
		}
		return a.system.RemoveBackupFile(old.Path)
	})
}

// History is newest first. Only actual local archives consume a retention slot.
func (s *Store) pruneScheduledLocalBackups(schedule BackupSchedule, siteID string, local func(Backup) bool, removeLocal func(Backup) error) error {
	if schedule.Keep <= 0 {
		return nil
	}
	s.mu.RLock()
	items := append([]Backup{}, s.cfg.Backups...)
	s.mu.RUnlock()
	remaining := schedule.Keep
	for _, old := range items {
		if old.ScheduleID != schedule.ID || old.SiteID != siteID || old.Status != "complete" || !local(old) {
			continue
		}
		if remaining > 0 {
			remaining--
			continue
		}
		if err := removeLocal(old); err != nil {
			return err
		}
		// The path is also the remote object's key, even after local deletion.
		if old.RemotePath == "" {
			if err := s.RemoveBackups(map[string]bool{old.ID: true}); err != nil {
				return err
			}
		}
	}
	return nil
}
