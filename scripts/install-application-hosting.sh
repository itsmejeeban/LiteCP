#!/usr/bin/env bash
set -euo pipefail
[[ $(id -u) == 0 ]] || { echo 'Run as root'; exit 1; }
. /etc/os-release
if [[ "${1:-}" == --repair-if-needed ]]; then
  case "$ID" in
    almalinux)
      p="$(rpm -q --qf '%{VERSION}' podman 2>/dev/null)" || p=0
      n="$(rpm -q --qf '%{VERSION}' netavark 2>/dev/null)" || n=0
      a="$(rpm -q --qf '%{VERSION}' aardvark-dns 2>/dev/null)" || a=0
      if [[ "${p%%.*}" -ge 6 && "${n%%.*}" -ge 2 && "${a%%.*}" -ge 2 ]] ||
         [[ "${p%%.*}" -gt 0 && "${p%%.*}" -lt 6 && "${n%%.*}" -lt 2 && "${a%%.*}" -lt 2 ]]; then
        echo "Container networking packages are compatible."
        exit 0
      fi
      ;;
    ubuntu) echo "Container packages are managed together by APT."; exit 0 ;;
  esac
fi
if command -v podman >/dev/null 2>&1 && [[ -n "$(podman ps -q)" ]]; then
  echo "Running containers detected. Review the repository transaction and schedule container maintenance before repairing container packages." >&2
  exit 1
fi
# Preserve configuration and package versions before a repository transaction.
install -d -m 0700 /var/lib/litecp
recovery="$(mktemp -d /var/lib/litecp/container-stack-recovery-XXXXXXXX)"
for directory in /etc/containers /etc/cni; do
  if [[ -d "$directory" ]]; then cp -a -- "$directory" "$recovery/"; fi
done
case "$ID" in
 ubuntu)
  dpkg-query -W podman netavark aardvark-dns >"$recovery/packages.txt" 2>&1 || true
  apt-get update
  packages=(podman)
  for package in netavark aardvark-dns; do
    if apt-cache show "$package" >/dev/null 2>&1; then packages+=("$package"); fi
  done
  DEBIAN_FRONTEND=noninteractive apt-get install --no-remove --no-install-recommends -y "${packages[@]}"
  ;;
 almalinux)
  rpm -q podman netavark aardvark-dns >"$recovery/packages.txt" 2>&1 || true
  dnf install --setopt=install_weak_deps=False -y podman netavark aardvark-dns
  dnf upgrade --setopt=install_weak_deps=False -y podman netavark aardvark-dns
  ;;
 *) echo 'Unsupported operating system' >&2; exit 1 ;;
esac
version=$(podman --version)
echo "$version"
if [[ "$ID" == almalinux ]]; then
  p="$(rpm -q --qf '%{VERSION}' podman)"; n="$(rpm -q --qf '%{VERSION}' netavark)"; a="$(rpm -q --qf '%{VERSION}' aardvark-dns)"
  if [[ "${p%%.*}" -ge 6 ]]; then
    [[ "${n%%.*}" -ge 2 && "${a%%.*}" -ge 2 ]] || { echo "Incompatible repository stack: Podman $p, netavark $n, aardvark-dns $a. Configuration backup: $recovery" >&2; exit 1; }
  else
    [[ "${n%%.*}" -lt 2 && "${a%%.*}" -lt 2 ]] || { echo "Incompatible repository stack: Podman $p, netavark $n, aardvark-dns $a" >&2; exit 1; }
  fi
fi
case "$version" in
  'podman version 3.'*|'podman version 4.'*|'podman version 5.'*)
    if ! command -v slirp4netns >/dev/null; then
      if [[ "$ID" == ubuntu ]]; then
        DEBIAN_FRONTEND=noninteractive apt-get install --no-remove --no-install-recommends -y slirp4netns || echo 'Hosting account applications need slirp4netns.' >&2
      else
        dnf install --setopt=install_weak_deps=False -y slirp4netns || echo 'Hosting account applications need slirp4netns.' >&2
      fi
    fi
    ;;
  *) echo 'Hosting account applications require a Podman version with slirp4netns networking.' >&2 ;;
esac
echo "Container packages installed. Configuration and previous versions saved in $recovery. Validate application startup and HTTPS through LiteCP."
