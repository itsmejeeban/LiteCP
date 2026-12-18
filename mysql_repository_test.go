package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMySQLRepositoryInstallRecoversFromDNFCrash(t *testing.T) {
	shell := memoryTestShell(t)
	helper, err := filepath.Abs("scripts/prepare-mysql-repository.sh")
	if err != nil {
		t.Fatal(err)
	}
	fixture := `
set -Eeuo pipefail
source "$1"
case_name=$2
installed=0
attempts=0
[[ "$case_name" != existing ]] || installed=1
info() { :; }
warn() { :; }
success() { printf 'resumed\n'; }
fail() { printf '%s\n' "$*"; exit 1; }
rpm() { [[ "$*" == '-q mysql84-community-release' && "$installed" == 1 ]]; }
rpmdb() {
  [[ "$1" == --verifydb ]] || exit 10
  printf 'verified\n'
  [[ "$case_name" != corrupt ]]
}
dnf() {
  if [[ "$*" == '-q repolist --all' ]]; then
    printf 'mysql-8.4-lts-community server disabled\n'
    [[ "$case_name" == incomplete ]] || printf 'mysql-tools-8.4-lts-community tools disabled\n'
    return 0
  fi
  attempts=$((attempts + 1))
  printf 'install %s\n' "$*"
  case "$case_name" in
    normal|other-el) return 0 ;;
    committed|incomplete) installed=1; return 139 ;;
    retry) [[ "$attempts" == 2 ]] && return 0; return 139 ;;
    other-error) return 2 ;;
    *) return 139 ;;
  esac
}
litecp_prepare_mysql_repository "$3"
printf 'continued\n'
`
	for _, tc := range []struct {
		name, version, message string
		installs               int
		success                bool
	}{
		{"normal", "9", "el9-4.noarch.rpm", 1, true},
		{"existing", "9", "continued", 0, true},
		{"committed", "9", "resumed", 1, true},
		{"retry", "9", "--refresh install -y", 2, true},
		{"repeated", "9", "DNF crashed again", 2, false},
		{"corrupt", "9", "RPM database verification failed", 1, false},
		{"incomplete", "9", "could not verify its MySQL 8.4 repository definitions", 1, false},
		{"other-error", "9", "el9-4.noarch.rpm", 1, false},
		{"other-el", "10", "el10-3.noarch.rpm", 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(shell, "-c", fixture, "mysql-repository-test", filepath.ToSlash(helper), tc.name, tc.version)
			cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(shell)+string(os.PathListSeparator)+os.Getenv("PATH"))
			output, err := cmd.CombinedOutput()
			got := strings.ReplaceAll(string(output), "\r\n", "\n")
			if (err == nil) != tc.success || strings.Count("\n"+got, "\ninstall ") != tc.installs || !strings.Contains(got, tc.message) {
				t.Fatalf("unexpected result (%v):\n%s", err, got)
			}
		})
	}
}
