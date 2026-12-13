package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBackblazeBackupRoundTrip(t *testing.T) {
	const content = "example backup"
	const version = "4_test_backup_version"
	const authScope = "us-west-004/s3/aws4_request"
	destination := BackupDestination{
		Name: "B2 backups", Protocol: backblazeProtocol, Port: 443,
		Host: "s3.us-west-004.backblazeb2.com", Bucket: "example-backups",
		Username: "test-key-id", RemotePath: "/site backups/litecp",
	}
	started := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	runFolder := backupRunFolder(started)
	dir := t.TempDir()
	system := NewSystem(dir)
	system.demo = false
	secret := "test-application-key"
	var err error
	destination.PasswordCipher, err = system.EncryptSecret(secret)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "example.zip")
	if err = os.WriteFile(file, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	prev := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = prev })
	var requests []string
	http.DefaultTransport = releaseTestTransport(func(req *http.Request) (*http.Response, error) {
		requests = append(requests, req.Method)
		query := req.URL.Query()
		auth := req.Header.Get("Authorization")
		if req.URL.Host != destination.Host || req.URL.Scheme != "https" ||
			!strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=test-key-id/") || !strings.Contains(auth, authScope) {
			t.Fatalf("unexpected S3 request target or signature: %s", req.URL)
		}
		response := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Request: req}
		body := ""
		if req.URL.Path == "/example-backups" {
			if req.Method != http.MethodGet || query.Get("list-type") != "2" ||
				query.Get("prefix") != "site backups/litecp/" || query.Get("max-keys") != "1" {
				t.Fatalf("unexpected B2 list operation: %s %s", req.Method, req.URL)
			}
			body = `<ListBucketResult><IsTruncated>false</IsTruncated></ListBucketResult>`
		} else {
			if req.URL.Path != "/example-backups/site backups/litecp/"+runFolder+"/example.zip" {
				t.Fatalf("incorrect object key: %s", req.URL)
			}
			if req.Method == http.MethodPut {
				data, err := io.ReadAll(req.Body)
				if err != nil || string(data) != content {
					t.Fatalf("incorrect upload body: %q %v", data, err)
				}
				response.Header.Set("x-amz-version-id", version)
			} else {
				if query.Get("versionId") != version {
					t.Fatalf("operation did not pin the uploaded version: %s", req.URL)
				}
				if req.Method == http.MethodHead || req.Method == http.MethodGet {
					response.Header.Set("Content-Length", "14")
				}
				if req.Method == http.MethodGet {
					body = content
				}
				if req.Method == http.MethodDelete {
					response.StatusCode = http.StatusNoContent
				}
			}
		}
		response.Body = io.NopCloser(strings.NewReader(body))
		return response, nil
	})
	ctx := context.Background()
	if err = system.testBackupConnection(ctx, destination); err != nil {
		t.Fatal(err)
	}
	remote, err := system.UploadBackup(ctx, backupRunDestination(destination, started), file)
	wantURL := "https://s3.us-west-004.backblazeb2.com/example-backups/site%20backups/litecp/" + runFolder + "/example.zip?versionId=" + version
	if err != nil || remote != wantURL {
		t.Fatalf("upload = %q, %v", remote, err)
	}
	record := Backup{Path: file, RemotePath: remote, RunFolder: runFolder, Size: int64(len(content))}
	downloaded := filepath.Join(dir, "restore.zip")
	if err = os.WriteFile(downloaded, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"stat", "download", "remove"} {
		if err = system.historyRemoteOperation(ctx, &destination, record, operation, downloaded); err != nil {
			t.Fatalf("%s failed: %v", operation, err)
		}
	}
	result, err := os.ReadFile(downloaded)
	if err != nil || string(result) != content {
		t.Fatalf("restored backup = %q, %v", result, err)
	}
	if got := strings.Join(requests, " "); got != "GET PUT HEAD GET HEAD DELETE" {
		t.Fatalf("unexpected requests: %s", got)
	}
	record.RemotePath = strings.Replace(record.RemotePath, "/example-backups/", "/another-bucket/", 1)
	if err = system.historyRemoteOperation(ctx, &destination, record, "remove", ""); err == nil || len(requests) != 6 {
		t.Fatal("accepted a recorded B2 URL from a different bucket")
	}
	destination.Host = "s3.us-west-004.backblazeb2.com.example.net"
	if err = validateBackupDestination(destination, true); err == nil {
		t.Fatal("accepted an external endpoint for a Backblaze B2 credential")
	}
}
