//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPHPHealthRejectsExecutableSymlinkEscape(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("the approved executable fixture requires Linux root")
	}
	root, err := os.MkdirTemp("/run", "litecp-private-check-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	bin := filepath.Join(root, ".litecp-health", "bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	name, err := randomToken(12)
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, name)
	if err := os.WriteFile(outside, []byte(name), 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(bin, name)
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if err := approvedPHPHealthExecutable(root, link); !errors.Is(err, errPHPExecutablePolicy) {
		t.Fatalf("symlink did not fail the executable approval policy: %v", err)
	}
	trusted := filepath.Join(bin, name+"-approved")
	if err := os.WriteFile(trusted, []byte(name), 0755); err != nil {
		t.Fatal(err)
	}
	if err := approvedPHPHealthExecutable(root, trusted); err != nil {
		t.Fatal(err)
	}
}

func TestPHPHealthHonorsGlobalSubprocessPolicy(t *testing.T) {
	php, err := exec.LookPath("php8.3")
	if err != nil {
		t.Skip("PHP 8.3 CLI is required for the global PHP policy fixture")
	}
	script := filepath.Join(t.TempDir(), "private-worker.php")
	if err := os.WriteFile(script, phpWorkerHealthScript, 0600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(php, "-n", "-d", "disable_functions=proc_open", script)
	command.Env = append(os.Environ(), "LITECP_PRIVATE_CHECK=1")
	body, err := command.Output()
	var result map[string]string
	if err != nil || json.Unmarshal(body, &result) != nil || result["status"] != "policy_denied" {
		t.Fatalf("worker check did not respect the host PHP policy: %v", err)
	}
}
