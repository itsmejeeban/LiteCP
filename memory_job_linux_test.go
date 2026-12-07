//go:build linux

package main

import (
	"path/filepath"
	"testing"
)

func TestMemoryJobAdmissionAndRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "job.lock")
	release, err := lockMemoryJob(path)
	if err != nil {
		t.Fatal(err)
	}
	if second, e := lockMemoryJob(path); e == nil {
		second()
		t.Fatal("parallel heavy work admitted")
	}
	release()
	next, err := lockMemoryJob(path)
	if err != nil {
		t.Fatal(err)
	}
	next()
}
