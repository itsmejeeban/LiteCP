package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testSSOTOTPSecret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
const testSSORecoveryCode = "0123456789abcdef0123456789abcdef"

func setupSSOTestFactor(t *testing.T, a *App) string {
	t.Helper()
	a.system = NewSystem(t.TempDir())
	cipher, err := a.system.EncryptSecret(testSSOTOTPSecret)
	if err != nil {
		t.Fatal(err)
	}
	a.store.cfg.Admin.TwoFactor = twoFactorConfig{
		Enabled: true, SecretCipher: cipher, LastStep: -1, Revision: "test-factor-revision",
		RecoveryHashes: []string{recoveryHash(testSSORecoveryCode)},
	}
	code, err := totpCode(testSSOTOTPSecret, time.Now().Unix()/30)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func issueTestSSOTicket(t *testing.T, a *App, id, secret, action string) string {
	t.Helper()
	w := apiCall(a, id, secret, action, "{}")
	if w.Code != http.StatusOK {
		t.Fatalf("ticket issue: %d %s", w.Code, w.Body.String())
	}
	var response struct {
		Ticket    string `json:"ticket"`
		ExpiresIn int    `json:"expiresIn"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Ticket == "" || response.ExpiresIn != 60 {
		t.Fatal("invalid ticket response")
	}
	return response.Ticket
}

func testSSOBrowserPOST(t *testing.T, a *App, path string, payload map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "https://panel.example"+path, bytes.NewReader(encoded))
	r.Header.Set("Origin", "https://panel.example")
	r.Header.Set("Content-Type", "application/json")
	r.RemoteAddr = "198.51.100.23:4444"
	for _, cookie := range cookies {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, r)
	return w
}

func readTestSSOCookie(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == name && cookie.Value != "" {
			return cookie
		}
	}
	return nil
}

func readTestSSOChallenge(t *testing.T, w *httptest.ResponseRecorder, path string) (*http.Cookie, string) {
	t.Helper()
	var response struct {
		TwoFactorRequired bool   `json:"twoFactorRequired"`
		Challenge         string `json:"challenge"`
	}
	cookie := readTestSSOCookie(w, adminSSOPendingCookie)
	if w.Code != http.StatusAccepted || json.Unmarshal(w.Body.Bytes(), &response) != nil ||
		!response.TwoFactorRequired || cookie == nil || !cookie.HttpOnly || !cookie.Secure ||
		cookie.SameSite != http.SameSiteStrictMode || cookie.Path != path ||
		cookie.MaxAge != int(adminSSOChallengeLifetime/time.Second) || response.Challenge == "" || cookie.Value == response.Challenge ||
		readTestSSOCookie(w, "litecp_session") != nil {
		t.Fatalf("did not create a secure pending challenge: %d %s", w.Code, w.Body.String())
	}
	return cookie, response.Challenge
}

func TestAdminSSORequiresAuthenticatorWithOrWithoutExistingSession(t *testing.T) {
	for _, kind := range []struct {
		action string
		path   string
	}{
		{whmcsAdminSSOAction, "/api/whmcs/sso"},
		{adminSSOAction, "/api/sso"},
	} {
		t.Run(kind.action, func(t *testing.T) {
			a, id, secret := whmcsFixture(t)
			if kind.action == adminSSOAction {
				a.store.cfg.TrustWHMCSAdminSSO = false
				a.store.cfg.APIRules[0].Permissions = []string{adminSSOAction, dashboardMetricsAction, snapshotSettingsAction}
				a.store.cfg.APICredentials[0].AllowedIPs = []string{"203.0.113.10/32"}
			}
			code := setupSSOTestFactor(t, a)
			var cookies []*http.Cookie
			if kind.action == whmcsAdminSSOAction {
				cookies = append(cookies, &http.Cookie{Name: "litecp_session", Value: "test-session"})
			}
			ticket := issueTestSSOTicket(t, a, id, secret, kind.action)
			w := testSSOBrowserPOST(t, a, kind.path, map[string]string{"ticket": ticket}, cookies...)
			cookie, challenge := readTestSSOChallenge(t, w, kind.path)
			if len(a.sessions) != 1 || !a.validSession("test-session") {
				t.Fatal("pending sign-in changed existing sessions")
			}
			w = testSSOBrowserPOST(t, a, kind.path, map[string]string{"ticket": ticket})
			if w.Code != http.StatusUnauthorized {
				t.Fatal("ticket reused after opening MFA prompt", w.Code)
			}
			w = testSSOBrowserPOST(t, a, kind.path, map[string]string{"code": code, "challenge": challenge})
			if w.Code != http.StatusUnauthorized {
				t.Fatal("challenge used from a different browser", w.Code)
			}
			w = testSSOBrowserPOST(t, a, kind.path, map[string]string{"code": testSSORecoveryCode, "challenge": challenge}, cookie)
			if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"twoFactorRequired":true`) ||
				readTestSSOCookie(w, "litecp_session") != nil || len(a.store.twoFactor().RecoveryHashes) != 1 {
				t.Fatal("SSO accepted or consumed a recovery code", w.Code)
			}
			w = testSSOBrowserPOST(t, a, kind.path, map[string]string{"code": code, "challenge": challenge}, cookie)
			session := readTestSSOCookie(w, "litecp_session")
			if w.Code != http.StatusOK || session == nil || !a.validSession(session.Value) {
				t.Fatalf("valid code did not create a session: %d %s", w.Code, w.Body.String())
			}
			if w := testSSOBrowserPOST(t, a, kind.path, map[string]string{"code": code, "challenge": challenge}, cookie); w.Code != http.StatusUnauthorized {
				t.Fatal("completed challenge was accepted again", w.Code)
			}
			newTicket := issueTestSSOTicket(t, a, id, secret, kind.action)
			newCookie, newChallenge := readTestSSOChallenge(t, testSSOBrowserPOST(t, a, kind.path, map[string]string{"ticket": newTicket}, session), kind.path)
			if w := testSSOBrowserPOST(t, a, kind.path, map[string]string{"code": code, "challenge": newChallenge}, newCookie); w.Code != http.StatusUnauthorized {
				t.Fatal("same authenticator code accepted for a fresh ticket", w.Code)
			}
		})
	}
}

