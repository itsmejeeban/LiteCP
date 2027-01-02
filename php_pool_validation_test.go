package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSiteFPMReadOnlyBroker(t *testing.T) {
	for _, platform := range []string{"almalinux", "ubuntu"} {
		for _, reject := range []bool{false, true} {
			s := &System{os: OSInfo{ID: platform}, dataDir: t.TempDir()}
			calls := 0
			var output string
			err := s.validateSiteFPM(context.Background(), "8.5", func(_ context.Context, _ time.Duration, executable string, args ...string) (string, error) {
				calls++
				want := "/opt/remi/php85/root/usr/sbin/php-fpm"
				if platform == "ubuntu" {
					want = "/usr/sbin/php-fpm8.5"
				}
				if calls == 1 {
					if executable != want || strings.Join(args, " ") != "-t" {
						t.Fatal(executable, args)
					}
					return "ERROR: failed to open error_log (/var/log/php.log): Read-only file system (30)\nERROR: FPM initialization failed", errors.New("exit 78")
				}
				if executable != "systemd-run" || strings.Contains(strings.Join(args, " "), "--pipe") || strings.Join(args[len(args)-3:], " ") != "-- "+want+" -t" {
					t.Fatal(executable, args)
				}
				for _, arg := range args {
					if strings.HasPrefix(arg, "--property=StandardOutput=file:") {
						output = strings.TrimPrefix(arg, "--property=StandardOutput=file:")
					}
				}
				if _, err := os.Stat(output); err != nil {
					t.Fatal(err)
				}
				if reject {
					if err := os.WriteFile(output, []byte("unknown entry secret-value"), 0600); err != nil {
						t.Fatal(err)
					}
					return "", errors.New("failed")
				}
				return "", nil
			})
			if calls != 2 || reject != (err != nil) || (err != nil && (!strings.Contains(err.Error(), "invalid directives") || strings.Contains(err.Error(), "secret-value"))) {
				t.Fatal(calls, err)
			}
			if _, err := os.Stat(output); !os.IsNotExist(err) {
				t.Fatal("temporary output retained")
			}
		}
	}
}

func TestSiteFPMInvalidPoolNoRetry(t *testing.T) {
	s := &System{os: OSInfo{ID: "almalinux"}, dataDir: t.TempDir()}
	calls := 0
	run := func(context.Context, time.Duration, string, ...string) (string, error) {
		calls++
		return "syntax error private-value", errors.New("failed")
	}
	err := s.validateSiteFPM(context.Background(), "8.5", run)
	if err == nil || strings.Contains(err.Error(), "private-value") || calls != 1 {
		t.Fatal(err, calls)
	}
	if s.validateSiteFPM(context.Background(), "../invalid", run) == nil || calls != 1 {
		t.Fatal("invalid runtime accepted")
	}
}
