package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type pmaLaunch struct {
	HostingSiteID string    `json:"-"`
	DatabaseID    string    `json:"-"`
	Username      string    `json:"username"`
	Password      string    `json:"password"`
	Database      string    `json:"database"`
	Session       string    `json:"-"`
	Expires       time.Time `json:"-"`
}

var pmaTicketMu sync.Mutex
var pmaTickets = map[string]pmaLaunch{}

func (a *App) databaseAdminLaunch(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID string `json:"id"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	database := a.store.DatabaseByID(input.ID)
	if database == nil {
		writeError(w, 404, "Managed database not found.")
		return
	}
	if a.system.demo {
		writeError(w, 400, "Automatic database access requires the installed server.")
		return
	}
	sessionToken, err := a.webmailSession(w, r)
	if err != nil {
		writeError(w, 401, "Sign in again before opening the database.")
		return
	}
	credentials, err := a.system.pmaCredentials(r.Context(), *database, false)
	if err != nil {
		writeError(w, 502, "Cannot prepare database access. Verify phpMyAdmin installation and MySQL availability.")
		return
	}
	credentials.Session = sessionToken
	token, err := newPMATicket(credentials)
	if errors.Is(err, errTooManyPMATickets) {
		writeError(w, http.StatusTooManyRequests, "Too many pending database sessions.")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not start database session.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"ticket": token})
}

var errTooManyPMATickets = errors.New("too many pending database sessions")

func newPMATicket(credentials pmaLaunch) (string, error) {
	token, err := randomToken(32)
	if err != nil {
		return "", err
	}
	now := time.Now()
	credentials.Expires = now.Add(30 * time.Second)
	pmaTicketMu.Lock()
	defer pmaTicketMu.Unlock()
	for key, value := range pmaTickets {
		if !value.Expires.After(now) {
			delete(pmaTickets, key)
		}
	}
	if len(pmaTickets) >= 100 {
		return "", errTooManyPMATickets
	}
	pmaTickets[token] = credentials
	return token, nil
}

func takePMATicket(token string) (pmaLaunch, bool) {
	pmaTicketMu.Lock()
	defer pmaTicketMu.Unlock()
	launch, ok := pmaTickets[token]
	delete(pmaTickets, token)
	return launch, ok
}

func (s *System) pmaCredentials(ctx context.Context, database ManagedDatabase, hosting bool) (pmaLaunch, error) {
	var result pmaLaunch
	if err := validateDatabaseObjects(database.Name, database.Username); err != nil {
		return result, err
	}
	identity := database.ID + ":" + database.Name
	if hosting {
		identity += ":hosting"
	}
	digest := sha256.Sum256([]byte(identity))
	result.Username = "lpma_" + hex.EncodeToString(digest[:])[:24]
	result.Database = database.Name
	result.DatabaseID = database.ID
	root := filepath.Join(s.dataDir, "phpmyadmin-credentials")
	if err := os.MkdirAll(root, 0700); err != nil {
		return result, err
	}
	file := filepath.Join(root, hex.EncodeToString(digest[:])+".json")
	var saved struct {
		Cipher string `json:"cipher"`
	}
	content, err := os.ReadFile(file)
	if err == nil {
		if err = json.Unmarshal(content, &saved); err != nil {
			return result, err
		}
		result.Password, err = s.DecryptSecret(saved.Cipher)
		if err != nil {
			return result, err
		}
	} else if os.IsNotExist(err) {
		result.Password, err = randomToken(32)
		if err != nil {
			return result, err
		}
		saved.Cipher, err = s.EncryptSecret(result.Password)
		if err != nil {
			return result, err
		}
		content, _ = json.Marshal(saved)
		if err = writeAtomic(file, content, 0600); err != nil {
			return result, err
		}
	} else {
		return result, err
	}
	// The internal account has access to this one managed database, with no
	// global privileges or GRANT OPTION. Application passwords are unchanged.
	client := firstAvailableCommand("mysql", "mariadb")
	pattern, err := managedDatabaseGrantPattern(ctx, client, database.Name)
	if err != nil {
		return result, err
	}
	account := "'" + result.Username + "'@'localhost'"
	privileges := "ALL PRIVILEGES"
	if hosting {
		// Preserve application-owned SQL definers. Creating objects with a
		// different definer would break the hosting database isolation checks.
		privileges = "SELECT, INSERT, UPDATE, DELETE, CREATE, DROP, REFERENCES, INDEX, ALTER, CREATE TEMPORARY TABLES, LOCK TABLES, SHOW VIEW"
	}
	args := []string{"--protocol=socket", "--user=root", "--batch", "--raw", "--skip-column-names", "--binary-mode"}
	sql := fmt.Sprintf("CREATE USER IF NOT EXISTS %s %s; GRANT %s ON %s.* TO %s;", account, s.databaseUserIdentification(result.Password, false), privileges, "`"+pattern+"`", account)
	if _, err = runCommandInput(ctx, 20*time.Second, sql, client, args...); err != nil || !hosting {
		return result, err
	}
	if err = verifyLocalDatabaseAccount(ctx, client, result.Username, args); err != nil {
		return result, err
	}
	grants, err := runCommandInput(ctx, 5*time.Second, "SHOW GRANTS FOR "+account+";", client, args...)
	if err != nil {
		return result, err
	}
	wildcard, err := classifyHostingDatabaseGrants(grants, database.Name, pattern, result.Username)
	if err == nil && wildcard {
		err = errors.New("phpMyAdmin database scope needs administrator review")
	}
	return result, err
}

func (a *App) consumePMATicket(w http.ResponseWriter, r *http.Request) {
	if !localSignonRequest(r) {
		writeError(w, 403, "Internal access only.")
		return
	}
	var input struct {
		Ticket string `json:"ticket"`
	}
	if err := decodeJSONWithLimit(r, &input, 1024); err != nil {
		writeError(w, 400, "Invalid launch ticket.")
		return
	}
	launch, ok := takePMATicket(input.Ticket)
	if !ok || !launch.Expires.After(time.Now()) || !a.pmaLaunchAllowed(launch) {
		writeError(w, 403, "Database launch expired. Open the database again from LiteCP.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, launch)
}

func (a *App) pmaLaunchAllowed(launch pmaLaunch) bool {
	if launch.HostingSiteID == "" {
		return a.validSession(launch.Session) && a.store.DatabaseByID(launch.DatabaseID) != nil
	}
	account := a.hostingSession(launch.Session)
	return account != nil && account.SiteID == launch.HostingSiteID &&
		a.hostingPMADatabaseCurrent(account.SiteID, launch.DatabaseID, launch.Database)
}