func TestAdminSSOChallengeRechecksAuthorization(t *testing.T) {
	for name, change := range map[string]func(*App, string){
		"credential revoked": func(a *App, _ string) {
			now := time.Now()
			a.store.cfg.APICredentials[0].RevokedAt = &now
		},
		"credential rotated": func(a *App, _ string) {
			a.store.cfg.APICredentials[0].SecretHash = apiSecretHash("rotated-test-secret")
		},
		"trust disabled": func(a *App, _ string) {
			a.store.cfg.TrustWHMCSAdminSSO = false
		},
		"authenticator disabled": func(a *App, _ string) {
			a.store.cfg.Admin.TwoFactor.Enabled = false
		},
		"authenticator replaced": func(a *App, _ string) {
			a.store.cfg.Admin.TwoFactor.Revision = "replacement-factor"
		},
		"challenge expired": func(a *App, key string) {
			challenge := a.ssoChallenges[key]
			challenge.Expires = time.Now().Add(-time.Second)
			a.ssoChallenges[key] = challenge
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, id, secret := whmcsFixture(t)
			code := setupSSOTestFactor(t, a)
			path := "/api/whmcs/sso"
			ticket := issueTestSSOTicket(t, a, id, secret, whmcsAdminSSOAction)
			cookie, challenge := readTestSSOChallenge(t, testSSOBrowserPOST(t, a, path, map[string]string{"ticket": ticket}), path)
			change(a, challenge)
			w := testSSOBrowserPOST(t, a, path, map[string]string{"code": code, "challenge": challenge}, cookie)
			if w.Code != http.StatusUnauthorized || readTestSSOCookie(w, "litecp_session") != nil {
				t.Fatalf("stale authorization created a session: %d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestAdminSSOPendingChallengeIsBoundedAndTabSpecific(t *testing.T) {
	a, id, secret := whmcsFixture(t)
	code := setupSSOTestFactor(t, a)
	path := "/api/whmcs/sso"
	first := issueTestSSOTicket(t, a, id, secret, whmcsAdminSSOAction)
	oldCookie, oldReference := readTestSSOChallenge(t, testSSOBrowserPOST(t, a, path, map[string]string{"ticket": first}), path)
	second := issueTestSSOTicket(t, a, id, secret, whmcsAdminSSOAction)
	newCookie, newReference := readTestSSOChallenge(t, testSSOBrowserPOST(t, a, path, map[string]string{"ticket": second}, oldCookie), path)
	if _, exists := a.ssoChallenges[oldReference]; exists {
		t.Fatal("superseded browser challenge was retained")
	}
	w := testSSOBrowserPOST(t, a, path, map[string]string{"code": code, "challenge": oldReference}, newCookie)
	if w.Code != http.StatusUnauthorized || len(w.Result().Cookies()) != 0 {
		t.Fatal("old tab changed the new browser challenge", w.Code)
	}
	for i := 1; i <= adminSSOChallengeAttempts; i++ {
		w = testSSOBrowserPOST(t, a, path, map[string]string{"code": "invalid-code", "challenge": newReference}, newCookie)
		want := http.StatusUnauthorized
		if i == adminSSOChallengeAttempts {
			want = http.StatusTooManyRequests
		}
		if w.Code != want || readTestSSOCookie(w, "litecp_session") != nil {
			t.Fatalf("attempt %d got %d, want %d", i, w.Code, want)
		}
	}
	if w := testSSOBrowserPOST(t, a, path, map[string]string{"code": code, "challenge": newReference}, newCookie); w.Code != http.StatusUnauthorized {
		t.Fatal("exhausted challenge still accepted a code", w.Code)
	}
}

func TestCustomAdminSSOOneClickAndBrowserRoute(t *testing.T) {
	a, id, secret := whmcsFixture(t)
	a.store.cfg.TrustWHMCSAdminSSO = false
	a.store.cfg.APIRules[0].Permissions = []string{adminSSOAction}
	a.store.cfg.APICredentials[0].AllowedIPs = []string{"0.0.0.0/0"}
	if w := apiCall(a, id, secret, adminSSOAction, "{}"); w.Code != http.StatusForbidden {
		t.Fatal("unrestricted stored credential could issue a ticket", w.Code)
	}
	a.store.cfg.APICredentials[0].AllowedIPs = []string{"203.0.113.10/32"}
	path := "/api/sso"
	if !brokerAllowedOperations[path] {
		t.Fatal("browser SSO route is missing from the broker")
	}
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://panel.example"+path, nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "sso-factor-form") ||
		w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" ||
		len(w.Result().Cookies()) != 0 {
		t.Fatal("unsafe or missing SSO landing response", w.Code)
	}
	ticket := issueTestSSOTicket(t, a, id, secret, adminSSOAction)
	if w := whmcsRedeem(a, ticket); w.Code != http.StatusUnauthorized {
		t.Fatal("custom ticket accepted on WHMCS route", w.Code)
	}
	w = testSSOBrowserPOST(t, a, path, map[string]string{"ticket": ticket})
	session := readTestSSOCookie(w, "litecp_session")
	if w.Code != http.StatusOK || session == nil || !a.validSession(session.Value) {
		t.Fatalf("one-click sign-in failed with 2FA disabled: %d %s", w.Code, w.Body.String())
	}
}

func TestMaskedSSOServer(t *testing.T) {
	host, ip := maskedSSOServer("web01.example.com", "192.0.2.40")
	if host != "we***.ex***.co***" || ip != "192.0.***.***" {
		t.Fatal(host, ip)
	}
	_, ip = maskedSSOServer("local", "2001:db8::1234")
	if ip != "2001:****:****:****:****:****:****:****" {
		t.Fatal(ip)
	}
}
