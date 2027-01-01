package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed scripts/manage-coturn.sh
var coturnScript string

// No private values are passed over argv, systemd environment or job logs.
// The broker supplies a private, short-lived input directory to the host worker.
func runCoturnTask(ctx context.Context, dataDir string, req coturnRequest, saved *coturnConfig, secret, cert string) error {
	// Keep secrets and rollback copies out of persistent panel backups.
	dir, err := os.MkdirTemp("/run/litecp", ".coturn-")
	if err != nil {
		return errors.New("Cannot stage the Coturn task.")
	}
	defer os.RemoveAll(dir)
	cfg := saved
	if req.Config != nil {
		cfg = req.Config
		conf, e := cfg.render(secret)
		if e != nil {
			return e
		}
		data, e := json.Marshal(cfg)
		if e != nil || os.WriteFile(filepath.Join(dir, "turnserver.conf"), []byte(conf), 0600) != nil || os.WriteFile(filepath.Join(dir, "settings.json"), data, 0600) != nil {
			return errors.New("Cannot stage the private Coturn configuration.")
		}
	}
	if cfg == nil {
		return errors.New("Coturn settings are required.")
	}
	args := []string{req.Action, dir, cert, cfg.Hostname, cfg.ListenIP}
	// Use the same file-based systemd transport as hostname SSL. Older
	// systemd versions lack Type=exec and StandardOutput=append.
	run := func(ctx context.Context, t time.Duration, name string, cmd ...string) (string, error) {
		var command []string
		for _, arg := range cmd {
			if arg != "--service-type=exec" {
				command = append(command, strings.Replace(arg, "StandardOutput=append:", "StandardOutput=file:", 1))
			}
		}
		return runCommand(ctx, t, name, command...)
	}
	err = runHostnameSSLTask(ctx, dataDir, "litecp-manage-coturn", 11*time.Minute, 600, run, coturnScript, args...)
	if err == nil {
		return nil
	}
	// Only fixed stage names can appear in HTTP errors. Package and systemd
	// diagnostics can contain repository tokens or credential material.
	stage, _ := os.ReadFile(filepath.Join(dir, "stage"))
	switch strings.TrimSpace(string(stage)) {
	case "ownership":
		return errors.New("Coturn has unmanaged files or a conflicting systemd unit. No takeover was attempted.")
	case "packages":
		return errors.New("Coturn package installation or update failed. Check APT Universe or DNF EPEL and CRB/PowerTools availability and the package manager logs.")
	case "remove":
		return errors.New("Coturn removal failed. Check package dependencies and the system journal.")
	case "verify":
		return errors.New("Coturn did not pass listener and certificate checks. Review Coturn logs, the hostname certificate and listening ports.")
	case "rollback":
		return errors.New("Coturn rollback needs attention. Check coturn.service before retrying.")
	default:
		return errors.New("Coturn host task failed. Check systemd and the Coturn service logs.")
	}
}
