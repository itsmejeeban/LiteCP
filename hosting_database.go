package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func databaseGrantPattern(name, mode string) (string, error) {
	switch strings.TrimSpace(mode) {
	case "", "partial_revokes\tOFF", "partial_revokes\t0":
		return strings.ReplaceAll(name, "_", `\_`), nil
	case "partial_revokes\tON", "partial_revokes\t1":
		return name, nil
	default:
		return "", errors.New("unrecognized database grant mode")
	}
}

func managedDatabaseGrantPattern(ctx context.Context, client, name string) (string, error) {
	mode, err := runCommandInput(ctx, 5*time.Second, "SHOW VARIABLES LIKE 'partial_revokes';", client, "--protocol=socket", "--user=root", "--batch", "--skip-column-names")
	if err != nil {
		return "", errors.New("cannot verify database grant mode")
	}
	return databaseGrantPattern(name, mode)
}

func systemDatabaseName(name string) bool {
	switch strings.ToLower(name) {
	case "mysql", "sys", "information_schema", "performance_schema":
		return true
	default:
		return false
	}
}

func (a *App) hostingDatabaseByID(r *http.Request, id string) *ManagedDatabase {
	database := a.store.DatabaseByID(id)
	if account := hostingAccountFromRequest(r); account != nil && (database == nil || database.SiteID != account.SiteID) {
		return nil
	}
	return database
}

// A managed schema and its local account must be dedicated to one website.
// The primary database is often recorded both on Site and in Databases.
func verifyHostingDatabaseRecord(site Site, db ManagedDatabase, sites []Site, databases []ManagedDatabase) error {
	if db.SiteID != site.ID || systemDatabaseName(db.Name) || validateDatabaseObjects(db.Name, db.Username) != nil {
		return errors.New("database is not an isolated managed schema for this website")
	}
	for _, other := range sites {
		if other.ID == site.ID && other.Database == db.Name && other.DBUser == db.Username {
			continue
		}
		if strings.EqualFold(other.Database, db.Name) || strings.EqualFold(other.DBUser, db.Username) {
			return errors.New("database schema or username is shared with another application")
		}
	}
	for _, other := range databases {
		if other.ID == db.ID && other.SiteID == db.SiteID && other.Name == db.Name && other.Username == db.Username {
			continue
		}
		if strings.EqualFold(other.Name, db.Name) || strings.EqualFold(other.Username, db.Username) {
			return errors.New("database schema or username is shared with another managed database")
		}
	}
	return nil
}

func (a *App) verifyHostingDatabaseMutation(ctx context.Context, db ManagedDatabase) error {
	site := a.store.SiteByID(db.SiteID)
	if site == nil {
		return errors.New("website no longer exists")
	}
	if err := verifyHostingDatabaseRecord(*site, db, a.store.Sites(), a.store.PublicState().Databases); err != nil {
		return err
	}
	return a.system.verifyHostingDatabaseGrants(ctx, db, false)
}

func (a *App) validateHostingDatabaseIsolation(ctx context.Context, site Site) error {
	databases := a.store.PublicState().Databases
	sites := a.store.Sites()
	var owned []ManagedDatabase
	primaryListed := false
	for _, db := range databases {
		if db.SiteID == site.ID {
			owned = append(owned, db)
			primaryListed = primaryListed || db.Name == site.Database && db.Username == site.DBUser
		}
	}
	if !primaryListed && (site.Database != "" || site.DBUser != "") {
		owned = append(owned, ManagedDatabase{SiteID: site.ID, Name: site.Database, Username: site.DBUser})
	}
	for _, db := range owned {
		if err := verifyHostingDatabaseRecord(site, db, sites, databases); err != nil {
			return fmt.Errorf("cannot isolate database %q: %w", db.Name, err)
		}
		if err := a.system.verifyHostingDatabaseGrants(ctx, db, true); err != nil {
			return fmt.Errorf("cannot isolate database %q: %w", db.Name, err)
		}
	}
	return nil
}

