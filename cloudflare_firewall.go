package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var cloudflareFirewallMu sync.Mutex

type cloudflareNetworks struct {
	IPv4 []string `json:"ipv4"`
	IPv6 []string `json:"ipv6"`
}

func parseCloudflareNetworks(text string, ipv6 bool) ([]string, error) {
	values := []string{}
	seen := map[string]bool{}
	for _, line := range strings.Fields(text) {
		prefix, err := netip.ParsePrefix(line)
		if err != nil || prefix.Addr().Is6() != ipv6 || prefix.Bits() == 0 || !prefix.Addr().IsGlobalUnicast() || prefix.Addr().IsPrivate() || prefix.Addr().Is4In6() || prefix != prefix.Masked() {
			return nil, fmt.Errorf("invalid Cloudflare network list")
		}
		if !seen[prefix.String()] {
			values = append(values, prefix.String())
			seen[prefix.String()] = true
		}
	}
	if len(values) < 2 || len(values) > 256 {
		return nil, fmt.Errorf("Cloudflare network list is empty or unexpectedly sized")
	}
	return values, nil
}
func fetchCloudflareNetworks(ctx context.Context) (cloudflareNetworks, error) {
	var result cloudflareNetworks
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return fmt.Errorf("Cloudflare list redirects are not accepted")
	}}
	for i, url := range []string{"https://www.cloudflare.com/ips-v4/", "https://www.cloudflare.com/ips-v6/"} {
		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			return result, err
		}
		response, err := client.Do(req)
		if err != nil {
			return result, err
		}
		content, readErr := io.ReadAll(io.LimitReader(response.Body, 32769))
		response.Body.Close()
		if readErr != nil || response.StatusCode != 200 || len(content) > 32768 {
			return result, fmt.Errorf("Cloudflare IP list download failed")
		}
		values, err := parseCloudflareNetworks(string(content), i == 1)
		if err != nil {
			return result, err
		}
		if i == 0 {
			result.IPv4 = values
		} else {
			result.IPv6 = values
		}
	}
	return result, nil
}
func cloudflareGuard(rule FirewallRule, networks cloudflareNetworks) string {
	name := fmt.Sprintf("litecp_cf_%d_%s", rule.Port, rule.Protocol)
	return fmt.Sprintf("add table inet %s\ndelete table inet %s\ntable inet %s {\nset cf4 { type ipv4_addr; flags interval; elements = { %s }; }\nset cf6 { type ipv6_addr; flags interval; elements = { %s }; }\nchain input { type filter hook input priority -310; policy accept;\niifname lo accept\n%s dport %d ip saddr @cf4 accept\n%s dport %d ip6 saddr @cf6 accept\n%s dport %d drop\n}\n}\n", name, name, name, strings.Join(networks.IPv4, ", "), strings.Join(networks.IPv6, ", "), rule.Protocol, rule.Port, rule.Protocol, rule.Port, rule.Protocol, rule.Port)
}

// A separate early input chain drops direct connections before broad installer
// allow rules. Its persistent boot unit starts before network configuration.
func (s *System) applyCloudflareFirewall(ctx context.Context, rule FirewallRule, remove bool) error {
	cloudflareFirewallMu.Lock()
	defer cloudflareFirewallMu.Unlock()
	if s.demo {
		return nil
	}
	name := fmt.Sprintf("litecp_cf_%d_%s", rule.Port, rule.Protocol)
	if remove {
		script := `set -e
name=$1;port=$2;protocol=$3;backend=$4;profile_only=$5
if [[ $profile_only == 1 ]]; then
 : # The linked required-port rule owns its allow selector.
elif [[ $backend == firewalld ]]; then
 for family in ipv4 ipv6; do
  firewall-cmd --permanent --zone=public --remove-rich-rule="rule family=\"$family\" priority=\"-90\" port port=\"$port\" protocol=\"$protocol\" accept"
 done
 firewall-cmd --reload
else
 ufw --force delete allow "$port/$protocol" comment "$name"
fi
systemctl disable "$name.service"
printf 'add table inet %s\ndelete table inet %s\n' "$name" "$name" | nft -f -
echo 'Cloudflare-only restriction removed; other firewall rules remain unchanged.'
`
		return runCloudflareFirewallUnit(ctx, s.dataDir, 45*time.Second, runCommand, script, "", name, fmt.Sprint(rule.Port), rule.Protocol, s.firewallBackend(), cloudflareProfileOnly(rule))
	}
	output, probeErr := runFirewallCommand(ctx, 10*time.Second, "/usr/sbin/sshd", "-T")
	if probeErr != nil {
		return fmt.Errorf("cannot verify SSH ports before applying restriction: %w", probeErr)
	}
	if err := verifyCloudflareSSHPort(output, savedFirewallSSHPorts(s.dataDir), rule.Port); err != nil {
		return err
	}
	networks, err := fetchCloudflareNetworks(ctx)
	if err != nil {
		return fmt.Errorf("Cloudflare rules unchanged: %w", err)
	}
	return s.installCloudflareGuard(ctx, rule, networks)
}

