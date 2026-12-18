package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepositoryPackageInstallRecoversFromDNFCrash(t *testing.T) {
	shell := memoryTestShell(t)
	helper, err := filepath.Abs("scripts/prepare-package-repositories.sh")
	if err != nil {
		t.Fatal(err)
	}
	fixture := `
set -Eeuo pipefail
source "$1"
case_name=$2
el_major=$3
package=$4
installed=0
attempts=0
case "$case_name" in existing|existing-incomplete) installed=1 ;; esac
warn() { :; }
success() { printf 'resumed\n'; }
fail() { printf '%s\n' "$*"; exit 1; }
rpm() { [[ "$*" == "-q $package" && "$installed" == 1 ]]; }
rpmdb() {
  [[ "$1" == --verifydb ]] || exit 10
  printf 'verified\n'
  [[ "$case_name" != corrupt ]]
}
dnf() {
  if [[ "$1 $2" == '-q repolist' ]]; then
    case "$package $3" in
      'epel-release --enabled')
        printf 'epel-testing EPEL Testing\n'
        case "$case_name" in incomplete|existing-incomplete) ;; *) printf 'epel EPEL 9\n' ;; esac
        ;;
      'mysql84-community-release --all')
        printf 'mysql-8.4-lts-community server disabled\n'
        [[ "$case_name" == incomplete ]] || printf 'mysql-tools-8.4-lts-community tools disabled\n'
        ;;
      'remi-release --enabled') printf 'remi-safe Safe Remi packages\n' ;;
      *) printf 'unexpected repository listing: %s\n' "$*" >&2; return 10 ;;
    esac
    return 0
  fi
  attempts=$((attempts + 1))
  printf 'install %s\n' "$*"
  case "$case_name" in
    normal|other-el) return 0 ;;
    committed|incomplete) installed=1; return 139 ;;
    retry) [[ "$attempts" == 2 ]] && return 0; return 139 ;;
    retry-committed) [[ "$attempts" != 2 ]] || installed=1; return 139 ;;
    other-error) return 2 ;;
    *) return 139 ;;
  esac
}
case "$package" in
  epel-release) litecp_install_repository_package "$el_major" "$package" "$package" --enabled epel ;;
  mysql84-community-release) litecp_prepare_mysql_repository "$el_major" ;;
  remi-release) litecp_install_repository_package "$el_major" "$package" "https://rpms.remirepo.net/enterprise/remi-release-${el_major}.rpm" --enabled remi-safe ;;
esac
printf 'continued\n'
`
	for _, tc := range []struct {
		name, version, pkg, message string
		installs, verifications     int
		exit                        int
	}{
		{"normal", "9", "epel-release", "continued", 1, 0, 0},
		{"existing", "9", "epel-release", "continued", 0, 0, 0},
		{"existing-incomplete", "9", "epel-release", "could not verify repository epel (--enabled)", 0, 0, 1},
		{"committed", "9", "epel-release", "resumed", 1, 1, 0},
		{"retry", "9", "epel-release", "--refresh install -y epel-release", 2, 1, 0},
		{"retry-committed", "9", "epel-release", "resumed", 2, 2, 0},
		{"repeated", "9", "epel-release", "DNF crashed again while installing epel-release", 2, 2, 1},
		{"corrupt", "9", "epel-release", "RPM database verification failed", 1, 1, 1},
		{"incomplete", "9", "epel-release", "could not verify repository epel (--enabled)", 1, 1, 1},
		{"other-error", "9", "epel-release", "install -y epel-release", 1, 0, 2},
		{"normal", "9", "mysql84-community-release", "el9-4.noarch.rpm", 1, 0, 0},
		{"committed", "9", "mysql84-community-release", "resumed", 1, 1, 0},
		{"incomplete", "9", "mysql84-community-release", "could not verify repository mysql-tools-8.4-lts-community (--all)", 1, 1, 1},
		{"other-el", "10", "mysql84-community-release", "el10-3.noarch.rpm", 1, 0, 0},
		{"repeated", "10", "epel-release", "install -y epel-release", 1, 0, 139},
		{"committed", "9", "remi-release", "resumed", 1, 1, 0},
	} {
		t.Run(tc.pkg+"/"+tc.version+"/"+tc.name, func(t *testing.T) {
			cmd := exec.Command(shell, "-c", fixture, "repository-test", filepath.ToSlash(helper), tc.name, tc.version, tc.pkg)
			cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(shell)+string(os.PathListSeparator)+os.Getenv("PATH"))
			output, err := cmd.CombinedOutput()
			got := strings.ReplaceAll(string(output), "\r\n", "\n")
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.exit ||
				strings.Count("\n"+got, "\ninstall ") != tc.installs ||
				strings.Count("\n"+got, "\nverified\n") != tc.verifications || !strings.Contains(got, tc.message) {
				t.Fatalf("unexpected result (%v):\n%s", err, got)
			}
		})
	}
}
