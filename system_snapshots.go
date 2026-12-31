package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const snapshotRoot = "/var/backups/litecp/system-snapshots"

var errSnapshotNotRegular = errors.New("select a regular snapshot ZIP")

type snapshotJobStatus struct {
	State  string `json:"state"`
	Action string `json:"action"`
	Result struct {
		Path string `json:"path"`
		Size int64  `json:"size"`
	} `json:"result"`
}

const snapshotInterrupted = "Snapshot job stopped before completion. Any local files were retained."

func readSnapshotJobStatus() (snapshotJobStatus, []byte, error) {
	var status snapshotJobStatus
	content, err := os.ReadFile(filepath.Join(snapshotRoot, "status.json"))
	if err == nil {
		err = json.Unmarshal(content, &status)
	}
	return status, content, err
}

func snapshotPath(name string) (string, error) {
	if name == "" || filepath.Base(name) != name || !strings.HasSuffix(name, ".zip") || strings.ContainsAny(name, "\\\x00\r\n") {
		return "", fmt.Errorf("Select a ZIP filename from the snapshot folder.")
	}
	return filepath.Join(snapshotRoot, name), nil
}
func (a *App) snapshotCommand(ctx context.Context, action, path string) (json.RawMessage, error) {
	output, err := a.system.applicationHostCommand(ctx, 40*time.Minute, "/usr/bin/python3", "/usr/local/lib/litecp/system-snapshot.py", action, path)
	if err != nil {
		return nil, fmt.Errorf("Snapshot operation stopped. %s", strings.TrimSpace(output))
	}
	return json.RawMessage(strings.TrimSpace(output)), nil
}
func (a *App) systemSnapshots(w http.ResponseWriter, r *http.Request) {
	if a.system.demo {
		writeError(w, 400, "System snapshots require an installed server.")
		return
	}
	if err := os.MkdirAll(snapshotRoot, 0700); err != nil {
		writeError(w, 500, "Cannot access snapshot storage.")
		return
	}
	switch r.Method {
	case http.MethodGet:
		if r.URL.Query().Get("status") == "1" {
			snapshotSettingsMu.Lock()
			defer snapshotSettingsMu.Unlock()
			status, content, err := readSnapshotJobStatus()
			if err != nil {
				writeJSON(w, 200, map[string]string{"state": "idle"})
				return
			}
			if status.State == "queued" || status.State == "running" {
				if active, err := snapshotJobActive(r.Context()); err == nil && !active {
					latest, latestContent, err := readSnapshotJobStatus()
					if err != nil || latest.State == "queued" || latest.State == "running" {
						writeJSON(w, http.StatusOK, map[string]string{"state": "failed", "action": status.Action, "error": snapshotInterrupted})
						return
					}
					content = latestContent
				}
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write(content)
			return
		}
		if name := r.URL.Query().Get("download"); name != "" {
			path, err := snapshotPath(name)
			if err != nil {
				writeError(w, 400, err.Error())
				return
			}
			f, err := secureOpenManaged(snapshotRoot, filepath.Base(path), os.O_RDONLY, 0)
			if err != nil {
				writeError(w, 404, "Snapshot not found.")
				return
			}
			defer f.Close()
			info, _ := f.Stat()
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filepath.Base(path)))
			http.ServeContent(w, r, name, info.ModTime(), f)
			return
		}
		entries, _ := os.ReadDir(snapshotRoot)
		items := []map[string]any{}
		for _, e := range entries {
			if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".zip") {
				info, err := e.Info()
				if err == nil {
					items = append(items, map[string]any{
						"name": e.Name(), "size": info.Size(),
						"createdAt": snapshotListCreatedAt(snapshotRoot, e.Name(), info.Size()),
					})
				}
			}
		}
		writeJSON(w, 200, map[string]any{"items": items, "folder": snapshotRoot})
	case http.MethodPost:
		var input struct {
			Storage       string `json:"storage"`
			DestinationID string `json:"destinationID"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, 400, "Choose local or remote snapshot storage")
			return
		}
		if input.Storage == "" {
			input.Storage = "local"
		}
		if input.Storage != "local" && input.Storage != "remote" && input.Storage != "remote-only" {
			writeError(w, 400, "Choose local or remote snapshot storage")
			return
		}
		snapshotSettingsMu.Lock()
		defer snapshotSettingsMu.Unlock()
		cfg, settingsErr := a.readSnapshotSettings()
		if settingsErr != nil || cfg.Pending != "" {
			writeError(w, 409, "Wait for the current snapshot operation to finish")
			return
		}
		if input.Storage != "local" {
			target := cfg
			if !target.selectRemote(input.DestinationID) {
				writeError(w, 409, "Refresh and select an existing snapshot destination")
				return
			}
			if target.Destination.Host == "" {
				writeError(w, 400, "Configure snapshot remote storage first")
				return
			}
			if err := validateBackupDestination(target.Destination, true); err != nil {
				writeError(w, 400, "Check the snapshot destination: "+err.Error())
				return
			}
		}
		name := newSnapshotName(time.Now())
		path, _ := snapshotPath(name)
		cfg.Pending = name
		cfg.PendingTarget = ""
		cfg.PendingRemoteOnly = input.Storage == "remote-only"
		if input.Storage == "local" {
			cfg.LocalCapture = name
		} else {
			cfg.PendingTarget = input.DestinationID
		}
		cfg.UploadStatus = "Waiting for snapshot creation"
		if err := a.startSnapshotJob(r.Context(), "create", path, ""); err != nil {
			cfg.recordSnapshot(cfg.snapshotRun(), "failed", "Manual snapshot could not start. Check the snapshot service.", 0)
			cfg.Pending, cfg.PendingTarget, cfg.UploadStatus = "", "", ""
			cfg.PendingRemoteOnly = false
			_ = a.writeSnapshotSettings(cfg)
			writeError(w, 502, err.Error())
			return
		}
		if err := a.writeSnapshotSettings(cfg); err != nil {
			writeError(w, 500, "Snapshot started locally, but its tracking and storage request could not be saved")
			return
		}
		a.store.AddActivity("System snapshot requested", name, "info")
		writeJSON(w, 202, map[string]string{"name": name, "message": "Live snapshot started. Hosted services stay running during capture."})
	case http.MethodDelete:
		a.deleteLocalSystemSnapshot(w, r)
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		writeError(w, 405, "Use GET, POST, or DELETE.")
	}
}

func (a *App) deleteLocalSystemSnapshot(w http.ResponseWriter, r *http.Request) {
	var input struct {
		HistorySize *int64 `json:"historySize,omitempty"`
		Name        string `json:"name"`
		Confirm     bool   `json:"confirm"`
	}
	if decodeJSONWithLimit(r, &input, 4096) != nil || !input.Confirm {
		writeError(w, 400, "Confirm deletion of one local snapshot.")
		return
	}
	path, err := snapshotPath(input.Name)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	snapshotSettingsMu.Lock()
	defer snapshotSettingsMu.Unlock()
	cfg, err := a.readSnapshotSettings()
	if err != nil {
		writeError(w, 500, "Cannot check snapshot upload status.")
		return
	}
	if cfg.Pending == input.Name || scheduledSnapshot(cfg.Pending) {
		writeError(w, 409, "Wait for the current snapshot operation to finish before deleting it.")
		return
	}
	active, err := snapshotJobActive(r.Context())
	if err != nil {
		writeError(w, 503, "Cannot check whether a snapshot operation is running.")
		return
	}
	if active {
		writeError(w, 409, "Wait for the current snapshot creation or restore to finish before deleting snapshots.")
		return
	}
	if input.HistorySize != nil && !cfg.localHistoryCopyMatches(path, *input.HistorySize) {
		writeError(w, 409, "The recorded local ZIP is missing or changed. Refresh snapshot history.")
		return
	}
	switch err := removeLocalSnapshotFile(path); {
	case errors.Is(err, os.ErrNotExist):
		writeError(w, 404, "Local snapshot not found.")
	case errors.Is(err, errSnapshotNotRegular):
		writeError(w, 400, "Select a regular snapshot ZIP.")
	case err != nil:
		writeError(w, 500, "Cannot delete the local snapshot.")
	default:
		_ = a.store.AddActivity("Local system snapshot deleted", input.Name, "warning")
		w.WriteHeader(http.StatusNoContent)
	}
}

func (cfg snapshotSettings) localHistoryCopyMatches(path string, size int64) bool {
	if !cfg.historyCopyMatches(filepath.Base(path), size, "") {
		return false
	}
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() == size
}

func removeLocalSnapshotFile(path string) error {
	root, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		return err
	}
	if !root.IsDir() {
		return errSnapshotNotRegular
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errSnapshotNotRegular
	}
	return os.Remove(path)
}

func (a *App) uploadSystemSnapshot(w http.ResponseWriter, r *http.Request) {
	if a.system.demo {
		writeError(w, 400, "Server required.")
		return
	}
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, 400, "Choose a snapshot ZIP.")
		return
	}
	part, err := reader.NextPart()
	if err != nil || !strings.HasSuffix(strings.ToLower(part.FileName()), ".zip") {
		writeError(w, 400, "Choose a snapshot ZIP.")
		return
	}
	defer part.Close()
	os.MkdirAll(snapshotRoot, 0700)
	id, _ := randomToken(12)
	name := "uploaded-" + safeSiteID(id) + ".zip"
	path, _ := snapshotPath(name)
	// Publish only completed uploads so snapshot actions cannot see a partial ZIP.
	f, err := os.CreateTemp(snapshotRoot, "upload-*.part")
	if err != nil {
		writeError(w, 500, "Cannot store upload.")
		return
	}
	defer os.Remove(f.Name())
	_, err = io.Copy(f, part)
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		writeError(w, 500, "Upload incomplete.")
		return
	}
	if err := os.Link(f.Name(), path); err != nil {
		writeError(w, 500, "Cannot save the uploaded snapshot.")
		return
	}
	writeJSON(w, 201, map[string]string{"name": name})
}
func (a *App) inspectSystemSnapshot(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name string `json:"name"`
	}
	if decodeJSON(r, &input) != nil {
		writeError(w, 400, "Select a snapshot.")
		return
	}
	path, err := snapshotPath(input.Name)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	result, err := a.snapshotCommand(r.Context(), "inspect", path)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, result)
}
func (a *App) restoreSystemSnapshot(w http.ResponseWriter, r *http.Request) {
	if !a.system.demo && phpRuntimeReserved("") {
		writeError(w, 409, "Wait for the PHP runtime operation to finish before restoring a snapshot.")
		return
	}
	snapshotSettingsMu.Lock()
	cfg, settingsErr := a.readSnapshotSettings()
	snapshotSettingsMu.Unlock()
	if settingsErr != nil || cfg.Pending != "" {
		writeError(w, 409, "Wait for the snapshot upload before restoring")
		return
	}

	var input struct {
		Name         string `json:"name"`
		Confirmation string `json:"confirmation"`
	}
	if decodeJSON(r, &input) != nil || input.Confirmation != "RESTORE ENTIRE LITECP" {
		writeError(w, 400, "Type RESTORE ENTIRE LITECP to confirm replacement.")
		return
	}
	path, err := snapshotPath(input.Name)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if _, err = a.snapshotCommand(r.Context(), "inspect", path); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	snapshotSettingsMu.Lock()
	defer snapshotSettingsMu.Unlock()
	cfg, settingsErr = a.readSnapshotSettings()
	if settingsErr != nil || cfg.Pending != "" {
		writeError(w, 409, "Wait for the snapshot upload before restoring")
		return
	}
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		writeError(w, 404, "Local snapshot not found.")
		return
	}
	err = a.startSnapshotJob(r.Context(), "restore", path, "RESTORE ENTIRE LITECP")
	if err != nil {
		writeError(w, 502, "Cannot start snapshot restore: "+err.Error())
		return
	}
	writeJSON(w, 202, map[string]string{"message": "Restore scheduled. The panel will disconnect. Sign in with the snapshot administrator credentials after completion."})
}

func snapshotJobActive(ctx context.Context) (bool, error) {
	for _, unit := range []string{"litecp-system-snapshot.service", "litecp-system-snapshot.timer"} {
		state, err := runCommand(ctx, 5*time.Second, "systemctl", "is-active", unit)
		if err == nil {
			return true, nil
		}
		switch strings.TrimSpace(state) {
		case "inactive", "failed", "unknown":
			continue
		case "activating", "deactivating", "reloading", "refreshing", "maintenance":
			return true, nil
		default:
			return false, err
		}
	}
	return false, nil
}

func (a *App) startSnapshotJob(ctx context.Context, action, path, confirmation string) error {
	if err := os.MkdirAll(snapshotRoot, 0700); err != nil {
		return err
	}
	active, err := snapshotJobActive(ctx)
	if err != nil {
		return fmt.Errorf("Cannot check whether a snapshot operation is running: %w", err)
	}
	if active {
		return fmt.Errorf("A snapshot operation is already running")
	}
	if _, err := os.Lstat(path); err == nil && action == "create" {
		return fmt.Errorf("Snapshot filename already exists; try again")
	}
	args := []string{"--unit=litecp-system-snapshot", "--collect", "--on-active=3s", "--property=UMask=0077", "/usr/bin/python3", "/usr/local/lib/litecp/system-snapshot.py", action, path}
	if detectedMemoryProfile().Name != "Normal" {
		args = append(args, "--low-memory")
	}
	if confirmation != "" {
		args = append(args, "--confirm", confirmation)
	}
	queued, _ := json.Marshal(map[string]string{"state": "queued", "action": action})
	if err := writeAtomic(filepath.Join(snapshotRoot, "status.json"), queued, 0600); err != nil {
		return err
	}
	_, err = runCommand(ctx, 10*time.Second, "systemd-run", args...)
	if err != nil {
		return fmt.Errorf("Another snapshot operation may already be running; wait for it to finish.")
	}
	return nil
}
