package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Profile documents contain portable custom rules. Host rule IDs and links
// to the installer-managed profile are assigned only by the server.
type firewallProfileRule struct {
	Direction   string `json:"direction"`
	Action      string `json:"action"`
	Port        int    `json:"port"`
	Protocol    string `json:"protocol"`
	Source      string `json:"source,omitempty"`
	Destination string `json:"destination,omitempty"`
	Label       string `json:"label,omitempty"`
	Remarks     string `json:"remarks,omitempty"`
}

type firewallProfileDocument struct {
	Version int                   `json:"version"`
	Name    string                `json:"name"`
	Rules   []firewallProfileRule `json:"rules"`
}

type firewallProfile struct {
	ID string `json:"id"`
	firewallProfileDocument
}

func portableFirewallRule(rule FirewallRule) firewallProfileRule {
	return firewallProfileRule{
		Direction: rule.Direction, Action: rule.Action, Port: rule.Port, Protocol: rule.Protocol,
		Source: rule.Source, Destination: rule.Destination, Label: rule.Label, Remarks: rule.Remarks,
	}
}

func (rule firewallProfileRule) firewallRule() FirewallRule {
	return FirewallRule{
		Direction: rule.Direction, Action: rule.Action, Port: rule.Port, Protocol: rule.Protocol,
		Source: rule.Source, Destination: rule.Destination, Label: rule.Label, Remarks: rule.Remarks,
	}
}

type firewallProfileMember struct {
	direction, action, protocol, address string
	port                                 int
}

func firewallProfileMembers(rules []FirewallRule) map[firewallProfileMember]bool {
	members := make(map[firewallProfileMember]bool)
	for _, rule := range rules {
		rule = canonicalFirewallRule(normalizeFirewallRule(rule))
		for _, address := range strings.Split(firewallAddresses(rule), ",") {
			members[firewallProfileMember{rule.Direction, rule.Action, rule.Protocol, address, rule.Port}] = true
		}
	}
	return members
}

func validateFirewallProfile(document *firewallProfileDocument) ([]FirewallRule, error) {
	if document.Version != 1 || document.Rules == nil {
		return nil, fmt.Errorf("use a version 1 LiteCP firewall profile with a rules list")
	}
	document.Name = strings.TrimSpace(document.Name)
	if document.Name == "" || utf8.RuneCountInString(document.Name) > 80 || strings.ContainsFunc(document.Name, unicode.IsControl) {
		return nil, fmt.Errorf("enter a profile name of 1 to 80 characters")
	}
	members := make(map[firewallProfileMember]bool)
	rules := make([]FirewallRule, 0, len(document.Rules))
	canonical := make([]firewallProfileRule, 0, len(document.Rules))
	for i, entry := range document.Rules {
		rule := normalizeFirewallRule(entry.firewallRule())
		if err := validateFirewallRule(rule); err != nil {
			return nil, fmt.Errorf("rule %d: %w", i+1, err)
		}
		rule = canonicalFirewallRule(rule)
		for _, address := range strings.Split(firewallAddresses(rule), ",") {
			member := firewallProfileMember{rule.Direction, rule.Action, rule.Protocol, address, rule.Port}
			if members[member] {
				return nil, fmt.Errorf("rule %d repeats an address already in this profile", i+1)
			}
			members[member] = true
		}
		rules = append(rules, rule)
		canonical = append(canonical, portableFirewallRule(rule))
	}
	document.Rules = canonical
	return rules, nil
}

func (s *Store) firewallProfileSnapshot() (profiles []firewallProfile, custom, required []FirewallRule) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	profiles = append([]firewallProfile{}, s.cfg.FirewallProfiles...)
	for _, rule := range s.cfg.FirewallRules {
		if rule.ProfileKey == "" {
			custom = append(custom, rule)
		} else {
			required = append(required, rule)
		}
	}
	return
}

func (s *Store) saveFirewallProfiles(profiles []firewallProfile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	original := s.cfg.FirewallProfiles
	s.cfg.FirewallProfiles = profiles
	if err := s.saveLocked(); err != nil {
		s.cfg.FirewallProfiles = original
		return err
	}
	return nil
}

