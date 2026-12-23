package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCustomPHPDirectives(t *testing.T) {
	settings, err := mergeCustomPHPSettings(map[string]string{"memory_limit": "512M"}, "; custom settings\nmax_file_uploads = 50\nsession.cookie_httponly = On\n")
	if err != nil || settings["max_file_uploads"] != "50" || validatePHPSettings(settings) != nil {
		t.Fatalf("valid custom settings rejected: %v", err)
	}
	if !strings.Contains(phpPoolSettings(settings), "php_admin_value[max_file_uploads] = 50\n") {
		t.Fatal("custom directive missing from pool")
	}
	for _, custom := range []string{
		"open_basedir = /", "auto_prepend_file = /tmp/code.php", "extension = test.so",
		"max_file_uploads = 50\nmax_file_uploads = 60", "memory_limit = 512M",
		"session.cookie_httponly = On; unsafe", "[other-pool]", "unknown = 1",
		"default_charset = UTF-8\nphp_admin_value[open_basedir] = /",
	} {
		if _, err := mergeCustomPHPSettings(nil, custom); err == nil {
			t.Fatalf("unsafe custom settings accepted: %s", custom)
		}
	}
}

func TestPHPSettingsValidationAndPoolScope(t *testing.T) {
	for _, settings := range []map[string]string{
		{"open_basedir": "/"}, {"memory_limit": "256M\nphp_admin_value[open_basedir] = /"},
		{"upload_max_filesize": "512M", "post_max_size": "128M"}, {"display_errors": "anything"},
		{"max_execution_time": "-1"}, {"date.timezone": "invalid/zone"},
	} {
		if validatePHPSettings(settings) == nil {
			t.Fatalf("accepted unsafe settings: %v", settings)
		}
	}
	settings := map[string]string{"memory_limit": "512M", "date.timezone": "Asia/Kolkata", "display_errors": "Off"}
	if err := validatePHPSettings(settings); err != nil {
		t.Fatal(err)
	}
	output := phpPoolSettings(settings)
	if !strings.Contains(output, "php_admin_value[memory_limit] = 512M\n") || strings.Contains(output, "open_basedir") {
		t.Fatal(output)
	}
	if phpPoolSettings(nil) != "" {
		t.Fatal("existing websites must retain their pool configuration")
	}
}

func TestPHPWorkerControlsValidateAndRenderPool(t *testing.T) {
	settings := map[string]string{"memory_limit": "256M"}
	options := &phpWorkerSettingsInput{
		Environment:       map[string]string{"PATH": "/usr/local/bin:/usr/bin:/bin", "APP_ENV": "staging", "LANG": "en_US.UTF-8", "TZ": "Asia/Kolkata"},
		DisabledFunctions: []string{"proc_open", "exec"},
	}
	if err := mergePHPWorkerSettings(settings, nil, options, ""); err != nil {
		t.Fatal(err)
	}
	if err := validatePHPSettings(settings); err != nil {
		t.Fatal(err)
	}
	s := &System{os: OSInfo{ID: "ubuntu"}}
	pool := s.phpPoolConfig(Site{ID: "worker-settings", Root: "/home/litecp/example.test/public_html", RuntimeUID: 100001, RuntimeGID: 100001, PHPVersion: "8.3", PHPSettings: settings})
	for _, line := range []string{
		"clear_env = yes\n", "env[PATH] = \"/usr/local/bin:/usr/bin:/bin\"\n", "env[APP_ENV] = \"staging\"\n",
		"env[LANG] = \"en_US.UTF-8\"\n", "php_admin_value[disable_functions] = exec,proc_open\n", "php_admin_value[memory_limit] = 256M\n",
	} {
		if !strings.Contains(pool, line) {
			t.Errorf("missing FPM setting %q", line)
		}
	}
	for key, values := range map[string][]string{
		"clear_env": {"no"}, "env.LD_PRELOAD": {"/tmp/fixture.so"}, "env.HOME": {"/home/litecp/site:/tmp"},
		"env.PATH": {"$PATH", "/usr/bin:${PATH}", "/usr/bin:$pool", "/usr/bin:", "bin:/usr/bin", "/usr/../bin", "/usr/bin\nclear_env=no", "/usr/bin;bad"},
		"env.LANG": {"en_US.UTF-8\""}, "env.TZ": {"Invalid/Zone"},
		"disable_functions": {"exec,exec", "exec,unknown", "exec;\n[global]"},
	} {
		for _, value := range values {
			input := map[string]string{key: value}
			if validatePHPSettings(input) == nil || phpPoolSettings(input) != "" {
				t.Fatalf("accepted invalid pool setting %q=%q", key, value)
			}
		}
	}
	if err := mergePHPWorkerSettings(map[string]string{}, nil, &phpWorkerSettingsInput{DisabledFunctions: []string{"exec,system"}}, ""); err == nil {
		t.Fatal("worker function array accepted a combined entry")
	}
	values, disabled := parsePHPFPMRuntimeInfo("memory_limit => 128M => 256M\ndisable_functions => EXEC, popen, ini_set => EXEC, popen, ini_set\n")
	if values["memory_limit"] != "256M" || strings.Join(disabled, ",") != "exec,popen" {
		t.Fatalf("incorrect inherited PHP restrictions: %v", disabled)
	}
	_, disabled = parsePHPFPMRuntimeInfo("disable_functions => no value => no value\n")
	if disabled == nil || len(disabled) != 0 {
		t.Fatal("verified empty restrictions must be distinct from an unavailable runtime")
	}
}

