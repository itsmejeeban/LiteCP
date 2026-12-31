package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func (s *System) streamRemoteSnapshot(ctx context.Context, d BackupDestination, name string, send sendSnapshot) error {
	if !validSnapshotTransfer(d, name) || validateBackupDestination(d, true) != nil {
		return errors.New("invalid snapshot location")
	}
	password, err := s.DecryptSecret(d.PasswordCipher)
	if err != nil || strings.ContainsAny(password+d.Username, "\x00\r\n") {
		return errors.New("invalid snapshot credentials")
	}
	if d.Protocol != "sftp" {
		return streamSnapshotFTP(ctx, d, password, name, send)
	}
	// Servers may offer several keys. Select the saved key before negotiating
	// and require that exact public key again on the data connection.
	known, err := backupSFTPHostKey(ctx, d)
	if err != nil {
		return err
	}
	_, _, key, _, _, err := ssh.ParseKnownHosts([]byte(known))
	if err != nil {
		return err
	}
	return streamSnapshotSFTP(ctx, d, password, name, key, send)
}

func streamSnapshotSFTP(ctx context.Context, d BackupDestination, password, name string, key ssh.PublicKey, send sendSnapshot) error {
	address := net.JoinHostPort(d.Host, strconv.Itoa(d.Port))
	algorithms := []string{key.Type()}
	if key.Type() == ssh.KeyAlgoRSA {
		algorithms = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	config := &ssh.ClientConfig{User: d.Username, Auth: []ssh.AuthMethod{ssh.Password(password)},
		HostKeyCallback: ssh.FixedHostKey(key), HostKeyAlgorithms: algorithms}
	conn, err := (&net.Dialer{Timeout: 20 * time.Second}).DialContext(ctx, "tcp", address)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-stop:
		}
	}()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	transport, channels, requests, err := ssh.NewClientConn(conn, address, config)
	if err != nil {
		return err
	}
	client := ssh.NewClient(transport, channels, requests)
	defer client.Close()
	files, err := sftp.NewClient(client, sftp.MaxConcurrentRequestsPerFile(8))
	if err != nil {
		return err
	}
	defer files.Close()
	remote := path.Join(d.RemotePath, name)
	info, err := files.Lstat(remote)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("snapshot is not a regular file")
	}
	file, err := files.Open(remote)
	if err != nil {
		return err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || opened.Size() != info.Size() {
		return errors.New("remote file changed")
	}
	// Renew an idle deadline on each read, without imposing the handshake
	// deadline on a large ZIP. Closing the connection interrupts blocked I/O.
	return send(snapshotSFTPReader{conn, file}, opened.Size())
}

type snapshotSFTPReader struct {
	conn net.Conn
	file io.Reader
}

func (r snapshotSFTPReader) Read(p []byte) (int, error) {
	if err := r.conn.SetDeadline(time.Now().Add(5 * time.Minute)); err != nil {
		return 0, err
	}
	return r.file.Read(p)
}

// Use the same FTP login-relative path and TLS mode as snapshot uploads.
// Credentials go only to curl's stdin. Only ZIP bytes enter the data pipe.
func snapshotFTPConfig(d BackupDestination, password, name string) string {
	remote := snapshotRemoteRecord(d, name, 0).RemotePath
	lines := []string{"fail", "silent", "globoff", "connect-timeout = 20", "speed-limit = 1", "speed-time = 300",
		`user = "` + curlConfigEscape(d.Username+":"+password) + `"`,
		`url = "` + curlConfigEscape(remote) + `"`}
	if d.Protocol == "ftps" {
		lines = append(lines, "ssl-reqd")
	}
	return strings.Join(lines, "\n") + "\n"
}

func streamSnapshotFTP(ctx context.Context, d BackupDestination, password, name string, send sendSnapshot) error {
	config := snapshotFTPConfig(d, password, name)
	headers, err := runCommandInput(ctx, 45*time.Second, config, "curl", "--disable", "--head", "--config", "-")
	if err != nil {
		return err
	}
	size, err := remoteBackupSize(d.Protocol, "", headers)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "curl", "--disable", "--config", "-", "--max-filesize", strconv.FormatInt(size, 10))
	cmd.Stdin = strings.NewReader(config)
	reader, writer := io.Pipe()
	cmd.Stdout = writer
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = writer.CloseWithError(cmd.Run())
	}()
	defer func() {
		cancel()
		_ = reader.Close()
		<-done
	}()
	return send(reader, size)
}
