package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const coturnRoot = "/etc/litecp/coturn"
const coturnUnit = "coturn.service"

var coturnMu sync.Mutex

type coturnRequest struct {
	Action          string        `json:"action"`
	Config          *coturnConfig `json:"config,omitempty"`
	ApproveFirewall bool          `json:"approveFirewall"`
}

func (req coturnRequest) validate() error {
	switch req.Action {
	case "install", "configure":
		if req.Config == nil || req.Config.FirewallZone != "" {
			return errors.New("Supply only the Coturn settings shown in the editor.")
		}
		return req.Config.validate()
	case "enable", "disable", "update", "uninstall", "start", "stop", "restart", "test", "credentials", "secret":
		if req.Config != nil || req.ApproveFirewall {
			return errors.New("This action only accepts the saved Coturn configuration.")
		}
		return nil
	default:
		return errors.New("Choose a supported Coturn action.")
	}
}

func (s *System) supportsCoturn() bool {
	return !s.demo && (s.os.ID == "almalinux" || s.os.ID == "ubuntu")
}

func (a *App) coturnAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !requestIsHTTPS(r) || !a.signedInAPIOwner(r) || !validOrigin(r) {
		writeError(w, 403, "Sign in as the LiteCP panel owner over HTTPS to manage Coturn.")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		writeError(w, 405, "Use GET or POST.")
		return
	}
	if !a.system.supportsCoturn() {
		if r.Method == http.MethodGet {
			writeJSON(w, 200, map[string]any{"supported": false, "message": "Coturn management requires a live Ubuntu or AlmaLinux server."})
		} else {
			writeError(w, 409, "Coturn management requires a live Ubuntu or AlmaLinux server.")
		}
		return
	}
	if !coturnMu.TryLock() {
		writeError(w, 409, "A Coturn operation is still running. Refresh in a moment.")
		return
	}
	defer coturnMu.Unlock()
	saved, err := readCoturnConfig(coturnRoot)
	if err != nil {
		writeError(w, 500, "Cannot verify the LiteCP Coturn settings. Review the managed configuration before continuing.")
		return
	}
	version, installed, err := coturnPackage(r.Context(), a.system.os.ID)
	if err != nil {
		writeError(w, 502, err.Error())
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, 200, coturnStatus(r.Context(), saved, version, installed, r.URL.Query().Get("summary") == "1"))
		return
	}
	var req coturnRequest
	if decodeJSONWithLimit(r, &req, 4096) != nil {
		writeError(w, 400, "Invalid Coturn request.")
		return
	}
	if err := req.validate(); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if installed && saved == nil {
		writeError(w, 409, "LiteCP will not change an existing unmanaged Coturn installation.")
		return
	}
	if (req.Action == "install") == installed || (saved == nil && req.Action != "install") {
		writeError(w, 409, "The installation state has changed. Refresh Coturn and try again.")
		return
	}
	if (req.Action == "start" || req.Action == "restart") && !coturnEnabled(r.Context()) {
		writeError(w, 409, "Enable Coturn before running this action.")
		return
	}
	if !a.apiRateAllowed("coturn-"+req.Action, 6) {
		writeError(w, 429, "Wait before repeating this Coturn action.")
		return
	}
	result, err := a.coturnAction(r.Context(), req, saved)
	outcome := "success"
	if err != nil || result["passed"] == false {
		outcome = "failed"
	}
	_ = a.store.AddActivity("Coturn "+req.Action, "Panel owner requested a Coturn action.", outcome)
	if err != nil {
		writeError(w, 502, err.Error())
		return
	}
	writeJSON(w, 200, result)
}

func (a *App) coturnAction(ctx context.Context, req coturnRequest, saved *coturnConfig) (map[string]any, error) {
	result := map[string]any{}
	if req.Action == "test" || req.Action == "credentials" || req.Action == "secret" {
		secret, err := readCoturnSecret(coturnRoot, *saved)
		if err != nil {
			return nil, err
		}
		if req.Action == "secret" {
			result["secret"] = secret
			return result, nil
		}
		expiry := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
		if req.Action == "test" {
			expiry = time.Now().UTC().Add(time.Minute)
		}
		user, password, err := coturnCredentials(secret, expiry)
		if err != nil {
			return nil, err
		}
		if req.Action == "credentials" {
			result["username"], result["password"], result["expiresAt"] = user, password, expiry
			return result, nil
		}
		udp, tcp, tls := coturnListeners(ctx, *saved)
		checks := runCoturnDiagnostics(ctx, *saved, user, password, udp, tcp, tls, nil)
		return coturnTestResult(checks), nil
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.New("Coturn request cancelled.")
	}
	// Finish host changes and any required compensation even if the panel
	// connection closes while packages are being installed.
	op, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	if err := a.changeCoturn(op, req, saved); err != nil {
		return nil, err
	}
	result["message"] = map[string]string{"install": "Coturn installed and enabled at startup.", "enable": "Coturn enabled and started.", "disable": "Coturn stopped and disabled at startup.", "configure": "Coturn settings saved.", "uninstall": "Coturn uninstalled.", "update": "Coturn package update completed.", "start": "Coturn started.", "stop": "Coturn stopped.", "restart": "Coturn restarted."}[req.Action]
	return result, nil
}

func sameCoturnPorts(a, b coturnConfig) bool {
	return a.ListenIP == b.ListenIP && a.Port == b.Port && a.TLSPort == b.TLSPort && a.RelayMin == b.RelayMin && a.RelayMax == b.RelayMax
}

