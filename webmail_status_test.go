package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWebmailStatusOnly(t *testing.T) {
	a := apiTestApp(t)
	a.system.dataDir = t.TempDir()
	base := filepath.Join(a.system.dataDir, "webmail-setup")
	if err := os.MkdirAll(filepath.Join(base, "attempt-test"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"latest":                    "attempt-test",
		"attempt-test/result":       "0\n",
		"attempt-test/request.json": `{"hostname":"mail.example.com","port":8444}`,
		"attempt-test/setup.log":    "private setup details\n",
		"attempt-test/progress":     "complete",
	} {
		if err := os.WriteFile(filepath.Join(base, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	handler := a.routes()
	get := func(query string) map[string]any {
		t.Helper()
		r := httptest.NewRequest("GET", "https://panel.example/api/mail/webmail-configure"+query, nil)
		r.AddCookie(&http.Cookie{Name: "litecp_session", Value: "test-session"})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected webmail response %d, headers %v", w.Code, w.Header())
		}
		var result map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	full := get("")
	log, _ := full["log"].([]any)
	if full["hostname"] != "mail.example.com" || full["privateKey"] == nil || len(log) != 1 || log[0] != "private setup details" {
		t.Fatal("the full setup response lost configuration or log details")
	}
	brief := get("?statusOnly=1")
	if len(brief) != 3 || brief["configured"] != true || brief["status"] != "complete" || brief["url"] != "/webmail/" {
		t.Fatalf("unexpected status-only response: %#v", brief)
	}
	for key, value := range brief {
		if full[key] != value {
			t.Errorf("%s differs between setup and status-only responses", key)
		}
	}
}

func TestWebmailStatusOnlyPermissions(t *testing.T) {
	a := apiTestApp(t)
	a.system.dataDir = t.TempDir()
	a.store.cfg.Operators = []PanelOperator{{ID: "mail", Role: "email", Enabled: true, Revision: "r1"}}
	a.sessions["limited"] = session{Expires: time.Now().Add(time.Hour), OperatorID: "mail", OperatorRevision: "r1"}
	handler := a.routes()
	for token, want := range map[string]int{"": 401, "limited": 403, hostingSessionPrefix + "test": 403} {
		r := httptest.NewRequest("GET", "https://panel.example/api/mail/webmail-configure?statusOnly=1", nil)
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "litecp_session", Value: token})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("status-only request for %q returned %d, want %d", token, w.Code, want)
		}
	}
}
