package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func apiTestApp(t *testing.T) *App {
	t.Helper()
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store.cfg.Admin.Username = "admin"
	return &App{store: store, system: &System{demo: true}, sessions: map[string]session{"test-session": {Expires: time.Now().Add(time.Hour)}}}
}
func apiManage(t *testing.T, a *App, payload any) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(payload)
	r := httptest.NewRequest("POST", "https://panel.example/api/access", bytes.NewReader(b))
	r.Header.Set("Origin", "https://panel.example")
	r.AddCookie(&http.Cookie{Name: "litecp_session", Value: "test-session"})
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, r)
	return w
}
func apiTestKey(t *testing.T, a *App) (string, string) {
	t.Helper()
	w := apiManage(t, a, map[string]any{"operation": "save-rule", "rule": APIRule{Name: "Read sites", Permissions: []string{"sites.list"}}})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	rule := a.store.cfg.APIRules[0]
	w = apiManage(t, a, map[string]any{"operation": "create-credential", "credential": APICredential{Description: "Test integration", Enabled: true, RateLimit: 60, RuleIDs: []string{rule.ID}}})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var result map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &result)
	return result["identifier"].(string), result["secret"].(string)
}
func apiCall(a *App, id, secret, action, params string) *httptest.ResponseRecorder {
	if params == "" {
		params = "{}"
	}
	r := httptest.NewRequest("POST", "https://panel.example/api/v1", strings.NewReader(`{"action":"`+action+`","parameters":`+params+`}`))
	r.RemoteAddr = "203.0.113.10:1234"
	r.Header.Set("X-LiteCP-Identifier", id)
	r.Header.Set("X-LiteCP-Secret", secret)
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, r)
	return w
}
func TestAPISecretsPermissionsAndPersistence(t *testing.T) {
	a := apiTestApp(t)
	id, secret := apiTestKey(t, a)
	content, err := os.ReadFile(a.store.path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(content, []byte(secret)) {
		t.Fatal("raw API secret persisted")
	}
	reopened, err := OpenStore(filepath.Dir(a.store.path))
	if err != nil {
		t.Fatal(err)
	}
	a.store = reopened
	if got := apiCall(a, id, secret, "sites.list", ""); got.Code != 200 {
		t.Fatal(got.Code, got.Body.String())
	}
	if a.store.cfg.APICredentials[0].LastAccess == nil || a.store.cfg.APICredentials[0].LastIP != "203.0.113.10" {
		t.Fatal("last access not recorded")
	}
	if got := apiCall(a, id, "wrong", "sites.list", ""); got.Code != 401 {
		t.Fatal("wrong secret accepted", got.Code)
	}
	if got := apiCall(a, id, secret, "sites.create", `{"domain":"bad.example"}`); got.Code != 403 {
		t.Fatal("ungranted provisioning accepted", got.Code)
	}
	r := httptest.NewRequest("GET", "https://panel.example/api/access", nil)
	r.AddCookie(&http.Cookie{Name: "litecp_session", Value: "test-session"})
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, r)
	if strings.Contains(w.Body.String(), "secretHash") || strings.Contains(w.Body.String(), secret) {
		t.Fatal("management list leaked secret material")
	}
	a.store.cfg.APIRules[0].Permissions = []string{"databases.list"}
	if got := apiCall(a, id, secret, "sites.list", ""); got.Code != 403 {
		t.Fatal("rule changes did not take immediate effect")
	}
}
func TestAPIExpiryIPRateAndRevocation(t *testing.T) {
	a := apiTestApp(t)
	id, secret := apiTestKey(t, a)
	c := &a.store.cfg.APICredentials[0]
	c.AllowedIPs = []string{"198.51.100.0/24"}
	if got := apiCall(a, id, secret, "sites.list", ""); got.Code != 401 {
		t.Fatal("IP restriction bypassed")
	}
	c.AllowedIPs = []string{"203.0.113.0/24"}
	past := time.Now().Add(-time.Second)
	c.ExpiresAt = &past
	if got := apiCall(a, id, secret, "sites.list", ""); got.Code != 401 {
		t.Fatal("expired key accepted")
	}
	c.ExpiresAt = nil
	c.RateLimit = 1
	if got := apiCall(a, id, secret, "sites.list", ""); got.Code != 200 {
		t.Fatal(got.Body.String())
	}
	if got := apiCall(a, id, secret, "sites.list", ""); got.Code != 429 {
		t.Fatal("key rate limit bypassed")
	}
	w := apiManage(t, a, map[string]any{"operation": "revoke-credential", "id": id})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if got := apiCall(a, id, secret, "sites.list", ""); got.Code != 401 {
		t.Fatal("revoked key accepted")
	}
	candidate := a.store.cfg.APICredentials[0]
	candidate.Enabled = true
	w = apiManage(t, a, map[string]any{"operation": "save-credential", "credential": candidate})
	if w.Code != 400 {
		t.Fatal("revoked key re-enabled")
	}
}
func TestAPICredentialDeletion(t *testing.T) {
	for _, state := range []string{"enabled", "revoked"} {
		t.Run(state, func(t *testing.T) {
			a, id, secret := whmcsFixture(t)
			rule := a.store.cfg.APIRules[0]
			a.store.cfg.APIRules[0].Permissions = append(rule.Permissions, "panel.access.post")
			w := apiManage(t, a, map[string]any{
				"operation": "create-credential",
				"credential": APICredential{
					Description: "Another integration", Enabled: true, RuleIDs: []string{rule.ID},
				},
			})
			var other struct {
				Identifier string `json:"identifier"`
				Secret     string `json:"secret"`
			}
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &other) != nil || other.Identifier == "" || other.Secret == "" {
				t.Fatalf("second credential creation failed: %d", w.Code)
			}
			ticket := whmcsIssue(t, a, id, secret)
			if state == "revoked" {
				w = apiManage(t, a, map[string]any{"operation": "revoke-credential", "id": id})
				if w.Code != http.StatusOK {
					t.Fatal(w.Body.String())
				}
			}

			payload := map[string]any{"operation": "delete-credential", "id": id}
			body, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			w = apiCall(a, other.Identifier, other.Secret, "panel.access.post", string(body))
			if w.Code != http.StatusForbidden || len(a.store.cfg.APICredentials) != 2 {
				t.Fatalf("external API deletion was not blocked: %d", w.Code)
			}
			if w = apiManage(t, a, payload); w.Code != http.StatusOK {
				t.Fatal(w.Body.String())
			}
			if w = apiManage(t, a, payload); w.Code != http.StatusNotFound {
				t.Fatalf("repeat deletion returned %d", w.Code)
			}
			if w = apiCall(a, id, secret, "whmcs.server_info", ""); w.Code != http.StatusUnauthorized {
				t.Fatalf("deleted credential returned %d", w.Code)
			}
			if w = whmcsRedeem(a, ticket); w.Code != http.StatusUnauthorized {
				t.Fatalf("deleted credential's outstanding ticket returned %d", w.Code)
			}
			persisted, err := OpenStore(filepath.Dir(a.store.path))
			if err != nil {
				t.Fatal(err)
			}
			if len(persisted.cfg.APICredentials) != 1 || persisted.cfg.APICredentials[0].Identifier != other.Identifier ||
				len(persisted.cfg.APIRules) != 1 || persisted.cfg.APIRules[0].ID != rule.ID {
				t.Fatal("deletion did not persist, or changed unrelated credentials or rules")
			}
		})
	}
}

