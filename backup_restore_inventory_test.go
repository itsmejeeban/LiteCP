package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRestoreInventoryStorageLocations(t *testing.T) {
	f := newWebsiteZIPDeleteFixture(t)
	expires := time.Now().Add(time.Hour)
	f.app.sessions = map[string]session{
		"owner":    {Expires: expires},
		"operator": {Expires: expires, OperatorID: "backup-operator"},
	}
	const object = "s3.us-west-004.backblazeb2.com/backup-bucket/weekly/site.zip"
	f.item.DestinationID = "weekly-b2"
	f.item.RemotePath = "https://private-user:private-key@" + object + "?versionId=private-version#private-fragment"

	for _, tc := range []struct {
		name, cookie string
		external     bool
		remoteOnly   bool
	}{
		{name: "both copies", cookie: "owner"},
		{name: "operator", cookie: "operator"},
		{name: "external grant even with owner cookie", cookie: "owner", external: true},
		{name: "remote only", cookie: "owner", remoteOnly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.item.RemoteOnly = tc.remoteOnly
			f.save(t)
			req := httptest.NewRequest(http.MethodGet, "/api/backups/restorable", nil)
			req.AddCookie(&http.Cookie{Name: "litecp_session", Value: tc.cookie})
			if tc.external {
				grant := externalAPIGrant{Path: req.URL.Path, Method: req.Method}
				req = req.WithContext(context.WithValue(req.Context(), externalAPIGrantKey{}, grant))
			}
			w := httptest.NewRecorder()
			f.app.backupRestoreInventory(w, req)
			var response struct {
				Items []restorableBackup `json:"items"`
			}
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &response) != nil {
				t.Fatalf("invalid inventory response (HTTP %d)", w.Code)
			}
			for _, secret := range []string{"private-user", "private-key", "versionId", "private-version", "private-fragment"} {
				if strings.Contains(w.Body.String(), secret) {
					t.Fatal("inventory exposed a private URL component")
				}
			}
			for _, item := range response.Items {
				if item.ID != f.item.ID {
					continue
				}
				if !item.Remote || !item.RemoteRecorded || item.Local == tc.remoteOnly || item.Destination != f.item.DestinationID {
					t.Fatal("inventory changed recorded storage or the original ZIP destination")
				}
				if tc.cookie != "owner" || tc.external {
					if item.LocalPath != "" || item.RemoteLocation != "" || strings.Contains(w.Body.String(), object) {
						t.Fatal("owner-only backup locations were exposed")
					}
					return
				}
				if item.DestinationID != f.item.DestinationID || item.RemoteLocation != "https://"+object {
					t.Fatal("expected the saved destination ID and sanitized remote object URL")
				}
				local := filepath.Join(f.directory, "website.zip")
				if tc.remoteOnly {
					local = ""
				}
				if item.LocalPath != local {
					t.Fatalf("local path = %q, want %q", item.LocalPath, local)
				}
				return
			}
			t.Fatal("website ZIP missing from restore inventory")
		})
	}
}

func TestRestoreInventoryStorageFallbacks(t *testing.T) {
	const archive = "/var/backups/litecp/site.tar.gz"
	const remote = "sftp://backup.example.test:22/archives/run-1/site.tar.gz"
	local := restorableBackup{Local: true}
	local.setLocations(true, archive, "", "failed-target")
	if local.LocalPath != archive || local.DestinationID != "" || local.RemoteLocation != "" {
		t.Fatal("a failed upload must not add a remote location to a local archive")
	}
	unavailable := restorableBackup{Local: true, RemoteRecorded: true}
	unavailable.setLocations(true, archive, remote, "original-destination")
	if unavailable.Remote || unavailable.RemoteLocation != remote || unavailable.DestinationID != "original-destination" {
		t.Fatal("a recorded but unavailable copy must preserve its location without becoming available")
	}
	for _, raw := range []string{"file:///etc/private", "javascript:alert(1)", "ftp://", "sftp://example.test/%ZZ"} {
		item := restorableBackup{RemoteRecorded: true}
		item.setLocations(true, "", raw, "legacy")
		if item.RemoteLocation != "" {
			t.Error("malformed or unsupported location was returned")
		}
	}
}
