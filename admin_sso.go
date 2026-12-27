package main

import (
	"errors"
	"mime"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	adminSSOTicketLifetime    = time.Minute
	adminSSOChallengeLifetime = 5 * time.Minute
	adminSSOChallengeAttempts = 5
	adminSSOPendingLimit      = 256
	adminSSOPendingCookie     = "litecp_sso_pending"
)

type adminSSOTicket struct {
	Action     string
	Credential string
	AdminUser  string
	SecretHash string
	SourceIP   string
	Expires    time.Time
}

type adminSSOChallenge struct {
	Grant          adminSSOTicket
	FactorRevision string
	Expires        time.Time
	Attempts       int
}

// Caller holds store.mu. Validate the original integration again before each
// stage, including after the browser has completed the ticket exchange.
func (a *App) adminSSOCredentialAllowed(ticket adminSSOTicket, now time.Time) bool {
	if ticket.AdminUser != a.store.cfg.Admin.Username {
		return false
	}
	switch ticket.Action {
	case whmcsAdminSSOAction:
		if !a.store.cfg.TrustWHMCSAdminSSO {
			return false
		}
	case adminSSOAction:
	default:
		return false
	}
	for _, credential := range a.store.cfg.APICredentials {
		if credential.Identifier != ticket.Credential || !credential.Enabled || credential.RevokedAt != nil ||
			credential.AdminUser != ticket.AdminUser || credential.SecretHash != ticket.SecretHash ||
			(credential.ExpiresAt != nil && !credential.ExpiresAt.After(now)) ||
			!apiIPAllowed(credential.AllowedIPs, ticket.SourceIP) {
			continue
		}
		for _, rule := range a.store.cfg.APIRules {
			if containsAPIValue(credential.RuleIDs, rule.ID) && containsAPIValue(rule.Permissions, ticket.Action) {
				return ticket.Action == whmcsAdminSSOAction || validCustomSSOGrant(credential, rule)
			}
		}
	}
	return false
}

func (a *App) issueAdminSSOTicket(w http.ResponseWriter, r *http.Request, identifier, action string) {
	now := time.Now()
	ticket := adminSSOTicket{Action: action, Credential: identifier, SourceIP: clientIP(r), Expires: now.Add(adminSSOTicketLifetime)}
	a.store.mu.RLock()
	for _, credential := range a.store.cfg.APICredentials {
		if credential.Identifier == identifier {
			ticket.AdminUser = credential.AdminUser
			ticket.SecretHash = credential.SecretHash
			break
		}
	}
	allowed := a.adminSSOCredentialAllowed(ticket, now)
	a.store.mu.RUnlock()
	if !allowed {
		if action == whmcsAdminSSOAction {
			writeError(w, 403, "Enable trusted WHMCS administrator SSO and grant its dedicated API permission")
		} else {
			writeError(w, 403, "Use a dedicated SSO credential restricted to the integration server IP")
		}
		return
	}
	value, err := randomToken(32)
	if err != nil {
		writeError(w, 500, "Could not issue login ticket")
		return
	}
	a.mu.Lock()
	for key, pending := range a.ssoTickets {
		if !pending.Expires.After(now) {
			delete(a.ssoTickets, key)
		}
	}
	if len(a.ssoTickets) >= adminSSOPendingLimit {
		a.mu.Unlock()
		w.Header().Set("Retry-After", "60")
		writeError(w, 429, "Too many pending login tickets; retry after one minute")
		return
	}
	if a.ssoTickets == nil {
		a.ssoTickets = make(map[string]adminSSOTicket)
	}
	a.ssoTickets[apiSecretHash(value)] = ticket
	a.mu.Unlock()
	event := "Administrator SSO ticket issued"
	if action == whmcsAdminSSOAction {
		event = "WHMCS login ticket issued"
	}
	_ = a.store.AddActivity(event, "Dedicated API credential authorized an administrator login ticket", "info")
	writeJSON(w, 200, map[string]any{"ticket": value, "expiresIn": int(adminSSOTicketLifetime / time.Second)})
}

