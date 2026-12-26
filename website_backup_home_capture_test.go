package main

import (
	"archive/zip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebsiteBackupOperationalFilesStaySeparate(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{".env", "app/private.php", "public_html/index.php", "logs/access.log",
		"tmp/session", ".trash/old/payload", "backups/previous.zip", ".litecp-write-in-progress/payload",
		".trash/" + manualBackupTrashPrefix + "old/metadata.json", ".trash/" + manualBackupTrashPrefix + "old/payload/website.zip"} {
		writeWebsiteBackupCaptureFixture(t, home, name, name)
	}
	destination := t.TempDir()
	homeZIP := filepath.Join(destination, "home.zip")
	operationsZIP := filepath.Join(destination, "operations.zip")
	if _, err := zipWebsiteBackupHome(context.Background(), home, homeZIP, 0); err != nil {
		t.Fatal(err)
	}
	report, err := zipWebsiteBackupOperations(context.Background(), home, operationsZIP, 0)
	if err != nil || report.Files != 3 || report.Skipped != 0 {
		t.Fatalf("capture result %+v, %v", report, err)
	}
	assertWebsiteBackupZIPFiles(t, homeZIP, []string{"home/.env", "home/app/private.php"})
	assertWebsiteBackupZIPFiles(t, operationsZIP, []string{"operations/logs/access.log", "operations/tmp/session", "operations/.trash/old/payload"})
}

func writeWebsiteBackupCaptureFixture(t *testing.T, root, path, contents string) string {
	t.Helper()
	filename := filepath.Join(root, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	return filename
}

func assertWebsiteBackupZIPFiles(t *testing.T, filename string, expected []string) {
	t.Helper()
	reader, err := zip.OpenReader(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	files := map[string]bool{}
	for _, item := range reader.File {
		if !item.FileInfo().IsDir() {
			files[item.Name] = true
			input, err := item.Open()
			if err != nil {
				t.Fatal(err)
			}
			if _, err = io.Copy(io.Discard, input); err != nil {
				_ = input.Close()
				t.Fatal(err)
			}
			_ = input.Close()
		}
	}
	if len(files) != len(expected) {
		t.Fatalf("unexpected captured files %v", files)
	}
	for _, name := range expected {
		if !files[name] {
			t.Errorf("archive omitted %s", name)
		}
	}
}

func TestRevokedWebsiteBackupMailHiddenFromHostingAccount(t *testing.T) {
	f := newWebsiteZIPDeleteFixture(t)
	f.item.Hosting = true
	f.item.MailDomain = f.site.Domain
	f.save(t)
	collection := "/api/website-backups?siteId=" + f.site.ID
	check := func(target string) *httptest.ResponseRecorder {
		t.Helper()
		out := httptest.NewRecorder()
		f.app.websiteBackups(out, hostingWebsiteBackupRequest(f.site.ID, http.MethodGet, target, ""))
		return out
	}
	download := collection + "&id=" + f.item.ID
	if list := check(collection); strings.Contains(list.Body.String(), f.item.ID) || check(download).Code != http.StatusNotFound {
		t.Fatal("a disabled mail grant exposed the archive")
	}
	f.app.store.cfg.Sites[0].HostingBackupMailExport = true
	if list := check(collection); !strings.Contains(list.Body.String(), f.item.ID) || check(download).Code != http.StatusOK {
		t.Fatal("an authorized exact-domain mail backup was unavailable")
	}
	f.item.MailDomain = "other." + f.site.Domain
	f.save(t)
	if list := check(collection); strings.Contains(list.Body.String(), f.item.ID) || check(download).Code != http.StatusNotFound {
		t.Fatal("a different mail domain bypassed the exact-domain grant")
	}
}
