package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPHPCustomEnvironmentInheritanceAndMasking(t *testing.T) {
	system := &System{dataDir: t.TempDir()}
	token, err := randomToken(16)
	if err != nil {
		t.Fatal(err)
	}
	name := "SITE_" + strings.NewReplacer("-", "_").Replace(token)
	adminValue := token + " = ; # &"
	tenantValue := strings.ToLower(token) + " other"
	existing := map[string]string{"env.PATH": "/usr/bin:/bin"}
	if err := system.updatePHPCustomEnvironment(existing, nil,
		[]phpCustomEnvironmentVariable{{Name: name, Value: &adminValue, Sensitive: true}}, false); err != nil {
		t.Fatal(err)
	}
	second := map[string]string{}
	if err := system.updatePHPCustomEnvironment(second, nil,
		[]phpCustomEnvironmentVariable{{Name: name, Value: &tenantValue}}, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(existing[phpSensitiveEnvPrefix+name], adminValue) || phpCustomEnvironment(existing, false)[0].Value != nil ||
		phpCustomEnvironment(existing, true)[0].Value != nil {
		t.Fatal("sensitive variable exposed through persisted values or the settings view")
	}
	if err := system.updatePHPCustomEnvironment(map[string]string{}, existing,
		[]phpCustomEnvironmentVariable{{Name: name, Value: &tenantValue}}, true); err == nil {
		t.Fatal("hosting user could override the administrator variable")
	}
	firstPlain, err := system.materializePHPCustomEnvironment(existing)
	if err != nil {
		t.Fatal(err)
	}
	if got := phpPoolSettings(firstPlain); !strings.Contains(got, adminValue) || strings.Contains(got, tenantValue) {
		t.Fatal("first website did not receive its own literal")
	}
	if got := phpPoolSettings(second); !strings.Contains(got, tenantValue) || strings.Contains(got, adminValue) {
		t.Fatal("second website did not receive its own literal")
	}
	for _, invalid := range []string{token + "\n[global]", token + "\"", token + "$pool", token + "\\"} {
		if err := system.updatePHPCustomEnvironment(map[string]string{}, nil, []phpCustomEnvironmentVariable{{Name: name, Value: &invalid}}, false); err == nil || strings.Contains(err.Error(), token) {
			t.Fatal("accepted an unsafe worker literal or disclosed its contents")
		}
	}
	duplicate := phpCustomEnvironmentVariable{Name: name, Value: &tenantValue}
	if err := system.updatePHPCustomEnvironment(map[string]string{}, nil, []phpCustomEnvironmentVariable{duplicate, duplicate}, false); err == nil {
		t.Fatal("duplicate custom environment variable was accepted")
	}
	masked := map[string]string{}
	if err := system.updatePHPCustomEnvironment(masked, existing, []phpCustomEnvironmentVariable{{Name: name, Sensitive: true}}, false); err != nil ||
		masked[phpSensitiveEnvPrefix+name] != existing[phpSensitiveEnvPrefix+name] {
		t.Fatal("an unchanged masked value was not preserved")
	}
}

func TestPHPPoolValidationAndReloadRetainExactPreviousFile(t *testing.T) {
	old, candidate := []byte("previous pool\n"), []byte("candidate pool\n")
	for _, failAt := range []string{"validate", "reload", "save"} {
		t.Run(failAt, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "pool.conf")
			if err := os.WriteFile(target, old, 0600); err != nil {
				t.Fatal(err)
			}
			wantErr := errors.New("failed")
			reloads := 0
			err := replacePHPPoolConfig(context.Background(), target, candidate, func(context.Context) error {
				actual, err := os.ReadFile(target)
				if err != nil || !bytes.Equal(actual, candidate) {
					t.Fatal("validator did not inspect the candidate")
				}
				if failAt == "validate" {
					return wantErr
				}
				return nil
			}, func(context.Context) error {
				reloads++
				if reloads == 1 {
					if failAt == "reload" {
						return wantErr
					}
					return nil
				}
				data, err := os.ReadFile(target)
				if err != nil || !bytes.Equal(data, old) {
					t.Fatal("old pool was not restored before recovery reload")
				}
				return nil
			}, func() error { return nil }, func() error {
				if failAt != "save" || reloads != 1 {
					t.Fatal("save must run only after a successful reload")
				}
				return wantErr
			})
			data, readErr := os.ReadFile(target)
			if !errors.Is(err, wantErr) || readErr != nil || !bytes.Equal(data, old) ||
				failAt == "validate" && reloads != 0 || failAt != "validate" && reloads != 2 {
				t.Fatalf("unexpected rollback result: %v, reloads %d", err, reloads)
			}
		})
	}
}

