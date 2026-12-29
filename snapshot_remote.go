package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Snapshot storage has its own settings, including when copied from a saved destination.
type snapshotSettings struct {
	PendingRemoteOnly bool              `json:"pendingRemoteOnly,omitempty"`
	Destination       BackupDestination `json:"destination"`
	Cron              string            `json:"cron"`
	Enabled           bool              `json:"enabled"`
	ScheduleStorage   string            `json:"scheduleStorage"`
	LocalRetention    int               `json:"localRetention"`
	RemoteRetention   int               `json:"remoteRetention"`
	LastRun           time.Time         `json:"lastRun"`
	Pending           string            `json:"pending,omitempty"`
	UploadStatus      string            `json:"uploadStatus"`
}

var snapshotSettingsMu sync.Mutex

type snapshotDestinationChoice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Host string `json:"host"`
}

func supportedSnapshotDestination(protocol string) bool {
	return protocol == "sftp" || protocol == "ftps" || protocol == "ftp"
}

func (a *App) copySnapshotDestination(id string) (BackupDestination, error) {
	saved := a.store.BackupDestinationByID(id)
	if saved == nil || !supportedSnapshotDestination(saved.Protocol) {
		return BackupDestination{}, fmt.Errorf("Select a saved SFTP, FTPS or FTP destination.")
	}
	if err := validateBackupDestination(*saved, true); err != nil {
		return BackupDestination{}, err
	}
	// Use the saved credentials and pinned host key without disclosing them.
	// Keep system snapshots in their own folder under this backup destination.
	destination := *saved
	destination.RemotePath = path.Join(saved.RemotePath, "litecp-system-snapshots")
	destination.ID = ""
	return destination, nil
}

