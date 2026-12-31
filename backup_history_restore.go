package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Verify the exact object before a caller can publish the remote location or
// remove a local archive. A scheduled destination already includes its run folder.
func (s *System) uploadVerifiedBackup(ctx context.Context, destination BackupDestination, localPath string, size int64) (string, error) {
	if size <= 0 {
		return "", errors.New("cannot verify an empty backup")
	}
	remote, err := s.UploadBackup(ctx, destination, localPath)
	if err != nil || s.demo {
		return remote, err
	}
	record := Backup{Path: localPath, RemotePath: remote, Size: size}
	if err := s.historyRemoteOperation(ctx, &destination, record, "stat", ""); err != nil {
		return "", fmt.Errorf("remote verification failed; local backup retained: %w", err)
	}
	return remote, nil
}

// curl emits Content-Length for FTP SIZE. OpenSSH's numeric long listing
// reports the byte count in the fifth column. Never guess at missing or
// ambiguous metadata, or include the remote command output in an error.
func remoteBackupSize(protocol, remote, output string) (int64, error) {
	var size string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		var value string
		if protocol == "sftp" {
			if !strings.HasPrefix(line, "-") {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) < 9 || !(strings.HasSuffix(line, " "+remote) || strings.HasSuffix(line, " "+path.Base(remote))) {
				return 0, errors.New("unexpected SFTP backup listing")
			}
			value = fields[4]
		} else {
			key, header, ok := strings.Cut(line, ":")
			if !ok || !strings.EqualFold(key, "Content-Length") {
				continue
			}
			value = strings.TrimSpace(header)
		}
		if size != "" || value == "" {
			return 0, errors.New("ambiguous remote backup size")
		}
		size = value
	}
	bytes, err := strconv.ParseUint(size, 10, 63)
	if err != nil || bytes == 0 {
		return 0, errors.New("remote backup size unavailable")
	}
	return int64(bytes), nil
}

func verifyRemoteBackupSize(protocol, remote, output string, expected int64) error {
	bytes, err := remoteBackupSize(protocol, remote, output)
	if err != nil {
		return err
	}
	if expected <= 0 {
		return errors.New("remote backup size unavailable")
	}
	if bytes != expected {
		return fmt.Errorf("remote backup size mismatch (expected %d bytes, received %d)", expected, bytes)
	}
	return nil
}

// Match the path used by UploadBackup. A second slash after the host would
// make curl switch from the FTP login directory to the filesystem root.
func backupFTPDirectoryURL(d BackupDestination) string {
	dir := strings.TrimSuffix(path.Clean(d.RemotePath), "/") + "/"
	return (&url.URL{Scheme: d.Protocol, Host: net.JoinHostPort(d.Host, strconv.Itoa(d.Port)), Path: dir}).String()
}