func TestAPINoSessionFallbackAndManagementBoundary(t *testing.T) {
	a := apiTestApp(t)
	id, secret := apiTestKey(t, a)
	for _, path := range []string{"/api/access", "/api/state"} {
		r := httptest.NewRequest("GET", "https://panel.example"+path, nil)
		r.Header.Set("X-LiteCP-Identifier", id)
		r.Header.Set("X-LiteCP-Secret", secret)
		w := httptest.NewRecorder()
		a.routes().ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatal("API key accepted by administrator route", path, w.Code)
		}
	}
	r := httptest.NewRequest("POST", "https://panel.example/api/v1", strings.NewReader(`{"action":"sites.list"}`))
	r.AddCookie(&http.Cookie{Name: "litecp_session", Value: "test-session"})
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("browser session accepted as API credential")
	}
	r = httptest.NewRequest("POST", "http://panel.example/api/v1", strings.NewReader(`{"action":"sites.list"}`))
	r.Header.Set("X-LiteCP-Identifier", id)
	r.Header.Set("X-LiteCP-Secret", secret)
	r.RemoteAddr = "203.0.113.10:1234"
	r.Header.Set("X-Forwarded-Proto", "https")
	w = httptest.NewRecorder()
	a.routes().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("untrusted forwarded HTTPS bypassed TLS requirement")
	}
	for _, path := range []string{"/api/access", "/api/v1"} {
		op, _, err := brokerOperation(a.routeMux(), path)
		if err != nil || op != path {
			t.Fatal("new operation unavailable via broker", path, err)
		}
	}
}
func TestAPIInvalidRulesAndAssignedRuleRemoval(t *testing.T) {
	a := apiTestApp(t)
	id, _ := apiTestKey(t, a)
	_ = id
	w := apiManage(t, a, map[string]any{"operation": "save-rule", "rule": APIRule{Name: "Escalate", Permissions: []string{"terminal.exec"}}})
	if w.Code != 400 {
		t.Fatal("unknown action accepted")
	}
	w = apiManage(t, a, map[string]any{"operation": "remove-rule", "id": a.store.cfg.APIRules[0].ID})
	if w.Code != 409 {
		t.Fatal("assigned rule removed")
	}
	if !apiIPAllowed([]string{"2001:db8::/64"}, "2001:db8::123") || apiIPAllowed([]string{"2001:db8::/64"}, "203.0.113.1") {
		t.Fatal("IPv6 CIDR matching failed")
	}
}

