package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileManagerDirectUploadPreservesFilenameAndContents(t *testing.T) {
	app := apiTestApp(t)
	root := t.TempDir()
	app.store.cfg.Sites = []Site{{ID: "fixture", Domain: "files.example.com", Root: root, RuntimeUID: os.Getuid(), RuntimeGID: os.Getgid()}}
	const directory = "new files"
	const name = "résumé+100%.bin"
	if err := os.Mkdir(filepath.Join(root, directory), 0750); err != nil {
		t.Fatal(err)
	}
	upload := func(payload []byte) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "https://panel.example/api/files/upload", bytes.NewReader(payload))
		request.AddCookie(&http.Cookie{Name: "litecp_session", Value: "test-session"})
		request.Header.Set("Origin", "https://panel.example")
		request.Header.Set("Content-Type", "application/octet-stream")
		request.Header.Set("X-LiteCP-Site", "fixture")
		request.Header.Set("X-LiteCP-Directory", url.PathEscape(directory))
		request.Header.Set("X-LiteCP-Filename", url.PathEscape(name))
		response := httptest.NewRecorder()
		app.routes().ServeHTTP(response, request)
		return response
	}
	payload := bytes.Repeat([]byte{0, 255, 13, 10}, 65536)
	if response := upload(payload); response.Code != http.StatusCreated {
		t.Fatalf("upload returned %d: %s", response.Code, response.Body)
	}
	if response := upload([]byte("replacement")); response.Code != http.StatusConflict && response.Code != http.StatusBadRequest {
		t.Fatalf("duplicate upload returned %d: %s", response.Code, response.Body)
	}
	saved, err := os.ReadFile(filepath.Join(root, directory, name))
	if err != nil || !bytes.Equal(saved, payload) {
		t.Fatalf("stored upload differs from original: %v", err)
	}
}

func TestFileArchiveProgressStreamsPhasesAndCompletion(t *testing.T) {
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/files/extract", nil)
	request.Header.Set("Accept", fileProgressMediaType)
	ctx, cancel, finish := fileOperationResponse(response, request)
	defer cancel()
	startFileWork(ctx, "extracting", 3)
	if n, err := io.Copy(io.Discard, fileWorkReader(ctx, strings.NewReader("ZIP"))); err != nil || n != 3 {
		t.Fatalf("read %d bytes: %v", n, err)
	}
	finish(http.StatusOK, nil, nil)
	if !response.Flushed || response.Header().Get("X-Accel-Buffering") != "no" {
		t.Fatal("progress was not flushed to the client")
	}
	decoder := json.NewDecoder(response.Body)
	for i, want := range []string{"checking", "extracting", "complete"} {
		var message struct {
			Status string `json:"status"`
			Phase  string `json:"phase"`
			Total  int64  `json:"total"`
		}
		if err := decoder.Decode(&message); err != nil {
			t.Fatal(err)
		}
		if i < 2 && message.Phase != want || i == 1 && message.Total != 3 || i == 2 && message.Status != want {
			t.Fatalf("unexpected progress message %+v", message)
		}
	}
}

func TestFileArchiveRetainsJSONErrorsForExistingClients(t *testing.T) {
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/files/archive", nil)
	_, cancel, finish := fileOperationResponse(response, request)
	defer cancel()
	finish(http.StatusCreated, nil, errors.New("archive destination already exists"))
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "archive destination already exists") {
		t.Fatalf("unexpected response %d: %s", response.Code, response.Body.String())
	}
}
