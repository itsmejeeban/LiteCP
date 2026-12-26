package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

type phpDatabaseChange struct {
	database ManagedDatabase
	password string
}

// Validate the entire request before changing any account. A scalar password
// from an older client is only meaningful for one outstanding conversion.
func (s *Store) planLegacyPHPDatabases(site Site, single string, passwords map[string]string) ([]phpDatabaseChange, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	primaryFound := site.Database == "" && site.DBUser == ""
	var changes []phpDatabaseChange
	seen := map[string]bool{}
	for _, db := range s.cfg.Databases {
		if db.SiteID != site.ID {
			continue
		}
		if db.ID == "" || seen[db.ID] || verifyHostingDatabaseRecord(site, db, s.cfg.Sites, s.cfg.Databases) != nil {
			return nil, errors.New("Review the website’s database assignments before switching to legacy PHP.")
		}
		seen[db.ID] = true
		if db.Name == site.Database && db.Username == site.DBUser {
			primaryFound = true
		}
		if !db.LegacyAuth {
			changes = append(changes, phpDatabaseChange{db, passwords[db.ID]})
		}
	}
	if !primaryFound {
		return nil, errors.New("The primary database is missing from the website’s managed database assignments.")
	}
	if single != "" && len(passwords) == 0 && len(changes) == 1 {
		changes[0].password = single
	} else if single != "" || len(passwords) != len(changes) {
		return nil, errors.New("Supply the current password for each website database requiring legacy authentication.")
	}
	for _, change := range changes {
		if err := validateDatabasePassword(change.password); err != nil {
			return nil, fmt.Errorf("Check the current password for database %s. %w", change.database.Name, err)
		}
	}
	return changes, nil
}

// Verify the supplied current password before ALTER USER. Keep the local
// client socket configuration and never put passwords on the command line.
func (s *System) verifyPHPDatabasePassword(ctx context.Context, change phpDatabaseChange) bool {
	if s.demo {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return checkPHPDatabaseAccount(change, func(args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, firstAvailableCommand("mysql", "mariadb"), args...).Output()
	})
}

func checkPHPDatabaseAccount(change phpDatabaseChange, query func(...string) ([]byte, error)) bool {
	file, err := os.CreateTemp("", ".litecp-php-switch-*.cnf")
	if err != nil {
		return false
	}
	defer os.Remove(file.Name())
	escaped := strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(change.password)
	_, err = fmt.Fprintf(file, "[client]\npassword=\"%s\"\n", escaped)
	if closeErr := file.Close(); err != nil || closeErr != nil {
		return false
	}
	db := change.database
	user, err := query("--defaults-extra-file="+file.Name(), "--user="+db.Username, "--protocol=socket",
		"--batch", "--skip-column-names", "--database="+db.Name, "--execute", "SELECT CURRENT_USER()")
	return err == nil && strings.TrimSpace(string(user)) == db.Username+"@localhost"
}

func applyPHPDatabaseChanges(ctx context.Context, changes []phpDatabaseChange, reset func(context.Context, ManagedDatabase, string) error) (func() error, error) {
	applied := 0
	rollback := func() error {
		var result error
		for applied > 0 {
			applied--
			change := changes[applied]
			if err := reset(context.Background(), change.database, change.password); err != nil {
				result = errors.Join(result, fmt.Errorf("restoring authentication failed for database %s", change.database.Name))
			}
		}
		return result
	}
	for _, change := range changes {
		db := change.database
		db.LegacyAuth = true
		if err := reset(ctx, db, change.password); err != nil {
			return nil, errors.Join(fmt.Errorf("could not enable legacy authentication for database %s", db.Name), rollback())
		}
		applied++
	}
	return rollback, nil
}

// Save the runtime and all changed authentication flags in one write.
func (s *Store) saveSitePHPVersion(site Site, version string, changes []phpDatabaseChange) error {
	if len(changes) == 0 {
		return s.UpdateSite(site.ID, func(value *Site) { value.PHPVersion = version })
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Sites {
		if s.cfg.Sites[i].ID != site.ID || s.cfg.Sites[i].PHPVersion != site.PHPVersion {
			continue
		}
		previous := s.cfg.Databases
		updated := append([]ManagedDatabase(nil), previous...)
		count := 0
		for j, db := range updated {
			if db.SiteID == site.ID && !db.LegacyAuth {
				if count >= len(changes) || db != changes[count].database {
					return errors.New("website database assignments changed")
				}
				updated[j].LegacyAuth = true
				count++
			}
		}
		if count != len(changes) {
			return errors.New("website database assignments changed")
		}
		s.cfg.Databases = updated
		s.cfg.Sites[i].PHPVersion = version
		if err := s.saveLocked(); err != nil {
			s.cfg.Databases = previous
			s.cfg.Sites[i].PHPVersion = site.PHPVersion
			return err
		}
		return nil
	}
	return errors.New("website runtime changed")
}
