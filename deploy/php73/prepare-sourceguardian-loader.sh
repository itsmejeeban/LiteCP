#!/usr/bin/env bash
# Validate a downloaded vendor loader before replacing the installed copy.
set -Eeuo pipefail
export LC_ALL=C

[[ $# == 5 ]] || { echo 'Expected distribution, staged loader, PHP CLI, PHP FPM and destination.' >&2; exit 2; }
distribution=$1 source_loader=$2 php_cli=$3 php_fpm=$4 destination=$5

# Probe in the extension directory so the loader can map executable pages
# even if the download directory is mounted noexec. The final rename leaves
# running PHP workers on their original mapped copy until the service restarts.
loader=$(mktemp --suffix=.lin "${destination}.litecp-XXXXXX")
trap 'rm -f -- "$loader"' EXIT
install -m 0644 "$source_loader" "$loader"

probe_loader() {
  local cli_status=0 fpm_status=0 cli_output fpm_output
  cli_output=$("$php_cli" -n -d "zend_extension=$loader" -r 'exit(function_exists("sg_load") ? 0 : 1);' 2>&1) || cli_status=$?
  fpm_output=$("$php_fpm" -n -d "zend_extension=$loader" -m 2>&1) || fpm_status=$?
  if ((cli_status == 0 && fpm_status == 0)) && grep -ixq sourceguardian <<< "$fpm_output"; then
    return 0
  fi
  printf 'SourceGuardian CLI probe (exit %s): %s\nSourceGuardian FPM probe (exit %s): %s\n' \
    "$cli_status" "$cli_output" "$fpm_status" "$fpm_output"
  return 1
}

install_linker_tools() {
  if command -v patchelf >/dev/null && grep -Eq '^[[:space:]]*libudev[.]so[.]1[[:space:]]' <<< "$(ldconfig -p 2>/dev/null)"; then
    return 0
  fi
  case "$distribution" in
    almalinux) dnf -y --setopt=install_weak_deps=False --setopt=obsoletes=False install patchelf systemd-libs ;;
    debian|ubuntu)
      if [[ "$distribution" == debian ]]; then
        # The PHP 7.3 container uses archived Bullseye package metadata.
        apt-get update -o APT::Update::Error-Mode=any -o Acquire::Check-Valid-Until=false || return
      fi
      DEBIAN_FRONTEND=noninteractive NEEDRESTART_SUSPEND=1 apt-get -y --no-remove install --no-install-recommends patchelf libudev1
      ;;
    *) printf 'Cannot install the SourceGuardian library dependency on %s.\n' "$distribution" >&2; return 1 ;;
  esac
}

if ! diagnostics=$(probe_loader); then
  if [[ "$diagnostics" != *'undefined symbol: udev_'* ]]; then
    printf '%s\n' "$diagnostics" >&2
    exit 1
  fi

  # The affected vendor files import udev symbols without a DT_NEEDED entry.
  # Add the dependency to the staged copy so the dynamic linker loads the
  # library for both SAPIs without changing the host's preload configuration.
  printf 'Adding the missing libudev dependency to %s.\n' "${destination##*/}"
  install_linker_tools || { printf '%s\n' "$diagnostics" >&2; exit 1; }
  libraries=$(patchelf --print-needed "$loader")
  if ! grep -qxF 'libudev.so.1' <<< "$libraries"; then
    patchelf --add-needed libudev.so.1 "$loader"
  fi
  if ! diagnostics=$(probe_loader); then
    printf '%s\n' "$diagnostics" >&2
    exit 1
  fi
fi

mv -fT -- "$loader" "$destination"
