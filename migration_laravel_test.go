package main

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

func TestLiveLaravelCaptureKeepsApplicationOutsideDocumentRoot(t *testing.T) {
	for _, fixture := range []struct{ platform, docroot, project string }{
		{"litecp", "public_html", "laravel-app"},
		{"plesk", "httpdocs", ""},
	} {
		t.Run(fixture.platform, func(t *testing.T) {
			var archive bytes.Buffer
			writer := tar.NewWriter(&archive)
			app := path.Join("private_home", fixture.project)
			bootstrap := "<?php require __DIR__ . '/../" + path.Join(fixture.project, "vendor/autoload.php") +
				"'; return require_once __DIR__ . '/../" + path.Join(fixture.project, "bootstrap/app.php") + "';"
			env := "APP_NAME=Laravel\nDB_CONNECTION=mysql\nDB_DATABASE=source_db\nDB_USERNAME=source_user\nDB_PASSWORD=test\nDB_HOST=localhost\n"
			for name, content := range map[string]string{
				fixture.docroot + "/index.php":                           bootstrap,
				path.Join(app, "vendor/autoload.php"):                    "<?php",
				path.Join(app, "bootstrap/app.php"):                      "<?php",
				path.Join(app, ".env"):                                   env,
				path.Join(app, "fixtures", fixture.docroot, "index.php"): "<?php",
				path.Join(app, "database", "test.sql"):                   "internal application file",
				"databases/source_db.sql":                                "-- fixture",
			} {
				if err := writer.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(content))}); err != nil {
					t.Fatal(err)
				}
				if _, err := io.WriteString(writer, content); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			reader := io.NewSectionReader(bytes.NewReader(archive.Bytes()), 0, int64(archive.Len()))
			preview, err := extractMigrationReader(context.Background(), reader, root, fixture.platform, migrationExtractLimit, maxArchiveMembers)
			if err != nil || len(preview.Roots) != 1 || preview.Roots[0] != fixture.docroot || len(preview.Databases) != 1 {
				t.Fatalf("unexpected preview: %+v, %v", preview, err)
			}
			public := filepath.Join(root, fixture.docroot)
			private := filepath.Join(root, "private_home")
			if err := validateCapturedLaravelApplication(public, private); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(filepath.Join(public, ".env")); !os.IsNotExist(err) {
				t.Fatalf("Laravel environment reached the public root: %v", err)
			}
			plans, _, err := genericMigrationDatabasePlan(public, private, preview.Databases)
			if err != nil || len(plans) != 1 || !plans[0].Private || filepath.ToSlash(plans[0].Path) != path.Join(fixture.project, ".env") {
				t.Fatalf("private Laravel database mapping was not found: %+v, %v", plans, err)
			}
			if err := os.Remove(filepath.Join(root, filepath.FromSlash(path.Join(app, "vendor/autoload.php")))); err != nil {
				t.Fatal(err)
			}
			if err := validateCapturedLaravelApplication(public, private); err == nil || !strings.Contains(err.Error(), "Capture the website again") {
				t.Fatalf("incomplete capture was accepted: %v", err)
			}
		})
	}
}