func (a *App) adminSSO(w http.ResponseWriter, r *http.Request) {
	action := adminSSOAction
	if r.URL.Path == "/api/whmcs/sso" {
		action = whmcsAdminSSOAction
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if a.isDelegatedHostingHostname(r.Host) {
		writeError(w, 403, "Use the dedicated LiteCP panel address.")
		return
	}
	if !requestIsHTTPS(r) {
		writeError(w, 403, "Administrator SSO requires HTTPS")
		return
	}
	if r.URL.RawQuery != "" {
		writeError(w, 400, "SSO does not accept query parameters")
		return
	}
	switch r.Method {
	case http.MethodGet:
		page, err := webAssets.ReadFile("web/sso.html")
		if err != nil {
			writeError(w, 500, "Could not open the LiteCP sign-in page")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
		return
	case http.MethodPost:
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, 405, "Use GET or POST")
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" || r.Header.Get("Origin") == "" || !validOrigin(r) {
		writeError(w, 403, "Request origin was rejected")
		return
	}
	if !a.apiRateAllowed("admin-sso:"+clientIP(r), 30) {
		w.Header().Set("Retry-After", "60")
		writeError(w, 429, "Too many login attempts")
		return
	}
	var input struct {
		Ticket    *string `json:"ticket"`
		Code      *string `json:"code"`
		Challenge string  `json:"challenge"`
	}
	if err := decodeJSONWithLimit(r, &input, 1024); err != nil || (input.Ticket == nil) == (input.Code == nil) {
		writeError(w, 400, "Invalid administrator SSO request")
		return
	}
	// Prevent authorization changes between validating the integration and
	// completing either stage of sign-in.
	a.mutationMu.Lock()
	defer a.mutationMu.Unlock()
	if input.Ticket != nil {
		if input.Challenge != "" {
			writeError(w, 400, "Invalid administrator SSO request")
			return
		}
		a.redeemAdminSSOTicket(w, r, action, *input.Ticket)
		return
	}
	a.completeAdminSSOChallenge(w, r, action, input.Challenge, *input.Code)
}

func (a *App) redeemAdminSSOTicket(w http.ResponseWriter, r *http.Request, action, value string) {
	if len(value) < 40 || len(value) > 128 {
		writeError(w, 400, "Invalid login ticket")
		return
	}
	now := time.Now()
	key := apiSecretHash(value)
	a.mu.Lock()
	ticket, ok := a.ssoTickets[key]
	if ok && ticket.Action == action {
		delete(a.ssoTickets, key)
	}
	a.mu.Unlock()
	a.store.mu.RLock()
	allowed := ok && ticket.Action == action && ticket.Expires.After(now) && a.adminSSOCredentialAllowed(ticket, now)
	verify := a.store.cfg.Admin.TwoFactor.Enabled
	revision := a.store.cfg.Admin.TwoFactor.Revision
	a.store.mu.RUnlock()
	if !allowed {
		writeError(w, 401, "Login ticket expired, was already used, or is no longer authorized. Start again from the originating application.")
		return
	}
	if !verify {
		a.finishAdminSSOSignIn(w, r, action)
		return
	}

	pending, err := randomToken(32)
	if err != nil {
		writeError(w, 500, "Could not start authenticator verification")
		return
	}
	reference := apiSecretHash(pending)
	challenge := adminSSOChallenge{Grant: ticket, FactorRevision: revision, Expires: now.Add(adminSSOChallengeLifetime)}
	previous, hadPrevious := ssoBrowserChallengeKey(r)
	a.mu.Lock()
	if hadPrevious && a.ssoChallenges[previous].Grant.Action == action {
		delete(a.ssoChallenges, previous)
	}
	for key, current := range a.ssoChallenges {
		if !current.Expires.After(now) {
			delete(a.ssoChallenges, key)
		}
	}
	if len(a.ssoChallenges) >= adminSSOPendingLimit {
		a.mu.Unlock()
		w.Header().Set("Retry-After", "60")
		writeError(w, 429, "Too many pending authenticator challenges")
		return
	}
	if a.ssoChallenges == nil {
		a.ssoChallenges = make(map[string]adminSSOChallenge)
	}
	a.ssoChallenges[reference] = challenge
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name: adminSSOPendingCookie, Value: pending, Path: r.URL.Path, Expires: challenge.Expires,
		MaxAge: int(adminSSOChallengeLifetime / time.Second), HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	})
	hostname, _ := os.Hostname()
	host, ip := maskedSSOServer(hostname, primaryIP())
	writeJSON(w, http.StatusAccepted, map[string]any{"twoFactorRequired": true, "challenge": reference, "maskedHostname": host, "maskedIP": ip})
}

