package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func readCoturnConfig(root string) (*coturnConfig, error) {
	path := filepath.Join(root, "settings.json")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	var cfg coturnConfig
	if err != nil || json.Unmarshal(data, &cfg) != nil || cfg.validate() != nil {
		return nil, errors.New("invalid Coturn settings")
	}
	return &cfg, nil
}

// Use a single, root-only source of truth for the long-term shared secret.
// A modified configuration must not silently issue invalid credentials.
func readCoturnSecret(root string, c coturnConfig) (string, error) {
	secret, _, err := readManagedCoturn(root, c)
	return secret, err
}

func readManagedCoturn(root string, c coturnConfig) (string, []byte, error) {
	unavailable := errors.New("Cannot verify the private Coturn configuration. Check file permissions and managed settings.")
	path := filepath.Join(root, "turnserver.conf")
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0077 != 0 || fi.Size() > 65536 {
		return "", nil, unavailable
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nil, unavailable
	}
	_, tail, found := strings.Cut(string(data), "\nstatic-auth-secret=")
	secret, _, _ := strings.Cut(tail, "\n")
	expected, err := c.render(secret)
	if !found || err != nil || !matchesManagedCoturn(string(data), expected) {
		return "", nil, unavailable
	}
	return secret, data, nil
}

// Compare the entire generated file, including the secret, before using it.
// Recognize only the exact old generator or supported flag combinations.
func matchesManagedCoturn(actual, expected string) bool {
	for _, flags := range []string{"", "no-dtls\n", "no-cli\n", "no-dtls\nno-cli\n"} {
		candidate := strings.Replace(expected, "\nno-tcp-relay\n", "\n"+flags+"no-tcp-relay\n", 1)
		if actual == candidate {
			return true
		}
		if flags == "no-dtls\nno-cli\n" && actual == strings.Replace(candidate, "\ndenied-peer-ip=::1-", "\ndenied-peer-ip=::-", 1) {
			return true
		}
	}
	return false
}

func coturnEnabled(ctx context.Context) bool {
	out, err := runCommand(ctx, 5*time.Second, "systemctl", "is-enabled", coturnUnit)
	return err == nil && out == "enabled"
}

func coturnPackage(ctx context.Context, osID string) (string, bool, error) {
	if osID == "ubuntu" {
		v, err := runCommand(ctx, 5*time.Second, "env", "LC_ALL=C", "dpkg-query", "-W", "-f=${Status} ${Version}", "coturn")
		if err == nil {
			if strings.Contains(v, " ok installed ") {
				f := strings.Fields(v)
				return f[len(f)-1], true, nil
			}
			if strings.Contains(v, "config-files") || strings.Contains(v, "not-installed") {
				return "", false, nil
			}
		}
		if strings.Contains(v, "no packages found matching") {
			return "", false, nil
		}
		return "", false, errors.New("Cannot verify the Coturn package. Check the dpkg database.")
	}
	v, err := runCommand(ctx, 5*time.Second, "env", "LC_ALL=C", "rpm", "-q", "--qf", "%{VERSION}-%{RELEASE}", "coturn")
	if err == nil {
		return v, true, nil
	}
	if strings.Contains(v, "is not installed") {
		return "", false, nil
	}
	return "", false, errors.New("Could not query the Coturn package. Check the RPM database.")
}

func coturnMainPID(ctx context.Context) string {
	s, err := runCommand(ctx, 4*time.Second, "systemctl", "show", "--property=MainPID", "--value", coturnUnit)
	n, e := strconv.Atoi(s)
	if err != nil || e != nil || n < 2 {
		return ""
	}
	return s
}

func coturnStats(c coturnConfig, properties, sockets, pid string) map[string]uint64 {
	stats := map[string]uint64{}
	for _, p := range strings.Split(properties, "\n") {
		key, value, _ := strings.Cut(p, "=")
		k := map[string]string{"IPIngressBytes": "received", "IPEgressBytes": "sent"}[key]
		if n, err := strconv.ParseUint(value, 10, 64); err == nil && n != ^uint64(0) && k != "" {
			stats[k] = n
		}
	}
	if pid != "" {
		active := map[int]bool{}
		for _, s := range strings.Split(sockets, "\n") {
			fields := strings.Fields(s)
			if len(fields) < 5 || !strings.Contains(s, "pid="+pid+",") {
				continue
			}
			// ss -uanp omits the transport column when only UDP is requested.
			for _, f := range fields[:5] {
				host, port, err := net.SplitHostPort(f)
				if err == nil && host == c.ListenIP {
					if n, e := strconv.Atoi(port); e == nil && n >= c.RelayMin && n <= c.RelayMax {
						active[n] = true
					}
					break
				}
			}
		}
		stats["connections"] = uint64(len(active))
	}
	return stats
}

var coturnSensitiveLine = regexp.MustCompile(`(?i)secret|password|credential|authorization|private.key|nonce|[a-z0-9_+/=-]{40,}`)

func coturnLogs(output string) []string {
	var logs []string
	for _, s := range strings.Split(output, "\n") {
		s = strings.TrimSpace(s)
		if s == "" || coturnSensitiveLine.MatchString(s) {
			continue
		}
		if len(s) > 420 {
			s = s[:420] + "..."
		}
		logs = append(logs, s)
	}
	return logs
}

func coturnStatus(ctx context.Context, saved *coturnConfig, version string, installed, summary bool) map[string]any {
	result := map[string]any{"supported": true, "installed": installed, "managed": saved != nil, "version": version, "running": false, "enabled": false, "firewall": false}
	var properties string
	if installed {
		properties, _ = runCommand(ctx, 5*time.Second, "systemctl", "show", coturnUnit, "-p", "ActiveState,UnitFileState,IPIngressBytes,IPEgressBytes")
		result["running"] = strings.Contains("\n"+properties+"\n", "\nActiveState=active\n")
		result["enabled"] = strings.Contains("\n"+properties+"\n", "\nUnitFileState=enabled\n")
	}
	if summary {
		return result
	}
	if saved == nil {
		if installed {
			result["message"] = "The existing installation is unmanaged and will be left unchanged."
		} else {
			result["config"] = defaultCoturnConfig(ctx)
		}
		return result
	}
	c := *saved
	result["firewall"] = c.FirewallZone != ""
	c.FirewallZone = ""
	result["config"] = c
	result["urls"] = c.urls()
	if !installed {
		return result
	}
	if result["running"] == true {
		pid := coturnMainPID(ctx)
		sockets, err := runCommand(ctx, 4*time.Second, "ss", "-H", "-uanp", "sport", ">=", strconv.Itoa(c.RelayMin), "and", "sport", "<=", strconv.Itoa(c.RelayMax))
		if err != nil {
			pid = ""
		}
		result["stats"] = coturnStats(c, properties, sockets, pid)
	}
	if lines, err := runCommand(ctx, 5*time.Second, "journalctl", "-u", coturnUnit, "--no-pager", "--quiet", "-n", "60", "-o", "short-iso"); err == nil {
		result["logs"] = coturnLogs(lines)
	}
	return result
}
