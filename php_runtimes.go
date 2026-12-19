package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

//go:embed scripts/php-runtime.sh scripts/php-runtime-job.sh scripts/repair-php73-selinux.sh scripts/selinux-runtime.sh scripts/prepare-low-memory.sh deploy/php73/* deploy/litecp-php73-fpm.service deploy/litecp-php73-ready deploy/php-litecp.ini deploy/fpm-ubuntu.conf deploy/fpm-almalinux.conf deploy/memory-profile-threshold-kib
var phpRuntimeFiles embed.FS

const phpRuntimeRoot = "/run/litecp/php-runtimes"
const phpRuntimeUnit = "litecp-php-runtimes.service"

var phpRuntimeMu sync.Mutex

type phpRuntimeItem struct {
	Version       string `json:"version"`
	Installed     bool   `json:"installed"`
	Available     bool   `json:"available"`
	Repairable    bool   `json:"repairable,omitempty"`
	InstallReason string `json:"installReason,omitempty"`
	RemoveReason  string `json:"removeReason,omitempty"`
}

type phpRuntimeJob struct {
	Directory string `json:"directory,omitempty"`
	Action    string `json:"action"`
	Version   string `json:"version"`
	State     string `json:"state"`
	Message   string `json:"message"`
}

func (job *phpRuntimeJob) pending() bool {
	return job != nil && (job.State == "queued" || job.State == "running")
}

func readPHPRuntimeJob(root string) (*phpRuntimeJob, error) {
	data, err := os.ReadFile(filepath.Join(root, "job.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var job phpRuntimeJob
	if json.Unmarshal(data, &job) != nil || !strings.HasPrefix(job.Directory, "job-") ||
		filepath.Base(job.Directory) != job.Directory || !containsString(supportedPHPVersions, job.Version) {
		return nil, errors.New("cannot read the PHP runtime operation")
	}
	if !job.pending() {
		return &job, nil
	}
	dir := filepath.Join(root, job.Directory)
	if result, err := os.ReadFile(filepath.Join(dir, "result")); err == nil {
		if strings.TrimSpace(string(result)) == "0" {
			job.State = "complete"
			job.Message = "PHP " + job.Version + " was " + job.Action + "ed."
		} else {
			job.State = "failed"
			job.Message = "Could not " + job.Action + " PHP " + job.Version + "."
			if details := phpRuntimeOutput(filepath.Join(dir, "output.log")); details != "" {
				job.Message += "\n" + details
			}
		}
	}
	return &job, nil
}

func phpRuntimeOutput(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	const maxOutput = 1024
	if stat, err := file.Stat(); err == nil && stat.Size() > maxOutput {
		_, _ = file.Seek(-maxOutput, io.SeekEnd)
	}
	data, _ := io.ReadAll(io.LimitReader(file, maxOutput))
	return strings.ToValidUTF8(strings.TrimSpace(string(data)), "�")
}

func savePHPRuntimeJob(root string, job *phpRuntimeJob) error {
	data, err := json.Marshal(job)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(root, "job.json"), data, 0600)
}

func phpRuntimeUnitBusy(state string) bool {
	return containsString([]string{"active", "activating", "deactivating", "reloading"}, state)
}

// A pending job reserves its version across broker restarts. An idle systemd
// unit releases the reservation even if the worker exited before saving a result.
func reconcilePHPRuntimeJob(ctx context.Context, root string, job *phpRuntimeJob) {
	if !job.pending() {
		return
	}
	state, _ := runCommand(ctx, 5*time.Second, "systemctl", "is-active", phpRuntimeUnit)
	if phpRuntimeUnitBusy(state) {
		job.State = "running"
		job.Message = "Working on PHP " + job.Version + "…"
		return
	}
	switch strings.TrimSpace(state) {
	case "inactive", "failed", "unknown":
		// A very short job may complete between the first read and the unit query.
		if refreshed, err := readPHPRuntimeJob(root); err == nil && refreshed != nil && !refreshed.pending() {
			*job = *refreshed
			return
		}
		failed := *job
		failed.State = "failed"
		failed.Message = "The PHP runtime worker stopped before recording a result. Check the server journal for " + phpRuntimeUnit + "."
		if savePHPRuntimeJob(root, &failed) == nil {
			*job = failed
		}
	default:
		job.Message = "Waiting for systemd to report the PHP operation status."
	}
}

func phpRuntimeReserved(version string) bool {
	job, err := readPHPRuntimeJob(phpRuntimeRoot)
	return err != nil || (job.pending() && (version == "" || job.Version == version))
}

func (s *System) phpRuntimeInstallBlock() string {
	if s.demo {
		return "PHP runtime changes require an installed LiteCP server."
	}
	switch s.os.ID {
	case "almalinux", "ubuntu":
		return ""
	default:
		return "PHP runtime changes are available on AlmaLinux and Ubuntu."
	}
}

func phpRuntimeRemoveBlock(version string, sites []Site, installed int) string {
	if version == "8.3" {
		return "LiteCP uses PHP 8.3 for phpMyAdmin and webmail."
	}
	count, firstDomain := 0, ""
	for _, site := range sites {
		if site.PHPVersion == version {
			count++
			if firstDomain == "" {
				firstDomain = site.Domain
			}
		}
	}
	if count == 1 {
		return "Assigned to " + firstDomain + ". Change its PHP version before uninstalling."
	}
	if count > 1 {
		return fmt.Sprintf("Assigned to %d websites. Change their PHP versions before uninstalling.", count)
	}
	if installed <= 1 {
		return "Keep at least one PHP runtime installed."
	}
	return ""
}

func (a *App) phpRuntimeInventory(job *phpRuntimeJob) []phpRuntimeItem {
	items := make([]phpRuntimeItem, 0, len(supportedPHPVersions))
	sites := a.store.Sites()
	platformBlock := a.system.phpRuntimeInstallBlock()
	installed := 0
	for _, version := range supportedPHPVersions {
		item := phpRuntimeItem{Version: version, Installed: a.system.phpRuntimePresent(version), Available: platformBlock == "", InstallReason: platformBlock}
		if item.Installed {
			installed++
			item.Repairable = platformBlock == "" && job != nil && job.State == "failed" && job.Action == "install" && job.Version == version
		}
		items = append(items, item)
	}
	for i := range items {
		if !items[i].Installed {
			continue
		}
		items[i].RemoveReason = platformBlock
		if platformBlock == "" {
			items[i].RemoveReason = phpRuntimeRemoveBlock(items[i].Version, sites, installed)
		}
	}
	return items
}

func stagePHPRuntimeWorker(dir string) error {
	return fs.WalkDir(phpRuntimeFiles, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		path := filepath.Join(dir, name)
		if entry.IsDir() {
			return os.MkdirAll(path, 0700)
		}
		data, err := phpRuntimeFiles.ReadFile(name)
		if err != nil {
			return err
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			return err
		}
		// Podman preserves these modes for PHP running as an unprivileged user.
		if strings.HasPrefix(name, "deploy/php73/") {
			return os.Chmod(path, 0644)
		}
		return nil
	})
}

