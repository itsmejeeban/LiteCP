package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func snapshotLoopback(t *testing.T) *net.TCPListener {
	t.Helper()
	l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	l.SetDeadline(time.Now().Add(12 * time.Second))
	return l
}

func TestSnapshotStreamSFTP(t *testing.T) {
	key := func() ssh.Signer {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		signer, err := ssh.NewSignerFromKey(priv)
		if err != nil {
			t.Fatal(err)
		}
		return signer
	}
	signer := key()
	config := &ssh.ServerConfig{PasswordCallback: func(c ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if c.User() != "fixture" || string(p) != "fixture" {
			return nil, errors.New("wrong fixture")
		}
		return nil, nil
	}}
	config.AddHostKey(signer)
	data := bytes.Repeat([]byte("PK\x03\x04\x00\xff"), 161000)
	handlers := sftp.InMemHandler()
	file, err := handlers.FilePut.Filewrite(&sftp.Request{Method: "Put", Filepath: "/" + remoteDeleteName, Flags: 10})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteAt(data, 0); err != nil {
		t.Fatal(err)
	}
	for _, mismatch := range []bool{false, true} {
		listener := snapshotLoopback(t)
		go func() {
			c, e := listener.Accept()
			if e != nil {
				return
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(12 * time.Second))
			session, chans, reqs, e := ssh.NewServerConn(c, config)
			if e != nil {
				return
			}
			defer session.Close()
			go ssh.DiscardRequests(reqs)
			ch, ok := <-chans
			if !ok || ch.ChannelType() != "session" {
				return
			}
			stream, requests, e := ch.Accept()
			if e != nil {
				return
			}
			defer stream.Close()
			req, ok := <-requests
			if !ok || req.Type != "subsystem" || !bytes.HasSuffix(req.Payload, []byte("sftp")) {
				return
			}
			req.Reply(true, nil)
			server := sftp.NewRequestServer(stream, handlers)
			defer server.Close()
			_ = server.Serve()
		}()
		d := BackupDestination{Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Protocol: "sftp", Username: "fixture", RemotePath: "/"}
		pinned := signer.PublicKey()
		if mismatch {
			pinned = key().PublicKey()
		}
		w := httptest.NewRecorder()
		serveRemoteSnapshot(w, httptest.NewRequest("GET", remoteDeleteRoute, nil), d, remoteDeleteName, listFixtureSnapshot,
			func(ctx context.Context, d BackupDestination, name string, send sendSnapshot) error {
				err := streamSnapshotSFTP(ctx, d, "fixture", name, pinned, send)
				if !mismatch && err != nil {
					t.Error(err)
				}
				return err
			})
		if mismatch {
			if w.Code != 502 {
				t.Fatal("mismatched host key allowed")
			}
		} else if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), data) {
			t.Fatal("incorrect SFTP response", w.Code, w.Body.Len())
		}
	}
}

func TestSnapshotStreamFTP(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl required")
	}
	t.Setenv("NO_PROXY", "*")
	t.Setenv("no_proxy", "*")
	control := snapshotLoopback(t)
	passive := snapshotLoopback(t)
	d := BackupDestination{Host: "127.0.0.1", Port: control.Addr().(*net.TCPAddr).Port, Protocol: "ftp", Username: "fixture", RemotePath: "/snapshots"}
	data := bytes.Repeat([]byte("PK\x03\x04\x00\xff"), 161000)
	go func() {
		for i := 0; i < 2; i++ {
			c, err := control.Accept()
			if err != nil {
				return
			}
			c.SetDeadline(time.Now().Add(10 * time.Second))
			fmt.Fprint(c, "220 ready\r\n")
			sc := bufio.NewScanner(c)
		session:
			for sc.Scan() {
				cmd, arg, _ := strings.Cut(sc.Text(), " ")
				switch cmd {
				case "USER":
					fmt.Fprint(c, "331 password\r\n")
				case "PASS":
					fmt.Fprint(c, "230 logged in\r\n")
				case "PWD":
					fmt.Fprint(c, "257 \"/\"\r\n")
				case "CWD", "TYPE":
					fmt.Fprint(c, "250 ok\r\n")
				case "EPSV":
					fmt.Fprintf(c, "229 Entering Extended Passive Mode (|||%d|)\r\n", passive.Addr().(*net.TCPAddr).Port)
				case "SIZE":
					fmt.Fprintf(c, "213 %d\r\n", len(data))
				case "REST":
					fmt.Fprint(c, "350 ok\r\n")
				case "RETR":
					if arg != remoteDeleteName {
						c.Close()
						return
					}
					fmt.Fprint(c, "150 data\r\n")
					conn, e := passive.Accept()
					if e != nil {
						c.Close()
						return
					}
					conn.SetDeadline(time.Now().Add(10 * time.Second))
					_, _ = conn.Write(data)
					conn.Close()
					fmt.Fprint(c, "226 done\r\n")
				case "QUIT":
					fmt.Fprint(c, "221 bye\r\n")
					break session
				default:
					fmt.Fprint(c, "502 unsupported\r\n")
				}
			}
			c.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	err := streamSnapshotFTP(ctx, d, "fixture", remoteDeleteName, func(src io.Reader, size int64) error {
		got, err := io.ReadAll(src)
		if err != nil {
			return err
		}
		if size != int64(len(data)) || !bytes.Equal(got, data) {
			return errors.New("incorrect FTP response")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	d.Protocol = "ftps"
	cfg := snapshotFTPConfig(d, "fixture", remoteDeleteName)
	if !strings.Contains(cfg, "ssl-reqd") || !strings.Contains(cfg, "ftps://") || strings.Contains(cfg, "insecure") || strings.Contains(cfg, "output") {
		t.Fatal("incorrect FTPS options")
	}
}
