package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFirewallDirectCommandBoundary(t *testing.T) {
	cases := []struct {
		command string
		args    []string
		direct  bool
	}{
		{"firewall-cmd", []string{"--get-zones"}, true},
		{"firewall-cmd", []string{"--reload"}, true},
		{"/usr/sbin/sshd", []string{"-T"}, true},
		{"/usr/sbin/sshd", []string{"-D"}, false},
		{"/usr/sbin/sshd", []string{"-T", "-f", "/tmp/config"}, false},
		{"ss", []string{"-H", "-ltnp"}, true},
		{"ss", []string{"-K"}, false},
		{"ufw", []string{"allow", "80"}, false},
		{"/tmp/firewall-cmd", []string{"--get-zones"}, false},
	}
	for _, c := range cases {
		if firewallDirectCommand(c.command, c.args) != c.direct {
			t.Fatalf("unexpected execution boundary: %s %v", c.command, c.args)
		}
	}
}

func TestFirewallUsesVerifiedManagedSSHListeners(t *testing.T) {
	dataDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDir, "ssh-port"), []byte("369\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const managed = `LISTEN 0 128 0.0.0.0:369 0.0.0.0:* users:(("sshd",pid=345,fd=3))`
	const socket = `LISTEN 0 128 [::]:22 [::]:* users:(("systemd",pid=1,fd=47))`
	cases := []struct {
		name, config, listeners string
		want                    []string
	}{
		{"stale default removed", "port 22\n", managed, []string{"369/tcp"}},
		{"live socket still protected", "port 22\n", managed + "\n" + socket, []string{"369/tcp", "22/tcp"}},
		{"unverified override preserves both", "port 22\n", socket, []string{"369/tcp", "22/tcp"}},
		{"malformed listeners preserve both", "port 22\n", managed + "\ninvalid row", []string{"369/tcp", "22/tcp"}},
		{"probe failure preserves both", "port 22\n", "", []string{"369/tcp", "22/tcp"}},
		{"invalid sshd output rejected", "port invalid\n", managed, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := firewallSSHPorts(dataDir, func(command string, args ...string) (string, error) {
				switch {
				case command == "/usr/sbin/sshd" && slices.Equal(args, []string{"-T"}):
					return c.config, nil
				case command == "ss" && slices.Equal(args, []string{"-H", "-ltnp"}):
					if c.listeners == "" {
						return "", errors.New("ss unavailable")
					}
					return c.listeners, nil
				default:
					t.Fatalf("unexpected probe: %s %v", command, args)
					return "", nil
				}
			})
			if (err != nil) != (c.want == nil) || !slices.Equal(got, c.want) {
				t.Fatalf("unexpected SSH ports %v, err %v; want %v", got, err, c.want)
			}
		})
	}
}

func TestCloudflareUnitUsesPrivateFilesAndReportsHostErrors(t *testing.T) {
	dataDir := t.TempDir()
	const script = "exit 1\n"
	const input = "table inet test {}\n"
	commandErr := errors.New("unit failed")
	run := func(_ context.Context, _ time.Duration, command string, args ...string) (string, error) {
		if command != "systemd-run" || slices.Contains(args, "--pipe") || !slices.Contains(args, "--wait") {
			t.Fatalf("unexpected unit launcher: %s %v", command, args)
		}
		bash := slices.Index(args, "/bin/bash")
		if bash < 0 || !slices.Equal(args[bash+2:], []string{"80", "tcp"}) {
			t.Fatalf("unexpected script invocation: %v", args)
		}
		checkFile := func(path, want string) {
			t.Helper()
			content, err := os.ReadFile(path)
			if err != nil || string(content) != want {
				t.Fatalf("unexpected data in %s: %s (%v)", path, content, err)
			}
		}
		scriptPath := args[bash+1]
		checkFile(scriptPath, script)
		dir := filepath.Dir(scriptPath)
		inputPath := filepath.Join(dir, "rules.nft")
		logPath := filepath.Join(dir, "output.log")
		if !slices.Contains(args, "--property=StandardInput=file:"+inputPath) ||
			!slices.Contains(args, "--property=StandardOutput=append:"+logPath) ||
			!slices.Contains(args, "--property=StandardError=inherit") {
			t.Fatalf("unit output or input would not be opened by systemd: %v", args)
		}
		checkFile(inputPath, input)
		if err := os.WriteFile(logPath, []byte("nft check failed\n"), 0600); err != nil {
			t.Fatal(err)
		}
		return "", commandErr
	}
	err := runCloudflareFirewallUnit(context.Background(), dataDir, 45*time.Second, run, script, input, "80", "tcp")
	if !errors.Is(err, commandErr) || !strings.Contains(err.Error(), "nft check failed") {
		t.Fatalf("missing unit diagnostics: %v", err)
	}
	if entries, err := os.ReadDir(dataDir); err != nil || len(entries) != 0 {
		t.Fatalf("temporary command files were retained: %v (%v)", entries, err)
	}
}
func TestConfiguredSSHPortProtectedFromCustomRules(t *testing.T) {
	dataDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDir, "ssh-port"), []byte("369\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ports := savedFirewallSSHPorts(dataDir)
	if len(ports) != 1 || ports[0] != "369/tcp" {
		t.Fatal(ports)
	}
	system := &System{dataDir: dataDir, demo: true}
	for _, source := range []string{"any", "cloudflare"} {
		rule := FirewallRule{Direction: "inbound", Action: "allow", Protocol: "tcp", Port: 369, Source: source}
		if err := system.ApplyFirewallRule(context.Background(), rule, false); err == nil {
			t.Fatalf("SSH protection bypass for %s", source)
		}
	}
	if err := system.ApplyFirewallRule(context.Background(), FirewallRule{Direction: "inbound", Action: "deny", Protocol: "tcp", Port: 65001, Source: "203.0.113.254"}, false); err != nil {
		t.Fatal(err)
	}
}
