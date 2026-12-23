package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

const hostingSessionPrefix = "hosting-"

type hostingAccountContextKey struct{}

type HostingAccount struct {
	ID           string    `json:"id"`
	SiteID       string    `json:"siteId"`
	Username     string    `json:"username"`
	Enabled      bool      `json:"enabled"`
	CreatedAt    time.Time `json:"createdAt"`
	PasswordHash string    `json:"passwordHash"`
	Revision     string    `json:"revision"`
}

type hostingAccountSummary struct {
	ID        string    `json:"id"`
	SiteID    string    `json:"siteId"`
	Domain    string    `json:"domain"`
	Username  string    `json:"username"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"createdAt"`
}

var hostingUsernamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{3,48}$`)
var panelServerNames = regexp.MustCompile(`(?m)^\s*server_name\s+([^;\r\n]+);`)

func hostingHostname(host string) string {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
}

func (a *App) hostingPanelHostnameConflict(requestHost, domain string) bool {
	domain = hostingHostname(domain)
	for _, name := range a.hostingPanelHostnames(requestHost) {
		if name == domain || strings.HasPrefix(name, "*.") && strings.HasSuffix(domain, name[1:]) {
			return true
		}
	}
	return false
}

func (a *App) hostingPanelHostnames(requestHost string) []string {
	serverHost, _ := os.Hostname()
	names := []string{hostingHostname(requestHost), hostingHostname(serverHost)}
	if a.system.demo {
		return names
	}
	for _, file := range []string{"/etc/nginx/sites-available/litecp-panel.conf", "/etc/nginx/conf.d/litecp-panel.conf"} {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		for _, directive := range panelServerNames.FindAllSubmatch(data, -1) {
			for _, name := range strings.Fields(string(directive[1])) {
				names = append(names, hostingHostname(name))
			}
		}
	}
	return names
}

func (a *App) isDelegatedHostingHostname(host string) bool {
	if a == nil || a.store == nil || a.system == nil {
		return false
	}
	site := a.store.SiteByDomain(hostingHostname(host))
	if site == nil {
		return false
	}
	if a.system.hasHostingBoundary(*site) {
		return true
	}
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	for _, account := range a.store.cfg.HostingAccounts {
		if account.SiteID == site.ID {
			return true
		}
	}
	return false
}

func hostingAccountFromRequest(r *http.Request) *HostingAccount {
	account, _ := r.Context().Value(hostingAccountContextKey{}).(*HostingAccount)
	return account
}

func (a *App) hostingSiteForRequest(r *http.Request, id string) *Site {
	if account := hostingAccountFromRequest(r); account != nil && account.SiteID != id {
		return nil
	}
	return a.store.SiteByID(id)
}

func (a *App) hostingFileSite(r *http.Request, id string) *Site {
	site := a.hostingSiteForRequest(r, id)
	if site != nil && hostingAccountFromRequest(r) != nil {
		site.hostingPublicFiles = true
	}
	return site
}

func (s *Store) checkHostingPassword(username, password string) (*HostingAccount, bool) {
	s.mu.RLock()
	var account *HostingAccount
	for _, candidate := range s.cfg.HostingAccounts {
		if strings.EqualFold(candidate.Username, username) {
			account = &candidate
			break
		}
	}
	s.mu.RUnlock()
	if account == nil {
		return nil, false
	}
	if !verifyPassword(account.PasswordHash, password) || !account.Enabled {
		return nil, true
	}
	return account, true
}

func (a *App) hostingSession(token string) *HostingAccount {
	a.mu.Lock()
	current := a.sessions[token]
	a.mu.Unlock()
	if current.HostingAccountID == "" || !current.Expires.After(time.Now()) {
		return nil
	}
	a.store.mu.RLock()
	var account *HostingAccount
	for _, candidate := range a.store.cfg.HostingAccounts {
		if candidate.ID == current.HostingAccountID && candidate.Enabled && candidate.Revision == current.HostingRevision {
			account = &candidate
			break
		}
	}
	a.store.mu.RUnlock()
	if account == nil || a.hostingAccountAccessIssue(account) != "" {
		return nil
	}
	return account
}

func (a *App) hostingAccountAccessIssue(account *HostingAccount) string {
	site := a.store.SiteByID(account.SiteID)
	if site == nil {
		return "assigned website is missing"
	}
	if !hostingRuntimeExclusive(*site, a.store.Sites()) {
		return "assigned website shares storage or a runtime identity"
	}
	return a.system.hostingAccountRuntimeIssue(*site)
}

// Hosting sessions have an independent, default-deny route list. Each
// resource handler also resolves its selector against the assigned site's ID.
func hostingRouteAllowed(method, route string) bool {
	if strings.HasPrefix(route, pmaPath) {
		return method == http.MethodGet || method == http.MethodHead || method == http.MethodPost
	}
	switch method {
	case http.MethodGet:
		switch route {
		case "/api/state", "/api/sites/traffic", "/api/sites/sizes", "/api/databases/sizes", "/api/files",
			"/api/files/search", "/api/files/content", "/api/files/encodings", "/api/files/home",
			"/api/files/download", "/api/files/download-selected", "/api/files/trash",
			"/api/application-hosting", "/api/sites/dns", "/api/sites/redis", "/api/sites/php-settings",
			"/api/website-cron", "/api/website-ftp", "/api/website-backups",
			"/api/hosting-terminal/capabilities", "/api/sites/php-health", phpHealthTemplatesRoute, hostingTerminalPath:
			return true
		}
	case http.MethodPost:
		switch route {
		case "/api/logout", "/api/databases", "/api/files/create", "/api/files/upload",
			"/api/files/directory", "/api/files/rename", "/api/files/transfer",
			"/api/files/archive", "/api/files/extract", "/api/files/download-selected", "/api/files/trash",
			"/api/application-hosting", "/api/sites/cron", "/api/sites/php", "/api/sites/redis", "/api/sites/ssl",
			"/api/website-cron", "/api/website-cron/run", phpHealthRunRoute, phpHealthRegisterRoute, "/api/website-ftp", "/api/website-backups", "/api/website-backups/restore", hostingTerminalPath:
			return true
		}
	case http.MethodPut:
		switch route {
		case "/api/files/content", "/api/files/permissions", "/api/databases/password", "/api/sites/dns",
			"/api/sites/redis", "/api/sites/php-settings", "/api/website-cron", "/api/website-ftp":
			return true
		}
	case http.MethodDelete:
		return route == "/api/files" || route == "/api/files/trash" || route == "/api/website-cron" || route == hostingTerminalPath ||
			route == "/api/website-ftp" || route == "/api/website-backups" || route == phpHealthRegisterRoute ||
			(strings.HasPrefix(route, "/api/databases/") && hostingDatabaseID.MatchString(strings.TrimPrefix(route, "/api/databases/")))
	}
	return false
}

var hostingDatabaseID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func (a *App) serveHostingRequest(w http.ResponseWriter, r *http.Request, token string, next http.HandlerFunc) {
	if !hostingRouteAllowed(r.Method, r.URL.Path) {
		writeError(w, http.StatusForbidden, "This operation is unavailable to hosting accounts.")
		return
	}
	mutation := r.Method != http.MethodGet && r.Method != http.MethodHead
	if mutation && !validOrigin(r) {
		writeError(w, http.StatusForbidden, "Request origin was rejected.")
		return
	}
	// Serialize shell startup with website changes, but keep PTY I/O and
	// disconnects out of the server-wide mutation lock.
	terminalIO := r.URL.Path == hostingTerminalPath && (r.Method == http.MethodDelete || r.URL.Query().Get("id") != "")
	pmaIO := strings.HasPrefix(r.URL.Path, pmaPath) && r.URL.Path != pmaSignonPath
	if mutation && r.URL.Path != "/api/logout" && !terminalIO && !pmaIO && r.URL.Path != phpHealthRunRoute {
		a.mutationMu.Lock()
		defer a.mutationMu.Unlock()
	}
	account := a.hostingSession(token)
	if account == nil {
		writeError(w, http.StatusUnauthorized, "Your hosting session has expired. Please sign in again.")
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), hostingAccountContextKey{}, account))
	a.auditOperation(w, r, next)
}

func (a *App) hostingState(w http.ResponseWriter, account *HostingAccount) {
	site := a.store.SiteByID(account.SiteID)
	if site == nil {
		writeError(w, http.StatusUnauthorized, "This website is no longer available.")
		return
	}
	a.store.mu.RLock()
	databases := make([]ManagedDatabase, 0)
	for _, database := range a.store.cfg.Databases {
		if database.SiteID == site.ID {
			databases = append(databases, database)
		}
	}
	timezone := a.store.cfg.Settings.Timezone
	a.store.mu.RUnlock()

	publicSite := map[string]any{
		"id": site.ID, "domain": site.Domain, "appType": site.AppType, "phpVersion": site.PHPVersion,
		"ssl": site.SSL, "suspended": site.Suspended, "cron": site.Cron,
	}
	if site.Application != nil {
		publicSite["application"] = map[string]any{
			"enabled": site.Application.Enabled,
		}
	}
	versions := make([]string, 0)
	for _, version := range a.system.installedPHPVersions() {
		if !legacyPHPDatabaseAuth(version) {
			versions = append(versions, version)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"accessRole": "hosting", "version": version, "username": account.Username,
		"sites":      []map[string]any{publicSite},
		"databases":  databases,
		"technology": a.system.hostingTechnologyStack(*site, len(databases)),
		"settings":   map[string]string{"timezone": timezone},
		"system":     map[string][]string{"phpVersions": versions},
	})
}

func (a *App) hostingAccountsAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		a.store.mu.RLock()
		domains := make(map[string]string, len(a.store.cfg.Sites))
		for _, site := range a.store.cfg.Sites {
			domains[site.ID] = site.Domain
		}
		items := make([]hostingAccountSummary, 0, len(a.store.cfg.HostingAccounts))
		for _, account := range a.store.cfg.HostingAccounts {
			items = append(items, hostingAccountSummary{
				ID: account.ID, SiteID: account.SiteID, Domain: domains[account.SiteID], Username: account.Username,
				Enabled: account.Enabled, CreatedAt: account.CreatedAt,
			})
		}
		a.store.mu.RUnlock()
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		writeError(w, http.StatusMethodNotAllowed, "Use GET or POST.")
		return
	}
	var input struct {
		Action   string `json:"action"`
		ID       string `json:"id"`
		SiteID   string `json:"siteId"`
		Username string `json:"username"`
		Password string `json:"password"`
		Enabled  *bool  `json:"enabled"`
	}
	if err := decodeJSONWithLimit(r, &input, 16<<10); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid hosting account request.")
		return
	}
	if input.Action == "create" {
		a.createHostingAccount(w, r, input.SiteID, strings.TrimSpace(input.Username), input.Password)
		return
	}
	a.updateHostingAccount(w, r, input.Action, input.ID, input.Password, input.Enabled)
}

func hostingPassword(supplied string) (password, hash string, err error) {
	password = supplied
	if password == "" {
		password, err = randomToken(24)
		if err != nil {
			return "", "", err
		}
	}
	hash, err = hashPassword(password)
	return password, hash, err
}

func validHostingPasswordInput(password string) bool {
	return password == "" || (len(password) >= 12 && len(password) <= 128 && !strings.ContainsAny(password, "\x00\r\n"))
}

// Called with the store lock held.
func (s *Store) hostingUsernameTaken(username string) bool {
	if strings.EqualFold(s.cfg.Admin.Username, username) {
		return true
	}
	for _, operator := range s.cfg.Operators {
		if strings.EqualFold(operator.Username, username) {
			return true
		}
	}
	for _, account := range s.cfg.HostingAccounts {
		if strings.EqualFold(account.Username, username) {
			return true
		}
	}
	return false
}

// Called with the store lock held.
func (s *Store) hostingAccountExists(siteID, username string) bool {
	if s.hostingUsernameTaken(username) {
		return true
	}
	for _, account := range s.cfg.HostingAccounts {
		if account.SiteID == siteID {
			return true
		}
	}
	return false
}

func (a *App) prepareHostingAccess(ctx context.Context, host string, site *Site) error {
	if site == nil {
		return errors.New("Choose an existing website.")
	}
	if !hostingRuntimeEligible(*site) {
		return errors.New("Hosting accounts require a standard managed PHP website with an isolated runtime.")
	}
	if a.hostingPanelHostnameConflict(host, site.Domain) {
		return errors.New("Use a dedicated panel hostname before assigning a hosting account to this domain.")
	}
	sites := a.store.Sites()
	if !hostingRuntimeExclusive(*site, sites) {
		return errors.New("This website shares its storage or runtime identity with another website.")
	}
	if err := a.validateHostingDatabaseIsolation(ctx, *site); err != nil {
		return err
	}
	return a.system.prepareHostingAccount(ctx, *site, sites)
}

func (a *App) createHostingAccount(w http.ResponseWriter, r *http.Request, siteID, username, supplied string) {
	if !hostingUsernamePattern.MatchString(username) || !validHostingPasswordInput(supplied) {
		writeError(w, http.StatusBadRequest, "Use a username of 3–48 letters, digits, underscores or hyphens and a password of 12–128 bytes, or leave the password blank to generate one.")
		return
	}
	a.store.mu.RLock()
	conflict := a.store.hostingAccountExists(siteID, username)
	a.store.mu.RUnlock()
	if conflict {
		writeError(w, http.StatusConflict, "This username or website already has an account.")
		return
	}
	password, hash, err := hostingPassword(supplied)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not prepare hosting credentials.")
		return
	}
	id, err := randomToken(16)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not create the hosting account.")
		return
	}
	site := a.store.SiteByID(siteID)
	if err := a.prepareHostingAccess(r.Context(), r.Host, site); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	account := HostingAccount{
		ID: id, SiteID: siteID, Username: username, Enabled: true,
		CreatedAt: time.Now().UTC(), PasswordHash: hash, Revision: id,
	}
	a.store.mu.Lock()
	if a.store.hostingAccountExists(siteID, username) {
		a.store.mu.Unlock()
		writeError(w, http.StatusConflict, "This username or website already has an account.")
		return
	}
	original := a.store.cfg.HostingAccounts
	a.store.cfg.HostingAccounts = append(append([]HostingAccount{}, original...), account)
	err = a.store.saveLocked()
	if err != nil {
		a.store.cfg.HostingAccounts = original
	}
	a.store.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not save the hosting account.")
		return
	}
	_ = a.store.AddActivity("Hosting account created", site.Domain+": "+username, "success")
	writeJSON(w, http.StatusCreated, map[string]string{"username": username, "password": password})
}

func (a *App) updateHostingAccount(w http.ResponseWriter, r *http.Request, action, id, supplied string, enabled *bool) {
	if (action != "reset-password" && action != "set-enabled" && action != "remove") ||
		(action == "set-enabled" && enabled == nil) || (action == "reset-password" && !validHostingPasswordInput(supplied)) {
		writeError(w, http.StatusBadRequest, "Invalid hosting account action or password.")
		return
	}
	a.store.mu.RLock()
	var account HostingAccount
	index := -1
	for i, candidate := range a.store.cfg.HostingAccounts {
		if candidate.ID == id {
			account, index = candidate, i
			break
		}
	}
	a.store.mu.RUnlock()
	if index < 0 {
		writeError(w, http.StatusNotFound, "Hosting account not found.")
		return
	}
	password := ""
	var err error
	previousRevision := account.Revision
	account.Revision, err = randomToken(16)
	if err == nil && action == "reset-password" {
		password, account.PasswordHash, err = hostingPassword(supplied)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not update the hosting credentials.")
		return
	}
	if action == "set-enabled" {
		account.Enabled = *enabled
		if account.Enabled {
			if err := a.prepareHostingAccess(r.Context(), r.Host, a.store.SiteByID(account.SiteID)); err != nil {
				writeError(w, http.StatusConflict, err.Error())
				return
			}
		}
	}
	a.store.mu.Lock()
	original := a.store.cfg.HostingAccounts
	index = -1
	for i, current := range original {
		if current.ID == id && current.Revision == previousRevision {
			index = i
			break
		}
	}
	if index < 0 {
		a.store.mu.Unlock()
		writeError(w, http.StatusConflict, "Hosting account changed. Reload the accounts list.")
		return
	}
	next := append([]HostingAccount{}, original...)
	if action == "remove" {
		next = append(next[:index], next[index+1:]...)
	} else {
		next[index] = account
	}
	a.store.cfg.HostingAccounts = next
	err = a.store.saveLocked()
	if err != nil {
		a.store.cfg.HostingAccounts = original
	}
	a.store.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not save the hosting account.")
		return
	}
	closeHostingTerminals(func(_ string, session *hostingTerminal) bool { return session.accountID == account.ID })
	_ = a.store.AddActivity("Hosting account updated", account.Username+": "+action, "info")
	if action == "reset-password" {
		writeJSON(w, http.StatusOK, map[string]string{"username": account.Username, "password": password})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
