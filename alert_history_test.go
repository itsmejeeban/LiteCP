package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const alertHistoryTestRoute = "/api/operations/alert-history"

func alertTestApp(t *testing.T) *App {
	t.Helper()
	a := apiTestApp(t)
	a.system.dataDir = t.TempDir()
	return a
}

func readAlertsForTest(t *testing.T, a *App) operationsState {
	t.Helper()
	s, err := a.readOperations()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func historyRequest(t *testing.T, a *App, method string, body string, want int) []alertHistoryItem {
	t.Helper()
	r := httptest.NewRequest(method, "https://panel.example"+alertHistoryTestRoute, strings.NewReader(body))
	r.Header.Set("Origin", "https://panel.example")
	r.AddCookie(&http.Cookie{Name: "litecp_session", Value: "test-session"})
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, r)
	if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s: status %d, want %d, got %s", method, w.Code, want, w.Body.String())
	}
	if method == "GET" && want == 200 {
		var result struct {
			Items []alertHistoryItem
			Limit int
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Limit != alertHistoryLimit || result.Items == nil {
			t.Fatal("invalid history response", err, w.Body.String())
		}
		return result.Items
	}
	return nil
}

func TestAlertHistoryOwnerBoundary(t *testing.T) {
	a := alertTestApp(t)
	a.store.cfg.Operators = []PanelOperator{{ID: "viewer", Role: "viewer", Revision: "1", Enabled: true}}
	a.sessions["limited"] = session{OperatorID: "viewer", OperatorRevision: "1", Expires: time.Now().Add(time.Hour)}
	handler := a.routes()
	if !brokerAllowedOperations[alertHistoryTestRoute] || hostingRouteAllowed("GET", alertHistoryTestRoute) || hostingRouteAllowed("DELETE", alertHistoryTestRoute) {
		t.Fatal("incorrect alert history permissions")
	}
	for _, method := range []string{"GET", "DELETE"} {
		for _, credential := range []string{"", "limited", "api"} {
			r := httptest.NewRequest(method, "https://panel.example"+alertHistoryTestRoute, nil)
			want := 403
			switch credential {
			case "":
				want = 401
			case "limited":
				r.AddCookie(&http.Cookie{Name: "litecp_session", Value: credential})
			case "api":
				r = r.WithContext(context.WithValue(r.Context(), externalAPIGrantKey{}, externalAPIGrant{Path: r.URL.Path, Method: method}))
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != want {
				t.Fatalf("%s %q got %d want %d", method, credential, w.Code, want)
			}
		}
	}
	r := httptest.NewRequest("DELETE", "https://panel.example"+alertHistoryTestRoute, nil)
	r.Header.Set("Origin", "https://other.example")
	r.AddCookie(&http.Cookie{Name: "litecp_session", Value: "test-session"})
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("cross-origin deletion accepted")
	}
}

func TestAlertHistoryWhenEmailIsOff(t *testing.T) {
	a := alertTestApp(t)
	r := httptest.NewRequest("POST", "https://panel.example/api/login", nil)
	r.RemoteAddr = "192.0.2.48:31000"
	a.recordAdminLogin("secret-session-token", r, "password")
	a.recordOperationsEvent("snapshot", "job-1", "System snapshot upload failed", "Local ZIP retained.", "warning", "system-snapshot/create")
	s := readAlertsForTest(t, a)
	if len(s.Alerts) != 1 || len(s.history) != 2 || len(operationsEmailCandidates(s, time.Now())) != 0 {
		t.Fatal("history and mail queue were not independent")
	}
	s.Settings.EmailEnabled = true
	s.Settings.AlertRules = map[string]bool{adminLoginAlertCategory: false}
	if err := a.saveOperations(s); err != nil {
		t.Fatal(err)
	}
	a.recordAdminLogin("secret-second-token", r, "SSO")
	items := historyRequest(t, a, "GET", "", 200)
	if len(items) != 3 || items[0].Delivery != "muted" || items[1].Delivery != "disabled" || items[2].Delivery != "disabled" || !strings.Contains(items[2].Detail, "192.0.2.48") || items[1].CategoryLabel != "System snapshot failures" {
		t.Fatalf("unexpected history: %+v", items)
	}
	s = readAlertsForTest(t, a)
	s.Settings.AlertRules = nil
	for _, v := range operationsEmailCandidates(s, time.Now()) {
		if v.Category == adminLoginAlertCategory {
			t.Fatal("enabling email queued old sign-ins")
		}
	}
	raw, err := os.ReadFile(filepath.Join(a.system.dataDir, "operations.json"))
	if err != nil || strings.Contains(string(raw), "secret-") {
		t.Fatal("session data in history", err)
	}
	public, _ := json.Marshal(s)
	if strings.Contains(string(public), "192.0.2.48") || strings.Contains(string(public), "alertHistory") {
		t.Fatal("history exposed in general operations state")
	}
}

