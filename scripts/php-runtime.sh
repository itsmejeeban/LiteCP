#!/usr/bin/env bash
# Run by LiteCP's privileged PHP runtime maintenance job.
set -Eeuo pipefail
export LC_ALL=C

fail() { printf 'PHP runtime: %s\n' "$*" >&2; exit 1; }

[[ $# == 3 ]] || fail 'Expected an action, a PHP version and a work directory.'
action=$1 version=$2 payload=$3
case "$action" in install|uninstall) ;; *) fail 'Unsupported action.' ;; esac
case "$version" in 7.3|7.4|8.1|8.2|8.3|8.4|8.5) ;; *) fail 'Unsupported PHP version.' ;; esac
[[ $action != uninstall || $version != 8.3 ]] || fail 'LiteCP requires PHP 8.3.'
[[ $EUID == 0 ]] || fail 'Run as root.'

source /etc/os-release
compact=${version/.}
case "$ID" in
  ubuntu)
    package_prefix="php${version}-"
    unit="php${version}-fpm.service"
    cli="/usr/bin/php${version}"
    fpm="/usr/sbin/php-fpm${version}"
    mods_dir="/etc/php/${version}/mods-available"
    pool_dir="/etc/php/${version}/fpm/pool.d"
    socket="/run/php/php${version}-fpm.sock"
    ;;
  almalinux)
    package_prefix="php${compact}-php-"
    unit="php${compact}-php-fpm.service"
    cli="/opt/remi/php${compact}/root/usr/bin/php"
    fpm="/opt/remi/php${compact}/root/usr/sbin/php-fpm"
    mods_dir="/etc/opt/remi/php${compact}/php.d"
    pool_dir="/etc/opt/remi/php${compact}/php-fpm.d"
    socket="/var/opt/remi/php${compact}/run/php-fpm/www.sock"
    ;;
  *) fail "Unsupported distribution: $ID." ;;
esac

compat_unit=litecp-php73-fpm.service
compat_unit_path="/etc/systemd/system/$compat_unit"
compat_cli=/usr/local/bin/litecp-php73
compat_ready=/usr/local/libexec/litecp-php73-ready
compat_image=localhost/litecp-php73:7.3.33-4
php73_compatible_host() {
  [[ $version == 7.3 && $ID == almalinux && ${VERSION_ID%%.*} =~ ^(9|10)$ ]]
}

install_native_packages() {
  local package imap_candidates
  local -a packages=()
  if [[ $ID == ubuntu ]]; then
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -o APT::Update::Error-Mode=any
    for package in fpm cli common mysql curl gd imap mbstring xml intl bcmath gmp soap zip; do packages+=("$package_prefix$package"); done
    [[ $version == 8.5 ]] || packages+=("${package_prefix}opcache")
    NEEDRESTART_SUSPEND=1 apt-get -y --no-remove -o Dpkg::Options::=--force-confold install "${packages[@]}"
    return
  fi

  for package in fpm cli common mysqlnd gd mbstring xml intl bcmath gmp soap sodium process pecl-zip; do packages+=("$package_prefix$package"); done
  [[ $version == 8.5 ]] || packages+=("${package_prefix}opcache")
  imap_candidates=$(dnf -q --enablerepo=remi-safe repoquery --available --queryformat '%{name}' "${package_prefix}imap")
  if grep -Fxq "${package_prefix}imap" <<< "$imap_candidates"; then
    packages+=("${package_prefix}imap")
  else
    packages+=("${package_prefix}pecl-imap")
  fi
  dnf --enablerepo=remi-safe --setopt=install_weak_deps=False --setopt=obsoletes=False install -y "${packages[@]}"
}

configure_native_php() {
  local ini
  if [[ $ID == ubuntu ]]; then
    litecp_memory_php_ini "$payload/deploy/php-litecp.ini" "$mods_dir/litecp.ini"
    phpenmod -v "$version" litecp
  else
    ini="$mods_dir/99-litecp.ini"
    litecp_memory_php_ini "$payload/deploy/php-litecp.ini" "$ini"
    if [[ $LITECP_INI_CREATED == 1 ]]; then
      printf '\nmysqli.default_socket = /run/mysqld/mysqld.sock\npdo_mysql.default_socket = /run/mysqld/mysqld.sock\n' >> "$ini"
    fi
  fi
  litecp_memory_php_pool "$payload/deploy/fpm-${ID}.conf" "$socket" "$pool_dir/zz-litecp.conf"
}

