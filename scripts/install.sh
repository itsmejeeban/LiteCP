#!/usr/bin/env bash
set -Eeuo pipefail

LITECP_VERSION="9.0.16"
SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" >/dev/null 2>&1 && pwd)"
SOURCE_DIR="$(cd -- "${SCRIPT_DIR}/.." >/dev/null 2>&1 && pwd)"

# Record installer events without capturing command output or arguments that can contain credentials.
install_log=
install_stage='Checking installation prerequisites'
record_install_event() {
  [[ -n "$install_log" ]] || return 0
  if ! printf '[%s] %(%Y-%m-%d %H:%M:%S %z)T %s\n' "$1" -1 "$2" >> "$install_log"; then
    printf 'Warning: Cannot write the LiteCP installation log.\n' >&2
    install_log=
  fi
}
info() { install_stage="$*"; record_install_event INFO "$*"; printf '\033[1;36m[INFO]\033[0m %s\n' "$*"; }
success() { record_install_event OK "$*"; printf '\033[1;32m[OK]\033[0m %s\n' "$*"; }
warn() { record_install_event WARN "$*"; printf 'Warning: %s\n' "$*" >&2; }
install_error() { record_install_event ERROR "$*"; printf '\033[1;31mError:\033[0m %s\n' "$*" >&2; }
fail() { install_error "$*"; exit 1; }
unexpected_install_error() {
  if (( BASH_SUBSHELL == 0 )); then
    install_error "$install_stage failed (install.sh line $2, exit status $1). See the installer console for command output."
  fi
}

[[ "$(id -u)" -eq 0 ]] || fail "Run this installer as root."
log_path=/var/log/litecp-install.log
if [[ ! -L "$log_path" && ( ! -e "$log_path" || -f "$log_path" ) ]] &&
   (umask 077; : >> "$log_path") && chmod 0600 "$log_path"; then
  install_log="$log_path"
else
  warn "Cannot open the LiteCP installation log."
fi
trap 'unexpected_install_error "$?" "$LINENO"' ERR
info "Starting LiteCP ${LITECP_VERSION} installation"
[[ -r /etc/os-release ]] || fail "Cannot identify this Linux distribution."
# shellcheck disable=SC1091
source /etc/os-release
OS_ID="${ID,,}"
[[ "${OS_ID}" == "ubuntu" || "${OS_ID}" == "almalinux" ]] || fail "LiteCP supports Ubuntu and AlmaLinux. Detected: ${PRETTY_NAME:-$OS_ID}."
[[ -f "${SOURCE_DIR}/go.mod" && -f "${SOURCE_DIR}/deploy/litecp.service" ]] || fail "Run this script from a complete LiteCP source checkout."

if systemctl list-unit-files mariadb.service --no-legend 2>/dev/null | grep -q '^mariadb.service'; then
  fail "MariaDB is installed. LiteCP now requires MySQL; migrate and remove MariaDB before installing or upgrading LiteCP."
fi
source "${SCRIPT_DIR}/prepare-low-memory.sh"
FRESH_INSTALL=0
[[ -f /var/lib/litecp/config.json ]] || FRESH_INSTALL=1
if [[ "$FRESH_INSTALL" == 1 ]]; then
  info "Checking available disk space before installing packages"
  storage_path=/var/lib/litecp
  while [[ ! -d "$storage_path" ]]; do storage_path="$(dirname -- "$storage_path")"; done
  disk_bytes="$(LC_ALL=C df -B1 --output=avail -- "$storage_path" | awk 'NR == 2 { print $1 }')"
  [[ "$disk_bytes" =~ ^[0-9]+$ ]] || fail "Cannot determine available disk space on $storage_path."
  disk_mib=$((disk_bytes / 1048576))
  required_disk_gib=8
  if [[ -n "${LITECP_WEBSITE_STORAGE_GIB:-}" ]]; then
    [[ "$LITECP_WEBSITE_STORAGE_GIB" =~ ^[1-9][0-9]{0,5}$ ]] && (( LITECP_WEBSITE_STORAGE_GIB >= 2 )) || fail "LITECP_WEBSITE_STORAGE_GIB must be a whole number from 2 to 999999."
    required_disk_gib=$((LITECP_WEBSITE_STORAGE_GIB + 6))
  fi

  (( disk_bytes >= required_disk_gib * 1073741824 )) || fail "Disk: $disk_mib MiB available on $storage_path; at least $required_disk_gib GiB is required before installing packages. Expand the filesystem or free space, then rerun the installer."
  success "Disk requirements met ($disk_mib MiB available on $storage_path)."
fi
litecp_memory_prepare "$FRESH_INSTALL"
litecp_memory_lock
DATABASE_MEMORY_FRESH=$FRESH_INSTALL
# Do not retune a pre-existing MySQL instance on a new panel installation.
[[ ! -d /var/lib/mysql/mysql ]] || DATABASE_MEMORY_FRESH=0

LITECP_MEMORY_TUNING_PROFILE=normal
if [[ $FRESH_INSTALL == 1 ]]; then LITECP_MEMORY_TUNING_PROFILE=$LITECP_MEMORY_PROFILE; fi
if [[ -r /etc/litecp/memory-profile ]]; then
  SAVED_MEMORY_TUNING="$(cat /etc/litecp/memory-profile)"
  case "$SAVED_MEMORY_TUNING" in low|normal) LITECP_MEMORY_TUNING_PROFILE=$SAVED_MEMORY_TUNING ;; *) info 'Unknown saved memory tuning; existing files will be preserved.' ;; esac
fi


DATABASE_ENGINE="mysql"
if [[ "${OS_ID}" == "ubuntu" ]]; then
  DATABASE_PACKAGE="mysql-server"
  DATABASE_UNIT="mysql"
else
  DATABASE_PACKAGE="mysql-community-server"
  DATABASE_UNIT="mysqld"
fi

info "Installing the lean WHMCS and WordPress runtime with ${DATABASE_ENGINE} for ${PRETTY_NAME}"

REQUESTED_PHP_VERSIONS=("7.3" "7.4" "8.1" "8.2" "8.3" "8.4" "8.5")
PHP_VERSIONS=()
PHP_UNITS=()
NEEDS_PHP73_CONTAINER=0

if [[ "${OS_ID}" == "ubuntu" ]]; then
  export DEBIAN_FRONTEND=noninteractive
  apt-get update
  printf 'postfix postfix/mailname string %s\npostfix postfix/main_mailer_type select Internet Site\n' "$(hostname -f)" | debconf-set-selections
  apt-get install -y ca-certificates curl gnupg openssh-client openssh-server sshpass tar unzip bzip2 libc-bin software-properties-common openssl nginx "${DATABASE_PACKAGE}" certbot python3-certbot-nginx cron golang-go ufw nftables fail2ban postfix dovecot-core dovecot-imapd dovecot-lmtpd unattended-upgrades
  add-apt-repository -y ppa:ondrej/php
  apt-get update
  PHP_PACKAGES=()
  # Ubuntu's CLI and FPM packages already include Sodium.
  for PHP_VERSION in "${REQUESTED_PHP_VERSIONS[@]}"; do
    PHP_VERSIONS+=("${PHP_VERSION}")
    PHP_UNITS+=("php${PHP_VERSION}-fpm")
    for PHP_PACKAGE in fpm cli common mysql curl gd imap mbstring xml intl bcmath gmp soap zip opcache; do
      [[ "${PHP_VERSION}" != "8.5" || "${PHP_PACKAGE}" != "opcache" ]] || continue
      PHP_PACKAGES+=("php${PHP_VERSION}-${PHP_PACKAGE}")
    done
  done
  apt-get install -y "${PHP_PACKAGES[@]}" quota e2fsprogs xfsprogs util-linux
  CRON_UNIT="cron"
