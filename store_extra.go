package main

import (
	"errors"
	"fmt"
	"strings"
)

var (
	errMissingManagedDatabase     = errors.New("database not found")
	errMissingDatabaseWebsite     = errors.New("website not found")
	errDatabaseAssignmentConflict = errors.New("database assignment conflicts with website or database ownership")
)

func (s *Store) AddDatabase(database ManagedDatabase) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range s.cfg.Databases {
		if item.Name == database.Name || item.Username == database.Username {
			return errors.New("a database with that name or username already exists")
		}
	}
	s.cfg.Databases = append(s.cfg.Databases, database)
	if err := s.saveLocked(); err != nil {
		s.cfg.Databases = s.cfg.Databases[:len(s.cfg.Databases)-1]
		return err
	}
	return nil
}

func (s *Store) DatabaseByID(id string) *ManagedDatabase {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, item := range s.cfg.Databases {
		if item.ID == id {
			copy := item
			return &copy
		}
	}
	return nil
}

func (s *Store) DatabaseBySiteID(siteID string) *ManagedDatabase {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, item := range s.cfg.Databases {
		if item.SiteID == siteID {
			copy := item
			return &copy
		}
	}
	return nil
}

func (s *Store) AssignDatabaseWebsite(id, siteID string) (ManagedDatabase, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	databaseIndex := -1
	for i, database := range s.cfg.Databases {
		if database.ID == id {
			databaseIndex = i
			break
		}
	}
	if databaseIndex < 0 {
		return ManagedDatabase{}, errMissingManagedDatabase
	}
	var destination Site
	if siteID != "" {
		for _, site := range s.cfg.Sites {
			if site.ID == siteID {
				destination = site
				break
			}
		}
		if destination.ID == "" {
			return ManagedDatabase{}, errMissingDatabaseWebsite
		}
	}

	previous := s.cfg.Databases[databaseIndex]
	updated := previous
	updated.SiteID, updated.Domain = destination.ID, destination.Domain
	if updated == previous {
		return updated, nil
	}

	sites := append([]Site(nil), s.cfg.Sites...)
	for i := range sites {
		// A moved primary database must leave the old site's backup and restore metadata too.
		if previous.SiteID != siteID && previous.SiteID != "" && sites[i].ID == previous.SiteID && sites[i].Database == previous.Name {
			sites[i].Database, sites[i].DBUser = "", ""
			break
		}
	}
	databases := append([]ManagedDatabase(nil), s.cfg.Databases...)
	databases[databaseIndex] = updated
	if err := verifyHostingDatabaseRecord(destination, updated, sites, databases); err != nil {
		return ManagedDatabase{}, fmt.Errorf("%w: %v", errDatabaseAssignmentConflict, err)
	}

	originalSites, originalDatabases, originalActivities := s.cfg.Sites, s.cfg.Databases, s.cfg.Activities
	s.cfg.Sites, s.cfg.Databases = sites, databases
	detail := updated.Name + " is now standalone"
	if updated.SiteID != "" {
		detail = updated.Name + " assigned to " + updated.Domain
	}
	s.appendActivityLocked("Database website updated", detail, "success")
	if err := s.saveLocked(); err != nil {
		s.cfg.Sites, s.cfg.Databases, s.cfg.Activities = originalSites, originalDatabases, originalActivities
		return ManagedDatabase{}, err
	}
	return updated, nil
}

func (s *Store) UpdateDatabase(id string, update func(*ManagedDatabase)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Databases {
		if s.cfg.Databases[i].ID == id {
			original := s.cfg.Databases[i]
			update(&s.cfg.Databases[i])
			if err := s.saveLocked(); err != nil {
				s.cfg.Databases[i] = original
				return err
			}
			return nil
		}
	}
	return errors.New("database not found")
}

func (s *Store) RemoveDatabase(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Databases {
		if s.cfg.Databases[i].ID == id {
			original := append([]ManagedDatabase{}, s.cfg.Databases...)
			originalSites := append([]Site(nil), s.cfg.Sites...)
			database := s.cfg.Databases[i]
			s.cfg.Databases = append(s.cfg.Databases[:i], s.cfg.Databases[i+1:]...)
			for j := range s.cfg.Sites {
				site := &s.cfg.Sites[j]
				if site.ID == database.SiteID && site.Database == database.Name {
					site.Database, site.DBUser = "", ""
					break
				}
			}
			if err := s.saveLocked(); err != nil {
				s.cfg.Databases = original
				s.cfg.Sites = originalSites
				return err
			}
			return nil
		}
	}
	return nil
}

func (s *Store) AddBackupDestination(destination BackupDestination) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range s.cfg.BackupDestinations {
		if strings.EqualFold(item.Name, destination.Name) {
			return errors.New("a backup destination with that name already exists")
		}
	}
	s.cfg.BackupDestinations = append(s.cfg.BackupDestinations, destination)
	if err := s.saveLocked(); err != nil {
		s.cfg.BackupDestinations = s.cfg.BackupDestinations[:len(s.cfg.BackupDestinations)-1]
		return err
	}
	return nil
}