func verifyCloudflareSSHPort(output string, saved []string, port int) error {
	if containsString(saved, strconv.Itoa(port)+"/tcp") {
		return fmt.Errorf("Cloudflare-only access cannot restrict the SSH port")
	}
	verified := false
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[0] != "port" {
			continue
		}
		sshPort, err := strconv.Atoi(fields[1])
		if err != nil || sshPort < 1 || sshPort > 65535 {
			continue
		}
		verified = true
		if sshPort == port {
			return fmt.Errorf("Cloudflare-only access cannot restrict the SSH port")
		}
	}
	if !verified {
		return fmt.Errorf("cannot verify SSH ports before applying restriction: sshd reported no valid ports")
	}
	return nil
}

// Let systemd open private files for the script, nft input, and diagnostics so
// the host unit does not inherit the sandboxed broker's file descriptors.
func runCloudflareFirewallUnit(ctx context.Context, dataDir string, timeout time.Duration, run func(context.Context, time.Duration, string, ...string) (string, error), script, input string, args ...string) error {
	dir, err := os.MkdirTemp(dataDir, ".cloudflare-firewall-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	scriptPath := filepath.Join(dir, "apply.sh")
	if err := os.WriteFile(scriptPath, []byte(script), 0600); err != nil {
		return err
	}
	inputPath := filepath.Join(dir, "rules.nft")
	if err := os.WriteFile(inputPath, []byte(input), 0600); err != nil {
		return err
	}
	logPath := filepath.Join(dir, "output.log")
	systemdArgs := []string{"--quiet", "--wait", "--collect", "--service-type=exec",
		fmt.Sprintf("--property=RuntimeMaxSec=%d", int((timeout-5*time.Second)/time.Second)),
		"--property=TimeoutStopSec=5",
		"--property=UMask=0077",
		"--property=StandardInput=file:" + inputPath,
		"--property=StandardOutput=append:" + logPath,
		"--property=StandardError=inherit",
		"--", "/bin/bash", scriptPath,
	}
	if _, err := run(ctx, timeout, "systemd-run", append(systemdArgs, args...)...); err != nil {
		log, openErr := os.Open(logPath)
		if openErr == nil {
			defer log.Close()
			output, _ := io.ReadAll(io.LimitReader(log, 4096))
			if message := strings.TrimSpace(string(output)); message != "" {
				return fmt.Errorf("%w: %s", err, message)
			}
		}
		return err
	}
	return nil
}

func (s *System) installCloudflareGuard(ctx context.Context, rule FirewallRule, networks cloudflareNetworks) error {
	name := fmt.Sprintf("litecp_cf_%d_%s", rule.Port, rule.Protocol)
	// Pass the validated rules as input to nft; only fixed arguments enter the script.
	script := `set -Eeuo pipefail
name=$1; port=$2; protocol=$3; backend=$4; profile_only=$5
command -v nft >/dev/null || { echo 'Install the nftables package before using Cloudflare-only access.' >&2; exit 1; }
install -d -m 0700 /etc/litecp-cloudflare
config=/etc/litecp-cloudflare/$name.nft
previous=''
if [[ -f $config ]]; then previous=$(mktemp /etc/litecp-cloudflare/previous.XXXXXX); cp -p "$config" "$previous"; fi
rollback() {
 status=$?; trap - ERR
 if [[ -n $previous ]]; then
  nft -f "$previous" && install -m 0600 "$previous" "$config" || echo 'Previous Cloudflare guard could not be restored; inspect nftables immediately.' >&2
 else
  systemctl disable "$name.service" 2>/dev/null || true
  # Keep the guard in place if removing its new broad allow fails.
  if [[ $profile_only == 1 ]]; then
   printf 'add table inet %s\ndelete table inet %s\n' "$name" "$name" | nft -f -
  elif [[ $backend == firewalld ]]; then
   for family in ipv4 ipv6; do firewall-cmd --permanent --zone=public --remove-rich-rule="rule family=\"$family\" priority=\"-90\" port port=\"$port\" protocol=\"$protocol\" accept" || true; done
   firewall-cmd --reload && printf 'add table inet %s\ndelete table inet %s\n' "$name" "$name" | nft -f -
  else
   ufw --force delete allow "$port/$protocol" comment "$name" && printf 'add table inet %s\ndelete table inet %s\n' "$name" "$name" | nft -f -
  fi
 fi
 exit "$status"
}
trap rollback ERR
candidate=$(mktemp /etc/litecp-cloudflare/candidate.XXXXXX)
cat > "$candidate"
nft -c -f "$candidate"
nft -f "$candidate"
install -m 0600 "$candidate" "$config"
# These accepts only open the selected port in the host firewall. The early
# nftables chain still rejects every non-Cloudflare source on that port.
if [[ $profile_only == 1 ]]; then
 : # Preserve the separately managed profile allow selector and its comment.
elif [[ $backend == firewalld ]]; then
 for family in ipv4 ipv6; do
  firewall-cmd --permanent --zone=public --add-rich-rule="rule family=\"$family\" priority=\"-90\" port port=\"$port\" protocol=\"$protocol\" accept"
 done
 firewall-cmd --reload
else
 grep -q '^IPV6=yes' /etc/default/ufw || { echo 'Enable IPv6 in UFW before using Cloudflare IPv4 + IPv6 access.' >&2; exit 1; }
 ufw allow "$port/$protocol" comment "$name"
fi
nft -f "$candidate"
nft_path=$(command -v nft)
cat > "/etc/systemd/system/$name.service" <<UNIT
[Unit]
Description=LiteCP Cloudflare-only port $port/$protocol
DefaultDependencies=no
After=local-fs.target
Before=network-pre.target
Wants=network-pre.target
[Service]
Type=oneshot
ExecStart=$nft_path -f $config
RemainAfterExit=yes
[Install]
WantedBy=network-pre.target
UNIT
systemctl daemon-reload
systemctl enable "$name.service"
`
	err := runCloudflareFirewallUnit(ctx, s.dataDir, 90*time.Second, runCommand, script, cloudflareGuard(rule, networks), name, fmt.Sprint(rule.Port), rule.Protocol, s.firewallBackend(), cloudflareProfileOnly(rule))
	if err != nil {
		return fmt.Errorf("Cloudflare restriction could not be fully configured; check firewall status before retrying: %w", err)
	}
	return nil
}

func cloudflareProfileOnly(rule FirewallRule) string {
	if rule.ProfileKey != "" {
		return "1"
	}
	return "0"
}
func (a *App) startCloudflareFirewallUpdates() {
	if a.system.demo {
		return
	}
	go func() {
		// Existing boot guards remain active during a failed refresh. Never replace
		// a working list with a partial, empty or invalid download.
		for {
			rules := a.store.PublicState().FirewallRules
			found := false
			for _, rule := range rules {
				if rule.Source == "cloudflare" {
					found = true
					break
				}
			}
			if found {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
				cloudflareFirewallMu.Lock()
				networks, err := fetchCloudflareNetworks(ctx)
				if err == nil {
					for _, rule := range a.store.PublicState().FirewallRules {
						if rule.Source == "cloudflare" {
							name := fmt.Sprintf("litecp_cf_%d_%s.service", rule.Port, rule.Protocol)
							if _, activeErr := runCommand(ctx, 5*time.Second, "systemctl", "is-enabled", name); activeErr != nil {
								continue
							}
							if err = a.system.installCloudflareGuard(ctx, rule, networks); err != nil {
								break
							}
						}
					}
				}
				cloudflareFirewallMu.Unlock()
				cancel()
				if err != nil {
					a.store.AddActivity("Cloudflare firewall refresh failed", "Existing restrictions retained: "+err.Error(), "warning")
				}
			}
			time.Sleep(24 * time.Hour)
		}
	}()
}
