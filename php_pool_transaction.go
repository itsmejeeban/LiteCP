package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

var errPHPPoolRollback = errors.New("could not restore the previous PHP-FPM pool")
var errPHPPoolSave = errors.New("could not save website PHP settings")

func (s *System) phpFPMCommand(version, option string) (string, []string) {
	if s.usesPHP73Container(version) {
		return "/usr/bin/podman", []string{"exec", "litecp-php73", "/usr/local/sbin/php-fpm", option}
	}
	binary := "/usr/sbin/php-fpm" + version
	if s.os.ID == "almalinux" {
		binary = "/usr/sbin/php-fpm"
		if s.phpUnitForVersion(version) != "php-fpm" {
			binary = "/opt/remi/php" + strings.ReplaceAll(version, ".", "") + "/root/usr/sbin/php-fpm"
		}
	}
	return binary, []string{option}
}

func replacePHPPoolConfig(ctx context.Context, name string, desired []byte, validate, reload func(context.Context) error, sync, save func() error) error {
	var previous []byte
	mode := os.FileMode(0640)
	info, err := os.Lstat(name)
	existed := err == nil
	if existed {
		if !info.Mode().IsRegular() {
			return errors.New("invalid PHP-FPM pool file")
		}
		mode = info.Mode().Perm()
		previous, err = os.ReadFile(name)
	}
	if err != nil && (!errors.Is(err, os.ErrNotExist) || existed) {
		return err
	}
	changed := !existed || !bytes.Equal(previous, desired)
	if changed {
		if err := writeAtomic(name, desired, 0640); err != nil {
			return err
		}
	}
	restore := func(reloadNeeded bool) error {
		if !changed {
			return nil
		}
		if existed {
			err = writeAtomic(name, previous, mode)
		} else {
			err = os.Remove(name)
		}
		if err != nil || sync() != nil {
			return errPHPPoolRollback
		}
		if reloadNeeded {
			recovery, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			if err := reload(recovery); err != nil {
				return errPHPPoolRollback
			}
		}
		return nil
	}
	if err := validate(ctx); err != nil {
		if recovery := restore(false); recovery != nil {
			return recovery
		}
		return err
	}
	if err := reload(ctx); err != nil {
		if recovery := restore(true); recovery != nil {
			return recovery
		}
		return err
	}
	// Re-rendering the old settings from the edited pool would retain the
	// new override as tuning. Restore the exact pre-edit file instead.
	if err := save(); err != nil {
		if recovery := restore(true); recovery != nil {
			return recovery
		}
		return err
	}
	return nil
}

// FPM opens its logs even during -t. The broker's read-only filesystem may
// prevent that before FPM ever finishes validating the shared pool files.
func (s *System) validateSiteFPM(ctx context.Context, version string, run func(context.Context, time.Duration, string, ...string) (string, error)) error {
	if !containsString(supportedPHPVersions, version) {
		return errors.New("unsupported PHP runtime")
	}
	binary, args := s.phpFPMCommand(version, "-t")
	output, err := run(ctx, 15*time.Second, binary, args...)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("PHP %s FPM validator is missing. Check the installed PHP runtime", version)
	}
	// Keep Podman in its original validation path. Never pass user-provided
	// paths, directives or config contents to a privileged host command.
	if len(args) == 1 && fpmLogAccessFailure(output) {
		file, e := os.CreateTemp(s.dataDir, ".fpm-validation-")
		if e != nil {
			return errors.New("cannot prepare private PHP-FPM validation output")
		}
		path := file.Name()
		defer os.Remove(path)
		if e = file.Close(); e != nil {
			return e
		}
		// Do not pass broker pipes to PID 1 on SELinux hosts.
		_, err = run(ctx, 20*time.Second, "systemd-run", "--quiet", "--wait", "--collect",
			"--property=RuntimeMaxSec=15", "--property=NoNewPrivileges=yes",
			"--property=StandardOutput=file:"+path, "--property=StandardError=inherit", "--", binary, "-t")
		if err == nil {
			return nil
		}
		output = readTaskOutputTail(path)
		if output == "" {
			return fmt.Errorf("PHP %s FPM host validation failed. Check systemd and the PHP-FPM service log", version)
		}
	}
	// Arbitrary PHP parser messages may contain other sites' secret values.
	hint := "Check the runtime configuration and all pools for this PHP version"
	lower := strings.ToLower(output)
	switch {
	case fpmLogAccessFailure(output):
		hint = "Check PHP-FPM log permissions and SELinux labels"
	case strings.Contains(lower, "already used in"):
		hint = "Check for duplicate pool listening addresses"
	case strings.Contains(lower, "unknown entry") || strings.Contains(lower, "syntax error"):
		hint = "Check for invalid directives in the runtime or pool configuration"
	case strings.Contains(lower, "no such file or directory"):
		hint = "Check for a missing configuration file or log directory"
	}
	return fmt.Errorf("PHP %s FPM configuration validation failed. %s", version, hint)
}

func fpmLogAccessFailure(output string) bool {
	for _, line := range strings.Split(strings.ToLower(output), "\n") {
		if (strings.Contains(line, "failed to open error_log") || strings.Contains(line, "failed to open access log") || strings.Contains(line, "failed to open slowlog")) &&
			(strings.Contains(line, "read-only file system") || strings.Contains(line, "permission denied")) {
			return true
		}
	}
	return false
}