func maskedSSOServer(hostname, address string) (string, string) {
	host, ip := "Unavailable", "Unavailable"
	if name := strings.TrimSpace(hostname); name != "" {
		labels := strings.Split(strings.TrimSuffix(name, "."), ".")
		for i, label := range labels {
			chars := []rune(label)
			if len(chars) > 2 {
				labels[i] = string(chars[:2]) + "***"
			} else {
				labels[i] = "***"
			}
		}
		host = strings.Join(labels, ".")
	}
	if addr := net.ParseIP(address); addr != nil {
		if v4 := addr.To4(); v4 != nil {
			parts := strings.Split(v4.String(), ".")
			ip = parts[0] + "." + parts[1] + ".***.***"
		} else {
			ip = strings.SplitN(addr.String(), ":", 2)[0] + ":****:****:****:****:****:****:****"
		}
	}
	return host, ip
}

func ssoBrowserChallengeKey(r *http.Request) (string, bool) {
	cookie, err := r.Cookie(adminSSOPendingCookie)
	if err != nil || len(cookie.Value) != 43 {
		return "", false
	}
	return apiSecretHash(cookie.Value), true
}

func (a *App) discardAdminSSOChallenge(w http.ResponseWriter, r *http.Request, key string) {
	a.mu.Lock()
	delete(a.ssoChallenges, key)
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name: adminSSOPendingCookie, Path: r.URL.Path, MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	})
}

func (a *App) completeAdminSSOChallenge(w http.ResponseWriter, r *http.Request, action, reference, code string) {
	key, hasCookie := ssoBrowserChallengeKey(r)
	if !hasCookie || key != reference {
		writeError(w, 401, "Start a new sign-in from the originating application.")
		return
	}
	a.mu.Lock()
	challenge, exists := a.ssoChallenges[key]
	a.mu.Unlock()
	if exists && challenge.Grant.Action != action {
		writeError(w, 401, "Start a new sign-in from the originating application.")
		return
	}
	now := time.Now()
	a.store.mu.RLock()
	factor := a.store.cfg.Admin.TwoFactor
	allowed := exists && challenge.Expires.After(now) && factor.Enabled && factor.Revision == challenge.FactorRevision &&
		a.adminSSOCredentialAllowed(challenge.Grant, now)
	a.store.mu.RUnlock()
	if !allowed {
		a.discardAdminSSOChallenge(w, r, key)
		writeError(w, 401, "Sign-in expired or is no longer authorized. Start again from the originating application.")
		return
	}
	if !a.reserveLoginAttempt(clientIP(r)) {
		a.discardAdminSSOChallenge(w, r, key)
		writeError(w, 429, "Too many authentication attempts. Try again later.")
		return
	}
	// The store atomically rejects reused authenticator codes. SSO never
	// accepts or consumes the account's one-time recovery codes.
	if err := a.verifySecondFactor(code, false); err != nil {
		if !errors.Is(err, errAuthenticationCode) {
			a.discardAdminSSOChallenge(w, r, key)
			writeError(w, 500, "Could not complete authenticator verification. Start sign-in again.")
			return
		}
		a.authenticationEvent("failed", r)
		challenge.Attempts++
		if challenge.Attempts >= adminSSOChallengeAttempts {
			a.discardAdminSSOChallenge(w, r, key)
			writeError(w, 429, "Too many incorrect codes. Start sign-in again later.")
			return
		}
		a.mu.Lock()
		a.ssoChallenges[key] = challenge
		a.mu.Unlock()
		writeJSON(w, 401, map[string]any{"error": "Enter a current, unused authenticator code.", "twoFactorRequired": true})
		return
	}
	a.clearLoginFailures(clientIP(r))
	a.discardAdminSSOChallenge(w, r, key)
	a.finishAdminSSOSignIn(w, r, action)
}

func (a *App) finishAdminSSOSignIn(w http.ResponseWriter, r *http.Request, action string) {
	token, err := randomToken(32)
	if err != nil {
		writeError(w, 500, "Could not create a session. Start sign-in again.")
		return
	}
	expires := time.Now().Add(12 * time.Hour)
	a.rememberSession(token, expires)
	// Use the regular panel cookie without creating a persistent trusted browser.
	a.forgetBrowser(w, r)
	http.SetCookie(w, &http.Cookie{Name: "litecp_session", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	http.SetCookie(w, &http.Cookie{Name: "litecp_session", Value: token, Path: "/api/", Expires: expires, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	event, method := "Administrator signed in with SSO", "API single sign-on"
	if action == whmcsAdminSSOAction {
		event, method = "WHMCS administrator signed in", "WHMCS single sign-on"
	}
	_ = a.store.AddActivity(event, "Single-use API sign-in completed", "success")
	a.recordAdminLogin(token, r, method)
	writeJSON(w, 200, map[string]bool{"ok": true})
}
