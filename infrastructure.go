package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var databaseObjectPattern = regexp.MustCompile(`^[a-zA-Z0-9_]+$`)
var backupHostKeyPattern = regexp.MustCompile(`^(?:SHA256:)?[A-Za-z0-9+/]{43}=?$`)

func (s *System) EncryptSecret(plaintext string) (string, error) {
	key, err := s.secretKey()
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), []byte("litecp-backup-v1"))
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (s *System) DecryptSecret(ciphertext string) (string, error) {
	key, err := s.secretKey()
	if err != nil {
		return "", err
	}
	sealed, err := base64.RawURLEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", errors.New("backup credential is corrupted")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(sealed) < gcm.NonceSize() {
		return "", errors.New("backup credential is corrupted")
	}
	plaintext, err := gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], []byte("litecp-backup-v1"))
	if err != nil {
		return "", errors.New("backup credential could not be decrypted")
	}
	return string(plaintext), nil
}

func (s *System) secretKey() ([]byte, error) {
	s.secretMu.Lock()
	defer s.secretMu.Unlock()

	path := filepath.Join(s.dataDir, "secret.key")
	key, err := os.ReadFile(path)
	if err == nil {
		if len(key) != 32 {
			return nil, errors.New("LiteCP secret key has an invalid length")
		}
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read secret key: %w", err)
	}
	if err := os.MkdirAll(s.dataDir, 0700); err != nil {
		return nil, err
	}
	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return os.ReadFile(path)
	}
	if err != nil {
		return nil, fmt.Errorf("create secret key: %w", err)
	}
	if _, err := file.Write(key); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return nil, err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	return key, nil
}

func validateBackupDestination(destination BackupDestination, passwordRequired bool) error {
	destination.Name = strings.TrimSpace(destination.Name)
	destination.Protocol = strings.ToLower(strings.TrimSpace(destination.Protocol))
	if destination.Name == "" || len(destination.Name) > 64 {
		return errors.New("destination name must contain 1 to 64 characters")
	}
	if destination.Protocol == backblazeProtocol {
		return validateBackblazeDestination(destination, passwordRequired)
	}
	destination.Host = strings.TrimSpace(destination.Host)
	destination.Username = strings.TrimSpace(destination.Username)
	destination.RemotePath = strings.TrimSpace(destination.RemotePath)
	if destination.Protocol != "ftp" && destination.Protocol != "ftps" && destination.Protocol != "sftp" {
		return errors.New("backup protocol must be FTP, FTPS, SFTP or Backblaze B2")
	}
	if destination.Host == "" || len(destination.Host) > 253 || strings.ContainsAny(destination.Host, "/\r\n\t ") {
		return errors.New("enter a valid backup server hostname")
	}
	if destination.Port < 1 || destination.Port > 65535 {
		return errors.New("backup server port must be between 1 and 65535")
	}
	if destination.Username == "" || len(destination.Username) > 128 || strings.ContainsAny(destination.Username, "\r\n") {
		return errors.New("enter a valid backup username")
	}
	if destination.RemotePath == "" || !strings.HasPrefix(destination.RemotePath, "/") || strings.ContainsAny(destination.RemotePath, "\r\n") {
		return errors.New("remote backup path must be an absolute path")
	}
	if passwordRequired && destination.PasswordCipher == "" {
		return errors.New("backup destination password is required")
	}
	if destination.Protocol == "sftp" && !backupHostKeyPattern.MatchString(strings.TrimSpace(destination.HostKeySHA256)) {
		return errors.New("SFTP requires the server SHA256 host-key fingerprint")
	}
	return nil
}