else
  EL_MAJOR="$(rpm -E '%{rhel}')"
  DNF_INSTALL_OPTIONS=()
  source "${SCRIPT_DIR}/prepare-package-repositories.sh"
  info "Preparing the EPEL repository for Enterprise Linux ${EL_MAJOR}"
  litecp_install_repository_package "${EL_MAJOR}" epel-release epel-release --enabled epel
  info "Preparing Oracle's MySQL 8.4 repository for Enterprise Linux ${EL_MAJOR}"
  litecp_prepare_mysql_repository "${EL_MAJOR}"
  dnf config-manager --disable mysql-9.7-lts-community mysql-tools-9.7-lts-community >/dev/null 2>&1 || true
  dnf config-manager --enable mysql-8.4-lts-community mysql-tools-8.4-lts-community >/dev/null
  # AlmaLinux 10 advertises MariaDB 11.8 server packages as optional weak
  # dependencies. Installing those beside Oracle MySQL would cause file conflicts.
  DNF_INSTALL_OPTIONS+=(--setopt=install_weak_deps=False)
  dnf install -y "${DNF_INSTALL_OPTIONS[@]}" ca-certificates curl openssh-clients openssh-server sshpass tar unzip bzip2 glibc-common openssl nginx "${DATABASE_PACKAGE}" certbot python3-certbot-nginx cronie golang policycoreutils-python-utils firewalld nftables fail2ban fail2ban-firewalld postfix dovecot dnf-automatic
  info "Preparing the Remi PHP repository for Enterprise Linux ${EL_MAJOR}"
  litecp_install_repository_package "${EL_MAJOR}" remi-release \
    "https://rpms.remirepo.net/enterprise/remi-release-${EL_MAJOR}.rpm" --enabled remi-safe
  info "Installing parallel PHP-FPM packages"
  PHP_PACKAGES=()
  for PHP_VERSION in "${REQUESTED_PHP_VERSIONS[@]}"; do
    PHP_COMPACT="${PHP_VERSION/.}"
    if ! dnf repoquery --available "php${PHP_COMPACT}-php-fpm" 2>/dev/null | grep -q .; then
      if [[ "${PHP_VERSION}" == "7.3" && "${EL_MAJOR}" -ge 10 ]]; then
        NEEDS_PHP73_CONTAINER=1
        info "PHP 7.3 has no compatible AlmaLinux ${EL_MAJOR} RPM; scheduling the isolated compatibility runtime."
      else
        info "PHP ${PHP_VERSION} is unavailable as a native package on ${PRETTY_NAME}; skipping it."
      fi
      continue
    fi
    PHP_VERSIONS+=("${PHP_VERSION}")
    PHP_UNITS+=("php${PHP_COMPACT}-php-fpm")
    for PHP_PACKAGE in fpm cli common mysqlnd gd mbstring xml intl bcmath gmp soap sodium opcache process; do
      [[ "${PHP_VERSION}" != "8.5" || "${PHP_PACKAGE}" != "opcache" ]] || continue
      PHP_PACKAGES+=("php${PHP_COMPACT}-php-${PHP_PACKAGE}")
    done
    PHP_PACKAGES+=("php${PHP_COMPACT}-php-pecl-zip")
    if dnf repoquery --available "php${PHP_COMPACT}-php-imap" 2>/dev/null | grep -q .; then
      PHP_PACKAGES+=("php${PHP_COMPACT}-php-imap")
    else
      PHP_PACKAGES+=("php${PHP_COMPACT}-php-pecl-imap")
    fi
  done
  ((${#PHP_VERSIONS[@]} > 0)) || fail "No supported parallel PHP-FPM packages are available."
  dnf install -y "${PHP_PACKAGES[@]}" quota e2fsprogs xfsprogs util-linux
  CRON_UNIT="crond"
fi

info "Installing ionCube Loader, SourceGuardian Loader and low-memory pools for each PHP runtime"
MACHINE_ARCH="$(uname -m)"
case "${MACHINE_ARCH}" in
  x86_64|amd64) IONCUBE_ARCH="x86-64"; SOURCEGUARDIAN_ARCH="x86_64" ;;
  aarch64|arm64) IONCUBE_ARCH="aarch64"; SOURCEGUARDIAN_ARCH="aarch64" ;;
  *) fail "ionCube automatic installation supports x86_64 and aarch64; detected ${MACHINE_ARCH}." ;;
esac
PHP_LOADER_TMP="$(mktemp -d)"
trap 'rm -rf -- "${PHP_LOADER_TMP}"' EXIT
curl --fail --location --proto '=https' --tlsv1.2 --retry 3 "https://downloads.ioncube.com/loader_downloads/ioncube_loaders_lin_${IONCUBE_ARCH}.tar.gz" --output "${PHP_LOADER_TMP}/ioncube.tar.gz"
tar -xzf "${PHP_LOADER_TMP}/ioncube.tar.gz" -C "${PHP_LOADER_TMP}"
SOURCEGUARDIAN_ARCHIVE="${PHP_LOADER_TMP}/sourceguardian.tar.gz"
sourceguardian_cli_loaded() { "$1" -r 'exit(function_exists("sg_load") ? 0 : 1);'; }
sourceguardian_fpm_loaded() { "$1" -m | grep -ix sourceguardian >/dev/null; }

