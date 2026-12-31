package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxSnapshotRetention = 10000

// These histories live alongside the ZIPs, outside snapshot exports. A server
// restoring another server's settings must not inherit its deletion authority.
type scheduledSnapshotCopy struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// Records are in completion order (newest first), independent of clock changes.
// Only a successful automatic job can add a record. Never infer ownership from
// a listing, particularly for a remote directory shared by several servers.
func recordScheduledCopy(file string, latest scheduledSnapshotCopy, limit int, prune func([]scheduledSnapshotCopy) ([]scheduledSnapshotCopy, int, error)) (int, error) {
	if limit < 0 || limit > maxSnapshotRetention || !scheduledSnapshot(latest.Name) || latest.Size <= 0 || latest.Modified.IsZero() {
		return 0, errors.New("invalid scheduled snapshot")
	}
	if root, err := os.Lstat(filepath.Dir(file)); err != nil || !root.IsDir() {
		return 0, errors.New("invalid snapshot folder")
	}
	var old []scheduledSnapshotCopy
	if info, err := os.Lstat(file); err == nil {
		if !info.Mode().IsRegular() {
			return 0, errors.New("invalid snapshot history")
		}
		raw, err := os.ReadFile(file)
		if err != nil || json.Unmarshal(raw, &old) != nil {
			return 0, errors.New("cannot read snapshot history")
		}
	} else if !os.IsNotExist(err) {
		return 0, err
	}
	copies := []scheduledSnapshotCopy{latest}
	seen := make(map[string]bool, len(old))
	for _, item := range old {
		if !scheduledSnapshot(item.Name) || item.Size <= 0 || item.Modified.IsZero() || seen[item.Name] {
			return 0, errors.New("invalid snapshot history entry")
		}
		seen[item.Name] = true
		if item.Name != latest.Name {
			copies = append(copies, item)
		}
	}
	save := func(items []scheduledSnapshotCopy) error {
		raw, err := json.Marshal(items)
		if err != nil {
			return err
		}
		return writeAtomic(file, raw, 0600)
	}
	// Preserve the full history if interrupted. A retry ignores missing ZIPs.
	if err := save(copies); err != nil || limit == 0 || len(copies) <= limit {
		return 0, err
	}
	kept, count, err := prune(copies)
	if err == nil && len(kept) < len(copies) {
		err = save(kept)
	}
	return count, err
}

func pruneScheduledCopies(copies []scheduledSnapshotCopy, limit int, exists func(scheduledSnapshotCopy) (bool, error), remove func(scheduledSnapshotCopy) error) ([]scheduledSnapshotCopy, int, error) {
	if limit <= 0 || len(copies) <= limit {
		return copies, 0, nil
	}
	present := make([]scheduledSnapshotCopy, 0, len(copies))
	for i, item := range copies {
		found, err := exists(item)
		if err != nil {
			return nil, 0, err
		}
		if !found {
			if i == 0 {
				return nil, 0, errors.New("latest snapshot missing")
			}
			continue
		}
		present = append(present, item)
	}
	// Work oldest first so a timeout always leaves the more recent copies.
	removed := 0
	for len(present) > limit {
		last := len(present) - 1
		if err := remove(present[last]); err != nil {
			return nil, removed, err
		}
		present = present[:last]
		removed++
	}
	return present, removed, nil
}

func retainLocalSnapshots(dir string, latest scheduledSnapshotCopy, limit int) (int, error) {
	return recordScheduledCopy(filepath.Join(dir, ".scheduled-local.json"), latest, limit, func(copies []scheduledSnapshotCopy) ([]scheduledSnapshotCopy, int, error) {
		unchanged := func(item scheduledSnapshotCopy) (bool, error) {
			info, err := os.Lstat(filepath.Join(dir, item.Name))
			if os.IsNotExist(err) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			// Ignore replaced files and links. They cannot fill a retention slot.
			return info.Mode().IsRegular() && info.Size() == item.Size && info.ModTime().Equal(item.Modified), nil
		}
		return pruneScheduledCopies(copies, limit, unchanged, func(item scheduledSnapshotCopy) error {
			if ok, err := unchanged(item); err != nil {
				return err
			} else if !ok {
				return errors.New("local snapshot changed before removal")
			}
			return removeLocalSnapshotFile(filepath.Join(dir, item.Name))
		})
	})
}

func retainRemoteSnapshots(ctx context.Context, dir string, latest scheduledSnapshotCopy, limit int, d BackupDestination,
	scan func(context.Context, BackupDestination) ([]string, error),
	operation func(context.Context, *BackupDestination, Backup, string, string) error,
) (int, error) {
	file := filepath.Join(dir, ".scheduled-"+snapshotRemoteDestinationID(d)+".json")
	return recordScheduledCopy(file, latest, limit, func(copies []scheduledSnapshotCopy) ([]scheduledSnapshotCopy, int, error) {
		if !snapshotDeletionTargetAllowed(d) {
			return nil, 0, errors.New("invalid remote snapshot folder")
		}
		names, err := scan(ctx, d)
		if err != nil {
			return nil, 0, err
		}
		present := make(map[string]bool, len(names))
		for _, name := range names {
			present[name] = true
		}
		return pruneScheduledCopies(copies, limit, func(item scheduledSnapshotCopy) (bool, error) {
			return present[item.Name], nil
		}, func(item scheduledSnapshotCopy) error {
			b := snapshotRemoteRecord(d, item.Name, item.Size)
			if err := operation(ctx, &d, b, "stat", ""); err != nil {
				return err
			}
			return operation(ctx, &d, b, "remove", "")
		})
	})
}

// Pending stays set on disk until all storage operations finish. Each location
// has its own history, so changing modes never prunes an inactive location.
func (a *App) applySnapshotRetention(cfg *snapshotSettings, local string, info os.FileInfo) bool {
	dir := filepath.Dir(local)
	latest := scheduledSnapshotCopy{cfg.Pending, info.Size(), info.ModTime().UTC()}
	var failed []string
	report := func(location string, removed int, err error) {
		if removed > 0 {
			detail := fmt.Sprintf("Older automatic snapshots removed from %s storage: %d.", location, removed)
			cfg.UploadStatus = strings.TrimSuffix(cfg.UploadStatus, ".") + ". " + detail
			_ = a.store.AddActivity("Automatic snapshot retention", detail, "info")
		}
		if err != nil {
			failed = append(failed, location)
		}
	}
	if cfg.ScheduleStorage != "remote-only" {
		count, err := retainLocalSnapshots(dir, latest, cfg.LocalRetention)
		report("local", count, err)
	}
	if cfg.ScheduleStorage != "local" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		count, err := retainRemoteSnapshots(ctx, dir, latest, cfg.RemoteRetention, cfg.Destination, a.snapshotRemoteNames,
			func(ctx context.Context, d *BackupDestination, record Backup, op, local string) error {
				err := a.system.historyRemoteOperation(ctx, d, record, op, local)
				if err == nil && op == "remove" {
					cfg.markRemoteRemoved(record.Path, snapshotRemoteDestinationID(*d))
				}
				return err
			})
		report("remote", count, err)
	}
	if len(failed) != 0 {
		msg := "Could not finish automatic retention for " + strings.Join(failed, " and ") + " storage. Check snapshot history and storage permissions."
		cfg.UploadStatus = strings.TrimSuffix(cfg.UploadStatus, ".") + ". " + msg
		a.recordOperationsEvent("snapshot", cfg.Pending, "System snapshot retention incomplete", msg, "warning", "system-snapshot/history")
	}
	return len(failed) > 0
}
