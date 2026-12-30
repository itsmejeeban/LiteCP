package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebmailInstallerMemoryPolicy(t *testing.T) {
	// A panel setup attempt runs without a source checkout or a sibling deploy folder.
	dir, err := os.MkdirTemp(t.TempDir(), "attempt-")
	if err != nil {
		t.Fatal(err)
	}
	if err := stageWebmailInstaller(dir); err != nil {
		t.Fatal(err)
	}
	t.Run("embedded threshold", func(t *testing.T) {
		data, err := os.ReadFile(filepath.Join(dir, "memory-profile-threshold-kib"))
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != strings.ReplaceAll(memoryProfileThreshold, "\r\n", "\n") {
			t.Fatal("webmail setup did not stage the shared memory policy")
		}
	})
	for _, tc := range []struct {
		ram     uint64
		profile string
	}{{lowMemoryMaxKiB, "low"}, {lowMemoryMaxKiB + 1, "normal"}} {
		t.Run(tc.profile, func(t *testing.T) {
			shell := memoryTestShell(t)
			meminfo := fmt.Sprintf("MemTotal: %d kB\nSwapTotal: 0 kB\n", tc.ram)
			if err := os.WriteFile(filepath.Join(dir, "meminfo"), []byte(meminfo), 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(shell, "-c", `source ./prepare-low-memory.sh
litecp_memory_prepare
[[ $LITECP_MEMORY_PROFILE == "$1" ]]`, "webmail-setup", tc.profile)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "LITECP_MEMORY_REPORT_ONLY=1", "LITECP_MEMINFO_PATH=./meminfo",
				"PATH="+filepath.Dir(shell)+string(os.PathListSeparator)+os.Getenv("PATH"))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("staged memory preflight: %v\n%s", err, out)
			}
		})
	}
}

func TestValidateWebmailSetup(t *testing.T) {
	input := webmailSetupInput{Hostname: "mail.example.com", Port: 8444, Certificate: filepath.VolumeName(t.TempDir()) + "/tls/fullchain.pem", PrivateKey: filepath.VolumeName(t.TempDir()) + "/tls/privkey.pem"}
	// Linux is the deployment target; Windows paths use backslashes, which are deliberately forbidden.
	input.Certificate = filepath.ToSlash(input.Certificate)
	input.PrivateKey = filepath.ToSlash(input.PrivateKey)
	if err := validateWebmailSetup(input); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*webmailSetupInput){func(v *webmailSetupInput) { v.Hostname = "litecp" }, func(v *webmailSetupInput) { v.Hostname = "mail.example.com;evil" }, func(v *webmailSetupInput) { v.Port = 22 }, func(v *webmailSetupInput) { v.Port = 65536 }, func(v *webmailSetupInput) { v.Certificate = "relative.pem" }, func(v *webmailSetupInput) { v.PrivateKey = "/etc/key';evil" }, func(v *webmailSetupInput) { v.Certificate = "/etc/cert\ninvalid" }} {
		invalid := input
		change(&invalid)
		if validateWebmailSetup(invalid) == nil {
			t.Fatalf("accepted unsafe configuration: %#v", invalid)
		}
	}
}