ioncube_cli_loaded() { "$cli" -v | grep -i ioncube >/dev/null; }
ioncube_fpm_loaded() { "$fpm" -m | grep -i ioncube >/dev/null; }
sourceguardian_cli_loaded() { "$cli" -r 'exit(function_exists("sg_load") ? 0 : 1);'; }
sourceguardian_fpm_loaded() { "$fpm" -m | grep -ix sourceguardian >/dev/null; }

install_native_loader() {
  local module=$1 loader=$2 url=$3 entry=$4 priority=$5 ini extension_dir archive listing
  local -a missing=()
  "${module}_cli_loaded" || missing+=(cli)
  "${module}_fpm_loaded" || missing+=(fpm)
  ((${#missing[@]} > 0)) || return 0

  extension_dir=$("$cli" -n -r 'echo ini_get("extension_dir");')
  [[ $extension_dir == /* && -d $extension_dir ]] || fail "Cannot find the extension directory for PHP $version."
  archive="$downloads/$module.tar.gz"
  curl --fail --location --proto '=https' --proto-redir '=https' --tlsv1.2 --retry 3 --output "$archive" "$url"
  listing=$(tar -tzf "$archive")
  if ! grep -Fxq "$entry" <<< "$listing"; then
    if [[ $module == ioncube && $version == 8.5 ]]; then
      echo 'The current ionCube release does not include PHP 8.5. WHMCS still requires a compatible runtime.'
      return 0
    fi
    fail "The $module archive has no loader for PHP $version on this architecture."
  fi
  tar -xOzf "$archive" -- "$entry" > "$downloads/$loader"
  if [[ $module == sourceguardian ]]; then
    bash "$payload/deploy/php73/prepare-sourceguardian-loader.sh" "$ID" \
      "$downloads/$loader" "$cli" "$fpm" "$extension_dir/$loader" ||
      fail "Could not prepare SourceGuardian Loader for PHP $version CLI and FPM."
  else
    install -m 0644 "$downloads/$loader" "$extension_dir/$loader"
  fi

  case "$ID:$module" in
    ubuntu:ioncube) ini="$mods_dir/ioncube.ini" ;;
    ubuntu:sourceguardian) ini="$mods_dir/litecp-sourceguardian.ini" ;;
    almalinux:ioncube) ini="$mods_dir/00-ioncube.ini" ;;
    almalinux:sourceguardian) ini="$mods_dir/01-litecp-sourceguardian.ini" ;;
  esac
  if [[ ! -e $ini && ! -L $ini ]]; then
    (umask 022; set -o noclobber; printf '; priority=%s\nzend_extension=%s/%s\n' "$priority" "$extension_dir" "$loader" > "$ini")
  fi
  if [[ $ID == ubuntu ]]; then
    local sapi
    for sapi in "${missing[@]}"; do phpenmod -v "$version" -s "$sapi" "$(basename "$ini" .ini)"; done
  fi
  "${module}_cli_loaded" && "${module}_fpm_loaded" || fail "$module did not load for both PHP $version CLI and FPM. Check $ini."
}

install_native_php() {
  local loader="ioncube_loader_lin_${version}.so"
  install_native_packages
  configure_native_php
  "$cli" -r 'exit(extension_loaded("sodium") ? 0 : 1);' || fail "Sodium did not load for PHP $version CLI."
  "$fpm" -m | grep -ix sodium >/dev/null || fail "Sodium did not load for PHP $version FPM."
  install_native_loader ioncube "$loader" "https://downloads.ioncube.com/loader_downloads/ioncube_loaders_lin_${ioncube_arch}.tar.gz" "ioncube/$loader" 00
  if [[ $version != 7.3 || $sourceguardian_arch != aarch64 ]]; then
    loader="ixed.${version}.lin"
    install_native_loader sourceguardian "$loader" "https://www.sourceguardian.com/loaders/download/loaders.linux-${sourceguardian_arch}.tar.gz" "$loader" 01
  else
    echo 'SourceGuardian Loader is unavailable for PHP 7.3 on ARM64.'
  fi
  "$fpm" -t
  systemctl enable "$unit"
  systemctl restart "$unit"
  systemctl is-active --quiet "$unit" || fail "Could not start $unit."
  [[ -S $socket ]] || fail "The PHP $version FPM socket is missing: $socket."
}

install_compat_php() {
  local uid gid modules output module base=docker.io/library/php:7.3.33-fpm-bullseye
  if ! command -v podman >/dev/null; then
    dnf --setopt=install_weak_deps=False --setopt=obsoletes=False install -y podman
  fi
  uid=$(id -u nginx)
  gid=$(id -g nginx)
  if ! podman image exists "$compat_image"; then
    podman image exists "$base" || podman pull "$base"
    podman build --pull=never --build-arg "WEB_UID=$uid" --build-arg "WEB_GID=$gid" \
      --build-arg "IONCUBE_ARCH=$ioncube_arch" --build-arg "LITECP_BUILD_JOBS=$LITECP_BUILD_JOBS" \
      --tag "$compat_image" "$payload/deploy/php73"
  fi
  output=$(podman run --rm "$compat_image" php -v)
  grep -qi ioncube <<< "$output" || fail 'The PHP 7.3 compatibility image did not load ionCube.'
  modules=$(podman run --rm "$compat_image" php -m)
  for module in bcmath gd gmp imap intl mysqli pdo_mysql soap sodium zip; do
    grep -ixq "$module" <<< "$modules" || fail "The PHP 7.3 compatibility image is missing $module."
  done
  grep -qi opcache <<< "$modules" || fail 'The PHP 7.3 compatibility image is missing OPcache.'
  modules=$(podman run --rm "$compat_image" php-fpm -m)
  grep -ixq sodium <<< "$modules" || fail 'Sodium did not load for PHP 7.3 compatibility FPM.'
  if [[ $sourceguardian_arch == x86_64 ]]; then
    podman run --rm "$compat_image" php -r 'exit(function_exists("sg_load") ? 0 : 1);' || fail 'SourceGuardian Loader did not activate for the PHP 7.3 compatibility CLI.'
    grep -ixq sourceguardian <<< "$modules" || fail 'SourceGuardian Loader did not activate for the PHP 7.3 compatibility FPM.'
  else
    echo 'SourceGuardian Loader is unavailable for PHP 7.3 on ARM64.'
  fi

  [[ -d /usr/local/libexec ]] || install -d -m 0755 /usr/local/libexec
  [[ -d /etc/litecp/php73-pools ]] || install -d -m 0750 /etc/litecp/php73-pools
  if [[ ! -e /etc/litecp/php73-pools.conf && ! -L /etc/litecp/php73-pools.conf ]]; then
    (umask 027; set -o noclobber
      if [[ $LITECP_MEMORY_TUNING_PROFILE == low ]]; then
        printf '[global]\nprocess.max = 1\n[litecp_health]\npm.max_children = 1\nphp_admin_value[memory_limit] = 128M\n' > /etc/litecp/php73-pools.conf
      else
        : > /etc/litecp/php73-pools.conf
      fi)
  fi
  [[ -e $compat_ready || -L $compat_ready ]] || install -m 0755 "$payload/deploy/litecp-php73-ready" "$compat_ready"
  if [[ ! -e $compat_cli && ! -L $compat_cli ]]; then
    (umask 022; set -o noclobber; printf '#!/bin/sh\nexec /usr/bin/podman exec --user %s:%s litecp-php73 php "$@"\n' "$uid" "$gid" > "$compat_cli")
    chmod 0755 "$compat_cli"
  fi
  [[ -e $compat_unit_path || -L $compat_unit_path ]] || install -m 0644 "$payload/deploy/$compat_unit" "$compat_unit_path"
  systemctl daemon-reload
  bash "$payload/scripts/repair-php73-selinux.sh"
  systemctl enable "$compat_unit"
  systemctl restart "$compat_unit"
  systemctl is-active --quiet "$compat_unit" || fail "Could not start $compat_unit."
  output=$("$compat_cli" -v)
  grep -qi ioncube <<< "$output" || fail 'The PHP 7.3 CLI wrapper did not load ionCube.'
  "$compat_cli" -r 'exit(is_readable("/usr/local/etc/php/conf.d/99-litecp.ini") ? 0 : 1);' ||
    fail 'The PHP 7.3 CLI wrapper cannot read LiteCP PHP settings.'
  echo 'PHP 7.3 compatibility FPM was installed and started.'
}

check_pool_files() {
  local config
  for config in "$1"/*.conf; do
    [[ -f $config || -L $config ]] || continue
    if [[ $1 == "$pool_dir" && ( ${config##*/} == www.conf || ${config##*/} == zz-litecp.conf ) ]]; then
      continue
    fi
    fail "PHP $version still has an FPM pool configured: $config."
  done
}

remove_native_php() {
  local listed
  local -a packages=()
  check_pool_files "$pool_dir"
  if [[ $ID == ubuntu ]]; then
    listed=$(dpkg-query -W -f='${db:Status-Status}\t${binary:Package}\n')
    mapfile -t packages < <(awk -v prefix="$package_prefix" '$1 != "config-files" && $1 != "not-installed" && index($2, prefix) == 1 {print $2}' <<< "$listed")
    ((${#packages[@]} > 0)) || fail "No PHP $version packages were found."
    # Pass only the selected version's packages and keep their configuration.
    dpkg --no-act --remove "${packages[@]}" || fail "Removing PHP $version would break a package dependency."
    dpkg --remove "${packages[@]}"
  else
    listed=$(rpm -qa --qf '%{NAME}\n')
    mapfile -t packages < <(awk -v prefix="$package_prefix" -v family="php$compact" \
      'index($1, prefix) == 1 || $1 == family || $1 == family "-runtime" {print $1}' <<< "$listed" | sort -u)
    ((${#packages[@]} > 0)) || fail "No Remi PHP $version packages were found."
    # RPM refuses a broken dependency instead of widening the removal transaction.
    rpm --erase --test "${packages[@]}" || fail "Removing PHP $version would break a package dependency."
    rpm --erase "${packages[@]}"
  fi
}

remove_compat_php() {
  local backup
  check_pool_files /etc/litecp/php73-pools
  [[ -f $compat_unit_path && ! -L $compat_unit_path ]] || fail 'The PHP 7.3 compatibility service is outside its LiteCP-managed location.'
  backup=$(mktemp -d /var/backups/litecp/php73-runtime.XXXXXX)
  cp -a -- "$compat_unit_path" "$backup/"
  if [[ -e $compat_cli || -L $compat_cli ]]; then cp -a -- "$compat_cli" "$backup/"; fi
  systemctl disable --now "$compat_unit"
  rm -f -- "$compat_unit_path" "$compat_cli"
  systemctl daemon-reload
  echo "PHP 7.3 service and launcher saved in $backup. The image cache and PHP pool settings were retained."
}

if [[ $action == uninstall ]]; then
  if php73_compatible_host && systemctl cat "$compat_unit" >/dev/null 2>&1; then
    remove_compat_php
  else
    remove_native_php
  fi
  echo "PHP $version was uninstalled."
  exit 0
fi

source "$payload/scripts/prepare-low-memory.sh"
LITECP_MEMORY_REPORT_ONLY=1 litecp_memory_prepare 0
litecp_memory_lock
LITECP_MEMORY_TUNING_PROFILE=$LITECP_MEMORY_PROFILE
if [[ -r /etc/litecp/memory-profile ]]; then
  read -r saved_profile < /etc/litecp/memory-profile || true
  case "$saved_profile" in low|normal) LITECP_MEMORY_TUNING_PROFILE=$saved_profile ;; esac
fi
case "$(uname -m)" in
  x86_64|amd64) ioncube_arch=x86-64; sourceguardian_arch=x86_64 ;;
  aarch64|arm64) ioncube_arch=aarch64; sourceguardian_arch=aarch64 ;;
  *) fail 'PHP runtime installation supports x86-64 and ARM64.' ;;
esac
downloads=$(mktemp -d "$payload/downloads.XXXXXX")
trap 'rm -f -- "$downloads"/*; rmdir -- "$downloads"' EXIT

if php73_compatible_host; then
  if systemctl cat "$compat_unit" >/dev/null 2>&1; then
    install_compat_php
    exit 0
  fi
  candidates=$(dnf -q --enablerepo=remi-safe repoquery --available --queryformat '%{name}' "${package_prefix}fpm" "${package_prefix}cli")
  if ! grep -Fxq "${package_prefix}fpm" <<< "$candidates" || ! grep -Fxq "${package_prefix}cli" <<< "$candidates"; then
    echo 'Preparing the isolated PHP 7.3 FPM compatibility runtime.'
    install_compat_php
    exit 0
  fi
fi
install_native_php
echo "PHP $version was installed and started."
