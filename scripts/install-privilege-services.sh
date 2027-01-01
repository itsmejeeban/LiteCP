#!/usr/bin/env bash
# Install the unprivileged listener and local broker; never start a new root HTTP listener.
set -Eeuo pipefail
[[ $(id -u) == 0 ]] || { echo 'Run as root.' >&2; exit 1; }
source_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
units=(litecp.service litecp-broker.service litecp-broker.socket litecp-captcha.service)
if [[ ${1:-} == --restore ]]; then
  recovery=${2:?Recovery directory required}
  [[ -d $recovery && ! -L $recovery ]] || exit 1
  for unit in "${units[@]}"; do
    if [[ -f $recovery/$unit ]]; then install -m 0644 "$recovery/$unit" "/etc/systemd/system/$unit"; fi
  done
  systemctl daemon-reload
  exit 0
fi
prepare_only=0
if [[ ${1:-} == --prepare-only && $# == 1 ]]; then prepare_only=1
elif [[ $# != 0 ]]; then echo 'Usage: install-privilege-services.sh [--prepare-only | --restore recovery-directory]' >&2; exit 1
fi
for unit in "${units[@]}"; do [[ -f $source_dir/deploy/$unit ]] || exit 1; done
if ! id litecp-web >/dev/null 2>&1; then
  useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin litecp-web
fi
[[ $(id -u litecp-web) != 0 && $(id -gn litecp-web) == litecp-web ]] || { echo 'Unsafe litecp-web account identity.' >&2; exit 1; }
[[ $(id -Gn litecp-web) == litecp-web ]] || { echo 'Remove supplementary groups from litecp-web before installing; no administrator/container groups are permitted.' >&2; exit 1; }
[[ $(getent passwd litecp-web | cut -d: -f6-7) == /nonexistent:/usr/sbin/nologin ]] || { echo 'The dedicated web account must have /nonexistent as its home and /usr/sbin/nologin as its shell.' >&2; exit 1; }
install -d -m 0755 /etc/litecp
# systemd applies optional writable paths when the broker starts. Reserve
# the DNS directory now, even when BIND is installed later.
if [[ -L /etc/litecp/dns || ( -e /etc/litecp/dns && ! -d /etc/litecp/dns ) ]]; then
  echo 'LiteCP DNS storage must be a real directory.' >&2
  exit 1
fi
if [[ ! -d /etc/litecp/dns ]]; then
  install -d -m 0755 -o root -g root /etc/litecp/dns
fi
update_storage=/usr/local/lib/litecp-updates
if [[ -L $update_storage || ( -e $update_storage && ! -d $update_storage ) ]]; then
  echo 'LiteCP update recovery storage must be a real directory.' >&2
  exit 1
fi
if [[ ! -d $update_storage ]]; then
  install -d -m 0700 -o root -g root "$update_storage"
fi
if ! id litecp-captcha >/dev/null 2>&1; then
  useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin litecp-captcha
fi
[[ $(id -u litecp-captcha) != 0 && $(id -Gn litecp-captcha) == litecp-captcha ]] || { echo 'Unsafe CAPTCHA service identity.' >&2; exit 1; }
[[ $(getent passwd litecp-captcha | cut -d: -f6-7) == /nonexistent:/usr/sbin/nologin ]] || { echo 'The CAPTCHA account must use /nonexistent and /usr/sbin/nologin.' >&2; exit 1; }
install -d -m 0750 -o root -g litecp-captcha /var/lib/litecp-captcha
if [[ ! -e /etc/litecp/frontend.env ]]; then
  # Copy only the bind setting, never administrator/database secrets.
  bind=$(awk -F= '/^LITECP_BIND=/{value=substr($0,index($0,"=")+1)} END {print value}' /etc/litecp/litecp.env 2>/dev/null || true)
  [[ -n $bind ]] || bind=127.0.0.1:9090
  printf 'LITECP_BIND=%s\n' "$bind" > /etc/litecp/frontend.env
  chmod 0600 /etc/litecp/frontend.env
fi
echo 'Checking the candidate unprivileged web sandbox before replacing service units...'
bash "$source_dir/scripts/check-web-sandbox.sh" "$source_dir/deploy/litecp.service"
# The running version's updater invokes this preflight from the candidate
# release before stopping the panel, including when upgrading from 8.0.29.
if (( prepare_only )); then
  bash "$source_dir/scripts/prepare-hosting-terminal.sh" ||
    printf 'Warning: Hosting terminal setup failed. The panel update can continue.\n' >&2
  bash "$source_dir/scripts/install-missing-php-sodium.sh" ||
    printf 'Warning: PHP Sodium setup was incomplete. The panel update can continue.\n' >&2
fi
[[ $prepare_only == 0 ]] || exit 0
recovery=${LITECP_SERVICE_BACKUP_DIR:-}
if [[ -z $recovery ]]; then
  install -d -m 0700 /var/backups/litecp
  recovery=$(mktemp -d /var/backups/litecp/service-split-XXXXXXXX)
else
  [[ ! -e $recovery ]] || { echo 'Service recovery directory already exists; refusing to overwrite it.' >&2; exit 1; }
  install -d -m 0700 "$recovery"
fi
for unit in "${units[@]}"; do
  if [[ -f /etc/systemd/system/$unit ]]; then cp -p "/etc/systemd/system/$unit" "$recovery/$unit"; fi
done
for unit in "${units[@]}"; do install -m 0644 "$source_dir/deploy/$unit" "/etc/systemd/system/$unit"; done
systemctl daemon-reload
[[ $(systemctl show litecp.service -p User --value) == litecp-web ]] || { echo 'A service override prevents unprivileged operation. Previous units are retained for recovery.' >&2; exit 1; }
systemctl enable litecp-captcha.service
bash "$source_dir/scripts/install-application-boot-order.sh"
# Older panel updaters also invoke this installer from the candidate release.
# A custom vault policy must not prevent the panel from starting.
if ! python3 -I "$source_dir/scripts/repair-cockpit-vault.py"; then
  echo 'Warning: Review Cockpit vault access before enabling SELinux enforcement.' >&2
fi
install -d -m 0755 /usr/local/lib/litecp /etc/letsencrypt/renewal-hooks/deploy
install -m 0700 "$source_dir/scripts/panel-bind.sh" /usr/local/lib/litecp/panel-bind.sh
install -m 0700 "$source_dir/scripts/sync-ftps-tls.py" /usr/local/lib/litecp/sync-ftps-tls.py
install -m 0700 "$source_dir/scripts/sync-mail-tls.py" /usr/local/lib/litecp/sync-mail-tls.py
install -m 0755 "$source_dir/scripts/renew-ftps-tls.sh" /etc/letsencrypt/renewal-hooks/deploy/litecp-ftps
if ! python3 -I /usr/local/lib/litecp/sync-ftps-tls.py; then
  echo 'Warning: FTPS certificate synchronization failed. Review the FTPS service before retrying.' >&2
fi
# The 9.0.23 panel runs its embedded updater but invokes this candidate
# script after stopping the panel. Both update paths build next-litecp.
if [[ -n ${LITECP_SERVICE_BACKUP_DIR:-} && -f /etc/litecp/coturn/settings.json ]]; then
  candidate="$(dirname -- "$recovery")/next-litecp"
  "$candidate" repair-coturn
fi
echo "Privilege-separated service units installed. Previous units retained in $recovery"
