package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//go:embed scripts/panel-restore-points.py
var panelRestorePointsScript string

//go:embed scripts/panel-rollback.sh
var panelRollbackScript string

const panelRestoreWorkerPath = "/run/litecp/panel-rollback.sh"

var panelRestorePointID = regexp.MustCompile(`^update-[a-zA-Z0-9]{8}$`)

func (a *App) panelRestorePoints(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.runPanelRestorePoints(w, r, "list")
	case http.MethodPut:
		var input struct {
			Limit *int `json:"limit"`
		}
		if err := decodeJSONWithLimit(r, &input, 1024); err != nil || input.Limit == nil || *input.Limit < 0 || *input.Limit > 10 {
			writeError(w, http.StatusBadRequest, "Enter a maximum of 0 to 10 restore points.")
			return
		}
		a.runPanelRestorePoints(w, r, "set-limit", strconv.Itoa(*input.Limit))
	default:
		w.Header().Set("Allow", "GET, PUT")
		writeError(w, http.StatusMethodNotAllowed, "Use GET or PUT.")
	}
}

func (a *App) panelRestorePointAction(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodDelete:
		a.deletePanelRestorePoint(w, r)
	case http.MethodPost:
		a.restorePanelRestorePoint(w, r)
	default:
		w.Header().Set("Allow", "DELETE, POST")
		writeError(w, http.StatusMethodNotAllowed, "Use DELETE or POST.")
	}
}

func (a *App) deletePanelRestorePoint(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/updates/restore-points/")
	if !panelRestorePointID.MatchString(id) {
		writeError(w, http.StatusBadRequest, "Choose a valid restore point.")
		return
	}
	a.runPanelRestorePoints(w, r, "delete", id)
}

func (a *App) restorePanelRestorePoint(w http.ResponseWriter, r *http.Request) {
	if validExternalAPIGrant(r) || a.requestOperator(r) != nil || hostingAccountFromRequest(r) != nil {
		writeError(w, http.StatusForbidden, "Only a signed-in panel owner can restore the panel binary.")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/updates/restore-points/")
	id, ok := strings.CutSuffix(path, "/restore")
	if !ok || !panelRestorePointID.MatchString(id) {
		writeError(w, http.StatusBadRequest, "Choose a valid restore point.")
		return
	}
	var input struct {
		Confirm bool `json:"confirm"`
	}
	if err := decodeJSONWithLimit(r, &input, 1024); err != nil || !input.Confirm {
		writeError(w, http.StatusBadRequest, "Confirm the panel restore before starting it.")
		return
	}
	if a.system.demo {
		writeError(w, http.StatusConflict, "Restore points require an installed LiteCP server.")
		return
	}
	if err := writeAtomic(panelRestoreWorkerPath, []byte(strings.ReplaceAll(panelRollbackScript, "\r\n", "\n")), 0700); err != nil {
		log.Printf("Prepare panel restore: %v", err)
		writeError(w, http.StatusInternalServerError, "Could not prepare the panel restore worker.")
		return
	}
	// Keep the restart outside the broker. The worker signals readiness after
	// acquiring the update lock, checking the candidate, and recording progress.
	dataDir := strings.NewReplacer("$", "$$", "%", "%%").Replace(a.system.dataDir)
	_, err := runCommand(r.Context(), 25*time.Second, "systemd-run", "--quiet", "--unit="+panelUpdateUnit,
		"--description=LiteCP panel restore", "--collect", "--service-type=notify", "--property=NotifyAccess=all",
		"--property=TimeoutStartSec=20", "--property=RuntimeMaxSec=300", "--property=TimeoutStopSec=150", "--property=UMask=0077",
		"--", "/bin/bash", panelRestoreWorkerPath, "--confirmed-restore-point", id, dataDir)
	if err != nil {
		log.Printf("Start panel restore %s: %v", id, err)
		writeError(w, http.StatusConflict, "Could not start the restore. Check for an active update and review journalctl -u litecp-panel-update.")
		return
	}
	status := readPanelUpdateStatus(filepath.Join(a.system.dataDir, "panel-update.json"), nil)
	_ = a.store.AddActivity("Panel restore started", id, "warning")
	writeJSON(w, http.StatusAccepted, map[string]string{"state": "running", "operation": "restore", "version": status["version"]})
}

func (a *App) runPanelRestorePoints(w http.ResponseWriter, r *http.Request, operation string, args ...string) {
	if a.system.demo {
		writeError(w, http.StatusConflict, "Restore points require an installed LiteCP server.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	command := append([]string{"-I", "-c", panelRestorePointsScript, operation}, args...)
	result, err := exec.CommandContext(ctx, "/usr/bin/python3", command...).Output()
	if err != nil {
		var failure *exec.ExitError
		if errors.As(err, &failure) {
			switch failure.ExitCode() {
			case 3:
				message := strings.TrimSpace(string(failure.Stderr))
				if message == "" || len(message) > 512 {
					message = "Restore point storage is busy. Refresh and try again."
				}
				writeError(w, http.StatusConflict, message)
				return
			case 4:
				writeError(w, http.StatusNotFound, "Restore point was not found. Refresh the list.")
				return
			}
			log.Printf("Panel restore points %s: %.512q", operation, failure.Stderr)
		} else {
			log.Printf("Panel restore points %s: %v", operation, err)
		}
		writeError(w, http.StatusInternalServerError, "Could not complete the restore point operation. Refresh the list before retrying.")
		return
	}
	if !json.Valid(result) {
		writeError(w, http.StatusInternalServerError, "Invalid restore point response.")
		return
	}
	if operation == "delete" {
		_ = a.store.AddActivity("Panel restore point deleted", args[0], "success")
	} else if operation == "set-limit" {
		_ = a.store.AddActivity("Panel restore point limit saved", "Maximum verified restore points: "+args[0], "success")
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, json.RawMessage(result))
}
