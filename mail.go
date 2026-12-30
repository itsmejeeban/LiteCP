package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/mail"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var mailboxLocalPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9._+\-]{0,62}[a-z0-9])?$`)

type mailFileSpec struct {
	name    string
	content string
	mode    os.FileMode
}

type mailFileSnapshot struct {
	path    string
	content []byte
	mode    os.FileMode
	exists  bool
}

func snapshotMailFiles(paths []string) ([]mailFileSnapshot, error) {
	result := make([]mailFileSnapshot, 0, len(paths))
	for _, path := range paths {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			result = append(result, mailFileSnapshot{path: path})
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("mail configuration path is not a regular file: %s", path)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		result = append(result, mailFileSnapshot{path: path, content: content, mode: info.Mode().Perm(), exists: true})
	}
	return result, nil
}

func restoreMailFiles(snapshots []mailFileSnapshot) error {
	errorsFound := []string{}
	for _, snapshot := range snapshots {
		var err error
		if snapshot.exists {
			err = writeAtomic(snapshot.path, snapshot.content, snapshot.mode)
		} else {
			err = os.Remove(snapshot.path)
			if errors.Is(err, os.ErrNotExist) {
				err = nil
			}
		}
		if err != nil {
			errorsFound = append(errorsFound, snapshot.path+": "+err.Error())
		}
	}
	if len(errorsFound) > 0 {
		return errors.New(strings.Join(errorsFound, "; "))
	}
	return nil
}

func validateMailDomain(domain string) error {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if len(domain) > 253 || !domainPattern.MatchString(domain) {
		return errors.New("enter a valid mail domain")
	}
	return nil
}

func validateMailboxAddress(address, domain string) error {
	address = strings.ToLower(strings.TrimSpace(address))
	domain = strings.ToLower(strings.TrimSpace(domain))
	if err := validateMailDomain(domain); err != nil {
		return err
	}
	parts := strings.Split(address, "@")
	if len(parts) != 2 || parts[1] != domain || !mailboxLocalPattern.MatchString(parts[0]) {
		return errors.New("enter a valid mailbox address for the selected domain")
	}
	return nil
}

func validateAliasAddress(source, destination string) error {
	if strings.Contains(destination, "*") {
		return errors.New("enter a single destination address without a wildcard")
	}
	return validateMailRoute(source, destination)
}

// Older versions accepted literal asterisks in exact forwards' destinations.
// Keep those routes working on a rebuild, but never allow them on a catch-all.
func validateMailRoute(source, destination string) error {
	local, domain, ok := strings.Cut(strings.ToLower(strings.TrimSpace(source)), "@")
	if !ok || (local != "*" && !mailboxLocalPattern.MatchString(local)) || domain != strings.TrimSpace(domain) || validateMailDomain(domain) != nil {
		return errors.New("enter a valid alias source address or *@example.com for a catch-all")
	}
	destination = strings.TrimSpace(destination)
	parsed, err := mail.ParseAddress(destination)
	if err != nil || parsed.Address != destination || strings.ContainsAny(destination, "\r\n\t ") || (local == "*" && strings.Contains(destination, "*")) {
		return errors.New("enter a valid alias destination address")
	}
	return nil
}

var errCatchAllLoop = errors.New("this change would create a catch-all forwarding loop. Point the catch-all to an existing mailbox or an address that delivers elsewhere")
var errMailboxCopyLoop = errors.New("this forward would send mail back to the source mailbox. Choose a different destination")
var errMailboxCopySource = errors.New("choose an existing mailbox as the source to keep a copy in the inbox")
var errMailboxNeedsCopy = errors.New("this address already has a mailbox. In Email Forward, select “Keep a copy in the inbox” to forward new messages")

