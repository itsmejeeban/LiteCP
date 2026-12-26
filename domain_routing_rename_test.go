//go:build linux

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDomainRenameEnabledRouting(t *testing.T) {
	for _, scenario := range []string{"success", "activation-failed", "link-conflict"} {
		t.Run(scenario, func(t *testing.T) {
			root := t.TempDir()
			available := filepath.Join(root, "sites-available")
			enabled := filepath.Join(root, "sites-enabled")
			for _, dir := range []string{available, enabled} {
				if err := os.Mkdir(dir, 0755); err != nil {
					t.Fatal(err)
				}
			}
			oldFile, newFile := filepath.Join(available, "old.conf"), filepath.Join(available, "new.conf")
			oldLink, newLink := filepath.Join(enabled, "old.conf"), filepath.Join(enabled, "new.conf")
			if err := os.WriteFile(oldFile, []byte("original"), 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(oldFile, oldLink); err != nil {
				t.Fatal(err)
			}
			if scenario == "link-conflict" {
				if err := os.WriteFile(newLink, []byte("external"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			verify := func(name, content string, count int) {
				t.Helper()
				list, err := os.ReadDir(enabled)
				if err != nil || len(list) != count {
					t.Fatalf("unexpected active configurations: %v, %v", list, err)
				}
				data, err := os.ReadFile(name)
				if err != nil || string(data) != content {
					t.Fatalf("expected %s at %s, got %q, %v", content, name, data, err)
				}
			}
			injected := errors.New("commit failed")
			err := replaceDomainRouting(oldFile, oldLink, newFile, newLink, []byte("replacement"), func() error {
				verify(newLink, "replacement", 1)
				if scenario == "activation-failed" {
					return injected
				}
				return nil
			})
			switch scenario {
			case "success":
				if err != nil {
					t.Fatal(err)
				}
				verify(newLink, "replacement", 1)
			case "link-conflict":
				if err == nil {
					t.Fatal("conflicting link was replaced")
				}
				verify(newLink, "external", 2)
				verify(oldLink, "original", 2)
			case "activation-failed":
				if !errors.Is(err, injected) {
					t.Fatal("activation failure was lost")
				}
				verify(oldLink, "original", 1)
			}
		})
	}
}