func TestPHPWorkerControlsRequireOwnerAndPreserveLegacyUpdates(t *testing.T) {
	app := apiTestApp(t)
	app.store.cfg.Sites = []Site{{ID: "worker-site", Domain: "example.test", PHPVersion: "8.3"}}
	app.sessions["operator"] = session{OperatorID: "limited", Expires: time.Now().Add(time.Hour)}
	const route = "/api/sites/php-settings"
	request := func(method, body, actor string, code int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://panel.example"+route+"?siteId=worker-site", strings.NewReader(body))
		r.Header.Set("Origin", "https://panel.example")
		token := actor
		switch actor {
		case "hosting":
			r = r.WithContext(context.WithValue(r.Context(), hostingAccountContextKey{}, &HostingAccount{SiteID: "worker-site"}))
		case "external":
			token = "test-session"
			r = r.WithContext(context.WithValue(r.Context(), externalAPIGrantKey{}, externalAPIGrant{Path: route, Method: method}))
		}
		r.AddCookie(&http.Cookie{Name: "litecp_session", Value: token})
		w := httptest.NewRecorder()
		app.sitePHPSettings(w, r)
		if w.Code != code {
			t.Fatalf("%s %s: HTTP %d instead of %d: %s", actor, method, w.Code, code, w.Body)
		}
		return w
	}
	const owner = "test-session"
	const edit = `{"settings":{"memory_limit":"256M"},"worker":{"environment":{"APP_ENV":"test-site-mode","PATH":"/usr/bin:/bin"},"disabledFunctions":["proc_open"]}}`
	request(http.MethodPut, edit, owner, http.StatusOK)

	var view struct {
		Worker *phpWorkerSettingsView `json:"worker"`
	}
	w := request(http.MethodGet, "", owner, http.StatusOK)
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil || view.Worker == nil || !view.Worker.ClearEnvironment ||
		view.Worker.Environment["APP_ENV"] != "test-site-mode" || strings.Join(view.Worker.DisabledFunctions, ",") != "proc_open" {
		t.Fatalf("invalid panel owner worker settings view: %s", w.Body)
	}
	for _, actor := range []string{"operator", "hosting", "external"} {
		if w := request(http.MethodGet, "", actor, http.StatusOK); strings.Contains(w.Body.String(), "test-site-mode") || strings.Contains(w.Body.String(), `"worker":`) {
			t.Fatalf("worker controls leaked to %s", actor)
		}
		request(http.MethodPut, edit, actor, http.StatusForbidden)
	}
	request(http.MethodPut, `{"settings":{"env.APP_ENV":"bypass"}}`, "hosting", http.StatusBadRequest)
	request(http.MethodPut, `{"custom":"disable_functions = exec"}`, "hosting", http.StatusBadRequest)
	request(http.MethodPut, `{"settings":{"memory_limit":"384M"}}`, "hosting", http.StatusOK)
	current := app.store.SiteByID("worker-site").PHPSettings
	if current["env.APP_ENV"] != "test-site-mode" || current[phpWorkerDisabledFunctions] != "proc_open" || current["memory_limit"] != "384M" {
		t.Fatalf("legacy settings update did not preserve worker settings: %v", current)
	}
	if public := app.store.PublicState().Sites[0].PHPSettings; len(public) != 1 || public["memory_limit"] != "384M" {
		t.Fatalf("public site state included worker options: %v", public)
	}
	id, secret := apiTestKey(t, app)
	if w := apiCall(app, id, secret, "sites.list", "{}"); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "test-site-mode") {
		t.Fatalf("external website list returned unavailable or private settings: HTTP %d", w.Code)
	}
	request(http.MethodPut, `{"settings":{"memory_limit":"384M"},"worker":{"environment":{},"disabledFunctions":[]}}`, owner, http.StatusOK)
	if current := app.store.SiteByID("worker-site").PHPSettings; len(current) != 1 || current["memory_limit"] != "384M" {
		t.Fatalf("owner could not reset worker overrides: %v", current)
	}
}