func TestAdminSSOAPIConfigurationRequiresOwnerSession(t *testing.T) {
	a := apiTestApp(t)
	id, secret := apiTestKey(t, a)
	managerRule := a.store.cfg.APIRules[0]
	a.store.cfg.APIRules[0].Permissions = []string{"panel.access.post"}
	externalManage := func(payload map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		return apiCall(a, id, secret, "panel.access.post", string(body))
	}
	for _, permission := range []string{adminSSOAction, whmcsAdminSSOAction} {
		t.Run(permission, func(t *testing.T) {
			rule := APIRule{Name: permission, Permissions: []string{permission}}
			if permission == whmcsAdminSSOAction {
				rule.Permissions = append(rule.Permissions, "whmcs.server_info")
			}
			saveRule := map[string]any{"operation": "save-rule", "rule": rule}
			if w := externalManage(saveRule); w.Code != 403 {
				t.Fatal("API caller could create an SSO rule", w.Code, w.Body.String())
			}
			promoted := managerRule
			promoted.Permissions = rule.Permissions
			if w := externalManage(map[string]any{"operation": "save-rule", "rule": promoted}); w.Code != 403 {
				t.Fatal("API caller could grant SSO through an existing rule", w.Code, w.Body.String())
			}
			if w := apiManage(t, a, saveRule); w.Code != 200 {
				t.Fatal("owner could not create an SSO rule", w.Code, w.Body.String())
			}
			issuedRule := a.store.cfg.APIRules[len(a.store.cfg.APIRules)-1]
			c := APICredential{Description: permission, Enabled: true, RuleIDs: []string{issuedRule.ID}, AllowedIPs: []string{"203.0.113.10"}}
			if w := externalManage(map[string]any{"operation": "create-credential", "credential": c}); w.Code != 403 {
				t.Fatal("API caller could create an SSO credential from an existing rule", w.Code, w.Body.String())
			}
			c.Identifier = id
			if w := externalManage(map[string]any{"operation": "save-credential", "credential": c}); w.Code != 403 {
				t.Fatal("API caller could add SSO to an existing credential", w.Code, w.Body.String())
			}
			c.Identifier = ""
			if w := apiManage(t, a, map[string]any{"operation": "create-credential", "credential": c}); w.Code != 200 {
				t.Fatal("owner could not attach the SSO rule", w.Code, w.Body.String())
			}
			c = a.store.cfg.APICredentials[len(a.store.cfg.APICredentials)-1]
			c.RuleIDs = []string{managerRule.ID}
			if w := externalManage(map[string]any{"operation": "save-credential", "credential": c}); w.Code != 403 {
				t.Fatal("API caller could change an SSO credential", w.Code, w.Body.String())
			}
			issuedRule.Permissions = []string{"sites.list"}
			if w := externalManage(map[string]any{"operation": "save-rule", "rule": issuedRule}); w.Code != 403 {
				t.Fatal("API caller could change an SSO rule", w.Code, w.Body.String())
			}
		})
	}
}

