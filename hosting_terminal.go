package main

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"time"
)

//go:embed scripts/hosting-terminal-pty.py
var hostingTerminalPTY string

const (
	hostingTerminalImage = "localhost/litecp-hosting-terminal:1"
	hostingTerminalPath  = "/api/hosting-terminal/session"
)

type hostingTerminal struct {
	mu        sync.Mutex
	inputMu   sync.Mutex
	owner     [32]byte
	accountID string
	identity  string
	bridge    *net.UnixConn
	output    []byte
	base      int64
	closed    bool
	touched   time.Time
}

var hostingTerminals = struct {
	sync.Mutex
	items map[string]*hostingTerminal
}{items: make(map[string]*hostingTerminal)}

func reserveHostingTerminal(id string, session *hostingTerminal) bool {
	hostingTerminals.Lock()
	defer hostingTerminals.Unlock()
	if len(hostingTerminals.items) >= 4 {
		return false
	}
	for _, current := range hostingTerminals.items {
		if current.accountID == session.accountID {
			return false
		}
	}
	hostingTerminals.items[id] = session
	return true
}

func closeHostingTerminals(matches func(string, *hostingTerminal) bool) {
	hostingTerminals.Lock()
	var removed []*hostingTerminal
	for id, session := range hostingTerminals.items {
		if matches(id, session) {
			delete(hostingTerminals.items, id)
			removed = append(removed, session)
		}
	}
	hostingTerminals.Unlock()
	for _, session := range removed {
		session.mu.Lock()
		session.closed = true
		bridge := session.bridge
		session.mu.Unlock()
		if bridge != nil {
			_ = bridge.Close()
		}
	}
}

func (a *App) hostingTerminalSite(r *http.Request) (*HostingAccount, *Site) {
	account := hostingAccountFromRequest(r)
	if account == nil || !requestIsHTTPS(r) || validExternalAPIGrant(r) {
		return nil, nil
	}
	return account, a.store.SiteByID(account.SiteID)
}

func (a *App) hostingTerminalReason(site *Site) string {
	switch {
	case site == nil || site.Suspended:
		return "The assigned website is unavailable or suspended."
	case a.system == nil || a.system.demo || runtime.GOOS != "linux":
		return "The hosting terminal requires an installed Linux server."
	case !hostingRuntimeEligible(*site):
		return "The assigned website needs an isolated managed runtime."
	}
	if info, err := os.Stat("/usr/bin/podman"); err != nil || !info.Mode().IsRegular() {
		return "Ask the administrator to install the hosting terminal sandbox."
	}
	return ""
}