for PHP_VERSION in "${PHP_VERSIONS[@]}"; do
  PHP_COMPACT="${PHP_VERSION/.}"
  IONCUBE_LOADER="${PHP_LOADER_TMP}/ioncube/ioncube_loader_lin_${PHP_VERSION}.so"
  [[ "${PHP_VERSION}" == "8.5" || -f "${IONCUBE_LOADER}" ]] || fail "ionCube Loader does not include PHP ${PHP_VERSION} support for ${MACHINE_ARCH}."
  if [[ "${OS_ID}" == "ubuntu" ]]; then
    PHP_BINARY="/usr/bin/php${PHP_VERSION}"
    PHP_FPM_BINARY="/usr/sbin/php-fpm${PHP_VERSION}"
    SOURCEGUARDIAN_INI="/etc/php/${PHP_VERSION}/mods-available/litecp-sourceguardian.ini"
    PHP_EXTENSION_DIR="$(${PHP_BINARY} -r 'echo ini_get("extension_dir");')"
    if [[ -f "${IONCUBE_LOADER}" ]]; then
      IONCUBE_INI="/etc/php/${PHP_VERSION}/mods-available/ioncube.ini"
      # Remove links at the previous priority before moving ionCube ahead of other Zend extensions.
      if [[ -f "${IONCUBE_INI}" ]] && ! grep -qxF '; priority=00' "${IONCUBE_INI}"; then
        phpdismod -v "${PHP_VERSION}" ioncube
      fi
      install -m 0644 "${IONCUBE_LOADER}" "${PHP_EXTENSION_DIR}/ioncube_loader_lin_${PHP_VERSION}.so"
      printf '; priority=00\nzend_extension=%s/ioncube_loader_lin_%s.so\n' "${PHP_EXTENSION_DIR}" "${PHP_VERSION}" > "${IONCUBE_INI}"
      phpenmod -v "${PHP_VERSION}" ioncube
    fi
    litecp_memory_php_ini "${SOURCE_DIR}/deploy/php-litecp.ini" "/etc/php/${PHP_VERSION}/mods-available/litecp.ini"
    phpenmod -v "${PHP_VERSION}" litecp
    PHP_SOCKET="/run/php/php${PHP_VERSION}-fpm.sock"
    litecp_memory_php_pool "${SOURCE_DIR}/deploy/fpm-ubuntu.conf" "$PHP_SOCKET" "/etc/php/${PHP_VERSION}/fpm/pool.d/zz-litecp.conf"
  else
    PHP_BINARY="/opt/remi/php${PHP_COMPACT}/root/usr/bin/php"
    PHP_FPM_BINARY="/opt/remi/php${PHP_COMPACT}/root/usr/sbin/php-fpm"
    SOURCEGUARDIAN_INI="/etc/opt/remi/php${PHP_COMPACT}/php.d/01-litecp-sourceguardian.ini"
    PHP_EXTENSION_DIR="$(${PHP_BINARY} -r 'echo ini_get("extension_dir");')"
    if [[ -f "${IONCUBE_LOADER}" ]]; then
    install -m 0644 "${IONCUBE_LOADER}" "${PHP_EXTENSION_DIR}/ioncube_loader_lin_${PHP_VERSION}.so"
    printf 'zend_extension=%s/ioncube_loader_lin_%s.so\n' "${PHP_EXTENSION_DIR}" "${PHP_VERSION}" > "/etc/opt/remi/php${PHP_COMPACT}/php.d/00-ioncube.ini"
    fi
    litecp_memory_php_ini "${SOURCE_DIR}/deploy/php-litecp.ini" "/etc/opt/remi/php${PHP_COMPACT}/php.d/99-litecp.ini"
    if [[ $LITECP_INI_CREATED == 1 ]] && ! grep -q '^mysqli.default_socket' "/etc/opt/remi/php${PHP_COMPACT}/php.d/99-litecp.ini"; then
    printf '\nmysqli.default_socket = /run/mysqld/mysqld.sock\npdo_mysql.default_socket = /run/mysqld/mysqld.sock\n' >> "/etc/opt/remi/php${PHP_COMPACT}/php.d/99-litecp.ini"
    fi
    PHP_SOCKET="/var/opt/remi/php${PHP_COMPACT}/run/php-fpm/www.sock"
    litecp_memory_php_pool "${SOURCE_DIR}/deploy/fpm-almalinux.conf" "$PHP_SOCKET" "/etc/opt/remi/php${PHP_COMPACT}/php-fpm.d/zz-litecp.conf"
  fi
  if [[ -f "${IONCUBE_LOADER}" ]]; then
  chmod 0644 "${PHP_EXTENSION_DIR}/ioncube_loader_lin_${PHP_VERSION}.so"
  "${PHP_BINARY}" -v | grep -qi ioncube || fail "ionCube Loader did not activate for PHP ${PHP_VERSION}."
  else
    info "PHP ${PHP_VERSION} installed without ionCube; WHMCS remains restricted to compatible runtimes."
  fi

  "${PHP_BINARY}" -r 'exit(extension_loaded("sodium") ? 0 : 1);' ||
    fail "Sodium did not load for PHP ${PHP_VERSION} CLI."
  "${PHP_FPM_BINARY}" -m | grep -ix sodium >/dev/null ||
    fail "Sodium did not load for PHP ${PHP_VERSION} FPM."

  if [[ "${SOURCEGUARDIAN_ARCH}" == "aarch64" && "${PHP_VERSION}" == "7.3" ]]; then
    warn "SourceGuardian Loader is unavailable for PHP 7.3 on ARM64. The vendor provides ARM64 loaders for PHP 7.4 and later."
    continue
  fi
  SOURCEGUARDIAN_SAPIS=()
  sourceguardian_cli_loaded "${PHP_BINARY}" || SOURCEGUARDIAN_SAPIS+=(cli)
  sourceguardian_fpm_loaded "${PHP_FPM_BINARY}" || SOURCEGUARDIAN_SAPIS+=(fpm)
  ((${#SOURCEGUARDIAN_SAPIS[@]} > 0)) || continue

  if [[ ! -f "${SOURCEGUARDIAN_ARCHIVE}" ]]; then
    curl --fail --location --proto '=https' --proto-redir '=https' --tlsv1.2 --retry 3 \
      "https://www.sourceguardian.com/loaders/download/loaders.linux-${SOURCEGUARDIAN_ARCH}.tar.gz" \
      --output "${SOURCEGUARDIAN_ARCHIVE}" || fail "Could not download SourceGuardian Loader for ${MACHINE_ARCH}."
  fi
  SOURCEGUARDIAN_LOADER="ixed.${PHP_VERSION}.lin"
  tar -xOzf "${SOURCEGUARDIAN_ARCHIVE}" -- "${SOURCEGUARDIAN_LOADER}" > "${PHP_LOADER_TMP}/${SOURCEGUARDIAN_LOADER}" ||
    fail "Could not extract SourceGuardian Loader for PHP ${PHP_VERSION} on ${MACHINE_ARCH}."
  bash "${SOURCE_DIR}/deploy/php73/prepare-sourceguardian-loader.sh" "${OS_ID}" \
    "${PHP_LOADER_TMP}/${SOURCEGUARDIAN_LOADER}" "${PHP_BINARY}" "${PHP_FPM_BINARY}" "${PHP_EXTENSION_DIR}/${SOURCEGUARDIAN_LOADER}" ||
    fail "Could not prepare SourceGuardian Loader for PHP ${PHP_VERSION} CLI and FPM."
  printf '; priority=01\nzend_extension=%s/%s\n' "${PHP_EXTENSION_DIR}" "${SOURCEGUARDIAN_LOADER}" > "${SOURCEGUARDIAN_INI}"
  if [[ "${OS_ID}" == "ubuntu" ]]; then
    for PHP_SAPI in "${SOURCEGUARDIAN_SAPIS[@]}"; do
      phpenmod -v "${PHP_VERSION}" -s "${PHP_SAPI}" litecp-sourceguardian
    done
  fi
  sourceguardian_cli_loaded "${PHP_BINARY}" || fail "SourceGuardian Loader did not activate for PHP ${PHP_VERSION} CLI."
  sourceguardian_fpm_loaded "${PHP_FPM_BINARY}" || fail "SourceGuardian Loader did not activate for PHP ${PHP_VERSION} FPM."
  success "SourceGuardian Loader enabled for PHP ${PHP_VERSION} CLI and FPM."
done

if [[ "${NEEDS_PHP73_CONTAINER}" -eq 1 ]]; then
  info "Building the isolated PHP 7.3 FPM compatibility runtime"
  bash "${SCRIPT_DIR}/install-application-hosting.sh"
  PHP73_IMAGE="localhost/litecp-php73:7.3.33-4"
  PHP73_BASE_IMAGE="docker.io/library/php:7.3.33-fpm-bullseye"
  WEB_UID="$(id -u nginx)"
  WEB_GID="$(id -g nginx)"
  if ! podman image exists "${PHP73_IMAGE}"; then
    podman image exists "${PHP73_BASE_IMAGE}" || podman pull "${PHP73_BASE_IMAGE}"
    podman build --pull=never \
      --build-arg "WEB_UID=${WEB_UID}" \
      --build-arg "WEB_GID=${WEB_GID}" \
      --build-arg "IONCUBE_ARCH=${IONCUBE_ARCH}" \
      --build-arg "LITECP_BUILD_JOBS=${LITECP_BUILD_JOBS}" \
      --tag "${PHP73_IMAGE}" "${SOURCE_DIR}/deploy/php73"
  fi
  PHP73_VERSION_OUTPUT="$(podman run --rm "${PHP73_IMAGE}" php -v)"
  grep -qi ioncube <<< "${PHP73_VERSION_OUTPUT}" || fail "The PHP 7.3 compatibility image failed its ionCube check."
  PHP73_FPM_MODULE_OUTPUT="$(podman run --rm "${PHP73_IMAGE}" php-fpm -m)"
  grep -ixq sodium <<< "${PHP73_FPM_MODULE_OUTPUT}" ||
    fail "Sodium did not load for PHP 7.3 compatibility FPM."
  if [[ "${SOURCEGUARDIAN_ARCH}" == "aarch64" ]]; then
    warn "SourceGuardian Loader is unavailable for the PHP 7.3 compatibility image on ARM64."
  else
    podman run --rm "${PHP73_IMAGE}" php -r 'exit(function_exists("sg_load") ? 0 : 1);' ||
      fail "SourceGuardian Loader did not activate for PHP 7.3 compatibility CLI."
    grep -ixq sourceguardian <<< "${PHP73_FPM_MODULE_OUTPUT}" ||
      fail "SourceGuardian Loader did not activate for PHP 7.3 compatibility FPM."
    success "SourceGuardian Loader enabled for the PHP 7.3 compatibility CLI and FPM."
  fi
  PHP73_MODULE_OUTPUT="$(podman run --rm "${PHP73_IMAGE}" php -m)"
  for PHP73_MODULE in bcmath gd gmp imap intl mysqli opcache pdo_mysql soap sodium zip; do
    if [[ "${PHP73_MODULE}" == "opcache" ]]; then
      grep -qi 'opcache' <<< "${PHP73_MODULE_OUTPUT}" || fail "The PHP 7.3 compatibility image is missing ${PHP73_MODULE}."
    else
      grep -qix "${PHP73_MODULE}" <<< "${PHP73_MODULE_OUTPUT}" || fail "The PHP 7.3 compatibility image is missing ${PHP73_MODULE}."
    fi
  done
  install -m 0644 "${SOURCE_DIR}/deploy/litecp-php73-fpm.service" /etc/systemd/system/litecp-php73-fpm.service
  install -m 0755 "${SOURCE_DIR}/deploy/litecp-php73-ready" /usr/local/libexec/litecp-php73-ready
  cat > /usr/local/bin/litecp-php73 <<EOF
#!/bin/sh
exec /usr/bin/podman exec --user ${WEB_UID}:${WEB_GID} litecp-php73 php "\$@"
EOF
  chmod 0755 /usr/local/bin/litecp-php73
  PHP_UNITS=("litecp-php73-fpm" "${PHP_UNITS[@]}")
fi

info "Preparing the hosting account terminal"
if bash "${SCRIPT_DIR}/prepare-hosting-terminal.sh"; then
  success "Hosting terminal image is available."
else
  warn "Hosting terminal setup failed. Installation will continue. Review the console output before retrying."
fi

info "Building the LiteCP single-binary service"
install -d -m 0700 /var/lib/litecp /var/backups/litecp
install -d -m 0755 /usr/local/lib/litecp
install -m 0700 "${SOURCE_DIR}/scripts/system-snapshot.py" /usr/local/lib/litecp/system-snapshot.py
install -m 0700 "${SOURCE_DIR}/scripts/configure-private-updates.sh" /usr/local/lib/litecp/configure-private-updates.sh
install -m 0700 "${SOURCE_DIR}/scripts/panel-rollback.sh" /usr/local/lib/litecp/panel-rollback.sh
bash "${SOURCE_DIR}/scripts/repair-php73-selinux.sh"
install -d -m 0755 /var/www/litecp
install -d -m 0755 /home/litecp
info "Preparing project-quota support for website storage"
install -m 0700 "${SCRIPT_DIR}/prepare-website-quotas.sh" /usr/local/lib/litecp/prepare-website-quotas.sh
if [[ "$FRESH_INSTALL" == 1 ]]; then
  bash /usr/local/lib/litecp/prepare-website-quotas.sh --prepare-fresh || {
    quota_result=$?
    [[ "$quota_result" == 2 ]] || fail "Website quota storage preparation failed; existing files were retained."
    info "Project quotas could not be verified. Installation will continue. Disk enforcement requires quota maintenance."
  }
else
  bash /usr/local/lib/litecp/prepare-website-quotas.sh --check || {
    quota_result=$?
    [[ "$quota_result" == 2 ]] || fail "Could not inspect quota storage."
    info "Existing installation preserved. Disk enforcement is unavailable until project quotas are configured."
  }
fi
install -m 0700 "${SCRIPT_DIR}/prepare-storage-trim.sh" /usr/local/lib/litecp/prepare-storage-trim.sh
if [[ "$FRESH_INSTALL" == 1 ]]; then
  info "Configuring automatic unused-block reclamation for server storage"
  if ! bash /usr/local/lib/litecp/prepare-storage-trim.sh --prepare-fresh; then
    warn "Automatic root trimming was not verified. Review the storage warnings above before creating cloud snapshots. Installation will continue."
  fi
else
  info "Existing installation preserved; automatic storage trim settings were not changed."
fi
install -d -m 0750 /etc/litecp /etc/litecp/tls /etc/litecp/mail /etc/litecp/php73-pools
if [[ "$FRESH_INSTALL" == 1 && ! -e /etc/litecp/memory-profile ]]; then
  (set -o noclobber; printf '%s\n' "$LITECP_MEMORY_PROFILE" > /etc/litecp/memory-profile)
  chmod 0644 /etc/litecp/memory-profile
fi
install -m 0700 "${SCRIPT_DIR}/prepare-low-memory.sh" /usr/local/lib/litecp/prepare-low-memory.sh
install -m 0644 "${SOURCE_DIR}/deploy/memory-profile-threshold-kib" /usr/local/lib/litecp/memory-profile-threshold-kib
if [[ ! -e /etc/litecp/php73-pools.conf && ! -L /etc/litecp/php73-pools.conf ]]; then
  (set -o noclobber
   if [[ $LITECP_MEMORY_TUNING_PROFILE == low && $FRESH_INSTALL == 1 ]]; then
     printf '[global]\nprocess.max = 1\n[litecp_health]\npm.max_children = 1\nphp_admin_value[memory_limit] = 128M\n' > /etc/litecp/php73-pools.conf
   else : > /etc/litecp/php73-pools.conf; fi)
  chmod 0640 /etc/litecp/php73-pools.conf
fi
cat > /etc/tmpfiles.d/litecp-runtime.conf <<'EOF'
d /run/litecp 0755 root root -
EOF
systemd-tmpfiles --create /etc/tmpfiles.d/litecp-runtime.conf

if [[ "${OS_ID}" == "ubuntu" ]]; then
  DATABASE_CONFIG=/etc/mysql/mysql.conf.d/99-litecp.cnf
else
  DATABASE_CONFIG=/etc/my.cnf.d/litecp.cnf
fi
DATABASE_SECTION="mysqld"
if [[ "${OS_ID}" == "almalinux" ]]; then
  install -d -o mysql -g mysql -m 0755 /run/mysqld
  printf 'd /run/mysqld 0755 mysql mysql -\n' > /etc/tmpfiles.d/litecp-mysql.conf
  systemd-tmpfiles --create /etc/tmpfiles.d/litecp-mysql.conf
  if ! grep -Eq '^[[:space:]]*!includedir[[:space:]]+/etc/my\.cnf\.d([[:space:]]|$)' /etc/my.cnf; then
    MYSQL_INCLUDE_RECOVERY="$(mktemp /etc/my.cnf.litecp-before-include.XXXXXXXX)"
    cp -p /etc/my.cnf "$MYSQL_INCLUDE_RECOVERY"
    info "MySQL include recovery copy: $MYSQL_INCLUDE_RECOVERY"
    printf '\n!includedir /etc/my.cnf.d\n' >> /etc/my.cnf
  fi
fi
litecp_memory_database_config "$DATABASE_CONFIG" "$OS_ID" "$DATABASE_MEMORY_FRESH"

if [[ "${OS_ID}" == "almalinux" && ! -d /var/lib/mysql/mysql ]]; then
  info "Initializing MySQL 8.4 with local socket authentication for LiteCP"
  install -d -o mysql -g mysql -m 0750 /var/lib/mysql
  mysqld --initialize-insecure --user=mysql
  systemctl enable --now mysqld
  mysql --protocol=socket --user=root --skip-password --execute "INSTALL PLUGIN auth_socket SONAME 'auth_socket.so'; ALTER USER 'root'@'localhost' IDENTIFIED WITH auth_socket;"
fi

info "Enabling automatic operating-system security updates"
if [[ "${OS_ID}" == "ubuntu" ]]; then
  cat > /etc/apt/apt.conf.d/20auto-upgrades <<'EOF'
APT::Periodic::Update-Package-Lists "1";
APT::Periodic::Unattended-Upgrade "1";
EOF
  systemctl enable --now apt-daily.timer apt-daily-upgrade.timer
else
  cat > /etc/dnf/automatic.conf <<'EOF'
[commands]
upgrade_type = security
random_sleep = 300
download_updates = yes
apply_updates = yes

[emitters]
emit_via = stdio

[base]
debuglevel = 1
EOF
  systemctl enable --now dnf-automatic-install.timer
fi
cd "${SOURCE_DIR}"
BUILD_REVISION="$(git rev-parse --verify HEAD 2>/dev/null || true)"
if [[ -z "$BUILD_REVISION" && -f "${SOURCE_DIR}/../litecp.tar.gz" ]]; then
  ARCHIVE_ROOT="$(tar -tzf "${SOURCE_DIR}/../litecp.tar.gz" | sed -n '1p')"
  [[ "$ARCHIVE_ROOT" =~ -([0-9a-f]{7,40})/ ]] && BUILD_REVISION="${BASH_REMATCH[1]}"
fi
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${LITECP_VERSION} -X main.buildRevision=${BUILD_REVISION}" -o /usr/local/bin/litecp .
chmod 0755 /usr/local/bin/litecp
command -v restorecon >/dev/null 2>&1 && restorecon /usr/local/bin/litecp || true
install -m 0644 "${SOURCE_DIR}/deploy/litecp-website-logs" /etc/logrotate.d/litecp-websites
keep_system_resolvers() {
  info "Checking the server's existing DNS resolvers"
  timeout 15 getent ahosts github.com >/dev/null ||
    fail "The existing system resolvers could not resolve github.com. Restore DNS before continuing installation."
  if systemctl cat litecp-resolvers.timer >/dev/null 2>&1; then
    systemctl disable --now litecp-resolvers.timer
    if systemctl cat litecp-resolvers.service >/dev/null 2>&1; then
      systemctl stop litecp-resolvers.service
    fi
  fi
  success "Keeping the server's existing DNS resolvers."
}
if [[ "${LITECP_KEEP_SYSTEM_RESOLVERS:-0}" == 1 ]]; then
  keep_system_resolvers
else
  info "Enforcing default resolvers: 8.8.8.8 and 8.8.4.4"
  if /usr/local/bin/litecp ensure-default-resolvers; then
    cp "${SOURCE_DIR}/deploy/litecp-resolvers.service" /etc/systemd/system/litecp-resolvers.service
    cp "${SOURCE_DIR}/deploy/litecp-resolvers.timer" /etc/systemd/system/litecp-resolvers.timer
    systemctl daemon-reload
    systemctl enable --now litecp-resolvers.timer
  else
    case "$?" in
      3) warn "DNS enforcement skipped because nmcli and the running NetworkManager have different versions."
         keep_system_resolvers ;;
      *) fail "Could not enforce Google DNS. If the server's existing DNS works, rerun the installer with LITECP_KEEP_SYSTEM_RESOLVERS=1." ;;
    esac
  fi
fi


ADMIN_USERNAME="${LITECP_ADMIN_USERNAME:-admin}"
first_install_pending=/var/lib/litecp/.first-install-pending
generated_admin=0
if [[ ! -f /var/lib/litecp/config.json ]]; then
  info "Initializing the LiteCP administrator"
  # Track incomplete first-time provisioning without storing a password.
  (umask 077; : > "$first_install_pending")
  # Generate for every fresh installation, even if an old provisioning password
  # remains in the caller's environment. Never reset an existing administrator.
  set +x # Never expose generated credentials through shell tracing.
  ADMIN_PASSWORD="$(openssl rand -hex 24)"
  [[ ${#ADMIN_PASSWORD} -eq 48 && "${ADMIN_PASSWORD}" != *[!0-9a-f]* ]] || fail "Could not generate a secure administrator password."
  LITECP_DATA_DIR=/var/lib/litecp LITECP_ADMIN_PASSWORD="${ADMIN_PASSWORD}" /usr/local/bin/litecp init --username "${ADMIN_USERNAME}"
  generated_admin=1
else
  ADMIN_USERNAME="existing administrator"
  info "Existing LiteCP configuration found; administrator credentials were preserved."
  if [[ -f "$first_install_pending" ]]; then
    warn "Resuming interrupted setup. If you did not receive the password, run /usr/local/bin/litecp reset-admin-password after installation."
  fi
fi
unset LITECP_ADMIN_PASSWORD

info "Checking the LiteCP internal listener..."
if [[ "${OS_ID}" == "ubuntu" ]]; then
  PANEL_CONFIG=/etc/nginx/sites-available/litecp-panel.conf
else
  PANEL_CONFIG=/etc/nginx/conf.d/litecp-panel.conf
fi
PREVIOUS_PANEL_BIND="$(bash "${SCRIPT_DIR}/panel-bind.sh")"
PANEL_BIND="$(bash "${SCRIPT_DIR}/panel-bind.sh" --select)" || fail "Could not select a free LiteCP internal port."
bash "${SCRIPT_DIR}/panel-bind.sh" --configure "${PANEL_BIND}" "${PANEL_CONFIG}"
bash "${SOURCE_DIR}/scripts/install-privilege-services.sh"

if [[ ! -f /etc/litecp/tls/litecp.key ]]; then
  openssl req -x509 -nodes -newkey rsa:3072 -days 825 -keyout /etc/litecp/tls/litecp.key -out /etc/litecp/tls/litecp.crt -subj "/CN=LiteCP" >/dev/null 2>&1
  chmod 0600 /etc/litecp/tls/litecp.key
fi

PANEL_NGINX=$(cat <<'EOF'
# LiteCP panel HTTPS reverse proxy
server {
    listen 4321 ssl;
    listen [::]:4321 ssl;
    server_name _;

    ssl_certificate /etc/litecp/tls/litecp.crt;
    ssl_certificate_key /etc/litecp/tls/litecp.key;
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_session_cache shared:LiteCPSSL:5m;
    ssl_session_timeout 1d;
    location = /api/files/upload {
        client_max_body_size 0;
        client_body_timeout 86400s;
        proxy_pass http://@LITECP_PANEL_BIND@;
        proxy_request_buffering off;
        proxy_http_version 1.1;
        proxy_set_header Host $host:$server_port;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto https;
        proxy_read_timeout 86400s;
        proxy_send_timeout 86400s;
    }
    location / {
        proxy_pass http://@LITECP_PANEL_BIND@;
        proxy_http_version 1.1;
        proxy_request_buffering off;
        proxy_set_header Host $host:$server_port;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto https;
        proxy_read_timeout 2700s;
        proxy_send_timeout 2700s;
        client_max_body_size 2100m;
    }
}
EOF
)
PANEL_NGINX="${PANEL_NGINX//@LITECP_PANEL_BIND@/${PANEL_BIND}}"
if [[ ! -f "${PANEL_CONFIG}" ]]; then
  printf '%s\n' "${PANEL_NGINX}" > "${PANEL_CONFIG}"
fi

if [[ "${OS_ID}" == "ubuntu" ]]; then
  ln -sfn /etc/nginx/sites-available/litecp-panel.conf /etc/nginx/sites-enabled/litecp-panel.conf
else
  setsebool -P httpd_can_network_connect 1 >/dev/null 2>&1 || true
  for port in 4321 9091; do
    semanage port -a -t http_port_t -p tcp "$port" >/dev/null 2>&1 || semanage port -m -t http_port_t -p tcp "$port"
  done
  semanage fcontext -a -t httpd_sys_rw_content_t '/var/www/litecp(/.*)?' >/dev/null 2>&1 || semanage fcontext -m -t httpd_sys_rw_content_t '/var/www/litecp(/.*)?' >/dev/null 2>&1
  semanage fcontext -a -t httpd_sys_content_t '/home/litecp(/.*)?' >/dev/null 2>&1 || semanage fcontext -m -t httpd_sys_content_t '/home/litecp(/.*)?'
  for folder in public_html tmp; do
    semanage fcontext -a -t httpd_sys_rw_content_t "/home/litecp/[^/]+/$folder(/.*)?" >/dev/null 2>&1 || semanage fcontext -m -t httpd_sys_rw_content_t "/home/litecp/[^/]+/$folder(/.*)?"
  done
  bash "${SOURCE_DIR}/scripts/repair-migration-runtime-labels.sh"
  semanage fcontext -a -t httpd_log_t '/home/litecp/[^/]+/logs(/.*)?' >/dev/null 2>&1 || semanage fcontext -m -t httpd_log_t '/home/litecp/[^/]+/logs(/.*)?'
  restorecon -R /home/litecp
  semanage fcontext -a -t cert_t '/etc/litecp/tls(/.*)?' >/dev/null 2>&1 || semanage fcontext -m -t cert_t '/etc/litecp/tls(/.*)?' >/dev/null 2>&1
  restorecon -R /var/www/litecp /etc/litecp/tls
fi

# Let the panel reject unauthenticated uploads before Nginx spools their bodies.
if grep -q 'proxy_request_buffering' "${PANEL_CONFIG}"; then
  sed -i -E 's/[[:space:]]*proxy_request_buffering[[:space:]]+[^;]+;/        proxy_request_buffering off;/' "${PANEL_CONFIG}"
else
  sed -i '/proxy_pass/a\        proxy_request_buffering off;' "${PANEL_CONFIG}"
fi

# Preserve an existing trusted panel certificate while raising upload/time limits for the file manager.
if grep -q 'client_max_body_size' "${PANEL_CONFIG}"; then
  sed -i -E 's/[[:space:]]*client_max_body_size[[:space:]]+[^;]+;/        client_max_body_size 2100m;/' "${PANEL_CONFIG}"
else
  sed -i '/proxy_pass/a\        client_max_body_size 2100m;' "${PANEL_CONFIG}"
fi
if grep -q 'proxy_read_timeout' "${PANEL_CONFIG}"; then
  sed -i -E 's/[[:space:]]*proxy_read_timeout[[:space:]]+[^;]+;/        proxy_read_timeout 2700s;/' "${PANEL_CONFIG}"
else
  sed -i '/proxy_pass/a\        proxy_read_timeout 2700s;' "${PANEL_CONFIG}"
fi
if grep -q 'proxy_send_timeout' "${PANEL_CONFIG}"; then
  sed -i -E 's/[[:space:]]*proxy_send_timeout[[:space:]]+[^;]+;/        proxy_send_timeout 2700s;/' "${PANEL_CONFIG}"
else
  sed -i '/proxy_pass/a\        proxy_send_timeout 2700s;' "${PANEL_CONFIG}"
fi
bash "${SCRIPT_DIR}/configure-panel-uploads.sh" "${PANEL_CONFIG}"

info "Configuring lightweight Postfix and Dovecot email hosting"
getent group vmail >/dev/null 2>&1 || groupadd --system vmail
id -u vmail >/dev/null 2>&1 || useradd --system --gid vmail --home-dir /var/vmail --create-home --shell /sbin/nologin vmail
install -d -o vmail -g vmail -m 0750 /var/vmail
for MAIL_MAP in domains mailboxes aliases users; do
  touch "/etc/litecp/mail/${MAIL_MAP}"
done
chmod 0600 /etc/litecp/mail/users
chmod 0644 /etc/litecp/mail/domains /etc/litecp/mail/mailboxes /etc/litecp/mail/aliases
chown root:dovecot /etc/litecp /etc/litecp/mail
chmod 0750 /etc/litecp /etc/litecp/mail
chown dovecot:dovecot /etc/litecp/mail/users
if postconf -m | grep -qx hash; then
  MAIL_MAP_TYPE=hash
elif postconf -m | grep -qx lmdb; then
  MAIL_MAP_TYPE=lmdb
else
  fail "Postfix provides neither hash nor LMDB lookup maps."
fi
postmap "${MAIL_MAP_TYPE}:/etc/litecp/mail/domains"
postmap "${MAIL_MAP_TYPE}:/etc/litecp/mail/mailboxes"
postmap "${MAIL_MAP_TYPE}:/etc/litecp/mail/aliases"
DETECTED_PANEL_NAME="$(awk '$1 == "server_name" && $2 != "_;" {gsub(/;/, "", $2); print $2; exit}' "${PANEL_CONFIG}")"
MAIL_HOSTNAME="${LITECP_MAIL_HOSTNAME:-${DETECTED_PANEL_NAME:-$(hostname -f)}}"
[[ "${MAIL_HOSTNAME}" =~ ^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$ ]] || fail "LITECP_MAIL_HOSTNAME must be a valid hostname."
MAIL_TLS_CERT="$(awk '$1 == "ssl_certificate" {gsub(/;/, "", $2); print $2; exit}' "${PANEL_CONFIG}")"
MAIL_TLS_KEY="$(awk '$1 == "ssl_certificate_key" {gsub(/;/, "", $2); print $2; exit}' "${PANEL_CONFIG}")"
[[ -r "${MAIL_TLS_CERT}" && -r "${MAIL_TLS_KEY}" ]] || { MAIL_TLS_CERT=/etc/litecp/tls/litecp.crt; MAIL_TLS_KEY=/etc/litecp/tls/litecp.key; }
postconf -e "myhostname = ${MAIL_HOSTNAME}"
postconf -e 'mydestination = localhost, localhost.localdomain'
postconf -e 'inet_interfaces = all'
postconf -e 'virtual_mailbox_base = /var/vmail'
postconf -e "virtual_mailbox_domains = ${MAIL_MAP_TYPE}:/etc/litecp/mail/domains"
postconf -e "virtual_mailbox_maps = ${MAIL_MAP_TYPE}:/etc/litecp/mail/mailboxes"
postconf -e "virtual_alias_maps = ${MAIL_MAP_TYPE}:/etc/litecp/mail/aliases"
postconf -e 'virtual_transport = lmtp:unix:private/dovecot-lmtp'
postconf -e 'smtpd_sasl_type = dovecot'
postconf -e 'smtpd_sasl_path = private/auth'
postconf -e 'smtpd_sasl_auth_enable = yes'
postconf -e 'smtpd_recipient_restrictions = permit_mynetworks, permit_sasl_authenticated, reject_unauth_destination'
postconf -e 'smtpd_relay_restrictions = permit_mynetworks, permit_sasl_authenticated, reject_unauth_destination'
postconf -e 'smtpd_tls_security_level = may'
postconf -e 'smtpd_tls_auth_only = yes'
postconf -e 'smtp_tls_security_level = may'
postconf -e "smtpd_tls_cert_file = ${MAIL_TLS_CERT}"
postconf -e "smtpd_tls_key_file = ${MAIL_TLS_KEY}"
postconf -e 'message_size_limit = 52428800'
postconf -M 'submission/inet=submission inet n - y - - smtpd'
postconf -P 'submission/inet/syslog_name=postfix/submission'
postconf -P 'submission/inet/smtpd_tls_security_level=encrypt'
postconf -P 'submission/inet/smtpd_sasl_auth_enable=yes'
postconf -P 'submission/inet/smtpd_recipient_restrictions=permit_sasl_authenticated,reject'
postconf -M 'smtps/inet=smtps inet n - y - - smtpd'
postconf -P 'smtps/inet/syslog_name=postfix/smtps'
postconf -P 'smtps/inet/smtpd_tls_wrappermode=yes'
postconf -P 'smtps/inet/smtpd_sasl_auth_enable=yes'
postconf -P 'smtps/inet/smtpd_recipient_restrictions=permit_sasl_authenticated,reject'
sed -e "s#@VMAIL_UID@#$(id -u vmail)#g" -e "s#@TLS_CERT@#${MAIL_TLS_CERT}#g" -e "s#@TLS_KEY@#${MAIL_TLS_KEY}#g" "${SOURCE_DIR}/deploy/dovecot-litecp.conf" > /etc/dovecot/conf.d/99-litecp.conf
chmod 0644 /etc/dovecot/conf.d/99-litecp.conf
postfix check
doveconf -n >/dev/null

if [[ "${OS_ID}" == "almalinux" ]]; then
  semanage fcontext -a -t mail_spool_t '/var/vmail(/.*)?' >/dev/null 2>&1 || semanage fcontext -m -t mail_spool_t '/var/vmail(/.*)?' >/dev/null 2>&1 || true
  restorecon -R /var/vmail
fi

nginx -t
systemctl daemon-reload
MAIL_UNITS=()
[[ -e /etc/litecp/mail/disabled ]] || MAIL_UNITS=(postfix dovecot)
systemctl enable --now nginx "${DATABASE_UNIT}" "${PHP_UNITS[@]}" "${CRON_UNIT}" "${MAIL_UNITS[@]}" litecp
systemctl restart "${DATABASE_UNIT}" "${PHP_UNITS[@]}" "${MAIL_UNITS[@]}" litecp
systemctl reload nginx
for CERTBOT_TIMER in certbot.timer certbot-renew.timer; do
  if systemctl list-unit-files "${CERTBOT_TIMER}" --no-legend 2>/dev/null | grep -q "^${CERTBOT_TIMER}"; then
    systemctl enable --now "${CERTBOT_TIMER}"
  fi
done

if [[ "${OS_ID}" == "ubuntu" ]]; then
  ufw allow 22/tcp >/dev/null
  ufw allow 80/tcp >/dev/null
  ufw allow 443/tcp >/dev/null
  ufw allow 4321/tcp >/dev/null
  ufw allow 25/tcp >/dev/null
  ufw allow 465/tcp >/dev/null
  ufw allow 587/tcp >/dev/null
  ufw allow 993/tcp >/dev/null
  ufw --force enable >/dev/null
elif systemctl is-active --quiet firewalld; then
  firewall-cmd --permanent --zone=public --remove-service=cockpit >/dev/null 2>&1 || true
  firewall-cmd --permanent --zone=public --add-service=ssh >/dev/null
  firewall-cmd --permanent --zone=public --add-service=http >/dev/null
  firewall-cmd --permanent --zone=public --add-service=https >/dev/null
  firewall-cmd --permanent --zone=public --add-port=4321/tcp >/dev/null
  firewall-cmd --permanent --zone=public --add-service=smtp >/dev/null
  firewall-cmd --permanent --zone=public --add-port=465/tcp >/dev/null
  firewall-cmd --permanent --zone=public --add-service=smtp-submission >/dev/null 2>&1 || firewall-cmd --permanent --zone=public --add-port=587/tcp >/dev/null
  firewall-cmd --permanent --zone=public --add-service=imaps >/dev/null
  firewall-cmd --reload >/dev/null
else
  firewall-offline-cmd --zone=public --remove-service=cockpit >/dev/null 2>&1 || true
  firewall-offline-cmd --zone=public --add-service=ssh >/dev/null
  firewall-offline-cmd --zone=public --add-service=http >/dev/null
  firewall-offline-cmd --zone=public --add-service=https >/dev/null
  firewall-offline-cmd --zone=public --add-port=4321/tcp >/dev/null
  firewall-offline-cmd --zone=public --add-service=smtp >/dev/null
  firewall-offline-cmd --zone=public --add-port=465/tcp >/dev/null
  firewall-offline-cmd --zone=public --add-port=587/tcp >/dev/null
  firewall-offline-cmd --zone=public --add-service=imaps >/dev/null
  systemctl enable --now firewalld
fi

# Retry an unfinished port change only on the original default listener.
if (( generated_admin )) || {
  [[ -f "$first_install_pending" && ! -e /var/lib/litecp/ssh-port ]] &&
  [[ "$(/usr/sbin/sshd -T | awk '$1=="port"{print $2}')" == 22 ]]
}; then
  info "Configuring SSH on port 369"
  bash "${SCRIPT_DIR}/configure-ssh-port.sh" 369
fi
info "Enabling SSH brute-force protection"
SSH_PROTECTION_PORTS="$(cat /var/lib/litecp/ssh-port 2>/dev/null || /usr/sbin/sshd -T | awk '$1=="port"{print $2;exit}')"
install -d -m 0755 /etc/fail2ban/jail.d
if [[ "${OS_ID}" == "ubuntu" ]]; then
  FAIL2BAN_ACTION="ufw"
else
  FAIL2BAN_ACTION="firewallcmd-rich-rules"
fi
cat > /etc/fail2ban/jail.d/litecp-sshd.local <<EOF
[sshd]
enabled = true
port = ${SSH_PROTECTION_PORTS:-22}
backend = systemd
banaction = ${FAIL2BAN_ACTION}
maxretry = 5
findtime = 10m
bantime = 1h
EOF
cat > /etc/fail2ban/jail.d/litecp-mail.local <<EOF
[postfix]
enabled = true
backend = systemd
banaction = ${FAIL2BAN_ACTION}
maxretry = 5
findtime = 10m
bantime = 1h

[postfix-sasl]
enabled = true
backend = systemd
banaction = ${FAIL2BAN_ACTION}
maxretry = 5
findtime = 10m
bantime = 1h

[dovecot]
enabled = true
backend = systemd
banaction = ${FAIL2BAN_ACTION}
maxretry = 5
findtime = 10m
bantime = 1h
EOF
fail2ban-client -t
systemctl enable --now fail2ban

info "Installing phpMyAdmin"
bash "${SCRIPT_DIR}/install-phpmyadmin.sh"
if [[ "${PANEL_BIND}" != "${PREVIOUS_PANEL_BIND}" && -f /opt/litecp/webmail/plugins/litecp_signon/litecp_signon.php ]]; then
  bash "${SCRIPT_DIR}/repair-webmail-runtime.sh"
fi

info "Installing encrypted website FTP (FTPS)"
bash "${SCRIPT_DIR}/install-ftp.sh"
systemctl is-active --quiet litecp-ftps || fail "FTPS did not start; inspect journalctl -u litecp-ftps."

if [[ "${LITECP_INSTALL_DNS:-1}" == 1 ]]; then
  info "Installing the authoritative LiteCP DNS service..."
  bash "${SCRIPT_DIR}/install-dns.sh"
fi

SERVER_IP="$(hostname -I 2>/dev/null | awk '{print $1}')"
# ClamAV and WAF are included by default. Explicit 0 keeps minimal/custom installs possible.
info "Installing default security components (ClamAV signatures and WAF); signature downloads may take several minutes."
OPTIONAL_FEATURES=()
[[ "${LITECP_INSTALL_WEBMAIL:-0}" != 1 ]] || OPTIONAL_FEATURES+=(mail)
[[ "${LITECP_INSTALL_ANTIVIRUS:-1}" != 1 ]] || OPTIONAL_FEATURES+=(antivirus)
[[ "${LITECP_INSTALL_WAF:-1}" != 1 ]] || OPTIONAL_FEATURES+=(waf)
[[ "${LITECP_INSTALL_ANTISPAM:-0}" != 1 ]] || OPTIONAL_FEATURES+=(antispam)
if ((${#OPTIONAL_FEATURES[@]})); then bash "${SCRIPT_DIR}/install-features.sh" "${OPTIONAL_FEATURES[@]}"; fi
info "Applying the LiteCP firewall profile..."
LITECP_DATA_DIR=/var/lib/litecp /usr/local/bin/litecp apply-firewall
info "Verifying the unprivileged web process and local broker..."
bash "${SCRIPT_DIR}/check-privilege-services.sh" "${LITECP_VERSION}"
if command -v selinuxenabled >/dev/null && selinuxenabled; then
  if [[ "$(getenforce)" == Enforcing ]] && grep -qx 'SELINUX=enforcing' /etc/selinux/config; then
    info "SELinux is already enforcing and configured to remain enforcing after reboot."
    if [[ "${NEEDS_PHP73_CONTAINER}" == 1 ]]; then
      bash "${SCRIPT_DIR}/repair-php73-selinux.sh" --check || fail "Could not verify the Nginx connection to PHP 7.3 FPM under SELinux enforcement."
    fi
  else
    info "Enabling SELinux enforcement with rollback protection..."
    if ! bash "${SCRIPT_DIR}/enable-selinux.sh" "${LITECP_VERSION}" "${PHP_UNITS[@]}"; then
      install_error "SELinux enforcement could not be verified. Review the installer console before retrying from the Security Dashboard."
    fi
  fi
elif [[ "${OS_ID}" == "almalinux" ]]; then
  warn "SELinux is inactive. Enable it at the OS level and relabel the filesystem before switching to enforcing mode."
fi
success "LiteCP - By Hostingtom is installed."
printf 'SSH port: %s (allow this TCP port in any external cloud firewall).\n' "${SSH_PROTECTION_PORTS:-22}"
printf '\nOpen: \033[1mhttps://%s:4321\033[0m\nUser: \033[1m%s\033[0m\n\n' "${SERVER_IP:-SERVER_IP}" "${ADMIN_USERNAME}"
printf 'The first visit uses a self-signed panel certificate. Verify its fingerprint or replace it with a trusted certificate before regular use.\n'
printf 'If an external cloud firewall is enabled, allow TCP 80, 443, 4321 mail ports 25, 465, 587, 993, and FTPS ports 21, 50000-50049 as needed.\n'
DATABASE_VERSION="$(mysql --protocol=socket --user=root --batch --skip-column-names --execute 'SELECT VERSION()' 2>/dev/null || true)"
if [[ -n "${DATABASE_VERSION}" ]]; then
  printf 'Database engine: MySQL %s.\n' "${DATABASE_VERSION}"
else
  printf 'Database engine: MySQL (%s package).\n' "${DATABASE_PACKAGE}"
fi
if (( generated_admin )); then
  printf '\nAdministrator password: %s\nSave it now; LiteCP will not display it again.\n' "${ADMIN_PASSWORD}"
else
  printf 'Administrator credentials preserved. If the original password was never displayed, run /usr/local/bin/litecp reset-admin-password from the root console.\n'
fi
unset ADMIN_PASSWORD
if [[ -f "$first_install_pending" ]]; then
  rm -f -- "$first_install_pending"
fi
