package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestTerminalServiceDoesNotPassBrokerDescriptors(t *testing.T) {
	const socket = "/run/litecp/terminal-test/bridge.sock"
	args := terminalServiceArgs(socket)
	if slices.Contains(args, "--pipe") || slices.Contains(args, "--pty") || slices.Contains(args, "--wait") {
		t.Fatal("terminal launcher requested descriptor passing or waited for the shell to exit")
	}
	if args[len(args)-1] != socket || !slices.Contains(args, "--property=RuntimeMaxSec=1800") {
		t.Fatal("terminal launcher must specify the private socket and service lifetime")
	}
}

func TestTerminalPTYOverUnixSocket(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the terminal bridge requires a Linux PTY")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is unavailable")
	}
	if _, err := os.Stat("/bin/bash"); err != nil {
		t.Skip("Bash is unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(t.TempDir(), "bridge.sock"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_ = listener.SetDeadline(deadline)
	cmd := exec.CommandContext(ctx, python, "-I", "-u", "-c", terminalPTY, listener.Addr().String())
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	bridge, err := listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	_ = bridge.SetDeadline(deadline)
	reader := bufio.NewReader(bridge)
	if ready, err := reader.ReadByte(); err != nil || ready != 1 {
		t.Fatalf("terminal bridge was not ready: byte %d, %v", ready, err)
	}
	encoder := json.NewEncoder(bridge)
	if err := encoder.Encode(map[string]int{"rows": 35, "cols": 100}); err != nil {
		t.Fatal(err)
	}
	input := base64.StdEncoding.EncodeToString([]byte("printf 'LITECP_PTY_%s %s\\n' READY \"$(stty size)\"\n"))
	if err := encoder.Encode(map[string]string{"data": input}); err != nil {
		t.Fatal(err)
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(line, "LITECP_PTY_READY 35 100") {
			break
		}
	}
	if err := bridge.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("terminal bridge failed to exit after disconnect: %v", err)
	}
}

func TestTerminalCapabilitiesSeparatedMode(t *testing.T) {
	previous := os.Args
	os.Args = []string{"litecp", "broker"}
	defer func() { os.Args = previous }()
	response := httptest.NewRecorder()
	app := &App{}
	app.terminalCapabilities(response, httptest.NewRequest(http.MethodGet, "/api/shell-capabilities", nil))
	var result struct {
		Available bool
		Reason    string
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if response.Code != 200 || result.Available || result.Reason == "" {
		t.Fatalf("unexpected capabilities: %s", response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("capabilities must not be cached")
	}
}

func TestTerminalCreateRequiresHTTPSAndRootPassword(t *testing.T) {
	app := apiTestApp(t)
	for _, tc := range []struct {
		url, body string
		status    int
	}{
		{"http://panel.example/api/terminal/session", `{"password":"example"}`, 403},
		{"https://panel.example/api/terminal/session", `{}`, 400},
		{"https://panel.example/api/terminal/session", `{"password":""}`, 400},
	} {
		w := httptest.NewRecorder()
		app.interactiveTerminal(w, httptest.NewRequest("POST", tc.url, strings.NewReader(tc.body)))
		if w.Code != tc.status {
			t.Fatalf("expected %d, got %d", tc.status, w.Code)
		}
	}
}

func TestTerminalSessionBoundToBrowser(t *testing.T) {
	ownerRequest := httptest.NewRequest(http.MethodGet, "/api/terminal/session", nil)
	ownerRequest.AddCookie(&http.Cookie{Name: "litecp_session", Value: "browser-a"})
	session := &interactiveTerminal{owner: terminalOwner(ownerRequest)}
	interactiveTerminals.Lock()
	interactiveTerminals.items["test-browser-ownership"] = session
	interactiveTerminals.Unlock()
	defer func() {
		interactiveTerminals.Lock()
		delete(interactiveTerminals.items, "test-browser-ownership")
		interactiveTerminals.Unlock()
	}()
	request := httptest.NewRequest(http.MethodGet, "/api/terminal/session?id=test-browser-ownership", nil)
	request.AddCookie(&http.Cookie{Name: "litecp_session", Value: "browser-b"})
	response := httptest.NewRecorder()
	app := &App{}
	app.interactiveTerminal(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("another browser accessed terminal: %d", response.Code)
	}
}

func TestTerminalRevocationPreservesOtherBrowsers(t *testing.T) {
	owner := terminalOwner(httptest.NewRequest("GET", "/", nil))
	other := owner
	other[0] ^= 1
	mine := &interactiveTerminal{owner: owner}
	theirs := &interactiveTerminal{owner: other}
	interactiveTerminals.Lock()
	interactiveTerminals.items["revoke-mine"] = mine
	interactiveTerminals.items["revoke-other"] = theirs
	interactiveTerminals.Unlock()
	defer func() {
		interactiveTerminals.Lock()
		delete(interactiveTerminals.items, "revoke-mine")
		delete(interactiveTerminals.items, "revoke-other")
		interactiveTerminals.Unlock()
	}()
	closeOwnedTerminals(owner)
	interactiveTerminals.Lock()
	_, remains := interactiveTerminals.items["revoke-mine"]
	preserved := interactiveTerminals.items["revoke-other"] == theirs
	interactiveTerminals.Unlock()
	if remains || !preserved || !mine.closed || theirs.closed {
		t.Fatal("terminal revocation crossed browser boundary or retained shell")
	}
	closeOwnedTerminals(owner) // Revocation is idempotent.
}