func (s *System) UploadBackup(ctx context.Context, destination BackupDestination, localPath string) (string, error) {
	if err := validateBackupDestination(destination, true); err != nil {
		return "", err
	}
	if destination.Protocol == backblazeProtocol {
		return s.uploadBackblazeBackup(ctx, destination, localPath)
	}
	if s.demo {
		return destination.Protocol + "://" + destination.Host + path.Join(destination.RemotePath, filepath.Base(localPath)), nil
	}
	password, err := s.DecryptSecret(destination.PasswordCipher)
	if err != nil {
		return "", err
	}
	remotePath := path.Join(destination.RemotePath, filepath.Base(localPath))
	remoteURL := (&url.URL{Scheme: destination.Protocol, Host: net.JoinHostPort(destination.Host, strconv.Itoa(destination.Port)), Path: remotePath}).String()
	if destination.Protocol == "sftp" {
		return s.uploadSFTPBackup(ctx, destination, localPath, password, remoteURL)
	}
	lines := []string{
		`fail`, `silent`, `show-error`, `connect-timeout = 20`, `retry = 2`, `ftp-create-dirs`,
		`user = "` + curlConfigEscape(destination.Username+":"+password) + `"`,
		`url = "` + curlConfigEscape(remoteURL) + `"`,
		`upload-file = "` + curlConfigEscape(localPath) + `"`,
	}
	if destination.Protocol == "ftps" {
		lines = append(lines, "ssl-reqd")
	}

	if _, err := runCommandInput(ctx, 30*time.Minute, strings.Join(lines, "\n")+"\n", "curl", "--disable", "--config", "-"); err != nil {
		return "", fmt.Errorf("local backup retained; upload to %s failed: %s", destination.Name, strings.ReplaceAll(err.Error(), password, "[redacted]"))
	}
	return remoteURL, nil
}

func curlConfigEscape(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	return strings.ReplaceAll(value, `"`, `\"`)
}

func validateDatabaseObjects(name, username string) error {
	if name == "" || len(name) > 64 || !databaseObjectPattern.MatchString(name) {
		return errors.New("database name may contain only letters, numbers and underscores and must be at most 64 characters")
	}
	if username == "" || len(username) > 32 || !databaseObjectPattern.MatchString(username) {
		return errors.New("database username may contain only letters, numbers and underscores and must be at most 32 characters")
	}
	return nil
}

func validateDatabasePassword(password string) error {
	if len(password) < 12 || len(password) > 128 || strings.ContainsRune(password, 0) {
		return errors.New("database password must contain 12 to 128 characters")
	}
	return nil
}

func (s *System) CreateManagedDatabase(ctx context.Context, name, username, password string) error {
	return s.createManagedDatabaseWithAuth(ctx, name, username, password, false)
}

func (s *System) createManagedDatabaseWithAuth(ctx context.Context, name, username, password string, legacy bool) error {
	if err := validateDatabaseObjects(name, username); err != nil {
		return err
	}
	if err := validateDatabasePassword(password); err != nil {
		return err
	}
	if s.demo {
		return nil
	}
	client := firstAvailableCommand("mysql", "mariadb")
	pattern, err := managedDatabaseGrantPattern(ctx, client, name)
	if err != nil {
		return err
	}
	args := []string{"--protocol=socket", "--user=root", "--batch", "--binary-mode"}
	account := "'" + username + "'@'localhost'"
	createUser := "CREATE USER " + account + " " + s.databaseUserIdentification(password, legacy) + ";"
	if _, err = runCommandInput(ctx, 10*time.Second, createUser, client, args...); err != nil {
		return errors.New("could not create the database user; check that the username is available and the password meets server policy")
	}
	cleanupUser := "DROP USER " + account + ";"
	createDatabase := "CREATE DATABASE `" + name + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"
	if _, err = runCommandInput(ctx, 10*time.Second, createDatabase, client, args...); err != nil {
		if _, cleanupErr := runCommandInput(context.Background(), 10*time.Second, cleanupUser, client, args...); cleanupErr != nil {
			return errors.New("database creation failed and the new database user could not be removed")
		}
		return errors.New("could not create the database; check that the schema name is available")
	}
	if _, err = runCommandInput(ctx, 10*time.Second, "GRANT ALL PRIVILEGES ON `"+pattern+"`.* TO "+account+";", client, args...); err != nil {
		_, schemaErr := runCommandInput(context.Background(), 10*time.Second, "DROP DATABASE `"+name+"`;", client, args...)
		_, userErr := runCommandInput(context.Background(), 10*time.Second, cleanupUser, client, args...)
		if schemaErr != nil || userErr != nil {
			return errors.New("database grants failed and the new database or user needs administrator cleanup")
		}
		return errors.New("could not grant isolated access to the database")
	}
	return nil
}

