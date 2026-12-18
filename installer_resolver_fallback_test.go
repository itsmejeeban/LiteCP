package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestInstallerResolverFallbackRequiresPreWriteMismatchAndWorkingDNS(t *testing.T) {
	shell := memoryTestShell(t)
	data, err := os.ReadFile("scripts/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	_, block, found := strings.Cut(string(data), "keep_system_resolvers() {")
	if !found {
		t.Fatal("installer resolver block missing")
	}
	block, _, found = strings.Cut(block, "ADMIN_USERNAME=")
	if !found {
		t.Fatal("installer resolver block has no end")
	}
	const resolverCommand = "/usr/local/bin/litecp ensure-default-resolvers"
	if !strings.Contains(block, resolverCommand) {
		t.Fatal("installer resolver command missing")
	}
	block = strings.ReplaceAll(block, resolverCommand, "probe_resolver_enforcement")
	fixture := `
set -Eeuo pipefail
mode=$1
mismatch_status=$2
SOURCE_DIR=/fixture
unset LITECP_KEEP_SYSTEM_RESOLVERS
if [[ "$mode" == opt-out ]]; then LITECP_KEEP_SYSTEM_RESOLVERS=1; fi
info() { :; }
warn() { printf 'warning\n'; }
success() { printf 'kept\n'; }
fail() { printf '%s\n' "$*"; exit 1; }
probe_resolver_enforcement() {
  printf 'enforcement\n'
  case "$mode" in
    success) return 0 ;;
    mismatch|broken-dns) return "$mismatch_status" ;;
    other-error) return 1 ;;
    *) exit 50 ;;
  esac
}
timeout() {
  [[ "$*" == '15 getent ahosts github.com' ]] || exit 51
  [[ "$mode" != broken-dns ]]
}
cp() { printf 'copy-unit\n'; }
systemctl() {
  case "$*" in
    'cat litecp-resolvers.timer'|'cat litecp-resolvers.service') [[ "$mode" == mismatch ]] ;;
    'disable --now litecp-resolvers.timer') printf 'disable-timer\n' ;;
    'stop litecp-resolvers.service') printf 'stop-service\n' ;;
    'daemon-reload') : ;;
    'enable --now litecp-resolvers.timer') printf 'enable-timer\n' ;;
    *) exit 52 ;;
  esac
}
keep_system_resolvers() {` + block
	for _, tc := range []struct {
		name, output string
		exit         int
	}{
		{"success", "enforcement\ncopy-unit\ncopy-unit\nenable-timer", 0},
		{"mismatch", "enforcement\nwarning\ndisable-timer\nstop-service\nkept", 0},
		{"opt-out", "kept", 0},
		{"broken-dns", "enforcement\nwarning\nThe existing system resolvers could not resolve github.com. Restore DNS before continuing installation.", 1},
		{"other-error", "enforcement\nCould not enforce Google DNS. If the server's existing DNS works, rerun the installer with LITECP_KEEP_SYSTEM_RESOLVERS=1.", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(shell, "-c", strings.ReplaceAll(fixture, "\r\n", "\n"), "resolver-installer-test", tc.name, strconv.Itoa(resolverVersionMismatchExit))
			cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(shell)+string(os.PathListSeparator)+os.Getenv("PATH"))
			output, err := cmd.CombinedOutput()
			got := strings.TrimSpace(strings.ReplaceAll(string(output), "\r\n", "\n"))
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.exit || got != tc.output {
				t.Fatalf("unexpected installer result (%v):\n%s", err, got)
			}
		})
	}
}
