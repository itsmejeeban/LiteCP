package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func sftpBatchQuote(value string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(value, `\`, `\\`), `"`, `\"`) + `"`
}

// Existing parents can reject mkdir. The caller must finish with a mandatory
// command (cd or put) so ignored mkdir errors cannot produce a false success.
func sftpCreateParents(remotePath string) string {
	var batch strings.Builder
	current := "/"
	for _, segment := range strings.Split(path.Clean(remotePath), "/") {
		if segment == "" {
			continue
		}
		current = path.Join(current, segment)
		batch.WriteString("-mkdir " + sftpBatchQuote(current) + "\n")
	}
	return batch.String()
}

func (s *System) uploadSFTPBackup(ctx context.Context, destination BackupDestination, localPath, password, remoteURL string) (string, error) {
	batch := sftpCreateParents(destination.RemotePath)
	batch += "put " + sftpBatchQuote(localPath) + " " + sftpBatchQuote(path.Join(destination.RemotePath, filepath.Base(localPath))) + "\n"

	if err := s.runBackupSFTP(ctx, destination, password, batch); err != nil {
		return "", fmt.Errorf("local backup retained; SFTP upload failed: %w", err)
	}
	return remoteURL, nil
}

func (s *System) runBackupSFTP(ctx context.Context, destination BackupDestination, password, batch string) error {
	_, err := s.backupSFTPOutput(ctx, destination, password, batch)
	return err
}

func (s *System) backupSFTPOutput(ctx context.Context, destination BackupDestination, password, batch string) (string, error) {
	for _, name := range []string{"ssh-keyscan", "sshpass", "sftp"} {
		if _, err := exec.LookPath(name); err != nil {
			return "", fmt.Errorf("SFTP requires %s", name)
		}
	}
	known, err := backupSFTPHostKey(ctx, destination)
	if err != nil {
		return "", err
	}
	return withBackupSFTPHostKey(s.dataDir, known, func(knownPath string) (string, error) {
		return runPinnedBackupSFTP(ctx, destination, password, batch, knownPath)
	})
}

func backupSFTPHostKey(ctx context.Context, destination BackupDestination) (string, error) {
	scan, err := runCommand(ctx, 20*time.Second, "ssh-keyscan", "-T", "10", "-p", strconv.Itoa(destination.Port), "-t", "ed25519,ecdsa,rsa", "--", destination.Host)
	if err != nil {
		return "", errors.New("cannot reach the SFTP server to verify its host key")
	}
	known, err := pinnedKnownHost(scan, destination.HostKeySHA256)
	if err != nil {
		return "", errors.New("SFTP host key differs from the saved fingerprint. Verify it before editing the destination")
	}
	return known, nil
}

func withBackupSFTPHostKey(dataDir, known string, run func(string) (string, error)) (string, error) {
	directory, err := os.MkdirTemp(dataDir, "sftp-upload-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(directory) // Only the directory created for this operation.
	// Public host-key metadata only; passwords are sent through an anonymous pipe.
	knownPath := filepath.Join(directory, "known_hosts")
	if err := os.WriteFile(knownPath, []byte(known), 0600); err != nil {
		return "", err
	}
	return run(knownPath)
}

func runPinnedBackupSFTP(ctx context.Context, destination BackupDestination, password, batch, knownPath string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	reader, writer, err := os.Pipe()
	if err != nil {
		return "", err
	}
	defer reader.Close()
	if _, err := writer.Write([]byte(password + "\n")); err != nil {
		writer.Close()
		return "", err
	}
	writer.Close()
	args := []string{"-d", "3", "sftp", "-F", "/dev/null", "-oBatchMode=no", "-b", "-", "-P", strconv.Itoa(destination.Port), "-oStrictHostKeyChecking=yes", "-oGlobalKnownHostsFile=/dev/null", "-oUserKnownHostsFile=" + knownPath, "-oPubkeyAuthentication=no", "-oPasswordAuthentication=yes", "-oKbdInteractiveAuthentication=no", "-oNumberOfPasswordPrompts=1", "-oConnectTimeout=20", "-oIdentityAgent=none", "-oForwardAgent=no", "-oClearAllForwardings=yes", "--", destination.Username + "@" + destination.Host}
	command := exec.CommandContext(ctx, "sshpass", args...)
	command.ExtraFiles = []*os.File{reader}
	command.Stdin = strings.NewReader(batch)
	output, err := command.CombinedOutput()
	if err != nil {
		return "", backupSFTPFailure(output, password)
	}
	return string(output), nil
}

var errSFTPFolderMissing = errors.New("SFTP login succeeded, but the configured remote folder does not exist. Choose an existing folder or create it on the backup server. Backup uploads will try to create missing folders when the account has permission")

// SFTP prints its batch command prompt only after the SSH authentication and
// subsystem startup succeeded. Separate remote filesystem errors from login
// failures so users do not keep replacing an already valid saved password.
func backupSFTPFailure(output []byte, password string) error {
	message := strings.TrimSpace(string(output))
	if password != "" {
		message = strings.ReplaceAll(message, password, "[redacted]")
	}
	lower := strings.ToLower(message)
	authenticated := strings.HasPrefix(lower, "sftp> ") || strings.Contains(lower, "\nsftp> ")
	if authenticated {
		if strings.Contains(lower, "no such file or directory") {
			return errSFTPFolderMissing
		}
		if strings.Contains(lower, "permission denied") {
			return errors.New("SFTP login succeeded, but access to the remote folder or file was denied. Check that this account can access the configured backup folder")
		}
	} else if strings.Contains(lower, "permission denied") || strings.Contains(lower, "authentication failed") {
		return errors.New("The remote SSH server rejected the saved login. This can also mean root password login is disallowed, the account is locked, or the source IP is blocked. Check the remote SSH authentication log; changing the backup folder will not fix a login rejection")
	}
	if len(message) > 600 {
		message = message[len(message)-600:]
	}
	if message == "" {
		message = "SFTP client failed"
	}
	return fmt.Errorf("SFTP operation failed: %s", message)
}
