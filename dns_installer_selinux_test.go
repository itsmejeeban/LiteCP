package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDNSInstallerUsesSELinuxPolicyRuntimePath(t *testing.T) {
	shell := memoryTestShell(t)
	data, err := os.ReadFile("scripts/install-dns.sh")
	if err != nil {
		t.Fatal(err)
	}
	source := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.Contains(source, "restorecon -R /run/litecp-dns") {
		t.Fatal("the DNS unit must label the real runtime directory")
	}
	const start = "if command -v selinuxenabled >/dev/null && selinuxenabled; then"
	_, block, found := strings.Cut(source, start)
	if !found {
		t.Fatal("DNS installer SELinux block not found")
	}
	block, _, found = strings.Cut(block, "if [[ -f /etc/apparmor.d/usr.sbin.named ]]")
	if !found {
		t.Fatal("DNS installer SELinux block end not found")
	}
	const helper = `source "$(dirname -- "${BASH_SOURCE[0]}")/selinux-runtime.sh"`
	if !strings.Contains(block, helper) {
		t.Fatal("DNS installer must source the SELinux runtime helper")
	}
	block = strings.Replace(block, helper, strings.ReplaceAll(selinuxRuntimeScript, "\r\n", "\n"), 1)
	fixture := `
set -euo pipefail
mode=$1
selinuxenabled() { [[ "$mode" != disabled ]]; }
semanage() {
  if [[ "$*" == 'fcontext -l' ]]; then
    printf '%s\n' 'SELinux Distribution fcontext Equivalence'
    case "$mode" in
      legacy|existing) printf '%s\n' '/run = /var/run' ;;
      current) printf '%s\n' '/var/run = /run' ;;
      list-failed) return 1 ;;
    esac
    return 0
  fi
  [[ "$1" == fcontext && "$3" == -t ]] || exit 50
  printf '%s %s %s\n' "$2" "$4" "$5"
  if [[ "$mode" == existing && "$2" == -a && "$4" == named_var_run_t ]]; then return 1; fi
}
restorecon() { printf 'restorecon %s\n' "$*"; }
` + start + block
	const config = "-a named_conf_t /etc/litecp/dns(/.*)?\n"
	const relabel = "\nrestorecon -R /etc/litecp/dns"
	for _, tc := range []struct {
		name, output string
		exit         int
	}{
		{"legacy", config + "-a named_var_run_t /var/run/litecp-dns(/.*)?" + relabel, 0},
		{"existing", config + "-a named_var_run_t /var/run/litecp-dns(/.*)?\n-m named_var_run_t /var/run/litecp-dns(/.*)?" + relabel, 0},
		{"current", config + "-a named_var_run_t /run/litecp-dns(/.*)?" + relabel, 0},
		{"no-equivalence", config + "-a named_var_run_t /run/litecp-dns(/.*)?" + relabel, 0},
		{"disabled", "", 0},
		{"list-failed", "Could not read SELinux file context equivalences.", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(shell, "-c", fixture, "dns-selinux-test", tc.name)
			cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(shell)+string(os.PathListSeparator)+os.Getenv("PATH"))
			output, err := cmd.CombinedOutput()
			got := strings.TrimSpace(strings.ReplaceAll(string(output), "\r\n", "\n"))
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.exit || got != tc.output {
				t.Fatalf("unexpected installer result (%v):\n%s", err, got)
			}
		})
	}
}