// Postfix consults virtual_alias_maps before mailbox delivery. A domain
// fallback therefore needs explicit self-mappings for that domain's mailboxes.
// These entries exist only in the compiled routing data, never in panel state.
func postfixAliasMap(domains []MailDomain, mailboxes []Mailbox, aliases []MailAlias) (string, error) {
	hosted := make(map[string]bool, len(domains))
	for _, domain := range domains {
		hosted[strings.ToLower(domain.Domain)] = true
	}
	inboxes := make(map[string]bool, len(mailboxes))
	for _, box := range mailboxes {
		if err := validateMailboxAddress(box.Address, box.Domain); err != nil {
			return "", err
		}
		inboxes[strings.ToLower(strings.TrimSpace(box.Address))] = true
	}
	routes := make(map[string]string, len(aliases))
	var catchAlls, copies []string
	for _, alias := range aliases {
		if err := validateMailRoute(alias.Source, alias.Destination); err != nil {
			return "", err
		}
		key := strings.ToLower(strings.TrimSpace(alias.Source))
		if alias.KeepCopy {
			_, domain, _ := strings.Cut(key, "@")
			if !hosted[domain] || !inboxes[key] {
				return "", errMailboxCopySource
			}
			if strings.EqualFold(key, strings.TrimSpace(alias.Destination)) {
				return "", errMailboxCopyLoop
			}
			copies = append(copies, key)
		} else if inboxes[key] {
			return "", errMailboxNeedsCopy
		}
		if strings.HasPrefix(key, "*@") {
			if !hosted[key[2:]] {
				return "", errors.New("the catch-all source domain is not hosted by LiteCP")
			}
			key = key[1:] // Postfix uses @domain, while the panel stores *@domain.
			catchAlls = append(catchAlls, key)
		}
		if _, exists := routes[key]; exists {
			return "", errors.New("duplicate mail forward source")
		}
		routes[key] = strings.TrimSpace(alias.Destination)
	}
	for address := range inboxes {
		_, domain, _ := strings.Cut(address, "@")
		if routes["@"+domain] != "" && routes[address] == "" {
			routes[address] = address
		}
	}
	if err := checkForwardRoutes(routes, catchAlls, errCatchAllLoop); err != nil {
		return "", err
	}
	if err := checkForwardRoutes(routes, copies, errMailboxCopyLoop); err != nil {
		return "", err
	}
	// Only the forwarding branch can loop. Add the terminal self-recipient
	// after validation so Postfix also delivers to the original mailbox.
	for _, address := range copies {
		routes[address] = address + ", " + routes[address]
	}
	keys := make([]string, 0, len(routes))
	for key := range routes {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var result strings.Builder
	for _, key := range keys {
		result.WriteString(key + " " + routes[key] + "\n")
	}
	return result.String(), nil
}

// Follow exact aliases before domain fallbacks, including across hosted
// domains. Recheck on every sync so removing a target cannot introduce a loop.
func checkForwardRoutes(routes map[string]string, sources []string, loopErr error) error {
	visited := make(map[string]string)
	for _, start := range sources {
		for key := start; routes[key] != ""; {
			if previous, seen := visited[key]; seen {
				if previous == start {
					return loopErr
				}
				break // A previous walk already verified this route.
			}
			visited[key] = start
			target := strings.ToLower(routes[key])
			if target == key {
				break // Self-maps stop Postfix's recursive alias expansion.
			}
			key = target
			if _, exact := routes[key]; !exact {
				_, domain, _ := strings.Cut(target, "@")
				key = "@" + domain
			}
		}
	}
	return nil
}

func (s *System) HashMailboxPassword(ctx context.Context, password string) (string, error) {
	if len(password) < 12 || len(password) > 128 || strings.ContainsRune(password, 0) {
		return "", errors.New("mailbox password must contain 12 to 128 characters")
	}
	if s.demo {
		return "{SHA512-CRYPT}$6$litecp-demo", nil
	}
	commandCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	command := exec.CommandContext(commandCtx, "doveadm", "pw", "-s", "SHA512-CRYPT")
	command.Stdin = strings.NewReader(password + "\n" + password + "\n")
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return "", fmt.Errorf("hash mailbox password: %s", message)
	}
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "{SHA512-CRYPT}") {
			return line, nil
		}
	}
	return "", errors.New("Dovecot did not return a password hash")
}

// Imported default cPanel inboxes can receive mail before a password is set.
const lockedMailboxPasswordHash = "{CRYPT}*"

