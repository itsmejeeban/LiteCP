#!/usr/bin/env bash
# Run by the authenticated broker through a transient systemd unit.
set -Eeuo pipefail
umask 077
export LC_ALL=C DEBIAN_FRONTEND=noninteractive
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
root=/etc/litecp/coturn
unit=/etc/systemd/system/coturn.service
hook=/etc/letsencrypt/renewal-hooks/deploy/litecp-coturn
marker='# Managed by LiteCP Coturn'
stage() { printf '%s\n' "$1" > "$job/stage"; }
installed() {
  if [[ $ID == ubuntu ]]; then
    [[ $(dpkg-query -W -f='${Status}' coturn 2>/dev/null) == *" ok installed" ]]
  else
    rpm -q coturn >/dev/null 2>&1
  fi
}

package() {
  stage packages
  if [[ $ID == ubuntu ]]; then
    apt-get update
    if ! apt-cache show coturn >/dev/null 2>&1; then
      command -v add-apt-repository >/dev/null || apt-get install -y software-properties-common
      add-apt-repository -y universe
      apt-get update
    fi
    if [[ $action == update ]]; then
      apt-get install -y --only-upgrade coturn
    else
      apt-get install -y coturn
    fi
  else
    local repo=crb operation=install
    [[ ${VERSION_ID%%.*} != 8 ]] || repo=powertools
    rpm -q epel-release >/dev/null || dnf -y install epel-release
    [[ $action != update ]] || operation=upgrade
    dnf -y --enablerepo=epel --enablerepo="$repo" "$operation" coturn
  fi
  installed
  [[ -x /usr/bin/turnserver && $(id -u "$account") =~ ^[1-9][0-9]*$ ]]
  getent group "$account" >/dev/null
  stage service
}

# --noautoremove alone does not protect reverse dependencies. Native
# single-package removal fails safely if another package requires Coturn.
remove_package() {
  if [[ $ID == ubuntu ]]; then dpkg --remove coturn; else rpm -e coturn; fi
}

# Root stages a private runtime copy at each start. The daemon never has
# access to other Certbot keys, the panel directory, or the renewal hook.
write_unit() {
  cat > "$job/unit" <<UNIT
$marker
[Unit]
Description=LiteCP Coturn TURN/STUN server
After=network-online.target
Wants=network-online.target
ConditionPathExists=$root/enabled

[Service]
Type=simple
User=$account
Group=$account
UMask=0077
ExecStartPre=+/usr/bin/install -d -m 0750 -o root -g $account /run/litecp-coturn
ExecStartPre=+/usr/bin/install -m 0640 -o root -g $account $root/turnserver.conf /run/litecp-coturn/turnserver.conf
ExecStartPre=+/usr/bin/install -m 0640 -o root -g $account $cert/fullchain.pem /run/litecp-coturn/fullchain.pem
ExecStartPre=+/usr/bin/install -m 0640 -o root -g $account $cert/privkey.pem /run/litecp-coturn/privkey.pem
ExecStartPre=/usr/bin/grep -Eq ^static-auth-secret=[a-zA-Z0-9_-]{43}$ /run/litecp-coturn/turnserver.conf
ExecStart=/usr/bin/turnserver -c /run/litecp-coturn/turnserver.conf --use-auth-secret
ExecStopPost=+/usr/bin/rm -f /run/litecp-coturn/turnserver.conf /run/litecp-coturn/fullchain.pem /run/litecp-coturn/privkey.pem
Restart=on-failure
RestartSec=5
LimitNOFILE=65536
LimitCORE=0
IPAccounting=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectHome=yes
ProtectSystem=strict
NoNewPrivileges=yes
CapabilityBoundingSet=
RestrictAddressFamilies=AF_UNIX AF_INET AF_NETLINK
StandardOutput=journal
StandardError=journal

[Install]
WantedBy=multi-user.target
UNIT
  cat > "$job/hook" <<HOOK
#!/bin/sh
$marker
[ "\$RENEWED_LINEAGE" = "$cert" ] || exit 0
[ -f "$root/enabled" ] || exit 0
exec /usr/bin/systemctl try-restart coturn.service
HOOK
  install -m 0644 "$job/unit" "$unit"
  install -m 0755 "$job/hook" "$hook"
  if command -v restorecon >/dev/null; then restorecon "$unit" "$hook" "$root" "$root/settings.json"; fi
  systemctl daemon-reload
}

