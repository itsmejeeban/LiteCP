package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

func backupConnectionCurlConfig(destination BackupDestination, password string) (string, error) {
	if strings.ContainsAny(password+destination.Username+destination.RemotePath, "\r\n\x00") {
		return "", errors.New("credentials and remote path cannot contain line breaks or null characters")
	}
	remoteURL := (&url.URL{Scheme: destination.Protocol, Host: net.JoinHostPort(destination.Host, strconv.Itoa(destination.Port)), Path: path.Clean(destination.RemotePath) + "/"}).String()
	lines := []string{"fail", "silent", "show-error", "list-only", `output = "/dev/null"`, "connect-timeout = 10", "max-time = 35",
		`user = "` + curlConfigEscape(destination.Username+":"+password) + `"`,
		`url = "` + curlConfigEscape(remoteURL) + `"`,
	}
	if destination.Protocol == "ftps" {
		lines = append(lines, "ssl-reqd")
	}
	return strings.Join(lines, "\n") + "\n", nil
}

func ftpConnectionProbe(destination BackupDestination, password string, createMissing bool) (string, error) {
	config, err := backupConnectionCurlConfig(destination, password)
	if err == nil && createMissing {
		config += "globoff\nftp-create-dirs\n"
	}
	return config, err
}

func backupSFTPDirectoryProbe(remotePath string) string {
	// OpenSSH's SFTP `ls` does not support the shell's -d flag. Entering
	// the directory and printing its path verifies access without listing data.
	return "cd " + sftpBatchQuote(remotePath) + "\npwd\n"
}

func (s *System) testBackupConnection(ctx context.Context, destination BackupDestination) error {
	return s.testRemoteConnection(ctx, destination, false)
}

func (s *System) testSnapshotConnection(ctx context.Context, destination BackupDestination) error {
	// Only create literal, absolute paths. Reject traversal before path.Clean
	// can silently redirect a request to a different folder.
	if !supportedSnapshotDestination(destination.Protocol) || !strings.HasPrefix(destination.RemotePath, "/") ||
		strings.Contains("/"+destination.RemotePath+"/", "/../") || strings.ContainsAny(destination.RemotePath, "*?[]{}\\\r\n\x00") ||
		len(destination.RemotePath) > 4096 || strings.Count(destination.RemotePath, "/") > 128 {
		return errors.New("use an absolute snapshot folder without wildcards or parent traversal (maximum 128 levels and 4096 bytes)")
	}
	destination.RemotePath = path.Clean(destination.RemotePath)
	return s.testRemoteConnection(ctx, destination, true)
}

func sftpConnectionProbe(remotePath string, createMissing bool) string {
	probe := backupSFTPDirectoryProbe(remotePath)
	if createMissing {
		return sftpCreateParents(remotePath) + probe
	}
	return probe
}

func (s *System) testRemoteConnection(ctx context.Context, destination BackupDestination, createMissing bool) error {
	if err := validateBackupDestination(destination, true); err != nil {
		return err
	}
	if !validBackupHostProbe(destination.Host, destination.Port) {
		return errors.New("invalid remote server hostname or port")
	}
	if s.demo {
		return errors.New("connection testing requires the installed server")
	}
	password, err := s.DecryptSecret(destination.PasswordCipher)
	if err != nil {
		return errors.New("cannot read saved credentials; edit and save the destination password again")
	}
	if password == "" || strings.ContainsAny(password, "\r\n\x00") {
		return errors.New("saved password is empty or contains unsupported control characters")
	}
	if strings.ContainsAny(destination.Username+destination.RemotePath, "\r\n\x00") {
		return errors.New("username and remote path contain unsupported control characters")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if destination.Protocol == backblazeProtocol {
		err = testBackblazeConnection(ctx, destination, password)
	} else if destination.Protocol == "sftp" {
		err = s.runBackupSFTP(ctx, destination, password, sftpConnectionProbe(destination.RemotePath, createMissing))
		if createMissing && errors.Is(err, errSFTPFolderMissing) {
			err = errors.New("SFTP login succeeded, but the snapshot folder could not be created or opened. Check the path and permission to create directories in its parent folder")
		}
	} else {
		var config string
		config, err = ftpConnectionProbe(destination, password, createMissing)
		if err == nil {
			_, err = runCommandInput(ctx, 40*time.Second, config, "curl", "--disable", "--config", "-")
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return errors.New("connection test timed out; check the remote server and firewall")
		}
		message := strings.ReplaceAll(err.Error(), password, "[redacted]")
		if len(message) > 600 {
			message = message[:600]
		}
		return fmt.Errorf("connection test failed: %s", message)
	}
	return nil
}

func (a *App) testBackupDestination(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID string `json:"id"`
	}
	if err := decodeJSONWithLimit(r, &input, 1024); err != nil || input.ID == "" {
		writeError(w, 400, "Choose a saved remote destination")
		return
	}
	destination := a.store.BackupDestinationByID(input.ID)
	if destination == nil {
		writeError(w, 404, "Remote destination not found")
		return
	}
	if err := a.system.testBackupConnection(r.Context(), *destination); err != nil {
		writeError(w, 502, err.Error())
		return
	}
	message := "Connected successfully. Login and remote folder access verified. Upload permission was not tested; no remote files were changed."
	if destination.Protocol == backblazeProtocol {
		message = "Connected successfully. The application key can list the configured bucket and prefix. Upload permission was not tested."
	}
	writeJSON(w, 200, map[string]string{"message": message})
}