func (s *System) SyncMailConfig(ctx context.Context, domains []MailDomain, mailboxes []Mailbox, aliases []MailAlias) error {
	aliasMap, err := postfixAliasMap(domains, mailboxes, aliases)
	if err != nil {
		return err
	}
	if s.demo {
		return nil
	}
	if _, err := exec.LookPath("postmap"); err != nil {
		return errors.New("email hosting is not installed; rerun the LiteCP installer")
	}
	if _, err := exec.LookPath("doveadm"); err != nil {
		return errors.New("Dovecot is not installed; rerun the LiteCP installer")
	}
	mapType, err := s.mailMapType(ctx)
	if err != nil {
		return err
	}
	mailDir := "/etc/litecp/mail"
	if err := os.MkdirAll(mailDir, 0750); err != nil {
		return fmt.Errorf("create mail configuration directory: %w", err)
	}
	// Sorting must not mutate caller-owned slices: handlers retain the original
	// ordering for durable-state rollback if a later save fails.
	domains = append([]MailDomain{}, domains...)
	mailboxes = append([]Mailbox{}, mailboxes...)
	sort.Slice(domains, func(i, j int) bool { return domains[i].Domain < domains[j].Domain })
	sort.Slice(mailboxes, func(i, j int) bool { return mailboxes[i].Address < mailboxes[j].Address })
	var domainMap, mailboxMap, passwordFile, senderMap strings.Builder
	for _, domain := range domains {
		if err := validateMailDomain(domain.Domain); err != nil {
			return err
		}
		domainMap.WriteString(domain.Domain + " OK\n")
	}
	for _, mailbox := range mailboxes {
		if mailbox.PasswordHash != lockedMailboxPasswordHash && !strings.HasPrefix(mailbox.PasswordHash, "{SHA512-CRYPT}") {
			return fmt.Errorf("mailbox %s has an invalid password hash", mailbox.Address)
		}
		mailboxMap.WriteString(mailbox.Address + " OK\n")
		senderMap.WriteString(mailbox.Address + " " + mailbox.Address + "\n")
		passwordFile.WriteString(fmt.Sprintf("%s:%s::::::userdb_quota_rule=*:storage=%dM\n", mailbox.Address, mailbox.PasswordHash, mailbox.QuotaMB))
		parts := strings.Split(mailbox.Address, "@")
		domainRoot := filepath.Join("/var/vmail", mailbox.Domain)
		mailboxRoot := filepath.Join(domainRoot, parts[0])
		mailRoot := filepath.Join(mailboxRoot, "Maildir")
		ownedPaths := []string{domainRoot, mailboxRoot, mailRoot}
		for _, folder := range []string{"cur", "new", "tmp"} {
			folderPath := filepath.Join(mailRoot, folder)
			if err := os.MkdirAll(folderPath, 0700); err != nil {
				return fmt.Errorf("create mailbox: %w", err)
			}
			ownedPaths = append(ownedPaths, folderPath)
		}
		for _, ownedPath := range ownedPaths {
			if err := chownWebTree(ownedPath, "vmail"); err != nil {
				return err
			}
		}
	}
	files := []mailFileSpec{
		{"domains", domainMap.String(), 0644},
		{"mailboxes", mailboxMap.String(), 0644},
		{"aliases", aliasMap, 0644},
		{"senders", senderMap.String(), 0644},
		{"users", passwordFile.String(), 0600},
	}
	staging, err := os.MkdirTemp(mailDir, ".litecp-mail-sync-")
	if err != nil {
		return fmt.Errorf("create mail configuration staging: %w", err)
	}
	defer os.RemoveAll(staging)
	for _, file := range files {
		if err := writeAtomic(filepath.Join(staging, file.name), []byte(file.content), file.mode); err != nil {
			return fmt.Errorf("write mail %s: %w", file.name, err)
		}
	}
	if err := chownWebTree(filepath.Join(staging, "users"), "dovecot"); err != nil {
		return fmt.Errorf("secure mailbox password file: %w", err)
	}
	for _, name := range []string{"domains", "mailboxes", "aliases", "senders"} {
		if _, err := runCommand(ctx, 20*time.Second, "postmap", mapType+":"+filepath.Join(staging, name)); err != nil {
			return err
		}
	}
	mapSuffix := ".db"
	if mapType == "lmdb" {
		mapSuffix = ".lmdb"
	}
	commitNames := []string{"domains", "mailboxes", "aliases", "senders", "users"}
	for _, name := range []string{"domains", "mailboxes", "aliases", "senders"} {
		commitNames = append(commitNames, name+mapSuffix)
	}
	snapshotPaths := make([]string, 0, len(commitNames)+2)
	for _, name := range commitNames {
		snapshotPaths = append(snapshotPaths, filepath.Join(mailDir, name))
	}
	snapshotPaths = append(snapshotPaths, filepath.Join(mailDir, "KeyTable"), filepath.Join(mailDir, "SigningTable"))
	snapshots, err := snapshotMailFiles(snapshotPaths)
	if err != nil {
		return fmt.Errorf("snapshot mail configuration: %w", err)
	}
	rollback := func(cause error) error {
		restoreErr := restoreMailFiles(snapshots)
		if _, statErr := os.Stat(filepath.Join(mailDir, "users")); statErr == nil {
			if ownerErr := chownWebTree(filepath.Join(mailDir, "users"), "dovecot"); ownerErr != nil && restoreErr == nil {
				restoreErr = ownerErr
			}
		}
		units := append([]string{}, s.mailUnits()...)
		for _, optionalUnit := range []string{"opendkim", "rspamd"} {
			if unitFileExists(optionalUnit) {
				units = append(units, optionalUnit)
			}
		}
		if !s.mailHostingDisabled() {
			for _, unit := range units {
				if _, reloadErr := runCommand(context.Background(), 30*time.Second, "systemctl", "reload-or-restart", unit); reloadErr != nil && restoreErr == nil {
					restoreErr = reloadErr
				}
			}
		}
		if restoreErr != nil {
			return fmt.Errorf("%v; mail configuration rollback failed: %v", cause, restoreErr)
		}
		return cause
	}
	for _, name := range commitNames {
		source := filepath.Join(staging, name)
		content, readErr := os.ReadFile(source)
		if readErr != nil {
			return rollback(fmt.Errorf("read staged mail %s: %w", name, readErr))
		}
		mode := os.FileMode(0644)
		if name == "users" {
			mode = 0600
		}
		if err := writeAtomic(filepath.Join(mailDir, name), content, mode); err != nil {
			return rollback(fmt.Errorf("activate mail %s: %w", name, err))
		}
	}
	if err := chownWebTree(filepath.Join(mailDir, "users"), "dovecot"); err != nil {
		return rollback(fmt.Errorf("secure active mailbox password file: %w", err))
	}
	if err := s.syncDKIM(ctx, domains); err != nil {
		return rollback(err)
	}
	if !s.mailHostingDisabled() {
		for _, unit := range s.mailUnits() {
			if _, err := runCommand(ctx, 30*time.Second, "systemctl", "reload-or-restart", unit); err != nil {
				return rollback(err)
			}
		}
	}
	return nil
}

