package main

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"
)

const pmaPath = "/api/phpmyadmin/"
const pmaSignonPath = pmaPath + "sign-on.php"

type hostingPMASession struct {
	siteID, databaseID, databaseName string
	cookies                          *cookiejar.Jar
}

func (a *App) hostingPHPMyAdmin(w http.ResponseWriter, r *http.Request, account *HostingAccount) {
	if !requestIsHTTPS(r) {
		writeError(w, http.StatusForbidden, "Open phpMyAdmin over HTTPS.")
		return
	}
	cookie, err := r.Cookie("litecp_session")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "Sign in again before opening the database.")
		return
	}
	if r.URL.Path == pmaSignonPath && r.Method == http.MethodPost {
		a.hostingPMASignon(w, r, account, cookie.Value)
		return
	}
	a.mu.Lock()
	active := a.sessions[cookie.Value].HostingPMA
	a.mu.Unlock()
	if active == nil || active.siteID != account.SiteID || !a.hostingPMADatabaseCurrent(active.siteID, active.databaseID, active.databaseName) {
		writeError(w, http.StatusForbidden, "Open a database from the LiteCP Databases page.")
		return
	}
	a.proxyPHPMyAdmin(w, r, active, nil)
}

func (a *App) hostingPMADatabaseCurrent(siteID, databaseID, name string) bool {
	database := a.store.DatabaseByID(databaseID)
	return database != nil && database.SiteID == siteID && database.Name == name && !systemDatabaseName(name)
}

func (a *App) hostingPMASignon(w http.ResponseWriter, r *http.Request, account *HostingAccount, sessionToken string) {
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if err := r.ParseForm(); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid database request.")
		return
	}
	database := a.hostingDatabaseByID(r, r.PostForm.Get("id"))
	if database == nil {
		writeError(w, http.StatusNotFound, "Managed database not found.")
		return
	}
	if err := a.verifyHostingDatabaseMutation(r.Context(), *database); err != nil {
		writeError(w, http.StatusConflict, "This database needs an administrator to verify its isolation before phpMyAdmin can open it.")
		return
	}
	credentials, err := a.system.pmaCredentials(r.Context(), *database, true)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Cannot prepare database access. Verify phpMyAdmin installation and MySQL availability.")
		return
	}
	credentials.Session = sessionToken
	credentials.HostingSiteID = account.SiteID
	ticket, err := newPMATicket(credentials)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Could not start database session. Try again.")
		return
	}

	defer takePMATicket(ticket)

	// Only the installed local sign-on script receives the credential ticket.
	// Hosting browsers send a database ID and never receive upstream cookies.
	form := url.Values{"ticket": {ticket}}.Encode()
	request := r.Clone(r.Context())
	request.URL.RawQuery = ""
	request.URL.ForceQuery = false
	request.Body = io.NopCloser(strings.NewReader(form))
	request.ContentLength = int64(len(form))
	request.Header.Del("Content-Length")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cookies, _ := cookiejar.New(nil)
	active := &hostingPMASession{siteID: account.SiteID, databaseID: database.ID, databaseName: database.Name, cookies: cookies}
	a.proxyPHPMyAdmin(w, request, active, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		current, ok := a.sessions[sessionToken]
		if ok && current.HostingAccountID == account.ID && current.HostingRevision == account.Revision && current.Expires.After(time.Now()) {
			current.HostingPMA = active
			a.sessions[sessionToken] = current
		}
	})
}