func (a *App) phpRuntimes(w http.ResponseWriter, r *http.Request) {
	if hostingAccountFromRequest(r) != nil || a.requestOperator(r) != nil || validExternalAPIGrant(r) {
		writeError(w, 403, "Only the panel owner can manage PHP runtimes.")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		writeError(w, 405, "Use GET or POST.")
		return
	}
	phpRuntimeMu.Lock()
	defer phpRuntimeMu.Unlock()
	job, err := readPHPRuntimeJob(phpRuntimeRoot)
	if err != nil {
		writeError(w, 500, "Cannot read the current PHP runtime operation.")
		return
	}
	reconcilePHPRuntimeJob(r.Context(), phpRuntimeRoot, job)
	items := a.phpRuntimeInventory(job)
	if r.Method == http.MethodGet {
		writeJSON(w, 200, map[string]any{"items": items, "job": job})
		return
	}
	var input struct {
		Action  string `json:"action"`
		Version string `json:"version"`
		Confirm bool   `json:"confirm"`
	}
	if decodeJSONWithLimit(r, &input, 1024) != nil || !input.Confirm ||
		(input.Action != "install" && input.Action != "uninstall") || !containsString(supportedPHPVersions, input.Version) {
		writeError(w, 400, "Choose a PHP version and confirm the install or uninstall action.")
		return
	}
	if job.pending() {
		writeError(w, 409, "Wait for the current PHP runtime operation to finish.")
		return
	}
	for _, item := range items {
		if item.Version != input.Version {
			continue
		}
		if input.Action == "install" {
			reason := item.InstallReason
			if reason == "" && item.Installed && !item.Repairable {
				reason = "This PHP version is already installed."
			}
			if reason != "" {
				writeError(w, 409, reason)
				return
			}
		} else if !item.Installed || item.RemoveReason != "" {
			reason := item.RemoveReason
			if reason == "" {
				reason = "This PHP version is already uninstalled."
			}
			writeError(w, 409, reason)
			return
		}
		break
	}
	if job != nil {
		state, _ := runCommand(r.Context(), 5*time.Second, "systemctl", "is-active", phpRuntimeUnit)
		if phpRuntimeUnitBusy(state) {
			writeError(w, 409, "The previous PHP operation is finishing. Try again in a moment.")
			return
		}
	}
	if err := os.MkdirAll(phpRuntimeRoot, 0700); err != nil {
		writeError(w, 500, "Cannot prepare PHP runtime storage.")
		return
	}
	dir, err := os.MkdirTemp(phpRuntimeRoot, "job-")
	if err != nil {
		writeError(w, 500, "Cannot prepare the PHP runtime worker.")
		return
	}
	next := &phpRuntimeJob{Directory: filepath.Base(dir), Action: input.Action, Version: input.Version, State: "queued", Message: "PHP " + input.Version + " operation queued."}
	if err := stagePHPRuntimeWorker(dir); err != nil {
		_ = os.RemoveAll(dir)
		writeError(w, 500, "Cannot stage the PHP runtime worker.")
		return
	}
	if err := savePHPRuntimeJob(phpRuntimeRoot, next); err != nil {
		_ = os.RemoveAll(dir)
		writeError(w, 500, "Cannot save the PHP runtime operation.")
		return
	}
	if job != nil {
		_ = os.RemoveAll(filepath.Join(phpRuntimeRoot, job.Directory))
	}
	_, err = runCommand(context.Background(), 15*time.Second, "systemd-run", "--quiet", "--collect",
		"--unit="+phpRuntimeUnit, "--service-type=exec", "--property=RuntimeMaxSec=3600",
		"--property=UMask=0077", "--", "/bin/bash", filepath.Join(dir, "scripts", "php-runtime-job.sh"),
		input.Action, input.Version, dir, a.store.path)
	if err != nil {
		reconcilePHPRuntimeJob(r.Context(), phpRuntimeRoot, next)
		if next.State != "running" && next.State != "complete" {
			writeError(w, 502, "Could not confirm that the PHP runtime worker started. "+err.Error())
			return
		}
	}
	a.store.AddActivity("PHP runtime operation started", input.Action+" PHP "+input.Version, "info")
	writeJSON(w, 202, map[string]any{"job": next})
}
