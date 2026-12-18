package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestFirewallProfilesSaveApplyCopyAndDelete(t *testing.T) {
	app := apiTestApp(t)
	current := FirewallRule{ID: "current", Direction: "inbound", Action: "allow", Port: 65002, Protocol: "tcp", Source: "203.0.113.0/24"}
	required := FirewallRule{ID: "required", Direction: "inbound", Action: "allow", Port: 80, Protocol: "tcp", Source: "cloudflare", ProfileKey: "inbound|public|80/tcp"}
	app.store.cfg.FirewallRules = []FirewallRule{current, required}
	request := func(method string, payload any, authenticated bool) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, "https://panel.example/api/firewall/profiles", bytes.NewReader(body))
		req.Header.Set("Origin", "https://panel.example")
		if authenticated {
			req.AddCookie(&http.Cookie{Name: "litecp_session", Value: "test-session"})
		}
		response := httptest.NewRecorder()
		app.routes().ServeHTTP(response, req)
		return response
	}
	if response := request(http.MethodGet, nil, false); response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated listing returned %d", response.Code)
	}
	list := request(http.MethodGet, nil, true)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "65002") || strings.Contains(list.Body.String(), "cloudflare") {
		t.Fatalf("invalid current-rule snapshot: %d %s", list.Code, list.Body)
	}
	document := firewallProfileDocument{Version: 1, Name: "Maintenance", Rules: []firewallProfileRule{
		{Direction: "outbound", Action: "allow", Port: 65003, Protocol: "udp", Destination: "192.0.2.2, 192.0.2.1"},
	}}
	save := func(document firewallProfileDocument) firewallProfile {
		t.Helper()
		response := request(http.MethodPost, map[string]any{"action": "save", "profile": document}, true)
		var profile firewallProfile
		if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &profile) != nil || profile.ID == "" {
			t.Fatalf("save returned %d: %s", response.Code, response.Body)
		}
		return profile
	}
	saved := save(document)
	document.Name = "Maintenance copy"
	copied := save(document)
	if copied.ID == saved.ID || !reflect.DeepEqual(saved.Rules, copied.Rules) {
		t.Fatalf("copy changed the rules or reused the saved ID: %+v", copied)
	}
	if got := app.store.PublicState().FirewallRules; !reflect.DeepEqual(got, []FirewallRule{current, required}) {
		t.Fatalf("saving profiles changed live rules: %+v", got)
	}
	response := request(http.MethodPost, map[string]string{"action": "apply", "id": saved.ID}, true)
	if response.Code != http.StatusOK {
		t.Fatalf("apply returned %d: %s", response.Code, response.Body)
	}
	got := app.store.PublicState().FirewallRules
	if len(got) != 2 || got[0].Destination != "192.0.2.1,192.0.2.2" || got[0].ID == current.ID || got[1] != required {
		t.Fatalf("apply did not replace only the custom rules: %+v", got)
	}
	response = request(http.MethodPost, map[string]string{"action": "delete", "id": saved.ID}, true)
	if response.Code != http.StatusOK || !reflect.DeepEqual(app.store.PublicState().FirewallRules, got) {
		t.Fatalf("deleting a saved profile changed live rules: %d %s", response.Code, response.Body)
	}
	reopened, err := OpenStore(filepath.Dir(app.store.path))
	if err != nil {
		t.Fatal(err)
	}
	profiles, _, _ := reopened.firewallProfileSnapshot()
	if len(profiles) != 1 || !reflect.DeepEqual(profiles[0], copied) {
		t.Fatalf("incorrect persisted profiles: %+v", profiles)
	}
}

func TestFirewallProfileValidationAndProtectedPort(t *testing.T) {
	app := apiTestApp(t)
	protected := firewallProfileRule{Port: currentPanelPort(), Protocol: "tcp", Source: "192.0.2.0/24", Action: "deny"}
	profile := firewallProfile{ID: "fixture", firewallProfileDocument: firewallProfileDocument{
		Name: "Fixture", Version: 1, Rules: []firewallProfileRule{protected},
	}}
	response := httptest.NewRecorder()
	app.applySavedFirewallProfile(response, httptest.NewRequest(http.MethodPost, "/api/firewall/profiles", nil), profile, nil, nil)
	if response.Code != http.StatusConflict || len(app.store.PublicState().FirewallRules) != 0 {
		t.Fatalf("changed rules on a protected port: %d %s", response.Code, response.Body)
	}
	document := profile.firewallProfileDocument
	document.Rules = append(document.Rules, protected)
	if _, err := validateFirewallProfile(&document); err == nil || !strings.Contains(err.Error(), "repeats") {
		t.Fatalf("duplicate selector was accepted: %v", err)
	}
	document.Version = 2
	if _, err := validateFirewallProfile(&document); err == nil {
		t.Fatal("unknown format version was accepted")
	}
}

func TestFirewallProfileRollbackKeepsSharedRules(t *testing.T) {
	old := FirewallRule{Port: 65001, Protocol: "tcp", Source: "192.0.2.1,192.0.2.2"}
	next := FirewallRule{Port: 65001, Protocol: "tcp", Source: "192.0.2.2,192.0.2.3"}
	changes := firewallProfileChanges([]FirewallRule{old}, []FirewallRule{next})
	if len(changes) != 2 || !changes[0].remove || changes[0].rule.Source != "192.0.2.1" ||
		changes[1].remove || changes[1].rule.Source != "192.0.2.3" {
		t.Fatalf("incorrect host delta: %+v", changes)
	}
	active := map[string]bool{"192.0.2.1": true, "192.0.2.2": true}
	saveErr := errors.New("cannot write store")
	err := applyFirewallProfileChanges(context.Background(), changes, func(_ context.Context, rule FirewallRule, remove bool) error {
		if remove {
			delete(active, rule.Source)
		} else {
			active[rule.Source] = true
		}
		return nil
	}, func() error { return saveErr })
	if !errors.Is(err, saveErr) || len(active) != 2 || !active["192.0.2.1"] || !active["192.0.2.2"] {
		t.Fatalf("previous custom rules were not restored: %v, %v", err, active)
	}
}