// Only the exact recorded object at its saved destination may be retrieved or removed.
func (s *System) historyRemoteOperation(ctx context.Context, d *BackupDestination, b Backup, operation, local string) error {
	if d == nil {
		return errors.New("Remote destination no longer exists")
	}
	if err := validateBackupDestination(*d, true); err != nil {
		return err
	}
	if b.RunFolder != "" {
		stamp, err := time.Parse("2006-01-02_15-04-05.000000000_UTC", b.RunFolder)
		if err != nil || backupRunFolder(stamp) != b.RunFolder {
			return errors.New("Invalid backup run folder")
		}
		grouped := *d
		grouped.RemotePath = path.Join(d.RemotePath, b.RunFolder)
		d = &grouped
	}
	if d.Protocol == backblazeProtocol {
		return s.backblazeBackupOperation(ctx, *d, b, operation, local)
	}
	expected := (&url.URL{Scheme: d.Protocol, Host: net.JoinHostPort(d.Host, strconv.Itoa(d.Port)), Path: path.Join(d.RemotePath, filepath.Base(b.Path))}).String()
	if b.RemotePath != expected {
		return errors.New("Recorded remote location does not match the saved destination; restore its original configuration first")
	}
	password, err := s.DecryptSecret(d.PasswordCipher)
	if err != nil {
		return errors.New("Cannot read remote credentials; edit and save destination")
	}
	remote := path.Join(d.RemotePath, filepath.Base(b.Path))
	if strings.ContainsAny(remote+password+d.Username, "\r\n\x00") {
		return errors.New("Invalid remote credentials or path")
	}
	if d.Protocol == "sftp" {
		batch := "get " + sftpBatchQuote(remote) + " " + sftpBatchQuote(local) + "\n"
		if operation == "stat" {
			output, err := s.backupSFTPOutput(ctx, *d, password, "ls -ln "+sftpBatchQuote(remote)+"\n")
			if err != nil {
				return err
			}
			return verifyRemoteBackupSize(d.Protocol, remote, output, b.Size)
		}
		if operation == "remove" {
			batch = "rm " + sftpBatchQuote(remote) + "\n"
		}
		return s.runBackupSFTP(ctx, *d, password, batch)
	}
	lines := []string{"fail", "silent", "show-error", "connect-timeout = 20", "max-time = 1800", `user = "` + curlConfigEscape(d.Username+":"+password) + `"`, `url = "` + curlConfigEscape(expected) + `"`}
	if d.Protocol == "ftps" {
		lines = append(lines, "ssl-reqd")
	}
	if operation == "remove" {
		// Enter the same directory as the upload and listing first. Sending
		// an absolute DELE before CWD can target another FTP directory when
		// the login starts below the server's filesystem root.
		lines[6] = `url = "` + curlConfigEscape(backupFTPDirectoryURL(*d)) + `"`
		lines = append(lines, `quote = "+DELE `+curlConfigEscape(path.Base(remote))+`"`, "list-only", `output = "`+os.DevNull+`"`)
	} else if operation == "stat" {
		lines = append(lines, "head")
	} else {
		lines = append(lines, "max-filesize = "+strconv.FormatInt(b.Size, 10), `output = "`+curlConfigEscape(local)+`"`)
	}
	output, err := runCommandInput(ctx, 30*time.Minute, strings.Join(lines, "\n")+"\n", "curl", "--disable", "--config", "-")
	if err != nil {
		return errors.New("Remote backup operation failed: " + strings.ReplaceAll(err.Error(), password, "[redacted]"))
	}
	if operation == "stat" {
		return verifyRemoteBackupSize(d.Protocol, remote, output, b.Size)
	}
	return nil
}
func (a *App) historyLocalCopy(ctx context.Context, b Backup) (string, error) {
	if b.Size <= 0 {
		return "", errors.New("Recorded backup size is invalid")
	}
	free, err := migrationFreeBytes(ctx, a.system.dataDir)
	if err != nil || free < b.Size+(512<<20) {
		return "", errors.New("Insufficient space to retrieve remote backup")
	}
	file, err := os.CreateTemp(a.system.dataDir, "history-download-*.tar.gz")
	if err != nil {
		return "", err
	}
	name := file.Name()
	file.Close()
	if err = a.system.historyRemoteOperation(ctx, a.store.BackupDestinationByID(b.DestinationID), b, "download", name); err != nil {
		os.Remove(name)
		return "", err
	}
	info, err := os.Stat(name)
	if err != nil || info.Size() != b.Size {
		os.Remove(name)
		return "", errors.New("Remote archive size does not match the recorded backup")
	}
	return name, nil
}

// Extract inert TAR members with the same confinement and size limits used for migration.
func unpackHistoryTar(ctx context.Context, archive, root string) (int, int64, error) {
	f, e := os.Open(archive)
	if e != nil {
		return 0, 0, e
	}
	defer f.Close()
	return unpackHistoryTarReader(ctx, f, root, migrationExtractLimit)
}

func unpackHistoryTarReader(ctx context.Context, input io.Reader, root string, extractLimit int64) (int, int64, error) {
	return unpackHistoryTarValidated(ctx, input, root, extractLimit, nil)
}

