package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

const networkManagerVersionWarning = "Warning: nmcli (1.54.4) and NetworkManager (1.40.0) versions don't match."

func TestNetworkManagerResolverReadFixture(t *testing.T) {
	value, fixture := os.LookupEnv("LITECP_TEST_NMCLI_VALUE")
	if !fixture {
		return
	}
	fmt.Fprintln(os.Stderr, networkManagerVersionWarning)
	if os.Getenv("LITECP_TEST_NMCLI_ERROR") == "true" {
		fmt.Fprintln(os.Stderr, "no such connection profile")
		os.Exit(10)
	}
	fmt.Fprintln(os.Stdout, value)
	os.Exit(0)
}

func fakeNetworkManagerResolverRead(value string, fail bool) (string, error) {
	command := exec.Command(os.Args[0], "-test.run=^TestNetworkManagerResolverReadFixture$")
	command.Env = append(os.Environ(), "LITECP_TEST_NMCLI_VALUE="+value, "LITECP_TEST_NMCLI_ERROR="+fmt.Sprint(fail))
	return readNetworkManagerResolverValue(command)
}

func TestNetworkManagerResolverProfileWarningsDoNotCorruptValues(t *testing.T) {
	const uuid = "5fb06bd0-0bb0-7ffb-45f1-d6edd65f3e03"
	fields := map[string]string{
		"ipv4.ignore-auto-dns": "no",
		"ipv4.dns":             "192.0.2.53",
		"ipv6.ignore-auto-dns": "yes",
		"ipv6.dns":             "",
	}
	read := func(args ...string) (string, error) {
		switch {
		case slices.Equal(args, []string{"--version"}):
			return "nmcli tool, version 1.54.4-1.el9", nil
		case slices.Equal(args, []string{"-g", "VERSION", "general", "status"}):
			return fakeNetworkManagerResolverRead("1.54.4", false)
		case slices.Equal(args, []string{"-g", "GENERAL.CON-UUID", "device", "show", "eth0"}):
			return fakeNetworkManagerResolverRead(uuid, false)
		}
		if len(args) != 8 || !slices.Equal(args[4:], []string{"connection", "show", "uuid", uuid}) {
			t.Fatalf("incorrect profile lookup arguments: %q", args)
		}
		value, ok := fields[args[3]]
		if !ok {
			t.Fatalf("unexpected field %q", args[3])
		}
		return fakeNetworkManagerResolverRead(value, false)
	}
	var commands [][]string
	run := func(_ context.Context, _ time.Duration, name string, args ...string) (string, error) {
		if name != "nmcli" {
			t.Fatalf("unexpected command %s", name)
		}
		commands = append(commands, args)
		if len(commands) == 2 {
			return "", errors.New("device reapply failed")
		}
		return "", nil
	}
	err := applyNetworkManagerResolvers(context.Background(), "eth0", []string{"8.8.8.8"}, read, run)
	want := [][]string{
		{"connection", "modify", "uuid", uuid, "ipv4.ignore-auto-dns", "yes", "ipv4.dns", "8.8.8.8", "ipv6.ignore-auto-dns", "yes", "ipv6.dns", ""},
		{"device", "reapply", "eth0"},
		{"connection", "modify", "uuid", uuid, "ipv4.ignore-auto-dns", "no", "ipv4.dns", "192.0.2.53", "ipv6.ignore-auto-dns", "yes", "ipv6.dns", ""},
		{"device", "reapply", "eth0"},
	}
	if err == nil || !strings.Contains(err.Error(), "device reapply failed") || !slices.EqualFunc(commands, want, slices.Equal[[]string, string]) {
		t.Fatalf("wrong apply or rollback commands: %q, %v", commands, err)
	}
}

func TestNetworkManagerResolverReadKeepsFailureDiagnostics(t *testing.T) {
	value, err := fakeNetworkManagerResolverRead("", true)
	if value != "" || err == nil || !strings.Contains(err.Error(), "no such connection profile") {
		t.Fatalf("expected original stderr, got %q, %v", value, err)
	}
}

func TestNetworkManagerResolverRejectsInvalidConnectionID(t *testing.T) {
	calls := 0
	read := func(args ...string) (string, error) {
		calls++
		switch {
		case slices.Equal(args, []string{"--version"}):
			return "nmcli tool, version 1.40.0", nil
		case slices.Equal(args, []string{"-g", "VERSION", "general", "status"}):
			return "1.40.0", nil
		default:
			return "warning\ninvalid", nil
		}
	}
	run := func(context.Context, time.Duration, string, ...string) (string, error) {
		t.Fatal("resolver settings changed without a valid UUID")
		return "", nil
	}
	err := applyNetworkManagerResolvers(context.Background(), "eth0", []string{"8.8.8.8"}, read, run)
	if calls != 3 || err == nil || !strings.Contains(err.Error(), "no changes made") {
		t.Fatalf("invalid UUID was not rejected before profile reads: %d, %v", calls, err)
	}
}

func TestNetworkManagerResolverVersionCheckBlocksProfileWrites(t *testing.T) {
	for _, tc := range []struct {
		name, daemon string
		mismatch     bool
	}{
		{"older running daemon", "1.40.0", true},
		{"unknown running daemon", "--", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := func(args ...string) (string, error) {
				switch {
				case slices.Equal(args, []string{"--version"}):
					return "nmcli tool, version 1.54.4", nil
				case slices.Equal(args, []string{"-g", "VERSION", "general", "status"}):
					return tc.daemon, nil
				default:
					t.Fatalf("unexpected profile query %q", args)
					return "", nil
				}
			}
			run := func(context.Context, time.Duration, string, ...string) (string, error) {
				t.Fatal("resolver settings changed without a compatible daemon")
				return "", nil
			}
			err := applyNetworkManagerResolvers(context.Background(), "eth0", []string{"8.8.8.8"}, read, run)
			if err == nil || errors.Is(err, errNetworkManagerVersionMismatch) != tc.mismatch {
				t.Fatalf("unexpected resolver error: %v", err)
			}
			if tc.mismatch && !strings.Contains(err.Error(), "no DNS changes made") {
				t.Fatalf("missing pre-write compatibility details: %v", err)
			}
		})
	}
}
