#!/usr/bin/env bash
# Installation-time memory protection. Existing swap and service settings are retained.
set -Eeuo pipefail

litecp_memory_prepare() {
  local memory_kib swap_kib choice available_kib filesystem recovery
  memory_kib="$(awk '/^MemTotal:/ {print $2}' /proc/meminfo)"
  swap_kib="$(awk '/^SwapTotal:/ {print $2}' /proc/meminfo)"
  [[ "$memory_kib" =~ ^[0-9]+$ && "$swap_kib" =~ ^[0-9]+$ ]] || { echo '[MEMORY] Cannot inspect memory.' >&2; return 1; }
  LITECP_BUILD_JOBS=2
  if (( memory_kib < 4194304 )); then
    LITECP_BUILD_JOBS=1
    export GOMAXPROCS=1 GOFLAGS="${GOFLAGS:-} -p=1"
    echo '[MEMORY] Low-memory server: using one compiler job.'
  fi
  export LITECP_BUILD_JOBS
  if (( memory_kib >= 4194304 || swap_kib > 0 )); then
    echo "[MEMORY] RAM=$((memory_kib/1024)) MiB; swap=$((swap_kib/1024)) MiB. Existing swap configuration retained."
    return 0
  fi
  choice="${LITECP_SWAP_MODE:-ask}"
  case "$choice" in
    auto) ;;
    skip) echo '[MEMORY] Swap creation skipped by administrator.'; return 0 ;;
    ask)
      if [[ -r /dev/tty && -w /dev/tty ]]; then
        printf 'Low RAM and no active swap. Create a persistent 2 GiB swap file (uses 2 GiB disk)? [Y/n] ' >/dev/tty
        read -r choice </dev/tty || return 1
        case "$choice" in ''|y|Y|yes|YES) ;; *) echo '[MEMORY] Swap creation skipped.'; return 0 ;; esac
      else
        echo '[MEMORY] No interactive terminal. Set LITECP_SWAP_MODE=auto or skip before installation.' >&2
        return 1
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
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  [[ "$(id -u)" == 0 ]] || { echo 'Run as root.' >&2; exit 1; }
  litecp_memory_prepare
fi
