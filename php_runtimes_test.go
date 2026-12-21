package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPHPRuntimeRemovalProtectsSiteAssignments(t *testing.T) {
	sites := []Site{{Domain: "suspended.example", PHPVersion: "7.3", Suspended: true}}
	for _, tc := range []struct {
		version string
		count   int
		want    string
	}{
		{"7.3", 3, "suspended.example"},
		{"8.3", 3, "phpMyAdmin"},
		{"8.4", 1, "at least one"},
		{"8.4", 3, ""},
	} {
		got := phpRuntimeRemoveBlock(tc.version, sites, tc.count)
		if tc.want == "" && got != "" || tc.want != "" && !strings.Contains(got, tc.want) {
			t.Errorf("PHP %s removal message = %q, expected %q", tc.version, got, tc.want)
		}
	}
}

func TestPHPRuntimeWorkerStagesAssetsAndReportsResult(t *testing.T) {
	root := t.TempDir()
	job := &phpRuntimeJob{Directory: "job-test", Action: "install", Version: "7.3", State: "queued"}
	dir := filepath.Join(root, job.Directory)
	if err := stagePHPRuntimeWorker(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"scripts/php-runtime-job.sh", "scripts/php-runtime.sh",
		"scripts/repair-php73-selinux.sh", "deploy/php73/Containerfile", "deploy/php73/prepare-sourceguardian-loader.sh",
		"deploy/litecp-php73-fpm.service"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Size() == 0 {
			t.Fatalf("Worker payload is missing %s: %v", name, err)
		}
	}
	if err := savePHPRuntimeJob(root, job); err != nil {
		t.Fatal(err)
	}
	current, err := readPHPRuntimeJob(root)
	if err != nil || !current.pending() {
		t.Fatalf("Pending job = %#v, %v", current, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "output.log"), []byte("Package unavailable"), 0600); err != nil {
		t.Fatal(err)
	}
	for result, want := range map[string]string{"1\n": "failed", "0\n": "complete"} {
		if err := os.WriteFile(filepath.Join(dir, "result"), []byte(result), 0600); err != nil {
			t.Fatal(err)
		}
		current, err = readPHPRuntimeJob(root)
		if err != nil || current == nil || current.State != want {
			t.Fatalf("Completed job = %#v, %v", current, err)
		}
		if want == "failed" && !strings.Contains(current.Message, "Package unavailable") {
			t.Fatalf("Failure omitted worker output: %q", current.Message)
		}
	}
}
