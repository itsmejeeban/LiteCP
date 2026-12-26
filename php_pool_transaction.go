package main

import (
	"bytes"
	"context"
	"errors"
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