# Coturn defaults have changed independently across releases. Match whole
# options from this build, not sub-options like --cli-ip or --dtls-cert-file.
# Older binaries can return nonzero for help. Use the short help path.
prepare_config() {
  local input=$1 help flags=''
  stage policy
  help=$(timeout 10 /usr/bin/turnserver -h 2>&1 || :)
  if ! grep -Eq '^[[:space:]]*--dtls([[:space:]=]|$)' <<<"$help" &&
     grep -Eq '^[[:space:]]*--no-dtls([[:space:]=]|$)' <<<"$help"; then
    flags+='no-dtls '
  fi
  if ! grep -Eq '^[[:space:]]*--cli([[:space:]=]|$)' <<<"$help"; then
    grep -Eq '^[[:space:]]*--no-cli([[:space:]=]|$)' <<<"$help" || return 1
    flags+='no-cli'
  fi
  awk -v flags="$flags" '
    $0 == "no-cli" || $0 == "no-dtls" { next }
    $0 == "no-tcp-relay" {
      n=split(flags, a, " ")
      for(i=1; i<=n; i++) print a[i]
    }
    {print}
  ' "$input" > "$job/candidate.conf"
  if grep -Eq '^(no-auth|allow-loopback-peers|cli|dtls|allowed-peer-ip)(=|$)|^denied-peer-ip=::-' "$job/candidate.conf"; then
    return 1
  fi
  grep -Fxq 'use-auth-secret' "$job/candidate.conf"
  grep -Eq '^static-auth-secret=[a-zA-Z0-9_-]{43}$' "$job/candidate.conf"
  grep -Fxq 'denied-peer-ip=::1-ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff' "$job/candidate.conf"
  stage service
}

replace_config() {
  local tmp
  tmp=$(mktemp "$root/.turnserver.XXXXXXXX") || return 1
  if ! install -m 0600 "$1" "$tmp" || ! mv -fT "$tmp" "$root/turnserver.conf"; then
    rm -f "$tmp"
    return 1
  fi
  if command -v restorecon >/dev/null; then restorecon "$root/turnserver.conf"; fi
}

restore_policy() {
  # Changes to the ACL must never change boot state or enable a stopped relay.
  trap - EXIT
  if ! replace_config "$job/before.conf"; then
    stage rollback
  elif [[ $active == yes ]]; then
    # A failed candidate can trip the unit start limit before verification ends.
    systemctl reset-failed coturn.service || :
    systemctl restart coturn.service && systemctl is-active --quiet coturn.service || stage rollback
  fi
}

verify() {
  stage verify
  python3 -I - "$root/settings.json" <<'PY'
import json, socket, ssl, subprocess, sys, time
with open(sys.argv[1]) as f:
    settings = json.load(f)
ip = settings['listenIP']
port, tls = settings['port'], settings['tlsPort']
context = ssl.create_default_context()
for _ in range(15):
    try:
        pid = int(subprocess.check_output(['systemctl','show','-p','MainPID','--value','coturn.service']))
        if pid <= 1:
            raise ValueError()
        rows = subprocess.check_output(['ss','-H','-lntup'], universal_newlines=True).splitlines()
        sockets = {(row.split()[0],row.split()[4]) for row in rows if 'pid=%d,' % pid in row}
        if not all((proto,'%s:%d' % (ip,p)) in sockets for proto,p in [('tcp',port),('udp',port),('tcp',tls)]):
            raise ValueError()
        with socket.create_connection((ip,tls),timeout=3) as s:
            with context.wrap_socket(s,server_hostname=settings['hostname']):
                pass
        break
    except (OSError,ValueError):
        time.sleep(1)
else:
    sys.exit(1)
PY
  stage service
}

recover() {
  local failed=0
  set +e
  if [[ $fresh == yes ]]; then
    systemctl disable --now coturn.service >/dev/null 2>&1
    rm -f "$root/enabled"
    if installed; then remove_package || failed=1; fi
    if (( !failed )); then
      rm -f "$unit" "$hook" "$root/turnserver.conf" "$root/settings.json"
      rmdir "$root" 2>/dev/null || :
    fi
  else
    if [[ -f $job/before.conf ]]; then replace_config "$job/before.conf" || failed=1; fi
    if [[ -f $job/old.unit ]]; then
      install -m 0644 "$job/old.unit" "$unit" || failed=1
      install -m 0755 "$job/old.hook" "$hook" || failed=1
      install -m 0600 "$job/old.conf" "$root/turnserver.conf" || failed=1
      install -m 0600 "$job/old.json" "$root/settings.json" || failed=1
    fi
    if [[ $enabled == yes ]]; then touch "$root/enabled"; else rm -f "$root/enabled"; fi
  fi
  systemctl daemon-reload || failed=1
  if [[ $fresh == no ]]; then
    if [[ $enabled == yes ]]; then systemctl enable coturn.service || failed=1; else systemctl disable coturn.service || failed=1; fi
    if [[ $active == yes ]]; then systemctl restart coturn.service || failed=1; else systemctl stop coturn.service || failed=1; fi
  fi
  if (( failed )); then stage rollback; fi
}