func unpackHistoryTarValidated(ctx context.Context, input io.Reader, root string, extractLimit int64, allowed func(string, byte) bool) (int, int64, error) {
	gz, e := gzip.NewReader(migrationContextReader{ctx, input})
	if e != nil {
		return 0, 0, e
	}
	defer gz.Close()
	tr := tar.NewReader(migrationContextReader{ctx, gz})
	count := 0
	var total int64
	seen := map[string]bool{}
	for {
		if e = ctx.Err(); e != nil {
			return count, total, e
		}
		h, e := tr.Next()
		if e == io.EOF {
			// GNU tar can pad its final record. Read the gzip trailer and
			// accept only a bounded amount of zero padding.
			padding, err := io.ReadAll(io.LimitReader(migrationContextReader{ctx, gz}, (64<<10)+1))
			if len(padding) > 64<<10 || len(strings.Trim(string(padding), "\x00")) != 0 {
				return count, total, errors.New("Unexpected data after backup TAR")
			}
			return count, total, err
		}
		if e != nil {
			return count, total, e
		}
		name, e := safeArchiveName(h.Name)
		if e != nil {
			return count, total, e
		}
		if name == "." {
			if h.Typeflag != tar.TypeDir {
				return count, total, errors.New("Invalid backup root entry")
			}
			continue
		}
		if allowed != nil && !allowed(name, h.Typeflag) {
			return count, total, errors.New("Unexpected backup entry: " + name)
		}
		if seen[name] || len(seen) >= maxBackupMembers {
			return count, total, errors.New("Duplicate or excessive archive members")
		}
		seen[name] = true
		if h.Typeflag == tar.TypeDir {
			e = secureEnsureManagedDirectory(root, name, 0700, os.Getuid(), os.Getgid())
		} else if h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeRegA {
			if h.Size < 0 || h.Size > extractLimit-total {
				return count, total, errors.New("Backup exceeds extraction limit")
			}
			e = secureEnsureManagedDirectory(root, path.Dir(name), 0700, os.Getuid(), os.Getgid())
			if e == nil {
				var n int64
				n, e = secureWriteManagedNoReplace(root, name, tr, h.Size, 0600, os.Getuid(), os.Getgid())
				total += n
				count++
				if n != h.Size && e == nil {
					e = io.ErrUnexpectedEOF
				}
			}
		} else {
			e = errors.New("Backup contains links or special files")
		}
		if e != nil {
			return count, total, e
		}
	}
}
func (a *App) prepareHistoryBackup(ctx context.Context, b Backup) (MigrationPreview, error) {
	var p MigrationPreview
	if a.store.SiteByID(b.SiteID) == nil && ctx.Value(directBackupRestoreContext{}) != true {
		return p, errors.New("Create or select the source website before restoring its backup")
	}
	parent := filepath.Join(a.system.dataDir, "migrations")
	if e := os.MkdirAll(parent, 0700); e != nil {
		return p, e
	}
	entries, _ := os.ReadDir(parent)
	for _, entry := range entries {
		preview, root, err := a.loadMigration(entry.Name())
		if err != nil {
			continue
		}
		origin, _ := os.ReadFile(filepath.Join(root, "backup-origin"))
		owner, _ := os.ReadFile(filepath.Join(root, "backup-owner"))
		if string(origin) == "history:"+b.ID && string(owner) == b.SiteID {
			return preview, nil
		}
	}
	count, e := a.retainedMigrationStages()
	if e != nil {
		return p, e
	}
	if count >= 3 && ctx.Value(directBackupRestoreContext{}) != true {
		return p, errors.New("Review retained migration stages before inspecting another backup")
	}
	if !validScheduledBackupPath(b.Path) {
		return p, errors.New("Backup is outside managed storage")
	}
	archive := b.Path
	resolved, e := filepath.EvalSymlinks(archive)
	if errors.Is(e, os.ErrNotExist) && b.RemotePath != "" {
		archive, e = a.historyLocalCopy(ctx, b)
		if e != nil {
			return p, e
		}
		defer os.Remove(archive)
	} else if e != nil || !validScheduledBackupPath(archive) || filepath.Clean(resolved) != filepath.Clean(archive) {
		return p, errors.New("Backup path cannot be verified")
	}
	info, e := os.Stat(archive)
	if e != nil || !info.Mode().IsRegular() || (b.Size > 0 && info.Size() != b.Size) {
		return p, errors.New("Backup archive is unavailable or differs from its recorded size")
	}
	free, e := a.system.manualBackupFreeBytes(ctx, parent)
	if e != nil || free <= folderMigrationReserve {
		return p, errors.New("Insufficient free space to inspect backup")
	}
	id, e := randomToken(18)
	if e != nil {
		return p, e
	}
	id = safeSiteID(id)
	root := filepath.Join(parent, id)
	if e = os.Mkdir(root, 0700); e != nil {
		return p, e
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(root) // Only this request's newly created staging directory.
		}
	}()
	input, e := os.Open(archive)
	if e != nil {
		return p, e
	}
	defer input.Close()
	p, e = stageNativeBackup(ctx, input, root, free-folderMigrationReserve, a.system.manualBackupFreeBytes)
	if e != nil {
		return p, e
	}
	if e = a.describeWebsiteBackup(ctx, root, &p); e != nil {
		return p, e
	}
	p.ID = id
	content, _ := json.Marshal(p)
	if e = writeAtomic(filepath.Join(root, "manifest.json"), content, 0600); e != nil {
		return p, e
	}
	if e = writeAtomic(filepath.Join(root, "backup-owner"), []byte(b.SiteID), 0600); e != nil {
		return p, e
	}
	if e = writeAtomic(filepath.Join(root, "backup-origin"), []byte("history:"+b.ID), 0600); e != nil {
		return p, e
	}
	keep = true
	return p, nil
}
