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
		{"ufw", []string{"allow", "80"}, false},
		{"/tmp/firewall-cmd", []string{"--get-zones"}, false},
	}
	for _, c := range cases {
		if firewallDirectCommand(c.command, c.args) != c.direct {
			t.Fatalf("unexpected execution boundary: %s %v", c.command, c.args)
		}
	}
}

func TestCloudflareVerifiesSSHPortsBeforeRestrictingAccess(t *testing.T) {
	cases := []struct {
		name, output string
		port         int
		wantError    bool
	}{
		{"HTTP allowed", "port 22\nport 2222\n", 80, false},
		{"additional sshd port protected", "port 22\nport\t2222\n", 2222, true},
		{"installer port protected", "port 22\n", 369, true},
		{"invalid probe output rejected", "port invalid\nport 65536\n", 80, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := verifyCloudflareSSHPort(c.output, []string{"369/tcp"}, c.port)
			if (err != nil) != c.wantError {
				t.Fatalf("unexpected SSH verification result: %v", err)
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