func (a *App) readSnapshotSettings() (snapshotSettings, error) {
	var cfg snapshotSettings
	b, err := os.ReadFile(filepath.Join(a.system.dataDir, "snapshot-settings.json"))
	if os.IsNotExist(err) {
		cfg.ScheduleStorage = "local"
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	err = json.Unmarshal(b, &cfg)
	// Earlier schedules uploaded whenever a destination existed and always
	// retained the local ZIP. Resolve this before any destination is edited.
	if cfg.ScheduleStorage == "" {
		cfg.ScheduleStorage = "local"
		if cfg.Destination.Host != "" {
			cfg.ScheduleStorage = "remote"
		}
	}
	return cfg, err
}

func (cfg snapshotSettings) validateScheduleStorage() error {
	if cfg.LocalRetention < 0 || cfg.LocalRetention > maxSnapshotRetention || cfg.RemoteRetention < 0 || cfg.RemoteRetention > maxSnapshotRetention {
		return fmt.Errorf("Use a whole number from 0 to %d for each snapshot retention limit", maxSnapshotRetention)
	}
	switch cfg.ScheduleStorage {
	case "local":
		return nil
	case "remote", "remote-only":
		if !cfg.Enabled {
			return nil
		}
		if strings.TrimSpace(cfg.Destination.Host) == "" {
			return fmt.Errorf("Configure remote storage or select Local server only for automatic snapshots")
		}
		if !supportedSnapshotDestination(cfg.Destination.Protocol) {
			return fmt.Errorf("Choose SFTP, FTPS or FTP for automatic snapshots")
		}
		return validateBackupDestination(cfg.Destination, true)
	default:
		return fmt.Errorf("Choose local storage, remote storage or both for automatic snapshots")
	}
}

func (a *App) writeSnapshotSettings(cfg snapshotSettings) error {
	b, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(a.system.dataDir, "snapshot-settings.json"), b, 0600)
}
func (a *App) snapshotSettingsAPI(w http.ResponseWriter, r *http.Request) {
	snapshotSettingsMu.Lock()
	defer snapshotSettingsMu.Unlock()
	cfg, err := a.readSnapshotSettings()
	if err != nil {
		writeError(w, 500, "Cannot read snapshot settings")
		return
	}
	if r.Method == http.MethodGet {
		cfg.Destination.HasPassword = cfg.Destination.PasswordCipher != ""
		cfg.Destination.PasswordCipher = ""
		choices := []snapshotDestinationChoice{}
		for _, destination := range a.store.PublicState().BackupDestinations {
			if !destination.HasPassword || !supportedSnapshotDestination(destination.Protocol) {
				continue
			}
			if destination.Protocol == "sftp" && !backupHostKeyPattern.MatchString(strings.TrimSpace(destination.HostKeySHA256)) {
				continue
			}
			choices = append(choices, snapshotDestinationChoice{ID: destination.ID, Name: destination.Name, Host: destination.Host})
		}
		writeJSON(w, 200, struct {
			snapshotSettings
			SavedDestinations []snapshotDestinationChoice `json:"savedDestinations"`
		}{cfg, choices})
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, 405, "Use GET or POST")
		return
	}
	var input struct {
		Destination         BackupDestination `json:"destination"`
		Password            string            `json:"password"`
		Cron                string            `json:"cron"`
		Enabled             bool              `json:"enabled"`
		ScheduleStorage     string            `json:"scheduleStorage"`
		LocalRetention      *int              `json:"localRetention"`
		RemoteRetention     *int              `json:"remoteRetention"`
		UseSavedDestination string            `json:"useSavedDestination"`
	}
	if decodeJSON(r, &input) != nil {
		writeError(w, 400, "Invalid settings")
		return
	}
	if cfg.Pending != "" {
		writeError(w, 409, "Wait for the current snapshot operation before changing settings")
		return
	}
	if input.UseSavedDestination != "" {
		destination, err := a.copySnapshotDestination(input.UseSavedDestination)
		if err != nil {
			writeError(w, 400, err.Error())
			return
		}
		cfg.Destination = destination
		cfg.UploadStatus = ""
		if err := a.writeSnapshotSettings(cfg); err != nil {
			writeError(w, 500, "Cannot save snapshot settings")
			return
		}
		writeJSON(w, 200, map[string]any{"saved": true})
		return
	}
	if input.Enabled {
		if err = validateCronSchedule(input.Cron); err != nil {
			writeError(w, 400, err.Error())
			return
		}
	}
	d := input.Destination
	if strings.EqualFold(strings.TrimSpace(d.Protocol), backblazeProtocol) {
		writeError(w, 400, "Backblaze B2 is available under Backup Destinations for website backups.")
		return
	}
	if strings.ContainsAny(d.Host+d.Username+d.RemotePath+d.HostKeySHA256, "\x00\r\n") {
		writeError(w, 400, "Invalid remote settings")
		return
	}
	d.PasswordCipher = cfg.Destination.PasswordCipher
	if input.Password != "" {
		if len(input.Password) > 256 || strings.ContainsAny(input.Password, "\r\n\x00") {
			writeError(w, 400, "Invalid password")
			return
		}
		d.PasswordCipher, err = a.system.EncryptSecret(input.Password)
		if err != nil {
			writeError(w, 500, "Cannot encrypt password")
			return
		}
	} else if d.Host != cfg.Destination.Host || d.Username != cfg.Destination.Username || d.Port != cfg.Destination.Port || d.Protocol != cfg.Destination.Protocol {
		d.PasswordCipher = ""
	}
	if d.Protocol == "sftp" && strings.TrimSpace(d.HostKeySHA256) == "" && d.Host != "" {
		if cfg.Destination.Protocol == "sftp" && cfg.Destination.Host == d.Host && cfg.Destination.Port == d.Port && cfg.Destination.HostKeySHA256 != "" {
			d.HostKeySHA256 = cfg.Destination.HostKeySHA256
		} else {
			// Validate the endpoint before connecting; the placeholder is never saved.
			check := d
			check.HostKeySHA256 = "SHA256:" + strings.Repeat("A", 43)
			if e := validateBackupDestination(check, true); e != nil {
				writeError(w, 400, e.Error())
				return
			}
			scan, e := runCommand(r.Context(), 20*time.Second, "ssh-keyscan", "-T", "10", "-p", strconv.Itoa(d.Port), "-t", "ed25519,ecdsa,rsa", "--", d.Host)
			if e != nil {
				writeError(w, 502, "Cannot detect the SFTP host key. Check the host and port or enter its fingerprint manually.")
				return
			}
			d.HostKeySHA256, e = snapshotDetectedFingerprint(scan)
			if e != nil {
				writeError(w, 502, e.Error())
				return
			}
		}
	}
	if d.Host != "" {
		if err = validateBackupDestination(d, true); err != nil {
			writeError(w, 400, err.Error())
			return
		}
	}
	cfg.Destination = d
	cfg.Cron = input.Cron
	cfg.Enabled = input.Enabled
	if input.ScheduleStorage != "" {
		cfg.ScheduleStorage = input.ScheduleStorage
	}
	// Omitted fields from older clients must not change either retention policy.
	if input.LocalRetention != nil {
		cfg.LocalRetention = *input.LocalRetention
	}
	if input.RemoteRetention != nil {
		cfg.RemoteRetention = *input.RemoteRetention
	}
	if err := cfg.validateScheduleStorage(); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if err = a.writeSnapshotSettings(cfg); err != nil {
		writeError(w, 500, "Cannot save snapshot settings")
		return
	}
	writeJSON(w, 200, map[string]bool{"saved": true})
}
func (a *App) snapshotRemoteNames(ctx context.Context, d BackupDestination) ([]string, error) {
	if err := validateBackupDestination(d, true); err != nil {
		return nil, err
	}
	password, err := a.system.DecryptSecret(d.PasswordCipher)
	if err != nil {
		return nil, fmt.Errorf("Cannot read snapshot credentials")
	}
	var output string
	if d.Protocol == "sftp" {
		output, err = a.system.backupSFTPOutput(ctx, d, password, "ls -1 "+sftpBatchQuote(path.Clean(d.RemotePath)+"/")+"\n")
	} else {
		remote := backupFTPDirectoryURL(d)
		lines := []string{"fail", "silent", "show-error", "list-only", "connect-timeout = 20", "max-time = 60", `user = "` + curlConfigEscape(d.Username+":"+password) + `"`, `url = "` + curlConfigEscape(remote) + `"`}
		if d.Protocol == "ftps" {
			lines = append(lines, "ssl-reqd")
		}
		output, err = runCommandInput(ctx, 70*time.Second, strings.Join(lines, "\n")+"\n", "curl", "--disable", "--config", "-")
	}
	if err != nil {
		return nil, fmt.Errorf("Remote snapshot scan failed: %s", strings.ReplaceAll(err.Error(), password, "[redacted]"))
	}
	return snapshotNamesFromListing(output), nil
}

