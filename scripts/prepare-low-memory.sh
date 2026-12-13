#!/usr/bin/env bash
# Installation-time memory protection. Existing swap and service settings are retained.
set -Eeuo pipefail

litecp_memory_prepare() {
  local policy_dir threshold_file threshold_kib
  policy_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
  threshold_file="$policy_dir/memory-profile-threshold-kib"
  [[ -f $threshold_file ]] || threshold_file="$policy_dir/../deploy/memory-profile-threshold-kib"
  threshold_kib="$(cat "$threshold_file")" || return 1
  [[ $threshold_kib =~ ^[1-9][0-9]{0,9}$ ]] || { echo '[MEMORY] Invalid profile policy.' >&2; return 1; }
  local memory_kib swap_kib available_memory_kib choice available_kib filesystem recovery
  # /proc/meminfo labels binary KiB as kB. Swap is not physical RAM.
  local values
  values="$(awk '
    /^(MemTotal|SwapTotal|MemAvailable):/ {
      if (NF != 3 || $3 != "kB" || $2 !~ /^[0-9]+$/ || $2 > 9007199254740991 || seen[$1]++) exit 1
      if ($1 == "MemTotal:") ram=$2; else if ($1 == "SwapTotal:") swap=$2; else available=$2
    }
    END {if (!seen["MemTotal:"] || !seen["SwapTotal:"] || ram <= 0) exit 1; print ram, swap, (seen["MemAvailable:"] ? available : "unknown")}
  ' "${LITECP_MEMINFO_PATH:-/proc/meminfo}")" || { echo '[MEMORY] Cannot inspect physical RAM; installation stopped without changing tuning.' >&2; return 1; }
  read -r memory_kib swap_kib available_memory_kib <<< "$values"
  # A nominal 1 GiB VM can report less usable RAM after kernel reservations.
  if [[ ${1:-0} == 1 ]] && (( memory_kib < 900 * 1024 )); then
    echo "[MEMORY] $((memory_kib / 1024)) MiB usable; at least 900 MiB is required. Resize to a VPS with at least 1 GiB RAM, then rerun the installer." >&2
    return 1
  fi
  LITECP_MEMORY_KIB=$memory_kib
  LITECP_MEMORY_PROFILE=normal
  LITECP_BUILD_JOBS=2
  if (( memory_kib <= threshold_kib )); then
    LITECP_MEMORY_PROFILE=low
    LITECP_BUILD_JOBS=1
    export GOMAXPROCS=1
    # Preserve explicit administrator flags; repeating detection adds no flags.
    case " ${GOFLAGS:-} " in *' -p=1 ') ;; *) export GOFLAGS="${GOFLAGS:+$GOFLAGS }-p=1" ;; esac
  fi
  export LITECP_BUILD_JOBS LITECP_MEMORY_PROFILE LITECP_MEMORY_KIB
  if [[ $available_memory_kib != unknown ]] && (( available_memory_kib < 524288 )); then
    echo '[MEMORY] WARNING: Less than 512 MiB RAM currently available. Defer heavy work or add capacity.'
  fi
  local profile_label=Normal
  [[ $LITECP_MEMORY_PROFILE != low ]] || profile_label='Low Memory'
  echo "[MEMORY] Physical RAM=$memory_kib KiB ($((memory_kib/1024)) MiB); profile=$profile_label; swap=$swap_kib KiB. Low Memory threshold: <=$threshold_kib KiB (2 GiB), excluding swap."
  if [[ $LITECP_MEMORY_PROFILE == low ]]; then
    echo '[MEMORY] Heavy tasks run sequentially with one compilation job. Multiple active runtimes, mail/antispam, antivirus, WAF builds and application hosting need additional memory headroom; this profile is not a minimum-RAM support guarantee.'
    (( swap_kib > 0 )) || echo '[MEMORY] WARNING: No active swap. Add RAM or explicitly configure swap before heavy workloads. No swap or fstab changes are made by default.'
  fi
  # Update/repair callers use report mode even if an old environment requests swap.
  [[ ${LITECP_MEMORY_REPORT_ONLY:-0} != 1 ]] || return 0
  if (( memory_kib > threshold_kib || swap_kib > 0 )); then return 0; fi
  choice="${LITECP_SWAP_MODE:-skip}"
  case "$choice" in
    auto) ;;
    skip) return 0 ;;
    ask)
      if [[ -r /dev/tty && -w /dev/tty ]]; then
        printf 'Create a persistent 2 GiB swap file (uses 2 GiB disk)? [y/N] ' >/dev/tty
        read -r choice </dev/tty || return 1
        case "$choice" in y|Y|yes|YES) ;; *) return 0 ;; esac
      else
        echo '[MEMORY] No terminal; swap was not created.'; return 0
      fi ;;
    *) echo '[MEMORY] LITECP_SWAP_MODE must be ask, auto or skip.' >&2; return 1 ;;
  esac
  for tool in dd mkswap swapon findmnt flock; do command -v "$tool" >/dev/null || return 1; done
  exec 8>/run/lock/litecp-swap.lock
  flock -n 8 || { echo '[MEMORY] Another swap setup is running.' >&2; return 1; }
  # Protect administrator-owned files and inactive swap entries as well.
  if [[ -e /litecp.swap || -L /litecp.swap ]] || awk '$1 !~ /^#/ && $3=="swap" {found=1} END {exit !found}' /etc/fstab; then
    echo '[MEMORY] Existing swap file or fstab entry found. Review it before creating additional swap.' >&2
    return 1
  fi
  filesystem="$(findmnt -n -o FSTYPE --target /)"
  case "$filesystem" in ext4|xfs) ;; *) echo "[MEMORY] Automatic swap unsupported on $filesystem; configure swap manually." >&2; return 1 ;; esac
  available_kib="$(df -Pk / | awk 'NR==2 {print $4}')"
  [[ "$available_kib" =~ ^[0-9]+$ ]] && (( available_kib >= 3145728 )) || { echo '[MEMORY] Need 3 GiB free for swap plus reserve.' >&2; return 1; }
  recovery="$(mktemp /etc/fstab.litecp-before-swap.XXXXXXXX)"
  cp -p /etc/fstab "$recovery"
  echo "[MEMORY] Creating 2 GiB swap. fstab recovery copy: $recovery"
  (umask 077; set -o noclobber; dd if=/dev/zero bs=1M count=2048 status=progress > /litecp.swap)
  chmod 600 /litecp.swap
  mkswap /litecp.swap
  swapon /litecp.swap
  printf '\n/litecp.swap none swap defaults 0 0\n' >> /etc/fstab
  systemctl daemon-reload
  swapon --show
  echo '[MEMORY] Persistent swap enabled. Physical RAM still determines sustained hosting capacity.'
}
# Shared with runtime jobs; inherited descriptor avoids nesting feature installs.
litecp_memory_lock() {
  [[ $LITECP_MEMORY_PROFILE == low ]] || return 0
  if [[ ${LITECP_MEMORY_JOB_HELD:-0} == 1 && -e /proc/$$/fd/7 ]]; then return 0; fi
  install -d -m 0755 /run/litecp
  (umask 077; : >> /run/litecp/memory-heavy.lock)
  exec 7<>/run/litecp/memory-heavy.lock
  flock -n 7 || { echo '[MEMORY] A backup, restore, scan or build is active. Retry installation when it finishes.' >&2; return 1; }
  export LITECP_MEMORY_JOB_HELD=1
}
# Only create absent files. Existing administrator tuning always wins, including
# on repeated fresh-install attempts. noclobber also protects against races.
litecp_memory_php_pool() {
  local template=$1 socket=$2 target=$3
  if [[ -e $target || -L $target ]]; then echo "[MEMORY] Preserving $target"; return 0; fi
  (set -o noclobber
   if [[ ${LITECP_MEMORY_TUNING_PROFILE:-$LITECP_MEMORY_PROFILE} == low ]]; then
     { printf '[global]\nprocess.max = 1\n'; sed -e "s#@PHP_SOCKET@#$socket#g" -e 's/pm.max_children = 10/pm.max_children = 1/' "$template"; } > "$target"
   else sed "s#@PHP_SOCKET@#$socket#g" "$template" > "$target"; fi)
}
litecp_memory_php_ini() {
  local template=$1 target=$2
  LITECP_INI_CREATED=0
  if [[ -e $target || -L $target ]]; then echo "[MEMORY] Preserving $target"; return 0; fi
  (set -o noclobber
   if [[ ${LITECP_MEMORY_TUNING_PROFILE:-$LITECP_MEMORY_PROFILE} == low ]]; then
     sed -e 's/memory_limit = 256M/memory_limit = 128M/' -e 's/opcache.memory_consumption = 128/opcache.memory_consumption = 32/' -e 's/opcache.interned_strings_buffer = 16/opcache.interned_strings_buffer = 4/' -e 's/opcache.enable_cli = 1/opcache.enable_cli = 0/' "$template" > "$target"
   else cat "$template" > "$target"; fi)
  LITECP_INI_CREATED=1
  chmod 0644 "$target"
}
litecp_memory_database_config() {
  local target=$1 os_id=$2 fresh=$3
  if [[ -e $target || -L $target ]]; then echo "[MEMORY] Preserving $target"; return 0; fi
  (set -o noclobber
   {
     printf '# LiteCP local database defaults. Administrator tuning is retained.\n[mysqld]\nbind-address=127.0.0.1\nskip-name-resolve\n'
     if [[ ${LITECP_MEMORY_TUNING_PROFILE:-$LITECP_MEMORY_PROFILE} == low && $fresh == 1 ]]; then
       printf 'innodb_buffer_pool_size=128M\ninnodb_log_buffer_size=8M\nmax_connections=30\ntable_open_cache=400\nthread_cache_size=4\ntmp_table_size=16M\nmax_heap_table_size=16M\n'
     fi
     if [[ $os_id == almalinux ]]; then
       printf 'socket=/run/mysqld/mysqld.sock\nmysqlx=0\nmysql_native_password=ON\n\n[client]\nsocket=/run/mysqld/mysqld.sock\n'
     fi
   } > "$target")
  chmod 0644 "$target"
}
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  [[ "$(id -u)" == 0 ]] || { echo 'Run as root.' >&2; exit 1; }
  litecp_memory_prepare
fi
