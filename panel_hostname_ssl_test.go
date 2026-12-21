package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestHostnameTLSProtocolUpgrade(t *testing.T) {
	for _, fixture := range []struct {
		protocol string
		commands []string
		replies  []string
	}{
		{"ftp", []string{"AUTH TLS"}, []string{"234 Ready"}},
		{"smtp", []string{"EHLO localhost", "STARTTLS"}, []string{"250-localhost\r\n250 STARTTLS", "220 Ready"}},
	} {
		t.Run(fixture.protocol, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			_ = client.SetDeadline(time.Now().Add(2 * time.Second))
			_ = server.SetDeadline(time.Now().Add(2 * time.Second))
			result := make(chan error, 1)
			go func() {
				defer server.Close()
				reader := bufio.NewReader(server)
				_, _ = fmt.Fprint(server, "220-test\r\n220 Ready\r\n")
				for index, command := range fixture.commands {
					line, err := reader.ReadString('\n')
					if err != nil || strings.TrimSpace(line) != command {
						result <- fmt.Errorf("expected %q, got %q: %v", command, line, err)
						return
					}
					_, _ = fmt.Fprint(server, fixture.replies[index]+"\r\n")
				}
				result <- nil
			}()
			if err := startHostnameTLS(client, fixture.protocol); err != nil {
				t.Fatal(err)
			}
			if err := <-result; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPanelHostnameSSLValidation(t *testing.T) {
	for _, name := range []string{"panel.example.org", "my-panel.example.org"} {
		if !validPanelSSLHostname(name) {
			t.Errorf("rejected public hostname %q", name)
		}
	}
	for _, name := range []string{"localhost", "192.0.2.1", "::1", "*.example.org", "panel.example.org:4321", "-panel.example.org", "panel.example.org;", strings.Repeat("x", 64) + ".test"} {
		if validPanelSSLHostname(name) {
			t.Errorf("accepted invalid hostname %q", name)
		}
	}
}

func TestPanelHostnameSSLRejectsUnsignedAndStaleRequests(t *testing.T) {
	app := apiTestApp(t)
	app.system.demo = false
	for _, authenticated := range []bool{false, true} {
		req := httptest.NewRequest(http.MethodPost, "https://panel.example/api/system/hostname/ssl", strings.NewReader(`{"hostname":"invalid host"}`))
		req.Header.Set("Origin", "https://panel.example")
		want := http.StatusUnauthorized
		if authenticated {
			req.AddCookie(&http.Cookie{Name: "litecp_session", Value: "test-session"})
			want = http.StatusBadRequest
		}
		result := httptest.NewRecorder()
		app.routes().ServeHTTP(result, req)
		if result.Code != want {
			t.Errorf("authenticated=%t returned %d, want %d: %s", authenticated, result.Code, want, result.Body)
		}
	}
}

func TestHostnameSSLTasksUsePrivateSystemdStreams(t *testing.T) {
	taskErr := errors.New("host task failed")
	for _, test := range []struct {
		unit, script   string
		timeout        time.Duration
		runtimeSeconds int
		args, wantArgs []string
		output         string
	}{
		{panelHostnameSSLUnit, configurePanelHostname, 5 * time.Minute, 270,
			[]string{"panel.example.org", "4321", "admin$ops%ssl@example.org"},
			[]string{"panel.example.org", "4321", "admin$$ops%%ssl@example.org"}, "Certbot failed to issue the certificate"},
		{servicesSSLUnit, installServicesTLS, 3 * time.Minute, 165,
			[]string{"sync", "skip"}, []string{"sync", "skip"}, "FTPS certificate sync failed"},
	} {
		t.Run(test.unit, func(t *testing.T) {
			dataDir := t.TempDir()
			run := func(_ context.Context, timeout time.Duration, command string, args ...string) (string, error) {
				required := []string{"--wait", "--collect", "--service-type=exec", "--unit=" + test.unit,
					"--property=RuntimeMaxSec=" + strconv.Itoa(test.runtimeSeconds), "--property=StandardError=inherit"}
				if command != "systemd-run" || timeout != test.timeout || slices.Contains(args, "--pipe") {
					t.Fatalf("unexpected SSL task command: %s %v, timeout %s", command, args, timeout)
				}
				for _, option := range required {
					if !slices.Contains(args, option) {
						t.Errorf("missing systemd option %q", option)
					}
				}
				separator := slices.Index(args, "--")
				if separator < 0 || !slices.Equal(args[separator+1:], append([]string{"/bin/bash", "-s", "--"}, test.wantArgs...)) {
					t.Fatalf("unexpected SSL task arguments: %v", args)
				}
				var scriptPath, outputPath string
				for _, arg := range args {
					if path, ok := strings.CutPrefix(arg, "--property=StandardInput=file:"); ok {
						scriptPath = path
					}
					if path, ok := strings.CutPrefix(arg, "--property=StandardOutput=append:"); ok {
						outputPath = path
					}
				}
				dir := filepath.Dir(scriptPath)
				if filepath.Dir(dir) != dataDir || filepath.Dir(outputPath) != dir {
					t.Fatalf("SSL job files were not staged together under the data directory: %v", args)
				}
				if runtime.GOOS != "windows" {
					for path, want := range map[string]os.FileMode{dir: 0700, scriptPath: 0600, outputPath: 0600} {
						info, err := os.Stat(path)
						if err != nil || info.Mode().Perm() != want {
							t.Fatalf("SSL task path %s is not private (%v, %v)", path, info, err)
						}
					}
				}
				if script, err := os.ReadFile(scriptPath); err != nil || string(script) != test.script {
					t.Fatalf("expected original embedded SSL script: %v", err)
				}
				if err := os.WriteFile(outputPath, []byte(strings.Repeat("x", 2048)+"\n"+test.output+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
				return "", taskErr
			}
			err := runHostnameSSLTask(context.Background(), dataDir, test.unit, test.timeout, test.runtimeSeconds, run, test.script, test.args...)
			if !errors.Is(err, taskErr) || !strings.HasSuffix(err.Error(), test.output) || len(err.Error()) > 1100 {
				t.Fatalf("missing or unbounded SSL task diagnostics: %v", err)
			}
			if entries, err := os.ReadDir(dataDir); err != nil || len(entries) != 0 {
				t.Fatalf("temporary SSL task files retained: %v (%v)", entries, err)
			}
		})
	}
}