func snapshotNamesFromListing(output string) []string {
	names := []string{}
	seen := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		name := path.Base(strings.TrimSpace(line))
		if strings.HasPrefix(strings.TrimSpace(line), "sftp>") {
			continue
		}
		if _, e := snapshotPath(name); e == nil && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}
func (a *App) snapshotRemoteAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete {
		a.deleteRemoteSnapshot(w, r, snapshotJobActive, a.snapshotRemoteNames, a.system.historyRemoteOperation)
		return
	}
	snapshotSettingsMu.Lock()
	cfg, err := a.readSnapshotSettings()
	snapshotSettingsMu.Unlock()
	if err != nil {
		writeError(w, 500, "Cannot read snapshot settings")
		return
	}
	if strings.TrimSpace(cfg.Destination.Host) == "" {
		writeError(w, 400, "Configure and save snapshot remote storage before scanning or retrieving snapshots.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Minute)
	defer cancel()
	if r.Method == http.MethodGet {
		names, e := a.snapshotRemoteNames(ctx, cfg.Destination)
		if e != nil {
			writeError(w, 502, e.Error())
			return
		}
		writeJSON(w, 200, remoteSnapshotInventory(cfg.Destination, names))
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, 405, "Use GET, POST or DELETE")
		return
	}
	var input struct {
		Name string `json:"name"`
	}
	if decodeJSON(r, &input) != nil {
		writeError(w, 400, "Choose a snapshot")
		return
	}
	target, err := snapshotPath(input.Name)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if _, err = os.Lstat(target); err == nil {
		writeError(w, 409, "A local snapshot already has this name. Use its Inspect & restore action.")
		return
	} else if !os.IsNotExist(err) {
		writeError(w, 500, "Cannot check local snapshot")
		return
	}
	if err = os.MkdirAll(snapshotRoot, 0700); err != nil {
		writeError(w, 500, "Cannot access snapshot folder")
		return
	}
	// Download to a unique name; failed downloads never replace an existing archive.
	token, err := randomToken(10)
	if err != nil {
		writeError(w, 500, "Cannot allocate download")
		return
	}
	local := filepath.Join(snapshotRoot, "remote-"+safeSiteID(token)+".zip")
	b := snapshotRemoteRecord(cfg.Destination, input.Name, 1<<40)
	if err = a.system.historyRemoteOperation(ctx, &cfg.Destination, b, "download", local); err != nil {
		writeError(w, 502, err.Error())
		return
	}
	if _, err = a.snapshotCommand(ctx, "inspect", local); err != nil {
		writeError(w, 400, "Downloaded snapshot did not pass validation; retained for review")
		return
	}
	writeJSON(w, 200, map[string]string{"name": filepath.Base(local)})
}
func (a *App) startSnapshotAutomation() {
	if a.system.demo {
		return
	}
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			a.tickSnapshotAutomation()
		}
	}()
}

