#!/usr/bin/env bash
# Add Sodium only to installed Remi PHP runtimes during panel updates.
set -euo pipefail

source /etc/os-release
[[ ${ID:-} == almalinux ]] || exit 0

installed=$(rpm -qa --qf '%{NAME}\n')
failed=0
for version in 73 74 81 82 83 84 85; do
  prefix="php${version}-php"
  package="${prefix}-sodium"
  grep -Fxq "$package" <<< "$installed" && continue
  cli=0 fpm=0
  if grep -Fxq "${prefix}-cli" <<< "$installed"; then cli=1; fi
  if grep -Fxq "${prefix}-fpm" <<< "$installed"; then fpm=1; fi
  (( cli || fpm )) || continue

  printf 'Installing Sodium for the existing PHP %s.%s runtime.\n' "${version:0:1}" "${version:1}"
  if ! dnf --enablerepo=remi-safe --setopt=install_weak_deps=False --setopt=obsoletes=False \
      --setopt=timeout=20 --setopt=retries=2 install -y "$package" ||
      ! rpm -q --quiet "$package"; then
    printf 'Warning: Could not install %s.\n' "$package" >&2
    failed=1
    continue
  fi

  runtime="/opt/remi/php${version}/root/usr"
  if (( cli )) && ! "$runtime/bin/php" -r 'exit(extension_loaded("sodium") ? 0 : 1);'; then
    printf 'Warning: %s is installed but Sodium did not load in PHP CLI.\n' "$package" >&2
    failed=1
  fi
  if (( fpm )); then
    fpm_binary="$runtime/sbin/php-fpm"
    unit="${prefix}-fpm.service"
    if ! "$fpm_binary" -m | grep -ix sodium >/dev/null; then
      printf 'Warning: %s is installed but Sodium did not load in PHP-FPM.\n' "$package" >&2
      failed=1
    elif systemctl is-active --quiet "$unit"; then
      if ! "$fpm_binary" -t || ! systemctl reload "$unit"; then
        printf 'Warning: Could not reload %s after installing %s.\n' "$unit" "$package" >&2
        failed=1
      fi
    fi
  fi
done
exit "$failed"