func (s *Store) replaceCustomFirewallRules(rules []FirewallRule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	original := s.cfg.FirewallRules
	next := slices.Clone(rules)
	for _, rule := range original {
		if rule.ProfileKey != "" {
			next = append(next, rule)
		}
	}
	s.cfg.FirewallRules = next
	if err := s.saveLocked(); err != nil {
		s.cfg.FirewallRules = original
		return err
	}
	return nil
}

func (a *App) firewallProfiles(w http.ResponseWriter, r *http.Request) {
	if validExternalAPIGrant(r) {
		writeError(w, http.StatusForbidden, "Firewall profiles require an administrator panel session.")
		return
	}
	if r.Method == http.MethodGet {
		profiles, custom, _ := a.store.firewallProfileSnapshot()
		current := make([]firewallProfileRule, 0, len(custom))
		for _, rule := range custom {
			current = append(current, portableFirewallRule(normalizeFirewallRule(rule)))
		}
		writeJSON(w, http.StatusOK, map[string]any{"profiles": profiles, "current": current})
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		writeError(w, http.StatusMethodNotAllowed, "Use GET or POST.")
		return
	}
	var input struct {
		Action  string                  `json:"action"`
		ID      string                  `json:"id"`
		Profile firewallProfileDocument `json:"profile"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.firewallMu.Lock()
	defer a.firewallMu.Unlock()
	profiles, current, required := a.store.firewallProfileSnapshot()
	index := slices.IndexFunc(profiles, func(profile firewallProfile) bool { return profile.ID == input.ID })
	if (input.ID != "" || input.Action != "save") && index < 0 {
		writeError(w, http.StatusNotFound, "Firewall profile not found.")
		return
	}
	switch input.Action {
	case "save":
		if _, err := validateFirewallProfile(&input.Profile); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		for i, profile := range profiles {
			if i != index && strings.EqualFold(profile.Name, input.Profile.Name) {
				writeError(w, http.StatusConflict, "A firewall profile with this name already exists.")
				return
			}
		}
		profile := firewallProfile{ID: input.ID, firewallProfileDocument: input.Profile}
		status := http.StatusOK
		if index < 0 {
			id, err := randomToken(12)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "Could not create the firewall profile.")
				return
			}
			profile.ID = id
			profiles = append(profiles, profile)
			status = http.StatusCreated
		} else {
			profiles[index] = profile
		}
		if err := a.store.saveFirewallProfiles(profiles); err != nil {
			writeError(w, http.StatusInternalServerError, "Could not save the firewall profile.")
			return
		}
		writeJSON(w, status, profile)
	case "delete":
		if err := a.store.saveFirewallProfiles(slices.Delete(profiles, index, index+1)); err != nil {
			writeError(w, http.StatusInternalServerError, "Could not delete the saved firewall profile.")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case "apply":
		a.applySavedFirewallProfile(w, r, profiles[index], current, required)
	default:
		writeError(w, http.StatusBadRequest, "Unknown firewall profile action.")
	}
}

type firewallProfileChange struct {
	rule   FirewallRule
	remove bool
}

func firewallProfileChanges(current, next []FirewallRule) []firewallProfileChange {
	changes := make([]firewallProfileChange, 0)
	for _, side := range []struct {
		rules, other []FirewallRule
		remove       bool
	}{{current, next, true}, {next, current, false}} {
		keep := firewallProfileMembers(side.other)
		for _, rule := range side.rules {
			rule = normalizeFirewallRule(rule)
			values := strings.Split(firewallAddresses(canonicalFirewallRule(rule)), ",")
			retained := make([]string, 0, len(values))
			for _, address := range values {
				if keep[firewallProfileMember{rule.Direction, rule.Action, rule.Protocol, address, rule.Port}] {
					retained = append(retained, address)
				}
			}
			if delta := firewallRuleAddressDifference(rule, values, retained); delta != nil {
				changes = append(changes, firewallProfileChange{*delta, side.remove})
			}
		}
	}
	return changes
}

func (s *System) checkFirewallProfileAccess(ctx context.Context, changes []firewallProfileChange) error {
	protected := append(savedFirewallSSHPorts(s.dataDir), strconv.Itoa(currentPanelPort())+"/tcp")
	if data, err := os.ReadFile(filepath.Join(s.dataDir, "panel-port-pending")); err == nil {
		if fields := strings.Fields(string(data)); len(fields) == 3 {
			protected = append(protected, fields[0]+"/tcp", fields[1]+"/tcp")
		}
	}
	hasInboundTCP := slices.ContainsFunc(changes, func(change firewallProfileChange) bool {
		return change.rule.Direction == "inbound" && change.rule.Protocol == "tcp"
	})
	if hasInboundTCP && !s.demo {
		ssh, err := firewallSSHPorts(s.dataDir, func(command string, args ...string) (string, error) {
			return runFirewallCommand(ctx, 15*time.Second, command, args...)
		})
		if err != nil {
			return fmt.Errorf("cannot verify SSH access before applying this profile: %w", err)
		}
		protected = append(protected, ssh...)
	}
	for _, change := range changes {
		rule := change.rule
		if rule.Direction == "inbound" && containsString(protected, strconv.Itoa(rule.Port)+"/"+rule.Protocol) {
			return fmt.Errorf("profile would change a custom rule on protected SSH or panel port %d/%s", rule.Port, rule.Protocol)
		}
	}
	return nil
}

func applyFirewallProfileChanges(ctx context.Context, changes []firewallProfileChange, apply func(context.Context, FirewallRule, bool) error, save func() error) error {
	applied := 0
	var err error
	for _, change := range changes {
		err = apply(ctx, change.rule, change.remove)
		if err != nil {
			break
		}
		applied++
	}
	if err == nil {
		err = save()
	}
	if err == nil {
		return nil
	}
	recovery, cancel := context.WithTimeout(context.Background(), firewallListTimeout(applied))
	defer cancel()
	var rollbackErr error
	for i := applied - 1; i >= 0; i-- {
		change := changes[i]
		rollbackErr = errors.Join(rollbackErr, apply(recovery, change.rule, !change.remove))
	}
	if rollbackErr != nil {
		return fmt.Errorf("profile could not be applied (%v); rollback was incomplete (%v). Check the host firewall.", err, rollbackErr)
	}
	return fmt.Errorf("profile could not be applied: %w", err)
}

func (a *App) applySavedFirewallProfile(w http.ResponseWriter, r *http.Request, profile firewallProfile, current, required []FirewallRule) {
	next, err := validateFirewallProfile(&profile.firewallProfileDocument)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	requiredMembers := firewallProfileMembers(required)
	for member := range firewallProfileMembers(next) {
		if requiredMembers[member] {
			writeError(w, http.StatusConflict, "This profile duplicates a Cloudflare guard owned by a required-port rule.")
			return
		}
	}
	byRule := make(map[FirewallRule]FirewallRule, len(current))
	for _, rule := range current {
		key := canonicalFirewallRule(normalizeFirewallRule(rule))
		key.ID, key.CreatedAt = "", time.Time{}
		byRule[key] = rule
	}
	for i, rule := range next {
		if existing, ok := byRule[rule]; ok {
			next[i] = existing
			continue
		}
		id, err := randomToken(8)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Could not allocate firewall rule IDs.")
			return
		}
		next[i].ID, next[i].CreatedAt = id, time.Now().UTC()
	}
	changes := firewallProfileChanges(current, next)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), firewallListTimeout(len(changes)))
	defer cancel()
	if err := a.system.checkFirewallProfileAccess(ctx, changes); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err := applyFirewallProfileChanges(ctx, changes, a.system.ApplyFirewallRule, func() error {
		return a.store.replaceCustomFirewallRules(next)
	}); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	a.store.AddActivity("Firewall profile applied", profile.Name, "warning")
	writeJSON(w, http.StatusOK, map[string]int{"rules": len(next)})
}