// Recognize a single schema grant and the harmless USAGE account entry. Extra
// grants, roles or delegated privileges need review before granting site access.
func classifyHostingDatabaseGrants(output, name, pattern, username string) (legacyWildcard bool, err error) {
	usage, literal, literalAll := false, false, false
	escaped := strings.ReplaceAll(name, "_", `\_`)
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		account := " TO `" + username + "`@`localhost`"
		if !strings.HasSuffix(line, account) {
			account = " TO '" + username + "'@'localhost'"
		}
		if !strings.HasSuffix(line, account) || !strings.HasPrefix(line, "GRANT ") {
			return false, errors.New("database account has an unsupported or delegated grant")
		}
		grant := strings.TrimSuffix(strings.TrimPrefix(line, "GRANT "), account)
		if grant == "USAGE ON *.*" && !usage {
			usage = true
			continue
		}
		privileges, scope, ok := strings.Cut(grant, " ON ")
		if !ok || privileges == "" {
			return false, errors.New("database account has an unsupported schema grant")
		}
		switch {
		case scope == "`"+pattern+"`.*" || (pattern == name && scope == "`"+escaped+"`.*"):
			if literal {
				return false, errors.New("database account has duplicate schema grants")
			}
			literal, literalAll = true, privileges == "ALL PRIVILEGES"
		case scope == "`"+name+"`.*":
			if legacyWildcard || privileges != "ALL PRIVILEGES" {
				return false, errors.New("database account has a nonliteral schema grant")
			}
			legacyWildcard = true
		default:
			return false, errors.New("database account has grants outside its managed schema")
		}
	}
	if !usage || (!literal && !legacyWildcard) || (literal && legacyWildcard && !literalAll) {
		return false, errors.New("database account does not have verifiable local schema privileges")
	}
	return legacyWildcard, nil
}

func (s *System) verifyHostingDatabaseGrants(ctx context.Context, db ManagedDatabase, repairLiteralGrant bool) error {
	if s.demo {
		return nil
	}
	client := firstAvailableCommand("mysql", "mariadb")
	args := []string{"--protocol=socket", "--user=root", "--batch", "--raw", "--skip-column-names", "--binary-mode"}
	pattern, err := managedDatabaseGrantPattern(ctx, client, db.Name)
	if err != nil {
		return err
	}
	if err := verifyLocalDatabaseAccount(ctx, client, db.Username, args); err != nil {
		return err
	}
	account := "'" + db.Username + "'@'localhost'"
	show := "SHOW GRANTS FOR " + account + ";"
	check := func() (bool, error) {
		grants, queryErr := runCommandInput(ctx, 5*time.Second, show, client, args...)
		if queryErr != nil {
			return false, errors.New("could not read database account privileges")
		}
		return classifyHostingDatabaseGrants(grants, db.Name, pattern, db.Username)
	}
	wildcard, err := check()
	if err != nil {
		return err
	}
	if wildcard && !repairLiteralGrant {
		return errors.New("database account privileges need administrator review")
	}
	definer := "'" + db.Username + "@localhost'"
	schema := "'" + db.Name + "'"
	query := "SELECT (SELECT COUNT(*) FROM information_schema.VIEWS WHERE TABLE_SCHEMA=" + schema + " AND SECURITY_TYPE <> 'INVOKER' AND BINARY DEFINER <> " + definer + ")" +
		"+ (SELECT COUNT(*) FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA=" + schema + " AND SECURITY_TYPE <> 'INVOKER' AND BINARY DEFINER <> " + definer + ")" +
		"+ (SELECT COUNT(*) FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA=" + schema + " AND BINARY DEFINER <> " + definer + ")" +
		"+ (SELECT COUNT(*) FROM information_schema.EVENTS WHERE EVENT_SCHEMA=" + schema + " AND BINARY DEFINER <> " + definer + ");"
	definers, err := runCommandInput(ctx, 10*time.Second, query, client, args...)
	if err != nil || definers != "0" {
		return errors.New("cannot verify that database objects run within the website account")
	}
	if wildcard {
		// Activate only after replacing the previous wildcard with a literal
		// grant. Add the literal first so the application keeps its access.
		statement := "GRANT ALL PRIVILEGES ON `" + pattern + "`.* TO " + account +
			"; REVOKE ALL PRIVILEGES ON `" + db.Name + "`.* FROM " + account + ";"
		if _, err = runCommandInput(ctx, 10*time.Second, statement, client, args...); err != nil {
			return errors.New("could not narrow the legacy database grant")
		}
		if wildcard, err = check(); err != nil || wildcard {
			return errors.New("could not verify the narrowed database grant")
		}
	}
	return nil
}

func verifyLocalDatabaseAccount(ctx context.Context, client, username string, args []string) error {
	roles, err := runCommandInput(ctx, 5*time.Second, "SHOW VARIABLES LIKE 'mandatory_roles';", client, args...)
	// An empty variable is trimmed to its name by runCommandInput.
	if err != nil || (roles != "" && roles != "mandatory_roles") {
		return errors.New("cannot verify that the database server has no mandatory roles")
	}
	hosts, err := runCommandInput(ctx, 5*time.Second, "SELECT Host FROM mysql.user WHERE BINARY User='"+username+"';", client, args...)
	if err != nil || hosts != "localhost" {
		return errors.New("database account is missing or has additional host entries")
	}
	return nil
}
