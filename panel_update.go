package main

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed scripts/update-panel.sh
var panelUpdateScript string

const panelUpdateUnit = "litecp-panel-update"

func (a *App) panelUpdateStatus(w http.ResponseWriter, r *http.Request) {
	var unitState func() string
	if !a.system.demo {
		unitState = func() string {
			output, _ := runCommand(r.Context(), 3*time.Second, "systemctl", "is-active", panelUpdateUnit+".service")
			return strings.TrimSpace(output)
		}
	}
	writeJSON(w, http.StatusOK, readPanelUpdateStatus(filepath.Join(a.system.dataDir, "panel-update.json"), unitState))
}

func readPanelUpdateStatus(path string, unitState func() string) map[string]string {
	read := func() map[string]string {
		var status map[string]string
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &status) == nil && status["state"] != "" {
			return status
		}
		return map[string]string{"state": "idle"}
	}
	status := read()
	if status["state"] != "running" || unitState == nil {
		return status
	}
	switch unitState() {
	case "inactive", "failed", "unknown":
		// The worker can report its result and exit between our file read and the unit probe.
		status = read()
		if status["state"] == "running" {
			status["state"] = "failed"
			if status["operation"] == "restore" {
				status["message"] = "The restore job stopped before reporting a result. Review journalctl -u litecp-panel-update before retrying."
			} else {
				status["message"] = "The update job stopped before reporting a result. Review journalctl -u litecp-panel-update before retrying."
			}
		}
	}
	return status
}

func (a *App) startPanelUpdate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Version string `json:"version"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Choose an available LiteCP release.")
		return
	}
	if a.system.demo {
		writeError(w, http.StatusBadRequest, "Updates are unavailable in demo mode.")
		return
	}
	release := checkRelease(version)
	if !release.Checked || !release.Available || body.Version != release.Latest {
		writeError(w, http.StatusConflict, "The selected release is no longer available. Check for updates again.")
		return
	}
	// A fixed transient unit prevents concurrent updates and survives panel restart.
	// systemd expands dollar expressions in transient service arguments.
	// Escape them so Bash receives the script and arguments verbatim.
	script := strings.ReplaceAll(panelUpdateScript, "$", "$$")
	dataDir := strings.ReplaceAll(a.system.dataDir, "$", "$$")
	_, err := runCommand(r.Context(), 10*time.Second, "systemd-run", "--quiet", "--unit="+panelUpdateUnit, "--collect", "--property=RuntimeMaxSec=1800", "--property=TimeoutStopSec=120", "--property=UMask=0077", "--setenv=GOMAXPROCS=1", "--", "/bin/bash", "-c", script, "litecp-update", release.Latest, dataDir)
	if err != nil {
		writeError(w, http.StatusConflict, "Could not start the update. Another update may already be running; check its status.")
		return
	}
	a.store.AddActivity("LiteCP update started", "Installing "+release.Latest, "info")
	writeJSON(w, http.StatusAccepted, map[string]string{"state": "running", "version": release.Latest})
}