func coturnFirewallPlan(req coturnRequest, saved *coturnConfig) (old, next *coturnConfig, err error) {
	if saved != nil && saved.FirewallZone != "" {
		old = saved
	}
	if req.Action == "uninstall" {
		return old, nil, nil
	}
	if req.Config == nil {
		return nil, nil, nil
	}
	if req.ApproveFirewall {
		return old, req.Config, nil
	}
	if old != nil {
		if !sameCoturnPorts(*old, *req.Config) {
			return nil, nil, errors.New("Approve the new firewall ports before changing the managed listeners or range.")
		}
		req.Config.FirewallZone = old.FirewallZone
	}
	return nil, nil, nil
}

func (a *App) changeCoturn(ctx context.Context, req coturnRequest, saved *coturnConfig) error {
	old, next, err := coturnFirewallPlan(req, saved)
	if err != nil {
		return err
	}
	var cert, secret string
	if req.Config != nil {
		c := *req.Config
		if !coturnLocalAddress(c.ListenIP) {
			return errors.New("The listening IPv4 address must belong to this server.")
		}
		if err := checkCoturnPorts(ctx, c); err != nil {
			return err
		}
		cert, err = coturnCertificate(c.Hostname)
		if err != nil {
			return err
		}
		if saved != nil {
			secret, err = readCoturnSecret(coturnRoot, *saved)
		} else {
			secret, err = randomToken(32)
		}
		if err != nil {
			return errors.New("Cannot prepare the Coturn secret. Existing configuration preserved.")
		}
	}
	if saved != nil && req.Action != "stop" && req.Action != "disable" && req.Action != "uninstall" && req.Config == nil {
		if _, err = readCoturnSecret(coturnRoot, *saved); err != nil {
			return err
		}
	}
	var rollback func() error
	if old != nil || next != nil {
		a.firewallMu.Lock()
		defer a.firewallMu.Unlock()
		rollback, err = applyCoturnFirewall(ctx, old, next)
		if err != nil {
			return err
		}
	}
	err = runCoturnTask(ctx, a.system.dataDir, req, saved, secret, cert)
	if err != nil && rollback != nil {
		if undoErr := rollback(); undoErr != nil {
			return fmt.Errorf("%w %v", err, undoErr)
		}
	}
	return err
}

func coturnLocalAddress(address string) bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		ip, _, _ := net.ParseCIDR(addr.String())
		if ip.String() == address {
			return true
		}
	}
	return false
}

func checkCoturnPorts(ctx context.Context, c coturnConfig) error {
	sockets, err := runCommand(ctx, 5*time.Second, "ss", "-H", "-lntup")
	if err != nil {
		return errors.New("Cannot verify the listening ports. Check iproute.")
	}
	return coturnPortConflict(c, sockets, coturnMainPID(ctx))
}

func coturnPortConflict(c coturnConfig, sockets, pid string) error {
	for _, row := range strings.Split(sockets, "\n") {
		f := strings.Fields(row)
		if len(f) < 6 || (pid != "" && strings.Contains(row, "pid="+pid+",")) {
			continue
		}
		ip, port, err := net.SplitHostPort(f[4])
		if err != nil || (ip != "*" && ip != "0.0.0.0" && ip != "::" && ip != c.ListenIP) {
			continue
		}
		n, _ := strconv.Atoi(port)
		if n == c.Port || (f[0] == "tcp" && n == c.TLSPort) || (f[0] == "udp" && n >= c.RelayMin && n <= c.RelayMax) {
			return fmt.Errorf("Port %d/%s is already in use. Choose different Coturn ports.", n, f[0])
		}
	}
	return nil
}

func coturnTestResult(checks coturnReport) map[string]any {
	passed := len(checks) > 0
	for _, check := range checks {
		if check.Status != "passed" {
			passed = false
			break
		}
	}
	message := "All server-side checks passed. Test a relay-only call from separate networks to verify external reachability."
	if !passed {
		message = "Some checks did not pass. Review each result below and retry."
	}
	return map[string]any{"checks": checks, "passed": passed, "message": message}
}

// Verify that the active managed service owns the listeners. A different
// process bound to the configured port must not receive a TURN auth attempt.
func coturnListeners(ctx context.Context, cfg coturnConfig) (udp, tcp, tls bool) {
	state, err := runCommand(ctx, 4*time.Second, "systemctl", "is-active", coturnUnit)
	if err != nil || state != "active" {
		return
	}
	pid := coturnMainPID(ctx)
	if pid == "" || !coturnLocalAddress(cfg.ListenIP) {
		return
	}
	sockets, err := runCommand(ctx, 4*time.Second, "ss", "-H", "-lntup")
	if err != nil {
		return
	}
	return ownedCoturnListeners(cfg, sockets, pid)
}

func ownedCoturnListeners(cfg coturnConfig, sockets, pid string) (udp, tcp, tls bool) {
	if pid == "" {
		return
	}
	owned := make(map[string]bool)
	foreign := make(map[string]bool)
	for _, row := range strings.Split(sockets, "\n") {
		fields := strings.Fields(row)
		if len(fields) < 5 {
			continue
		}
		ip, port, err := net.SplitHostPort(fields[4])
		if err != nil || ip != cfg.ListenIP {
			continue
		}
		key := fields[0] + ":" + port
		if strings.Contains(row, "pid="+pid+",") {
			owned[key] = true
		} else {
			foreign[key] = true
		}
	}
	has := func(proto string, port int) bool {
		key := proto + ":" + strconv.Itoa(port)
		return owned[key] && !foreign[key]
	}
	return has("udp", cfg.Port), has("tcp", cfg.Port), has("tcp", cfg.TLSPort)
}