func (a *App) hostingTerminalCapabilities(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	account, site := a.hostingTerminalSite(r)
	if account == nil {
		writeError(w, http.StatusForbidden, "Use an HTTPS hosting account session.")
		return
	}
	reason := a.hostingTerminalReason(site)
	if reason == "" {
		if !a.apiRateAllowed("hosting-terminal-probe:"+account.ID, 12) {
			writeError(w, http.StatusTooManyRequests, "Wait a minute before checking the terminal again.")
			return
		}
		_, err := runCommand(r.Context(), 5*time.Second, "systemd-run", "--quiet", "--wait", "--collect",
			"--service-type=exec", "--property=RuntimeMaxSec=4", "--setenv=CONTAINERS_CONF=/dev/null", "--",
			"/usr/bin/podman", "--remote=false", "image", "exists", hostingTerminalImage)
		if err != nil {
			reason = "Ask the administrator to install the hosting terminal image."
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": reason == "", "reason": reason})
}

func hostingTerminalArgs(socket, name string, site Site, privateEntries []string) []string {
	entries, _ := json.Marshal(privateEntries)
	return []string{"--quiet", "--collect", "--service-type=exec",
		"--unit=" + name, "--property=RuntimeMaxSec=1800", "--property=TimeoutStopSec=10",
		"--property=ExecStopPost=-/usr/bin/podman --remote=false rm --force --ignore " + name,
		"--", "/usr/bin/python3", "-I", "-u", "-c", hostingTerminalPTY, socket, name,
		site.Root, strconv.Itoa(site.RuntimeUID), strconv.Itoa(site.RuntimeGID), hostingTerminalImage,
		base64.StdEncoding.EncodeToString(entries)}
}

func startHostingTerminalBridge(ctx context.Context, id string, site Site, privateEntries []string) (*net.UnixConn, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/run/litecp", "hosting-terminal-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "bridge.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return nil, err
	}
	defer listener.Close()
	deadline, _ := ctx.Deadline()
	_ = listener.SetDeadline(deadline)
	stopListening := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stopListening()
	name := "litecp-tenant-terminal-" + hex.EncodeToString([]byte(id))
	if _, err := runCommand(ctx, 8*time.Second, "systemd-run", hostingTerminalArgs(socket, name, site, privateEntries)...); err != nil {
		return nil, err
	}
	bridge, err := listener.AcceptUnix()
	if err != nil {
		return nil, err
	}
	if uid, err := unixPeerUID(bridge); err != nil || uid != 0 {
		_ = bridge.Close()
		return nil, errors.New("unverified hosting terminal bridge")
	}
	_ = bridge.SetReadDeadline(deadline)
	var ready [1]byte
	if _, err := io.ReadFull(bridge, ready[:]); err != nil || ready[0] != 1 || ctx.Err() != nil {
		_ = bridge.Close()
		return nil, errors.New("the isolated shell did not become ready")
	}
	_ = bridge.SetReadDeadline(time.Time{})
	return bridge, nil
}

func (session *hostingTerminal) readOutput(bridge *net.UnixConn) {
	defer bridge.Close()
	buffer := make([]byte, 16384)
	for {
		n, err := bridge.Read(buffer)
		session.mu.Lock()
		session.output = append(session.output, buffer[:n]...)
		if drop := len(session.output) - (512 << 10); drop > 0 {
			session.output = append([]byte(nil), session.output[drop:]...)
			session.base += int64(drop)
		}
		if err != nil {
			session.closed = true
		}
		session.mu.Unlock()
		if err != nil {
			return
		}
	}
}

func (a *App) hostingTerminalSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	account, site := a.hostingTerminalSite(r)
	if account == nil {
		writeError(w, http.StatusForbidden, "Use an HTTPS hosting account session.")
		return
	}
	if site == nil || site.Suspended || !hostingRuntimeEligible(*site) {
		writeError(w, http.StatusForbidden, "The assigned website is unavailable.")
		return
	}
	owner := terminalOwner(r)
	identity := hostingBoundaryIdentity(*site)
	id := r.URL.Query().Get("id")
	if id == "" && r.Method == http.MethodPost {
		a.openHostingTerminal(w, r, account, *site, owner, identity)
		return
	}
	hostingTerminals.Lock()
	session := hostingTerminals.items[id]
	hostingTerminals.Unlock()
	if session == nil || session.owner != owner || session.accountID != account.ID || session.identity != identity {
		writeError(w, http.StatusNotFound, "Terminal session not found. Connect again.")
		return
	}
	session.mu.Lock()
	session.touched = time.Now()
	session.mu.Unlock()
	switch r.Method {
	case http.MethodGet:
		cursor, _ := strconv.ParseInt(r.URL.Query().Get("cursor"), 10, 64)
		session.mu.Lock()
		end := session.base + int64(len(session.output))
		reset := cursor < session.base || cursor > end
		if reset {
			cursor = session.base
		}
		data := base64.StdEncoding.EncodeToString(session.output[cursor-session.base:])
		closed := session.closed
		session.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"data": data, "cursor": end, "closed": closed, "reset": reset})
	case http.MethodPost:
		var message struct {
			Data string `json:"data"`
			Cols int    `json:"cols"`
			Rows int    `json:"rows"`
		}
		if decodeJSONWithLimit(r, &message, 96<<10) != nil {
			writeError(w, http.StatusBadRequest, "Invalid terminal input.")
			return
		}
		if _, err := base64.StdEncoding.DecodeString(message.Data); err != nil {
			writeError(w, http.StatusBadRequest, "Invalid terminal data.")
			return
		}
		session.inputMu.Lock()
		defer session.inputMu.Unlock()
		session.mu.Lock()
		bridge, closed := session.bridge, session.closed
		session.mu.Unlock()
		if closed || bridge == nil {
			writeError(w, http.StatusConflict, "Terminal has closed.")
			return
		}
		_ = bridge.SetWriteDeadline(time.Now().Add(3 * time.Second))
		if err := json.NewEncoder(bridge).Encode(message); err != nil {
			closeHostingTerminals(func(_ string, current *hostingTerminal) bool { return current == session })
			writeError(w, http.StatusConflict, "Terminal has closed.")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case http.MethodDelete:
		closeHostingTerminals(func(_ string, current *hostingTerminal) bool { return current == session })
		writeJSON(w, http.StatusOK, map[string]bool{"closed": true})
	default:
		writeError(w, http.StatusMethodNotAllowed, "Use GET, POST or DELETE.")
	}
}