func (s *System) mailMapType(ctx context.Context) (string, error) {
	if s.demo {
		return "hash", nil
	}
	output, err := runCommand(ctx, 10*time.Second, "postconf", "-m")
	if err != nil {
		return "", fmt.Errorf("detect Postfix map support: %w", err)
	}
	available := strings.Fields(strings.ToLower(output))
	for _, preferred := range []string{"hash", "lmdb"} {
		for _, candidate := range available {
			if candidate == preferred {
				return preferred, nil
			}
		}
	}
	return "", errors.New("Postfix provides neither hash nor LMDB lookup maps")
}

func (s *System) mailUnits() []string {
	units := make([]string, 0, 2)
	for _, unit := range []string{"postfix", "dovecot"} {
		if s.demo || unitFileExists(unit) {
			units = append(units, unit)
		}
	}
	return units
}

func (s *System) mailStackState(ctx context.Context) string {
	units := s.mailUnits()
	if len(units) < 2 {
		return "not installed"
	}
	for _, unit := range []string{"opendkim", "rspamd"} {
		if unitFileExists(unit) {
			units = append(units, unit)
		}
	}
	states := make([]string, 0, len(units))
	for _, unit := range units {
		states = append(states, s.serviceState(ctx, unit))
	}
	if state := aggregateServiceStates(states); state != "running" {
		return state
	}
	if !probeTCP("127.0.0.1:25") || !probeTCP("127.0.0.1:143") {
		return "degraded"
	}
	return "running"
}