type databaseUserCleanupError struct{ cause error }

func (e *databaseUserCleanupError) Error() string {
	return "The database was deleted, but removing its MySQL user failed: " + e.cause.Error()
}

func (s *System) DropManagedDatabase(ctx context.Context, database ManagedDatabase) error {
	if err := validateDatabaseObjects(database.Name, database.Username); err != nil {
		return err
	}
	if s.demo {
		return nil
	}
	client := firstAvailableCommand("mysql", "mariadb")
	return dropDatabaseAndUser(ctx, database, func(ctx context.Context, query string) (string, error) {
		return runCommandInput(ctx, 30*time.Second, query, client, "--protocol=socket", "--user=root", "--batch", "--binary-mode", "--skip-column-names")
	})
}

func dropDatabaseAndUser(ctx context.Context, database ManagedDatabase, query func(context.Context, string) (string, error)) error {
	if _, err := query(ctx, fmt.Sprintf("DROP DATABASE IF EXISTS `%s`;", database.Name)); err != nil {
		// A cancelled connection may lose the server's reply after MySQL committed the drop.
		found, checkErr := query(context.WithoutCancel(ctx), fmt.Sprintf("SELECT SCHEMA_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = '%s';", database.Name))
		if checkErr != nil {
			return fmt.Errorf("could not verify whether MySQL deleted the database: %w", errors.Join(err, checkErr))
		}
		if strings.TrimSpace(found) != "" {
			return fmt.Errorf("delete database: %w", err)
		}
	}
	if _, err := query(context.WithoutCancel(ctx), fmt.Sprintf("DROP USER IF EXISTS '%s'@'localhost';", database.Username)); err != nil {
		return &databaseUserCleanupError{cause: err}
	}
	return nil
}

func (s *System) ResetDatabasePassword(ctx context.Context, database ManagedDatabase, password string) error {
	if err := validateDatabaseObjects(database.Name, database.Username); err != nil {
		return err
	}
	if err := validateDatabasePassword(password); err != nil {
		return err
	}
	if s.demo {
		return nil
	}
	sql := fmt.Sprintf("ALTER USER '%s'@'localhost' %s;", database.Username, s.databaseUserIdentification(password, database.LegacyAuth))
	client := firstAvailableCommand("mysql", "mariadb")
	if _, err := runCommandInput(ctx, 30*time.Second, sql, client, "--protocol=socket", "--user=root", "--batch", "--binary-mode"); err != nil {
		return errors.New("could not reset the database password; check the database service and password policy")
	}
	return nil
}

