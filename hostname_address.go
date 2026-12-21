package main

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const hostnameAddressUnit = "litecp-hostname-address.service"

func hostnameAddressEntries(data []byte, hostname string) []string {
	addresses := []string{}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(strings.SplitN(line, "#", 2)[0])
		if len(fields) < 2 || net.ParseIP(fields[0]) == nil {
			continue
		}
		for _, name := range fields[1:] {
			if strings.EqualFold(name, hostname) {
				addresses = append(addresses, fields[0])
				break
			}
		}
	}
	return addresses
}

func hostnameAddressContent(data []byte, hostname, address string) ([]byte, error) {
	ip := net.ParseIP(address)
	if !validPanelSSLHostname(hostname) || ip == nil || !ip.IsGlobalUnicast() {
		return nil, fmt.Errorf("Enter a valid unicast IPv4 or IPv6 address for the saved fully qualified hostname")
	}
	short := strings.SplitN(hostname, ".", 2)[0]
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	result := []string{}
	for _, line := range lines {
		parts := strings.SplitN(line, "#", 2)
		fields := strings.Fields(parts[0])
		if len(fields) < 2 || net.ParseIP(fields[0]) == nil {
			result = append(result, line)
			continue
		}
		kept := []string{fields[0]}
		for _, name := range fields[1:] {
			if !strings.EqualFold(name, hostname) && !strings.EqualFold(name, short) {
				kept = append(kept, name)
			}
		}
		if len(kept) == len(fields) {
			result = append(result, line)
			continue
		}
		updated := ""
		if len(kept) > 1 {
			updated = strings.Join(kept, "\t")
		}
		if len(parts) == 2 {
			updated += " #" + parts[1]
		}
		if updated != "" {
			result = append(result, updated)
		}
	}
	result = append(result, ip.String()+"\t"+hostname+" "+short)
	return []byte(strings.Join(result, "\n") + "\n"), nil
}

func (a *App) hostnameAddress(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPut {
		writeError(w, 405, "Use GET or PUT")
		return
	}
	if a.system.demo {
		writeError(w, 409, "Hostname address settings require the installed Linux server")
		return
	}
	hostname, err := os.Hostname()
	if err != nil {
		writeError(w, 500, "Could not read the saved hostname")
		return
	}
	hostname = strings.ToLower(hostname)
	info, err := os.Lstat("/etc/hosts")
	if err != nil || !info.Mode().IsRegular() {
		writeError(w, 500, "Cannot safely read the server hosts file")
		return
	}
	original, err := os.ReadFile("/etc/hosts")
	if err != nil {
		writeError(w, 500, "Could not read the server hosts file")
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, 200, map[string]any{"hostname": hostname, "addresses": hostnameAddressEntries(original, hostname)})
		return
	}
	var input struct {
		Hostname string `json:"hostname"`
		IP       string `json:"ip"`
	}
	if decodeJSONWithLimit(r, &input, 4096) != nil || input.Hostname != hostname {
		writeError(w, 409, "The saved hostname changed. Refresh this card and try again")
		return
	}
	replacement, err := hostnameAddressContent(original, hostname, strings.TrimSpace(input.IP))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if bytes.Equal(original, replacement) {
		writeJSON(w, 200, map[string]any{"hostname": hostname, "addresses": hostnameAddressEntries(original, hostname)})
		return
	}
	if err = runHostnameAddressTask(r.Context(), a.system.dataDir, hostname, strings.TrimSpace(input.IP), runCommand); err != nil {
		log.Printf("Hostname address host task failed: %v", err)
		writeError(w, 500, "Could not save the hostname address. Check the LiteCP broker and "+hostnameAddressUnit+" logs")
		return
	}
	_ = a.store.AddActivity("Local hostname address updated", hostname+" → "+strings.TrimSpace(input.IP), "info")
	writeJSON(w, 200, map[string]any{"hostname": hostname, "addresses": hostnameAddressEntries(replacement, hostname)})
}

// Let systemd open the task's journal streams. Passing the broker's stdio
// descriptors to the host unit can cause systemd to reject the start request.
func runHostnameAddressTask(ctx context.Context, dataDir, hostname, address string, run func(context.Context, time.Duration, string, ...string) (string, error)) error {
	_, err := run(ctx, 30*time.Second, "systemd-run",
		"--quiet", "--wait", "--collect", "--service-type=exec", "--unit="+hostnameAddressUnit,
		"--property=RuntimeMaxSec=25", "--property=TimeoutStopSec=3",
		"--property=StandardInput=null", "--property=StandardOutput=journal", "--property=StandardError=journal",
		"--setenv=LITECP_DATA_DIR="+dataDir,
		"--", "/usr/local/bin/litecp", "host-hostname-address", hostname, address)
	return err
}

// Runs only in the root-only transient host task, outside the broker mount namespace.
func applyHostnameAddress(ctx context.Context, dataDir, hostname, address string) error {
	current, err := os.Hostname()
	if err != nil || !strings.EqualFold(current, hostname) {
		return fmt.Errorf("saved hostname changed; refresh and retry")
	}
	info, err := os.Lstat("/etc/hosts")
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("cannot safely read server hosts file")
	}
	original, err := os.ReadFile("/etc/hosts")
	if err != nil {
		return err
	}
	replacement, err := hostnameAddressContent(original, hostname, address)
	if err != nil {
		return err
	}
	if bytes.Equal(original, replacement) {
		return nil
	}
	token, err := randomToken(12)
	if err != nil {
		return err
	}
	backup := filepath.Join(dataDir, "hostname-address", "hosts-"+token+".bak")
	if err = os.MkdirAll(filepath.Dir(backup), 0700); err != nil {
		return err
	}
	if err = writeAtomic(backup, original, 0600); err != nil {
		return err
	}
	latest, err := os.ReadFile("/etc/hosts")
	if err != nil || !bytes.Equal(latest, original) {
		return fmt.Errorf("server hosts file changed; refresh and retry")
	}
	if err = writeAtomic("/etc/hosts", replacement, info.Mode().Perm()); err != nil {
		return fmt.Errorf("save hosts file: %w", err)
	}
	if restorecon, err := exec.LookPath("restorecon"); err == nil {
		if _, err = runCommand(ctx, 10*time.Second, restorecon, "/etc/hosts"); err != nil {
			rollback := writeAtomic("/etc/hosts", original, info.Mode().Perm())
			_, _ = runCommand(ctx, 10*time.Second, restorecon, "/etc/hosts")
			return fmt.Errorf("hosts label repair failed; rollback result: %v; recovery: %s", rollback, backup)
		}
	}
	return nil
}