const dashboardMetricsAction = "panel.overview.metrics.get"
const snapshotSettingsAction = "panel.system_snapshots.settings.get"

func TestCustomSSORuleAcceptsAllAvailableActions(t *testing.T) {
	a := apiTestApp(t)
	rule := APIRule{Name: "Catalog test"}
	for _, action := range apiActions {
		if action.Unavailable == "" {
			rule.Permissions = append(rule.Permissions, action.Name)
		}
	}
	if w := apiManage(t, a, map[string]any{"operation": "save-rule", "rule": rule}); w.Code != http.StatusOK {
		t.Fatalf("could not save all available permissions: %d %s", w.Code, w.Body.String())
	}
	rules := a.store.cfg.APIRules
	c := APICredential{RuleIDs: []string{rules[0].ID}, AllowedIPs: []string{"203.0.113.10"}}
	for _, action := range apiActions {
		if apiCredentialAllows(c, rules, action.Name) != (action.Unavailable == "") {
			t.Errorf("unexpected grant for %s", action.Name)
		}
	}
}

func TestCustomAdminSSOAllowsExplicitPermissionsWithRestrictedSources(t *testing.T) {
	a := apiTestApp(t)
	a.system.dataDir = t.TempDir()
	apiTestKey(t, a)
	readSites := a.store.cfg.APIRules[0]
	saveRule := func(rule APIRule) *httptest.ResponseRecorder {
		return apiManage(t, a, map[string]any{"operation": "save-rule", "rule": rule})
	}
	for _, invalid := range []string{adminSSOAction, "unknown.permission", "*"} {
		if w := saveRule(APIRule{Name: "Invalid", Permissions: []string{adminSSOAction, invalid}}); w.Code != 400 {
			t.Fatal("accepted invalid SSO permission", invalid, w.Code)
		}
	}
	promoted := readSites
	promoted.Permissions = []string{adminSSOAction}
	if w := saveRule(promoted); w.Code != 409 {
		t.Fatal("assigned rule could be promoted to SSO", w.Code, w.Body.String())
	}
	if w := saveRule(APIRule{Name: "Dedicated SSO", Permissions: []string{adminSSOAction}}); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	ssorule := a.store.cfg.APIRules[1]
	c := APICredential{Description: "Custom PHP app", Enabled: true, RuleIDs: []string{ssorule.ID}}
	createCredential := func(c APICredential) *httptest.ResponseRecorder {
		return apiManage(t, a, map[string]any{"operation": "create-credential", "credential": c})
	}
	if w := createCredential(c); w.Code != 400 {
		t.Fatal("SSO credential accepted without source IP restriction", w.Code, w.Body.String())
	}
	for _, unrestricted := range []string{"0.0.0.0/0", "::/0", "::ffff:0.0.0.0/96"} {
		c.AllowedIPs = []string{"203.0.113.10", unrestricted}
		if w := createCredential(c); w.Code != 400 {
			t.Fatal("SSO credential accepted an unrestricted CIDR", w.Code, w.Body.String())
		}
	}
	c.AllowedIPs = []string{"203.0.113.10"}
	w := createCredential(c)
	if w.Code != 200 {
		t.Fatal("dedicated SSO credential not accepted", w.Code, w.Body.String())
	}
	var credential struct{ Identifier, Secret string }
	if err := json.Unmarshal(w.Body.Bytes(), &credential); err != nil || credential.Identifier == "" || credential.Secret == "" {
		t.Fatal("missing credential")
	}
	if w := apiCall(a, credential.Identifier, credential.Secret, dashboardMetricsAction, ""); w.Code != http.StatusForbidden {
		t.Fatal("SSO credential could read metrics before the owner granted it", w.Code)
	}
	ssorule.Permissions = []string{dashboardMetricsAction, adminSSOAction}
	if w := saveRule(ssorule); w.Code != http.StatusOK {
		t.Fatalf("owner could not add metrics to the already assigned SSO rule: %d %s", w.Code, w.Body.String())
	}
	w = apiCall(a, credential.Identifier, credential.Secret, dashboardMetricsAction, "")
	var metrics struct {
		System map[string]json.RawMessage `json:"system"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &metrics) != nil {
		t.Fatalf("dashboard metrics request failed: %d %s", w.Code, w.Body.String())
	}
	for _, field := range []string{"cpuPercent", "memory", "disk", "uptimeSeconds"} {
		if _, ok := metrics.System[field]; !ok {
			t.Errorf("dashboard metrics response lacks %s", field)
		}
	}
	if w := apiCall(a, credential.Identifier, credential.Secret, snapshotSettingsAction, ""); w.Code != http.StatusForbidden {
		t.Fatal("snapshot access granted before selection", w.Code)
	}
	// Adding both snapshot actions to an assigned SSO + metrics rule must
	// survive a reload without granting the other snapshot permissions.
	snapshotActions := []string{"panel.system_snapshots.get", "panel.system_snapshots.post"}
	ssorule.Permissions = append(ssorule.Permissions, snapshotActions...)
	if w := saveRule(ssorule); w.Code != http.StatusOK {
		t.Fatalf("adding snapshot permissions failed: %d %s", w.Code, w.Body.String())
	}
	reopened, err := OpenStore(filepath.Dir(a.store.path))
	if err != nil {
		t.Fatal(err)
	}
	a.store = reopened
	for _, action := range snapshotActions {
		// Demo mode stops at the real handler before accessing snapshot storage.
		if w := apiCall(a, credential.Identifier, credential.Secret, action, ""); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "System snapshots require an installed server") {
			t.Fatalf("%s did not reach the snapshot handler: %d %s", action, w.Code, w.Body.String())
		}
	}
	if w := apiCall(a, credential.Identifier, credential.Secret, dashboardMetricsAction, ""); w.Code != http.StatusOK {
		t.Fatal("adding snapshot access removed metrics", w.Code)
	}
	if w := apiCall(a, credential.Identifier, credential.Secret, snapshotSettingsAction, ""); w.Code != http.StatusForbidden {
		t.Fatal("snapshot GET or POST granted access to settings", w.Code)
	}
	ssorule.Permissions = append(ssorule.Permissions, snapshotSettingsAction, "dns.read")
	if w := saveRule(ssorule); w.Code != http.StatusOK {
		t.Fatalf("could not add snapshot and DNS permissions: %d %s", w.Code, w.Body.String())
	}
	if w := apiCall(a, credential.Identifier, credential.Secret, snapshotSettingsAction, ""); w.Code != http.StatusOK {
		t.Fatalf("snapshot settings unavailable: %d %s", w.Code, w.Body.String())
	}
	if w := apiCall(a, credential.Identifier, credential.Secret, "panel.system_snapshots.restore.post", ""); w.Code != http.StatusForbidden {
		t.Fatal("snapshot settings granted restore permission", w.Code)
	}
	ticket := issueTestSSOTicket(t, a, credential.Identifier, credential.Secret, adminSSOAction)
	w = testSSOBrowserPOST(t, a, "/api/sso", map[string]string{"ticket": ticket})
	if w.Code != http.StatusOK || readTestSSOCookie(w, "litecp_session") == nil {
		t.Fatal("SSO stopped working after adding other permissions", w.Code)
	}
	if w := apiCall(a, credential.Identifier, credential.Secret, "sites.list", ""); w.Code != http.StatusForbidden {
		t.Fatal("the combined rule granted unrelated access", w.Code)
	}
	ssorule.Permissions = []string{adminSSOAction}
	if w := saveRule(ssorule); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	if w := apiCall(a, credential.Identifier, credential.Secret, snapshotSettingsAction, ""); w.Code != http.StatusForbidden {
		t.Fatal("removed snapshot permission still active", w.Code)
	}
}

func TestCustomSSOAllowsMultipleRulesWithOwnerApproval(t *testing.T) {
	a := apiTestApp(t)
	id, secret := apiTestKey(t, a)
	sites := a.store.cfg.APIRules[0]
	rule := APIRule{Name: "Integration", Permissions: []string{adminSSOAction, "panel.access.post", whmcsAdminSSOAction}}
	if w := apiManage(t, a, map[string]any{"operation": "save-rule", "rule": rule}); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	c := a.store.cfg.APICredentials[0]
	c.RuleIDs = []string{sites.ID, a.store.cfg.APIRules[1].ID}
	save := func() *httptest.ResponseRecorder {
		return apiManage(t, a, map[string]any{"operation": "save-credential", "credential": c})
	}
	if w := save(); w.Code != 400 {
		t.Fatal("unrestricted credential accepted with secondary SSO rule", w.Code)
	}
	c.AllowedIPs = []string{"203.0.113.10/32"}
	if w := save(); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := apiCall(a, id, secret, "sites.list", ""); w.Code != 200 {
		t.Fatal("explicit site permission lost", w.Code)
	}
	if w := apiCall(a, id, secret, whmcsAdminSSOAction, ""); w.Code != 403 {
		t.Fatal("custom SSO bypassed disabled WHMCS trust", w.Code)
	}
	ticket := issueTestSSOTicket(t, a, id, secret, adminSSOAction)
	if w := testSSOBrowserPOST(t, a, "/api/sso", map[string]string{"ticket": ticket}); w.Code != 200 {
		t.Fatal("multiple rules blocked SSO", w.Code)
	}
	sites.Permissions = []string{"sites.list", "sites.delete"}
	body, _ := json.Marshal(map[string]any{"operation": "save-rule", "rule": sites})
	if w := apiCall(a, id, secret, "panel.access.post", string(body)); w.Code != 403 {
		t.Fatal("API caller could expand an SSO credential through a secondary rule", w.Code)
	}
	ticket = issueTestSSOTicket(t, a, id, secret, adminSSOAction)
	a.store.cfg.APICredentials[0].AllowedIPs = nil
	if w := apiCall(a, id, secret, "sites.list", ""); w.Code != 403 {
		t.Fatal("first rule bypassed custom SSO IP restrictions", w.Code)
	}
	if w := testSSOBrowserPOST(t, a, "/api/sso", map[string]string{"ticket": ticket}); w.Code != 401 {
		t.Fatal("ticket survived loss of source restriction", w.Code)
	}
}

func TestAPIProvisioningUsesValidatedHandlers(t *testing.T) {
	a := apiTestApp(t)
	id, secret := apiTestKey(t, a)
	a.store.cfg.APIRules[0].Permissions = []string{"databases.create", "sites.delete", "mailboxes.list"}
	w := apiCall(a, id, secret, "databases.create", `{"name":"api_fixture","username":"api_fixture","password":"private-test-password-123"}`)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	if len(a.store.cfg.Databases) != 1 || a.store.cfg.Databases[0].Name != "api_fixture" {
		t.Fatal("database handler was not dispatched")
	}
	a.store.cfg.Mailboxes = []Mailbox{{ID: "mail", Address: "audit@example.com", PasswordHash: "private-hash"}}
	w = apiCall(a, id, secret, "mailboxes.list", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "private-hash") {
		t.Fatal("mailbox list leaked hash")
	}
	a.store.cfg.Sites = []Site{{ID: "fixture", Domain: "audit.example.com"}}
	w = apiCall(a, id, secret, "sites.delete", `{"id":"fixture","domain":"wrong.example.com"}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "exact website domain") {
		t.Fatal("delete confirmation not enforced", w.Code, w.Body.String())
	}
	if len(a.store.cfg.Sites) != 1 {
		t.Fatal("website removed with wrong confirmation")
	}
}