func escapeSQLString(value string) string {
	return strings.ReplaceAll(strings.ReplaceAll(value, `\`, `\\`), `'`, `''`)
}

func (s *System) databaseUserIdentification(password string, legacy bool) string {
	clause := "IDENTIFIED BY"
	if legacy && strings.EqualFold(s.DatabaseEngine(), "MySQL") {
		// PHP 7.3's bundled mysqlnd cannot authenticate with caching_sha2_password.
		// LiteCP's database server is bound to localhost and uses strong generated
		// passwords, so MySQL's legacy plugin is limited to local application users.
		clause = "IDENTIFIED WITH mysql_native_password BY"
	}
	return fmt.Sprintf("%s '%s'", clause, escapeSQLString(password))
}

func legacyPHPDatabaseAuth(version string) bool {
	return version == "7.3" || version == "7.4"
}

func (s *System) DatabaseEngine() string {
	if s.demo {
		return "MySQL"
	}
	for _, command := range []string{"mysql", "mariadb"} {
		path, err := exec.LookPath(command)
		if err != nil {
			continue
		}
		output, err := exec.Command(path, "--version").CombinedOutput()
		if err == nil && strings.Contains(strings.ToLower(string(output)), "mariadb") {
			return "MariaDB"
		}
	}
	return "MySQL"
}

func (s *System) databaseUnit() string {
	for _, unit := range []string{"mysql", "mysqld", "mariadb"} {
		if unitFileExists(unit) {
			return unit
		}
	}
	if s.os.ID == "ubuntu" || s.os.ID == "debian" {
		return "mysql"
	}
	return "mysqld"
}

func validateFirewallRule(rule FirewallRule) error {
	rule = normalizeFirewallRule(rule)
	if rule.Direction != "inbound" && rule.Direction != "outbound" {
		return errors.New("firewall direction must be inbound or outbound")
	}
	if rule.Action != "allow" && rule.Action != "deny" {
		return errors.New("firewall action must be allow or deny")
	}
	if rule.Port < 1 || rule.Port > 65535 {
		return errors.New("firewall port must be between 1 and 65535")
	}
	if rule.Protocol != "tcp" && rule.Protocol != "udp" {
		return errors.New("firewall protocol must be TCP or UDP")
	}
	if len(rule.Label) > 64 || strings.ContainsAny(rule.Label, "\r\n") {
		return errors.New("firewall rule label must be at most 64 characters")
	}
	if utf8.RuneCountInString(rule.Remarks) > 500 || strings.ContainsRune(rule.Remarks, '\x00') {
		return errors.New("firewall remarks must be at most 500 characters and contain no null bytes")
	}
	addresses, err := parseFirewallAddresses(firewallAddresses(rule))
	if err != nil {
		return err
	}
	if addresses[0] == "cloudflare" {
		if rule.Direction != "inbound" || rule.Action != "allow" {
			return errors.New("Cloudflare sources require an inbound allow rule")
		}
		if rule.Port == 22 || rule.Port == currentPanelPort() {
			return errors.New("Cloudflare-only access cannot be used for SSH or the LiteCP panel")
		}
		return nil
	}
	if rule.Direction == "inbound" && broadFirewallAddress(addresses) {
		for _, protected := range []int{22, 25, 80, 443, 465, 587, 993, 4321, 8443, currentPanelPort()} {
			if rule.Port == protected && rule.Protocol == "tcp" {
				return errors.New("unscoped changes to essential LiteCP ports are protected by the installer")
			}
		}
	}
	return nil
}

func (s *System) ApplyFirewallRule(ctx context.Context, rule FirewallRule, remove bool) error {
	rule = normalizeFirewallRule(rule)
	if err := validateFirewallRule(rule); err != nil {
		return err
	}
	addresses, _ := parseFirewallAddresses(firewallAddresses(rule))
	cloudflare := addresses[0] == "cloudflare"
	if rule.Direction == "inbound" && rule.Protocol == "tcp" && containsString(savedFirewallSSHPorts(s.dataDir), strconv.Itoa(rule.Port)+"/tcp") && (broadFirewallAddress(addresses) || cloudflare) {
		return errors.New("unscoped changes and Cloudflare restrictions on the configured SSH port are protected")
	}
	if cloudflare {
		return s.applyCloudflareFirewall(ctx, rule, remove)
	}
	if s.demo {
		return nil
	}
	// Keep the spelling of legacy single addresses when operating on their
	// existing host rule. New address lists are saved in canonical form.
	if fields := splitFirewallAddresses(firewallAddresses(rule)); len(fields) == 1 && addresses[0] != "any" {
		addresses[0] = fields[0]
	}
	return applyFirewallAddressRules(ctx, s.firewallBackend(), rule, addresses, remove, runFirewallCommand)
}

func ufwFirewallRuleArgs(rule FirewallRule, address string, remove bool) []string {
	action := rule.Action
	args := []string{}
	if remove {
		args = append(args, "--force", "delete")
	}
	args = append(args, action)
	if rule.Direction == "outbound" {
		args = append(args, "out", "to")
		args = append(args, address)
		args = append(args, "port", strconv.Itoa(rule.Port), "proto", rule.Protocol)
	} else if address != "any" {
		args = append(args, "from", address, "to", "any", "port", strconv.Itoa(rule.Port), "proto", rule.Protocol)
	} else {
		args = append(args, strconv.Itoa(rule.Port)+"/"+rule.Protocol)
	}
	if !remove && rule.Label != "" {
		args = append(args, "comment", "LiteCP: "+rule.Label)
	}
	return args
}

func (s *System) firewallBackend() string {
	if s.os.ID == "ubuntu" || s.os.ID == "debian" {
		return "ufw"
	}
	return "firewalld"
}

func (s *System) FirewallBackend() string {
	if s.demo {
		return "firewalld"
	}
	return s.firewallBackend()
}