func (a *App) openHostingTerminal(w http.ResponseWriter, r *http.Request, account *HostingAccount, site Site, owner [32]byte, identity string) {
	if decodeJSONWithLimit(r, &struct{}{}, 256) != nil {
		writeError(w, http.StatusBadRequest, "Invalid hosting terminal request.")
		return
	}
	if reason := a.hostingTerminalReason(&site); reason != "" {
		writeError(w, http.StatusServiceUnavailable, reason)
		return
	}
	if !a.apiRateAllowed("hosting-terminal-open:"+account.ID, 6) {
		writeError(w, http.StatusTooManyRequests, "Wait a minute before opening another terminal.")
		return
	}
	cookie, err := r.Cookie("litecp_session")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "Sign in to the hosting account again.")
		return
	}
	id, err := randomToken(24)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Cannot allocate terminal.")
		return
	}
	session := &hostingTerminal{owner: owner, accountID: account.ID, identity: identity, touched: time.Now()}
	if !reserveHostingTerminal(id, session) {
		writeError(w, http.StatusTooManyRequests, "Close an existing hosting terminal before connecting.")
		return
	}
	closeSession := func() {
		closeHostingTerminals(func(_ string, current *hostingTerminal) bool { return current == session })
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	err = checkHostingFilesystem(ctx, site)
	cancel()
	if err != nil {
		closeSession()
		log.Printf("Hosting terminal filesystem preflight rejected: %v", err)
		writeError(w, http.StatusConflict, "The website did not pass the terminal filesystem checks. Ask the administrator to review the LiteCP broker log.")
		return
	}
	ctx, cancel = context.WithTimeout(r.Context(), 10*time.Second)
	privateEntries, err := hostingTerminalPrivateEntries(ctx, siteHome(site), site.RuntimeUID)
	cancel()
	if err != nil {
		closeSession()
		log.Printf("Hosting terminal private filesystem preflight rejected: %v", err)
		writeError(w, http.StatusConflict, "The private website files could not be checked. Ask the administrator to review the LiteCP broker log.")
		return
	}
	bridge, err := startHostingTerminalBridge(r.Context(), id, site, privateEntries)
	if err != nil {
		closeSession()
		log.Printf("Hosting terminal startup failed: %v", err)
		writeError(w, http.StatusServiceUnavailable, "The isolated hosting terminal could not start. Ask the administrator to check the sandbox image and service log.")
		return
	}
	stillAuthorized := func() bool {
		active := a.hostingSession(cookie.Value)
		if active == nil || active.ID != account.ID || active.SiteID != account.SiteID {
			return false
		}
		assigned := a.store.SiteByID(active.SiteID)
		return assigned != nil && !assigned.Suspended && hostingBoundaryIdentity(*assigned) == identity
	}
	session.mu.Lock()
	if session.closed || !stillAuthorized() {
		session.mu.Unlock()
		_ = bridge.Close()
		closeSession()
		writeError(w, http.StatusUnauthorized, "Hosting terminal session ended during startup.")
		return
	}
	session.bridge = bridge
	session.mu.Unlock()
	go session.readOutput(bridge)
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			session.mu.Lock()
			expired := session.closed || time.Since(session.touched) > 5*time.Minute
			session.mu.Unlock()
			if expired || !stillAuthorized() {
				closeSession()
				return
			}
		}
	}()
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}
