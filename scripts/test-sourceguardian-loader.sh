#!/usr/bin/env bash
set -Eeuo pipefail

# Exercise the loader setup without running PHP or installing system packages.
helper="${BASH_SOURCE[0]%/*}/../deploy/php73/prepare-sourceguardian-loader.sh"
scratch=$(mktemp -d)
trap 'rm -f -- "$scratch"/ixed.* "$scratch"/operations; rmdir -- "$scratch"' EXIT
vendor_loader="$scratch/ixed.download.lin"
installed_loader="$scratch/ixed.7.4.lin"
export operations="$scratch/operations"
export scenario=''

probe() {
  local sapi=$1 loader=${2#zend_extension=}
  case "$scenario" in
    other_error) printf 'Failed loading: wrong ELF class\n' >&2; return 1 ;;
    missing_udev|unresolved)
      if [[ "$(< "$loader")" != 'patched' || "$scenario" == unresolved ]]; then
        printf 'Failed loading: undefined symbol: udev_new\n' >&2
        return 1
      fi
      ;;
    fpm_missing_udev)
      if [[ "$sapi" == fpm && "$(< "$loader")" != 'patched' ]]; then
        # PHP can report a loader startup warning and still return zero.
        printf '[19-Dec] Failed loading: undefined symbol: udev_new\n' >&2
        return 0
      fi
      ;;
  esac
  if [[ "$sapi" == fpm ]]; then printf '%s\n' '[PHP Modules]' SourceGuardian '[Zend Modules]'; fi
}

fake_php() { [[ $1 == -n && $2 == -d && $4 == -r ]] && probe cli "$3"; }
fake_fpm() { [[ $1 == -n && $2 == -d && $4 == -m ]] && probe fpm "$3"; }
ldconfig() {
  [[ $1 == -p ]] || return 1
  [[ "$scenario" == missing_udev ]] || printf '\tlibudev.so.1 (libc6) => /lib/libudev.so.1\n'
}
dnf() {
  [[ "$*" == *'install patchelf systemd-libs' ]] || return 1
  printf 'dnf\n' >> "$operations"
}
patchelf() {
  case "$1" in
    --print-needed) printf 'libc.so.6\n' ;;
    --add-needed)
      [[ $2 == libudev.so.1 && -f $3 ]] || return 1
      printf 'patched\n' > "$3"
      printf 'patch\n' >> "$operations"
      ;;
    *) return 1 ;;
  esac
}
export -f probe fake_php fake_fpm ldconfig dnf patchelf

check_loader() {
  scenario=$1
  local expected_status=$2 expected_copy=$3 expected_operations=$4 expected_output=${5:-}
  local status=0 output
  printf 'vendor\n' > "$vendor_loader"
  printf 'previous\n' > "$installed_loader"
  : > "$operations"
  output=$(bash "$helper" almalinux "$vendor_loader" fake_php fake_fpm "$installed_loader" 2>&1) || status=$?
  if [[ "$status" != "$expected_status" || "$(< "$installed_loader")" != "$expected_copy" ||
      "$(< "$operations")" != "$expected_operations" || "$output" != *"$expected_output"* ||
      "$(< "$vendor_loader")" != vendor ]] || compgen -G "$installed_loader.litecp-*" >/dev/null; then
    printf 'FAIL %s (status %s): %s\n' "$scenario" "$status" "$output" >&2
    exit 1
  fi
  printf 'PASS %s\n' "$scenario"
}

check_loader healthy 0 vendor ''
check_loader missing_udev 0 patched $'dnf\npatch'
check_loader fpm_missing_udev 0 patched patch
check_loader other_error 1 previous '' 'wrong ELF class'
check_loader unresolved 1 previous patch 'undefined symbol: udev_new'