func (s *Store) BackupDestinationByID(id string) *BackupDestination {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, item := range s.cfg.BackupDestinations {
		if item.ID == id {
			copy := item
			return &copy
		}
	}
	return nil
}

func (s *Store) RemoveBackupDestination(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.BackupDestinations {
		if s.cfg.BackupDestinations[i].ID == id {
			original := append([]BackupDestination{}, s.cfg.BackupDestinations...)
			s.cfg.BackupDestinations = append(s.cfg.BackupDestinations[:i], s.cfg.BackupDestinations[i+1:]...)
			if err := s.saveLocked(); err != nil {
				s.cfg.BackupDestinations = original
				return err
			}
			return nil
		}
	}
	return nil
}

func (s *Store) AddFirewallRule(rule FirewallRule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.FirewallRules = append(s.cfg.FirewallRules, rule)
	if err := s.saveLocked(); err != nil {
		s.cfg.FirewallRules = s.cfg.FirewallRules[:len(s.cfg.FirewallRules)-1]
		return err
	}
	return nil
}

func (s *Store) HasFirewallRule(rule FirewallRule) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rule = canonicalFirewallRule(normalizeFirewallRule(rule))
	addresses := strings.Split(firewallAddresses(rule), ",")
	requested := make(map[string]bool, len(addresses))
	for _, address := range addresses {
		requested[address] = true
	}
	for _, item := range s.cfg.FirewallRules {
		if rule.ID != "" && item.ID == rule.ID {
			continue
		}
		item = canonicalFirewallRule(normalizeFirewallRule(item))
		if item.Port == rule.Port && item.Protocol == rule.Protocol && item.Direction == rule.Direction && item.Action == rule.Action {
			for _, address := range strings.Split(firewallAddresses(item), ",") {
				if requested[address] {
					return true
				}
			}
		}
	}
	return false
}

func (s *Store) UpdateFirewallRule(id string, rule FirewallRule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.FirewallRules {
		if s.cfg.FirewallRules[i].ID == id {
			original := s.cfg.FirewallRules[i]
			rule.ID, rule.CreatedAt = original.ID, original.CreatedAt
			s.cfg.FirewallRules[i] = rule
			if err := s.saveLocked(); err != nil {
				s.cfg.FirewallRules[i] = original
				return err
			}
			return nil
		}
	}
	return errors.New("firewall rule not found")
}

func (s *Store) FirewallRuleByID(id string) *FirewallRule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, item := range s.cfg.FirewallRules {
		if item.ID == id {
			copy := item
			return &copy
		}
	}
	return nil
}

func (s *Store) RemoveFirewallRule(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.FirewallRules {
		if s.cfg.FirewallRules[i].ID == id {
			original := append([]FirewallRule{}, s.cfg.FirewallRules...)
			s.cfg.FirewallRules = append(s.cfg.FirewallRules[:i], s.cfg.FirewallRules[i+1:]...)
			if err := s.saveLocked(); err != nil {
				s.cfg.FirewallRules = original
				return err
			}
			return nil
		}
	}
	return nil
}

func (s *Store) MailConfig() ([]MailDomain, []Mailbox, []MailAlias) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]MailDomain{}, s.cfg.MailDomains...), append([]Mailbox{}, s.cfg.Mailboxes...), append([]MailAlias{}, s.cfg.MailAliases...)
}

func (s *Store) AddMailDomain(domain MailDomain) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.MailDomains = append(s.cfg.MailDomains, domain)
	if err := s.saveLocked(); err != nil {
		s.cfg.MailDomains = s.cfg.MailDomains[:len(s.cfg.MailDomains)-1]
		return err
	}
	return nil
}

func (s *Store) MailDomainByID(id string) *MailDomain {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, item := range s.cfg.MailDomains {
		if item.ID == id {
			copy := item
			return &copy
		}
	}
	return nil
}

func (s *Store) HasMailDomain(domain string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, item := range s.cfg.MailDomains {
		if item.Domain == domain {
			return true
		}
	}
	return false
}

func (s *Store) RemoveMailDomain(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	originalDomains := append([]MailDomain{}, s.cfg.MailDomains...)
	originalMailboxes := append([]Mailbox{}, s.cfg.Mailboxes...)
	originalAliases := append([]MailAlias{}, s.cfg.MailAliases...)
	domain := ""
	for i := range s.cfg.MailDomains {
		if s.cfg.MailDomains[i].ID == id {
			domain = s.cfg.MailDomains[i].Domain
			s.cfg.MailDomains = append(s.cfg.MailDomains[:i], s.cfg.MailDomains[i+1:]...)
			break
		}
	}
	if domain != "" {
		mailboxes := s.cfg.Mailboxes[:0]
		for _, item := range s.cfg.Mailboxes {
			if item.Domain != domain {
				mailboxes = append(mailboxes, item)
			}
		}
		s.cfg.Mailboxes = mailboxes
		aliases := s.cfg.MailAliases[:0]
		for _, item := range s.cfg.MailAliases {
			if !strings.HasSuffix(item.Source, "@"+domain) {
				aliases = append(aliases, item)
			}
		}
		s.cfg.MailAliases = aliases
	}
	if domain == "" {
		return nil
	}
	if err := s.saveLocked(); err != nil {
		s.cfg.MailDomains = originalDomains
		s.cfg.Mailboxes = originalMailboxes
		s.cfg.MailAliases = originalAliases
		return err
	}
	return nil
}