main() {
  [[ $EUID == 0 && $# == 5 ]] || exit 1
  action=$1 job=$2 cert=$3 host=$4
  [[ -d $job && ! -L $job && $job == /*/.coturn-* ]] || exit 1
  stage ownership
  source /etc/os-release
  case "$ID" in ubuntu) account=turnserver;; almalinux) account=coturn;; *) exit 1;; esac
  exec 9>/run/litecp-coturn.lock
  flock -n 9
  [[ ! -L $root && ! -L $root/settings.json && ! -L $root/turnserver.conf && ! -L $unit && ! -L $hook && ! -d $unit.d ]]
  active=no enabled=no fresh=no
  if [[ -e $root/settings.json ]]; then
    grep -Fxq "$marker" "$unit"
    grep -Fxq "$marker" "$hook"
    systemctl is-active --quiet coturn.service && active=yes
    [[ -f $root/enabled ]] && enabled=yes
  else
    [[ $action == install && ! -e $root && ! -e $hook && ! -e $unit && ! -e /run/systemd/system/coturn.service ]]
    if installed || systemctl is-active --quiet coturn.service; then exit 1; fi
    fresh=yes
  fi
  stage service
  case "$action" in
    repair)
      stage policy
      installed
      cmp -s "$root/settings.json" "$job/settings.json"
      cmp -s "$root/turnserver.conf" "$job/before.conf"
      prepare_config "$job/turnserver.conf"
      if ! cmp -s "$job/candidate.conf" "$job/before.conf"; then
        # Verify the exact service state before touching its live configuration.
        case "$(systemctl show -p ActiveState --value coturn.service)" in
          active) [[ $enabled == yes ]]; active=yes;;
          inactive|failed) active=no;;
          *) exit 1;;
        esac
        trap restore_policy EXIT
        replace_config "$job/candidate.conf"
        if [[ $active == yes ]]; then
          stage verify
          systemctl restart coturn.service
          verify
        fi
      fi
      ;;
    install|configure)
      [[ $host =~ ^[a-zA-Z0-9.-]+$ && $host != *..* && $host == *.* ]]
      [[ $cert == "/etc/letsencrypt/live/$host" || $cert =~ ^/etc/letsencrypt/live/litecp-panel-[a-f0-9]{64}$ ]]
      [[ -s $cert/fullchain.pem && -s $cert/privkey.pem ]]
      if [[ $fresh == no ]]; then
        cp "$unit" "$job/old.unit"
        cp "$hook" "$job/old.hook"
        cp "$root/turnserver.conf" "$job/old.conf"
        cp "$root/settings.json" "$job/old.json"
      fi
      trap recover EXIT
      install -d -m 0700 "$root"
      install -m 0600 "$job/settings.json" "$root/settings.json"
      # Block package post-install auto-start until our authenticated
      # unit and private files are in place, including on Ubuntu.
      write_unit
      if [[ $action == install ]]; then package; fi
      prepare_config "$job/turnserver.conf"
      replace_config "$job/candidate.conf"
      if [[ $action == install ]]; then
        touch "$root/enabled"
        systemctl enable coturn.service
      fi
      if [[ $action == install || $active == yes ]]; then systemctl restart coturn.service; verify; fi
      ;;
    update)
      cp "$root/turnserver.conf" "$job/before.conf"
      trap recover EXIT
      package
      prepare_config "$job/before.conf"
      replace_config "$job/candidate.conf"
      systemctl daemon-reload
      if [[ $active == yes ]]; then systemctl restart coturn.service; verify
      else systemctl stop coturn.service; fi
      if [[ $enabled == no ]]; then systemctl disable coturn.service; fi
      ;;
    disable)
      trap recover EXIT
      rm -f "$root/enabled"
      systemctl disable --now coturn.service
      ;;
    enable|start|restart)
      trap recover EXIT
      if [[ $action == enable ]]; then
        touch "$root/enabled"
        systemctl enable coturn.service
        action=start
      fi
      [[ -f $root/enabled ]]
      systemctl "$action" coturn.service
      verify
      ;;
    stop) systemctl stop coturn.service ;;
    uninstall)
      stage remove
      trap recover EXIT
      rm -f "$root/enabled"
      systemctl disable --now coturn.service
      remove_package
      trap - EXIT
      rm -f "$unit" "$hook" "$root/settings.json" "$root/turnserver.conf"
      rmdir "$root" 2>/dev/null || :
      systemctl daemon-reload
      ;;
    *) exit 1;;
  esac
  trap - EXIT
}
main "$@" </dev/null