func pendingSnapshotUpload(status snapshotJobStatus, pending string, archiveReady, active bool, activityErr error) (bool, string) {
	if status.State == "failed" {
		return false, "Snapshot failed; review snapshot status"
	}
	if status.State == "complete" && status.Action == "create" && filepath.Base(status.Result.Path) == pending && archiveReady {
		return true, ""
	}
	if !active && activityErr == nil {
		return false, snapshotInterrupted
	}
	return false, ""
}

func (a *App) tickSnapshotAutomation() {
	snapshotSettingsMu.Lock()
	defer snapshotSettingsMu.Unlock()
	cfg, err := a.readSnapshotSettings()
	if err != nil {
		return
	}
	if cfg.Pending != "" {
		local, _ := snapshotPath(cfg.Pending)
		decision := func(active bool, activityErr error) (bool, string) {
			status, _, readErr := readSnapshotJobStatus()
			if readErr != nil {
				status = snapshotJobStatus{}
			}
			info, statErr := os.Lstat(local)
			ready := statErr == nil && info.Mode().IsRegular()
			if scheduledSnapshot(cfg.Pending) {
				ready = ready && status.Result.Path == local && status.Result.Size > 0 && status.Result.Size == info.Size()
			}
			return pendingSnapshotUpload(status, cfg.Pending, ready, active, activityErr)
		}
		ready, failure := decision(true, nil)
		if !ready && failure == "" {
			active, activityErr := snapshotJobActive(context.Background())
			ready, failure = decision(active, activityErr)
		}
		if failure != "" {
			cfg.Pending = ""
			cfg.PendingRemoteOnly = false
			cfg.UploadStatus = failure
			_ = a.writeSnapshotSettings(cfg)
			return
		}
		if !ready {
			return
		}
		a.uploadPendingSnapshotLocked(cfg, local, a.system.uploadVerifiedBackup)
		return
	}
	now := time.Now()
	if loc, e := time.LoadLocation(a.store.Settings().Timezone); e == nil {
		now = now.In(loc)
	}
	a.startScheduledSnapshot(cfg, now, a.startSnapshotJob)
}

func (a *App) startScheduledSnapshot(cfg snapshotSettings, now time.Time, start func(context.Context, string, string, string) error) {
	if !cfg.Enabled || cfg.Pending != "" || cfg.LastRun.Unix()/60 == now.Unix()/60 || !backupScheduleDue(cfg.Cron, now) {
		return
	}
	cfg.LastRun = now
	name, err := scheduledSnapshotName(now)
	if err == nil {
		err = cfg.validateScheduleStorage()
	}
	if err == nil {
		cfg.Pending = name
		cfg.PendingRemoteOnly = cfg.ScheduleStorage == "remote-only"
		cfg.UploadStatus = "Waiting for snapshot creation"
		// Persist the intent with the minute claim so both transfer and
		// retention can resume after a panel restart during capture.
		if a.writeSnapshotSettings(cfg) != nil {
			return
		}
		local, _ := snapshotPath(name)
		err = start(context.Background(), "create", local, "")
	}
	if err != nil {
		cfg.Pending = ""
		cfg.PendingRemoteOnly = false
		cfg.UploadStatus = err.Error()
		_ = a.writeSnapshotSettings(cfg)
		a.recordOperationsEvent("snapshot", name, "Automatic system snapshot could not start", "Review the snapshot schedule and server service logs.", "warning", "system-snapshot/create")
	}
}