func (s *Store) AddMailbox(mailbox Mailbox) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.Mailboxes = append(s.cfg.Mailboxes, mailbox)
	if err := s.saveLocked(); err != nil {
		s.cfg.Mailboxes = s.cfg.Mailboxes[:len(s.cfg.Mailboxes)-1]
		return err
	}
	return nil
}

func (s *Store) MailboxByID(id string) *Mailbox {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, item := range s.cfg.Mailboxes {
		if item.ID == id {
			copy := item
			return &copy
		}
	}
	return nil
}

func (s *Store) UpdateMailbox(id string, update func(*Mailbox)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Mailboxes {
		if s.cfg.Mailboxes[i].ID == id {
			original := s.cfg.Mailboxes[i]
			update(&s.cfg.Mailboxes[i])
			if err := s.saveLocked(); err != nil {
				s.cfg.Mailboxes[i] = original
				return err
			}
			return nil
		}
	}
	return nil
}

func (s *Store) RemoveMailbox(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Mailboxes {
		if s.cfg.Mailboxes[i].ID == id {
			original := append([]Mailbox{}, s.cfg.Mailboxes...)
			s.cfg.Mailboxes = append(s.cfg.Mailboxes[:i], s.cfg.Mailboxes[i+1:]...)
			if err := s.saveLocked(); err != nil {
				s.cfg.Mailboxes = original
				return err
			}
			return nil
		}
	}
	return nil
}

func (s *Store) AddMailAlias(alias MailAlias) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.MailAliases = append(s.cfg.MailAliases, alias)
	if err := s.saveLocked(); err != nil {
		s.cfg.MailAliases = s.cfg.MailAliases[:len(s.cfg.MailAliases)-1]
		return err
	}
	return nil
}

func (s *Store) MailAliasByID(id string) *MailAlias {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, item := range s.cfg.MailAliases {
		if item.ID == id {
			copy := item
			return &copy
		}
	}
	return nil
}

func (s *Store) RemoveMailAlias(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.MailAliases {
		if s.cfg.MailAliases[i].ID == id {
			original := append([]MailAlias{}, s.cfg.MailAliases...)
			s.cfg.MailAliases = append(s.cfg.MailAliases[:i], s.cfg.MailAliases[i+1:]...)
			if err := s.saveLocked(); err != nil {
				s.cfg.MailAliases = original
				return err
			}
			return nil
		}
	}
	return nil
}

// Commit the website's first mail routing domain and mailbox together.
func (s *Store) AddMailboxWithDomain(mailbox Mailbox, domain *MailDomain) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range s.cfg.Mailboxes {
		if item.Address == mailbox.Address {
			return errors.New("mailbox already exists")
		}
	}
	originalDomains := append([]MailDomain{}, s.cfg.MailDomains...)
	originalMailboxes := append([]Mailbox{}, s.cfg.Mailboxes...)
	if domain != nil {
		for _, item := range s.cfg.MailDomains {
			if item.Domain == domain.Domain {
				return errors.New("mail domain already exists")
			}
		}
		s.cfg.MailDomains = append(s.cfg.MailDomains, *domain)
	}
	s.cfg.Mailboxes = append(s.cfg.Mailboxes, mailbox)
	if err := s.saveLocked(); err != nil {
		s.cfg.MailDomains = originalDomains
		s.cfg.Mailboxes = originalMailboxes
		return err
	}
	return nil
}

func (s *Store) UpdateBackupDestination(destination BackupDestination) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range s.cfg.BackupDestinations {
		if item.ID != destination.ID && strings.EqualFold(item.Name, destination.Name) {
			return errors.New("a backup destination with that name already exists")
		}
	}
	for i, item := range s.cfg.BackupDestinations {
		if item.ID == destination.ID {
			s.cfg.BackupDestinations[i] = destination
			if err := s.saveLocked(); err != nil {
				s.cfg.BackupDestinations[i] = item
				return err
			}
			return nil
		}
	}
	return errors.New("backup destination not found")
}

func (s *Store) UpdateMailAlias(alias MailAlias) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range s.cfg.MailAliases {
		if item.ID != alias.ID && item.Source == alias.Source {
			return errors.New("source already has a forward")
		}
	}
	for i, item := range s.cfg.MailAliases {
		if item.ID == alias.ID {
			s.cfg.MailAliases[i] = alias
			if err := s.saveLocked(); err != nil {
				s.cfg.MailAliases[i] = item
				return err
			}
			return nil
		}
	}
	return errors.New("mail forward not found")
}