func TestPHPHealthRunCannotAcceptCallerCommands(t *testing.T) {
	app := apiTestApp(t)
	app.system.demo = false
	app.system.dataDir = t.TempDir()
	domain := "isolated.example"
	app.store.cfg.Sites = []Site{{ID: "private-fixture", Domain: domain, Root: defaultSiteRoot(domain), PHPVersion: "8.3", RuntimeUID: 100001, RuntimeGID: 100001}}
	request := func(body, cookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "https://panel.example"+phpHealthRunRoute+"?siteId=private-fixture", strings.NewReader(body))
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "litecp_session", Value: cookie})
		}
		w := httptest.NewRecorder()
		app.routes().ServeHTTP(w, r)
		return w
	}
	id, err := randomToken(16)
	if err != nil {
		t.Fatal(err)
	}
	requestBody, _ := json.Marshal(map[string]string{"id": id})
	if got := request(string(requestBody), ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous runner status is %d", got.Code)
	}
	if got := request(string(requestBody), "test-session"); got.Code != http.StatusNotFound {
		t.Fatalf("unknown check status is %d: %s", got.Code, got.Body.String())
	}
	for _, field := range []string{"command", "arguments", "input", "executable"} {
		payload, _ := json.Marshal(map[string]string{"id": id, field: id})
		if got := request(string(payload), "test-session"); got.Code != http.StatusBadRequest {
			t.Fatalf("runner accepted field %q: HTTP %d", field, got.Code)
		}
	}
}

func TestPHPHealthFastCGITimeoutIsSanitized(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	go func() { _, _ = io.Copy(io.Discard, server) }()
	if err := client.SetDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	result, err := privateFPMExchange(client, "/fixture/runner.php", "/fixture", []byte("{}"))
	if err == nil || phpHealthResult(result, err) != "timeout" {
		t.Fatalf("unresponsive PHP worker returned an unexpected result: %v", err)
	}
	secret, err := randomToken(16)
	if err != nil {
		t.Fatal(err)
	}
	if got := phpHealthResult([]byte(secret), nil); got != "startup_failed" {
		t.Fatal("invalid PHP output escaped the status whitelist")
	}
}

func TestPHPHealthHostingAuthorizationAndLimits(t *testing.T) {
	app := apiTestApp(t)
	app.system.demo = false
	app.system.dataDir = t.TempDir()
	first := Site{ID: "health-a", Domain: "check-a.example", Root: defaultSiteRoot("check-a.example"), PHPVersion: "8.3", RuntimeUID: 100010, RuntimeGID: 100010}
	second := Site{ID: "health-b", Domain: "check-b.example", Root: defaultSiteRoot("check-b.example"), PHPVersion: "8.3", RuntimeUID: 100011, RuntimeGID: 100011}
	app.store.cfg.Sites = []Site{first, second}
	for _, site := range []Site{first, second} {
		_, file, _ := app.system.loadPHPHealth(site.ID)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal([]phpHealthRecord{{ID: site.ID, Name: site.ID}})
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	request := func(method, url, body string, handler http.HandlerFunc, code int) {
		t.Helper()
		r := httptest.NewRequest(method, url, strings.NewReader(body))
		r = r.WithContext(context.WithValue(r.Context(), hostingAccountContextKey{}, &HostingAccount{SiteID: first.ID}))
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != code {
			t.Fatalf("%s got %d, want %d: %s", url, w.Code, code, w.Body)
		}
		if strings.Contains(w.Body.String(), second.ID) {
			t.Fatal("other website check leaked")
		}
	}
	if !hostingRouteAllowed(http.MethodGet, "/api/sites/php-health") || !hostingRouteAllowed(http.MethodPost, phpHealthRunRoute) ||
		hostingRouteAllowed(http.MethodPut, "/api/sites/php-health") {
		t.Fatal("incorrect hosting check route permissions")
	}
	request(http.MethodGet, "/api/sites/php-health?siteId="+first.ID, "", app.phpHealthSettings, http.StatusOK)
	request(http.MethodGet, "/api/sites/php-health?siteId="+second.ID, "", app.phpHealthSettings, http.StatusNotFound)
	request(http.MethodPost, phpHealthRunRoute+"?siteId="+second.ID, `{"id":"health-b"}`, app.runPHPHealthCheck, http.StatusNotFound)
	request(http.MethodPost, phpHealthRunRoute+"?siteId="+first.ID, `{"id":"health-b"}`, app.runPHPHealthCheck, http.StatusNotFound)
	request(http.MethodPut, "/api/sites/php-health?siteId="+first.ID, "{}", app.phpHealthSettings, http.StatusForbidden)
	if phpHealthDependencies(filepath.Join(t.TempDir(), "missing")) {
		t.Fatal("missing runtime dependency accepted")
	}
	l := phpHealthLimiter{sites: map[string]*phpHealthUsage{}, runtimes: map[string]*phpHealthUsage{}}
	now := time.Now()
	release, ok := l.reserve("a", "php", now)
	if !ok {
		t.Fatal("first check rejected")
	}
	defer release()
	if _, ok := l.reserve("b", "php", now); ok {
		t.Fatal("runtime frequency limit bypassed")
	}
	releaseB, ok := l.reserve("b", "php", now.Add(time.Second))
	if !ok {
		t.Fatal("sibling check rejected")
	}
	if _, ok := l.reserve("c", "php", now.Add(2*time.Second)); ok {
		t.Fatal("runtime concurrency limit bypassed")
	}
	releaseB()
	if _, ok := l.reserve("b", "php", now.Add(2*time.Second)); ok {
		t.Fatal("website cooldown bypassed")
	}
}
