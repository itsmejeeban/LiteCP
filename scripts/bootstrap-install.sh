#!/usr/bin/env bash
# Copy this launcher beside LiteCP-2.0.6-source.tar.gz and run: bash install-litecp.sh
set -Eeuo pipefail
version=8.0.43
[[ "$(id -u)" -eq 0 ]] || { echo 'Run this installer as root.' >&2; exit 1; }
log_path=/var/log/litecp-install.log
bootstrap_log=
if [[ ! -L "$log_path" && ( ! -e "$log_path" || -f "$log_path" ) ]] &&
   (umask 077; : >> "$log_path") && chmod 0600 "$log_path"; then
  bootstrap_log="$log_path"
fi
bootstrap_error() {
  if [[ -n "$bootstrap_log" ]]; then
    printf '[ERROR] %(%Y-%m-%d %H:%M:%S %z)T %s\n' -1 "$*" >> "$bootstrap_log" || true
  fi
  printf '%s\n' "$*" >&2
}
bootstrap_fail() { bootstrap_error "$*"; exit 1; }
unexpected_bootstrap_error() {
  if (( BASH_SUBSHELL == 0 )); then
    bootstrap_error "$stage failed (bootstrap-install.sh line $2, exit status $1)."
  fi
}
stage='Checking the operating system'
# Keep the stage and exit status. Command arguments can include repository authentication.
trap 'unexpected_bootstrap_error "$?" "$LINENO"' ERR
source /etc/os-release
[[ "$ID" == almalinux || "$ID" == ubuntu ]] || bootstrap_fail 'Ubuntu or AlmaLinux is required.'
stage='Checking installation tools'
echo "[1/4] $stage..."
if ! command -v curl >/dev/null || ! command -v tar >/dev/null; then
  if command -v dnf >/dev/null; then dnf install -y ca-certificates curl tar;
  else apt-get update; apt-get install -y ca-certificates curl tar; fi
fi
directory="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
archive="$directory/LiteCP-$version-source.tar.gz"
if [[ ! -f "$archive" ]]; then
  stage='Downloading the LiteCP source archive'
  echo '[2/4] Downloading the source archive (Git is not required)...'
  work="$(mktemp -d /opt/litecp-download.XXXXXXXX)"
  archive="$work/LiteCP-$version-source.tar.gz"
  # Credentials remain in memory and are passed through stdin, not a URL or file.
  token=''
  if curl --fail --location --proto '=https' --proto-redir '=https' --output "$archive" 'https://api.github.com/repos/itsmejeeban/LiteCP/tarball/main'; then
    echo 'Source archive downloaded.'
  else
    [[ -r /dev/tty ]] || bootstrap_fail 'Private repository: run in an interactive SSH terminal or supply the source tarball.'
    read -r -s -p 'GitHub read token: ' token </dev/tty; printf '\n'
    [[ -n "$token" ]] || bootstrap_fail 'A read token is required for this repository.'
    [[ "$token" != *$'\n'* && "$token" != *$'\r'* && "$token" != *'"'* && "$token" != *'\'* ]] || bootstrap_fail 'Invalid token format.'
    printf 'header = "Authorization: Bearer %s"\n' "$token" | curl --config - --fail --location --proto '=https' --proto-redir '=https' --output "$archive" 'https://api.github.com/repos/itsmejeeban/LiteCP/tarball/main'
  fi
  unset token
else
  stage='Verifying the supplied source archive'
  echo '[2/4] Using the supplied source archive...'
  if [[ -f "$archive.sha256" ]]; then (cd "$directory" && sha256sum --check "$(basename "$archive").sha256"); fi
fi
stage='Extracting the LiteCP source archive'
echo '[3/4] Extracting into a new installation directory...'
work="$(mktemp -d /opt/litecp-install.XXXXXXXX)"
mkdir "$work/source"
tar -xzf "$archive" -C "$work/source" --strip-components=1 --no-same-owner
[[ -f "$work/source/go.mod" && -f "$work/source/scripts/install.sh" ]] || bootstrap_fail 'Invalid LiteCP installation archive.'
stage='Starting the LiteCP installer'
echo '[4/4] Starting LiteCP installation...'
cd "$work/source"
exec bash scripts/install.sh