func TestPHPWorkerControlsRecognizeTrustedOwnerAfterSessionLoss(t *testing.T) {
	app := apiTestApp(t)
	app.system.dataDir = t.TempDir()
	app.store.cfg.Sites = []Site{{ID: "php-fixture", Domain: "example.test", PHPVersion: "8.3"}}
	app.store.cfg.Operators = []PanelOperator{{ID: "limited", Role: "websites", Enabled: true, Revision: "operator-rev"}}
	app.sessions["operator-session"] = session{Expires: time.Now().Add(time.Hour), OperatorID: "limited", OperatorRevision: "operator-rev"}
	app.sessions["expired-owner"] = session{Expires: time.Now().Add(-time.Minute)}
	const trustedCookie = "trusted-owner-browser-fixture"
	trust := developerSettings{
		Enabled: true,
		Browsers: map[string]trustedBrowser{
			trustHash(trustedCookie): {Expires: time.Now().Add(time.Hour), Credential: app.credentialStamp()},
		},
	}
	if err := app.developerWrite(trust); err != nil {
		t.Fatal(err)
	}
	handler := app.routes()
	request := func(method, origin, token, form string, wantCode int) string {
		t.Helper()
		r := httptest.NewRequest(method, "https://panel.example/api/sites/php-settings?siteId=php-fixture", strings.NewReader(form))
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "litecp_session", Value: token})
		}
		r.AddCookie(&http.Cookie{Name: "litecp_trusted", Value: trustedCookie})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != wantCode {
			t.Fatalf("%s as %q returned %d, want %d: %s", method, token, w.Code, wantCode, w.Body.String())
		}
		return w.Body.String()
	}

	for _, missingOrExpired := range []string{"", "expired-owner"} {
		got := request(http.MethodGet, "", missingOrExpired, "", http.StatusOK)
		if !strings.Contains(got, `"workerAccess":"owner"`) || !strings.Contains(got, `"worker":`) {
			t.Fatalf("trusted owner cannot see worker controls: %s", got)
		}
	}
	const settings = `{"worker":{"environment":{"PATH":"/usr/bin:/bin"},"disabledFunctions":["proc_open"]}}`
	request(http.MethodPut, "https://other.example", "", settings, http.StatusForbidden)
	request(http.MethodPut, "https://panel.example", "", settings, http.StatusOK)
	saved := app.store.SiteByID("php-fixture").PHPSettings
	if saved["env.PATH"] != "/usr/bin:/bin" || saved["disable_functions"] != "proc_open" {
		t.Fatalf("trusted owner's settings were not saved: %v", saved)
	}

	got := request(http.MethodGet, "", "operator-session", "", http.StatusOK)
	if !strings.Contains(got, `"workerAccess":"restricted"`) || strings.Contains(got, `"worker":`) {
		t.Fatalf("operator acquired worker controls from an owner trust cookie: %s", got)
	}
	request(http.MethodPut, "https://panel.example", "operator-session", settings, http.StatusForbidden)
	request(http.MethodGet, "", hostingSessionPrefix+"stale-hosting-account", "", http.StatusUnauthorized)

	app.store.cfg.Admin.TwoFactor.Enabled = true
	request(http.MethodGet, "", "", "", http.StatusUnauthorized)
	app.store.cfg.Admin.TwoFactor.Enabled = false
	trust.Browsers = nil
	if err := app.developerWrite(trust); err != nil {
		t.Fatal(err)
	}
	request(http.MethodGet, "", "", "", http.StatusUnauthorized)
}