// Called with snapshotSettingsMu held. Pending protects this archive while
// settings reads and unrelated operations continue during a long transfer.
func (a *App) uploadPendingSnapshotLocked(cfg snapshotSettings, local string, uploadVerified func(context.Context, BackupDestination, string, int64) (string, error)) {
	automatic := scheduledSnapshot(cfg.Pending)
	localOnly := automatic && cfg.ScheduleStorage == "local"
	cfg.UploadStatus = "Finishing local snapshot"
	if !localOnly {
		cfg.UploadStatus = "Uploading snapshot"
	}
	if a.writeSnapshotSettings(cfg) != nil {
		return
	}
	snapshotSettingsMu.Unlock()
	defer func() {
		snapshotSettingsMu.Lock()
		cfg.Pending = ""
		cfg.PendingRemoteOnly = false
		_ = a.writeSnapshotSettings(cfg)
	}()
	info, err := os.Lstat(local)
	if err == nil && (!info.Mode().IsRegular() || info.Size() == 0 || filepath.Base(local) != cfg.Pending) {
		err = fmt.Errorf("the local snapshot is missing or invalid")
	}
	if localOnly {
		if err != nil {
			cfg.UploadStatus = "Cannot verify the local snapshot. Retention skipped."
			a.recordOperationsEvent("snapshot", cfg.Pending, "Local snapshot verification failed", cfg.UploadStatus, "warning", "system-snapshot/create")
			return
		}
		cfg.UploadStatus = "Local snapshot created"
		a.applySnapshotRetention(&cfg, local, info)
		return
	}
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Minute)
		_, err = uploadVerified(ctx, cfg.Destination, local, info.Size())
		cancel()
	}
	var cleanupErr error
	if err == nil {
		current, statErr := os.Lstat(local)
		switch {
		case statErr != nil:
			cleanupErr = statErr
		case !os.SameFile(info, current) || info.Size() != current.Size() || !info.ModTime().Equal(current.ModTime()):
			cleanupErr = fmt.Errorf("the local snapshot changed during upload")
		}
	}
	cfg.UploadStatus = finishSnapshotUpload(local, cfg.PendingRemoteOnly, err, func(filename string) error {
		if cleanupErr == nil {
			cleanupErr = os.Remove(filename)
		}
		return cleanupErr
	})
	if err != nil {
		a.recordOperationsEvent("snapshot", cfg.Pending, "System snapshot upload failed", "The local snapshot was retained. Review remote storage connectivity and upload status.", "warning", "system-snapshot/create")
	} else if cleanupErr != nil {
		if !cfg.PendingRemoteOnly {
			cfg.UploadStatus = "Uploaded successfully. Local snapshot changed during upload. Retention skipped."
		}
		a.recordOperationsEvent("snapshot", cfg.Pending, "Local snapshot cleanup failed", "Remote upload was verified. Check the local ZIP and available disk space.", "warning", "system-snapshot/restore")
	} else if automatic {
		a.applySnapshotRetention(&cfg, local, info)
	}
}

func snapshotDetectedFingerprint(scan string) (string, error) {
	for _, algorithm := range []string{"ssh-ed25519", "ecdsa-sha2-nistp256", "ssh-rsa"} {
		for _, line := range strings.Split(scan, "\n") {
			fields := strings.Fields(line)
			if len(fields) != 3 || fields[1] != algorithm {
				continue
			}
			key, err := base64.StdEncoding.DecodeString(fields[2])
			if err != nil || len(key) < 32 {
				continue
			}
			digest := sha256.Sum256(key)
			return "SHA256:" + base64.RawStdEncoding.EncodeToString(digest[:]), nil
		}
	}
	return "", fmt.Errorf("No supported SFTP host key was detected")
}

// Never remove the local recovery copy unless transfer and verification succeeded.
func finishSnapshotUpload(local string, remoteOnly bool, transferErr error, remove func(string) error) string {
	if transferErr != nil {
		return "Upload or verification failed; local snapshot retained: " + transferErr.Error()
	}
	if !remoteOnly {
		return "Uploaded successfully; local snapshot retained"
	}
	if err := remove(local); err != nil {
		return "Uploaded successfully; local copy could not be removed: " + err.Error()
	}
	return "Uploaded successfully; stored on remote server only"
}
