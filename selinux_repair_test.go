package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSELinuxRepairEligibility(t *testing.T) {
	for _, mode := range []string{"Permissive", "Enforcing", "Disabled", "Unknown", ""} {
		if selinuxRepairAllowed(mode) != (mode == "Permissive") {
			t.Fatalf("unsafe eligibility for %q", mode)
		}
	}
}

func TestSystemUpdateWorkerStagesVaultRepair(t *testing.T) {
	dir := t.TempDir()
	if err := refreshScheduledUpdateScripts(filepath.Join(dir, "missing")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "system-update.py"), []byte("old worker"), 0700); err != nil {
		t.Fatal(err)
	}
	// A real scheduled worker directory must be root-owned. Other test
	// environments can still exercise the same atomic installation path.
	if info, err := os.Stat(dir); err == nil && updateCredentialRootOwned(info) {
		if err := refreshScheduledUpdateScripts(dir); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := refreshScheduledUpdateScripts(dir); err == nil {
			t.Fatal("refreshed an untrusted directory")
		}
		if err := stageSystemUpdateScripts(dir); err != nil {
			t.Fatal(err)
		}
	}
	for name, expected := range map[string]string{"system-update.py": systemUpdateHelper, "repair-cockpit-vault.py": selinuxVaultScript} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(data) != expected {
			t.Fatalf("wrong staged %s: %v", name, err)
		}
	}
}

func TestSELinuxRepairStoredStatus(t *testing.T) {
	base := t.TempDir()
	if got := readSELinuxRepairStatus(base); got.State != "idle" {
		t.Fatal(got)
	}
	path := filepath.Join(base, "status.json")
	if err := os.WriteFile(path, []byte(`{"state":"failed","message":"check failed","job":"job-example"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := readSELinuxRepairStatus(base); got.State != "failed" || got.Job != "job-example" {
		t.Fatal(got)
	}
	if err := os.WriteFile(path, []byte(`invalid`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := readSELinuxRepairStatus(base); got.State != "error" {
		t.Fatal(got)
	}
}

func TestSELinuxRepairStagesHelperScripts(t *testing.T) {
	job := t.TempDir()
	if err := stageSELinuxRepairScripts(job); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"job.sh", "enable-selinux.sh", "repair-waf-labels.sh", "repair-php73-selinux.sh", "selinux-runtime.sh", "repair-cockpit-vault.py"} {
		content, err := os.ReadFile(filepath.Join(job, name))
		if err != nil {
			t.Fatalf("repair job could not read %s: %v", name, err)
		}
		interpreter := "bash"
		if strings.HasSuffix(name, ".py") {
			interpreter = "python3"
		}
		if !strings.HasPrefix(string(content), "#!/usr/bin/env "+interpreter+"\n") || strings.Contains(string(content), "\r\n") {
			t.Fatalf("%s was not staged as a Linux script", name)
		}
	}
}