func TestAlertHistoryLifecycleAndMailAttempts(t *testing.T) {
	s := operationsState{Settings: operationsSettings{EmailEnabled: true}}
	now := time.Now().UTC()
	v := operationsAlert{ID: "disk", Title: "Low server disk space", Detail: "Disk is 94% full.", Severity: "critical", Route: "disk-usage"}
	mergeOperationsAlerts(&s, []operationsAlert{v}, now)
	mergeOperationsAlerts(&s, []operationsAlert{v}, now.Add(time.Minute))
	if len(s.history) != 1 || s.alertHistoryView(false)[0].Delivery != "pending" || s.alertHistoryView(false)[0].Condition != "active" {
		t.Fatal("ongoing issue duplicated")
	}
	first := s.Alerts[0]
	s.recordAlertSubmission(first, now.Add(2*time.Minute), errors.New("secret-raw-smtp-response"))
	s.recordAlertSubmission(first, now.Add(7*time.Minute), nil)
	s.recordAlertSubmission(first, now.Add(25*time.Hour), nil)
	mergeOperationsAlerts(&s, nil, now.Add(26*time.Hour))
	v.Detail = "Disk is 96% full."
	mergeOperationsAlerts(&s, []operationsAlert{v}, now.Add(27*time.Hour))
	s.Alerts[0].Acknowledged = true
	items := s.alertHistoryView(false)
	if items[0].Condition != "acknowledged" || items[1].Condition != "resolved" || items[3].Condition != "resolved" {
		t.Fatal("a reopened issue changed its previous history")
	}
	if len(items) != 4 || items[0].Delivery != "not-sent" || items[0].Detail != v.Detail || items[1].Delivery != "sent" || items[2].Delivery != "sent" || items[3].Delivery != "failed" || items[3].Detail != first.Detail || items[3].EmailedAt == nil {
		t.Fatalf("wrong delivery history: %+v", items)
	}
	seen := map[string]bool{}
	for _, item := range items {
		if seen[item.ID] {
			t.Fatal("history IDs collided")
		}
		seen[item.ID] = true
	}
	raw, _ := json.Marshal(items)
	if strings.Contains(string(raw), "secret-") {
		t.Fatal("raw SMTP diagnostics leaked")
	}
}

func TestAlertHistoryMigrationAndDeletion(t *testing.T) {
	a := alertTestApp(t)
	now := time.Now().UTC()
	old := operationsState{
		Settings: operationsSettings{RetentionDays: 21, EmailEnabled: true},
		Alerts: []operationsAlert{
			{ID: "disk", Title: "Disk", FirstSeen: now, LastEmail: now, EmailError: "private diagnostics"},
			{ID: "memory", Title: "RAM", FirstSeen: now.Add(-time.Hour), LastEmail: now.Add(-time.Minute), Acknowledged: true},
			{ID: "cpu", Title: "CPU", FirstSeen: now.Add(-time.Minute)},
		}, EmailCount: 3, Verification: map[string]backupVerification{"backup": {Status: "failed"}},
	}
	raw, _ := json.Marshal(old)
	if err := os.WriteFile(filepath.Join(a.system.dataDir, "operations.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	items := historyRequest(t, a, "GET", "", 200)
	if len(items) != 3 || items[0].Delivery != "failed" || items[2].Delivery != "sent" || !items[2].EmailedAt.Equal(old.Alerts[1].LastEmail) {
		t.Fatalf("legacy import failed: %+v", items)
	}
	del := func(want int, confirm bool, ids ...string) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"ids": ids, "confirm": confirm})
		historyRequest(t, a, "DELETE", string(body), want)
	}
	del(400, false, items[0].ID)
	del(400, true)
	del(400, true, "*")
	del(400, true, items[0].ID, items[0].ID)
	del(409, true, items[0].ID, strings.Repeat("0", 32))
	if len(historyRequest(t, a, "GET", "", 200)) != 3 {
		t.Fatal("invalid bulk deletion was not atomic")
	}
	del(200, true, items[0].ID, items[2].ID)
	del(409, true, items[0].ID, items[1].ID)
	remaining := historyRequest(t, a, "GET", "", 200)
	if len(remaining) != 1 || remaining[0].ID != items[1].ID {
		t.Fatal("unselected alert was deleted")
	}
	del(200, true, items[1].ID)
	if len(historyRequest(t, a, "GET", "", 200)) != 0 {
		t.Fatal("empty history reimported live alerts")
	}
	s := readAlertsForTest(t, a)
	if !reflect.DeepEqual(old.Alerts, s.Alerts) || !reflect.DeepEqual(old.Settings, s.Settings) || !reflect.DeepEqual(s.Verification, old.Verification) || s.EmailCount != 3 {
		t.Fatal("history deletion changed monitoring or mail state")
	}
	mergeOperationsAlerts(&s, old.Alerts, now.Add(time.Minute))
	if len(s.history) != 0 {
		t.Fatal("live poll resurrected deleted entries")
	}
	s.recordAlertSubmission(s.Alerts[2], now.Add(2*time.Minute), nil)
	if len(s.history) != 1 || s.history[0].ID == items[1].ID || s.history[0].Delivery != "sent" {
		t.Fatal("new email after deletion was not recorded separately")
	}
}

func TestAlertHistoryTestEmailAndLimit(t *testing.T) {
	a := alertTestApp(t)
	v := operationsAlert{ID: "test-email", Category: "test-email", Title: "Notification test"}
	a.recordAlertTest(v, nil)
	items := historyRequest(t, a, "GET", "", 200)
	if len(items) != 1 || items[0].CategoryLabel != "Test email" || items[0].Delivery != "sent" {
		t.Fatal("missing test alert")
	}
	var s operationsState
	s.history = make([]alertHistoryItem, alertHistoryLimit)
	s.history[1].ID = "second"
	s.appendHistory(items[0])
	if len(s.history) != alertHistoryLimit || s.history[0].ID != "second" || s.history[alertHistoryLimit-1].ID != items[0].ID {
		t.Fatal("expected latest entries to be retained")
	}
}
