package main

import (
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPanelUpdateReportsFailingRepairAndRestartsPreviousPanel(t *testing.T) {
	shell := memoryTestShell(t)
	script := strings.ReplaceAll(panelUpdateScript, "\r\n", "\n")
	helpers, _, found := strings.Cut(script, "\nstatus running \"$update_step.\"\n")
	if !found {
		t.Fatal("updater entry point not found")
	}
	scenario := helpers + `
status() { printf '%s %s %s\n' "$completed_stages" "$1" "$2"; }
systemctl() { printf 'systemctl %s\n' "$*"; }
repair() { return 23; }
completed_stages=3
panel_stop_started=1
run_update_step "Checking PHP 7.3 SELinux labels" repair
`
	cmd := exec.Command(shell, "-c", scenario, "updater-test", "v8.0.13", t.TempDir())
	output, err := cmd.CombinedOutput()
	if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 23 ||
		!strings.Contains(string(output), "systemctl start litecp") ||
		!strings.Contains(string(output), "3 failed Checking PHP 7.3 SELinux labels failed (exit 23). The previous panel was restarted.") {
		t.Fatalf("unexpected updater result (%v):\n%s", err, output)
	}
}

func TestPanelUpdateStatusKeepsTheWorkersFinalResult(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel-update.json")
	save := func(value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	save(`{"state":"running","completedStages":"3"}`)
	status := readPanelUpdateStatus(path, func() string {
		save(`{"state":"success","completedStages":"4","message":"Verified"}`)
		return "inactive"
	})
	if status["state"] != "success" || status["message"] != "Verified" || status["completedStages"] != "4" {
		t.Fatalf("completed update was lost: %v", status)
	}
	save(`{"state":"running","completedStages":"3"}`)
	for _, unit := range []string{"active", "deactivating", "systemctl timed out"} {
		if status := readPanelUpdateStatus(path, func() string { return unit }); status["state"] != "running" {
			t.Fatalf("unexpected failure for unit state %q: %v", unit, status)
		}
	}
	if status := readPanelUpdateStatus(path, func() string { return "failed" }); status["state"] != "failed" || status["completedStages"] != "3" {
		t.Fatalf("unexpected status for abandoned update: %v", status)
	}
}

func TestPanelUpdateRejectsDemoAndInvalidRequests(t *testing.T) {
	app := &App{system: &System{demo: true}}
	for _, body := range []string{`{broken`, `{"version":"v999.0.0"}`} {
		response := httptest.NewRecorder()
		app.startPanelUpdate(response, httptest.NewRequest("POST", "/api/updates/install", strings.NewReader(body)))
		if response.Code != 400 {
			t.Fatalf("expected rejection, got %d", response.Code)
		}
	}
}

func TestPanelUpdateRejectsUnadvertisedRelease(t *testing.T) {
	releaseCache.Lock()
	oldUntil, oldTag, oldChecked := releaseCache.until, releaseCache.tag, releaseCache.checked
	releaseCache.until = time.Now().Add(time.Hour)
	releaseCache.tag = "v999.0.0"
	releaseCache.checked = true
	releaseCache.Unlock()
	defer func() {
		releaseCache.Lock()
		releaseCache.until, releaseCache.tag, releaseCache.checked = oldUntil, oldTag, oldChecked
		releaseCache.Unlock()
	}()
	app := &App{system: &System{}}
	response := httptest.NewRecorder()
	app.startPanelUpdate(response, httptest.NewRequest("POST", "/api/updates/install", strings.NewReader(`{"version":"v998.0.0"}`)))
	if response.Code != 409 {
		t.Fatalf("unadvertised release accepted: %d", response.Code)
	}
}

func TestPanelRestorePointsRejectInvalidMutation(t *testing.T) {
	app := &App{system: &System{demo: true}}
	for _, body := range []string{`{}`, `{"limit":null}`, `{"limit":-1}`, `{"limit":11}`, `{"limit":1.5}`} {
		response := httptest.NewRecorder()
		app.panelRestorePoints(response, httptest.NewRequest("PUT", "/api/updates/restore-points", strings.NewReader(body)))
		if response.Code != 400 {
			t.Fatalf("invalid retention %s returned %d", body, response.Code)
		}
	}
	for _, id := range []string{"../update-aBcD1234", "update-aBcD1234/source", "rollback-aBcD1234"} {
		response := httptest.NewRecorder()
		app.deletePanelRestorePoint(response, httptest.NewRequest("DELETE", "/api/updates/restore-points/"+id, nil))
		if response.Code != 400 {
			t.Fatalf("invalid restore point %q returned %d", id, response.Code)
		}
	}
}

func TestPanelRestorePointRestoreRequiresOwnerConfirmationAndInstalledPanel(t *testing.T) {
	app := &App{system: &System{demo: true}}
	const prefix = "/api/updates/restore-points/"
	for _, test := range []struct {
		name   string
		method string
		path   string
		body   string
		owner  string
		status int
	}{
		{"missing action", "POST", "update-abcd1234", `{"confirm":true}`, "", 400},
		{"invalid ID", "POST", "update-abcd1234/other/restore", `{"confirm":true}`, "", 400},
		{"missing confirmation", "POST", "update-abcd1234/restore", `{}`, "", 400},
		{"negative confirmation", "POST", "update-abcd1234/restore", `{"confirm":false}`, "", 400},
		{"external API", "POST", "update-abcd1234/restore", `{"confirm":true}`, "api", 403},
		{"hosting account", "POST", "update-abcd1234/restore", `{"confirm":true}`, "hosting", 403},
		{"limited operator", "POST", "update-abcd1234/restore", `{"confirm":true}`, "operator", 403},
		{"demo server", "POST", "update-abcd1234/restore", `{"confirm":true}`, "", 409},
		{"invalid method", "GET", "update-abcd1234/restore", "", "", 405},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, prefix+test.path, strings.NewReader(test.body))
			switch test.owner {
			case "api":
				request = request.WithContext(context.WithValue(request.Context(), externalAPIGrantKey{}, externalAPIGrant{Path: request.URL.Path, Method: request.Method}))
			case "hosting":
				request = request.WithContext(context.WithValue(request.Context(), hostingAccountContextKey{}, &HostingAccount{}))
			case "operator":
				request = request.WithContext(context.WithValue(request.Context(), operatorContextKey{}, &PanelOperator{Role: "websites"}))
			}
			response := httptest.NewRecorder()
			app.panelRestorePointAction(response, request)
			if response.Code != test.status {
				t.Fatalf("expected %d, got %d: %s", test.status, response.Code, response.Body.String())
			}
		})
	}
}
