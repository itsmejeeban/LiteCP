#!/usr/bin/env bash
# Provision the root-owned Podman image used by the isolated website shell.
set -Eeuo pipefail

fail() { printf 'Hosting terminal setup: %s\n' "$*" >&2; exit 1; }

[[ $EUID -eq 0 ]] || fail 'Run as root.'
image=localhost/litecp-hosting-terminal:1
upstream=docker.io/library/alpine:3.23
podman=(env HOME=/root CONTAINERS_CONF=/dev/null /usr/bin/podman --remote=false)

if [[ ! -x /usr/bin/podman ]]; then
  source /etc/os-release
  printf 'Installing Podman for the hosting terminal.\n'
  case "${ID:-}" in
    ubuntu)
      apt_options=(-o Acquire::Retries=1 -o Acquire::http::Timeout=20 -o Acquire::https::Timeout=20)
      apt-get "${apt_options[@]}" update
      candidate=$(LC_ALL=C apt-cache policy podman | awk '$1 == "Candidate:" {print $2}')
      [[ -n "$candidate" && "$candidate" != '(none)' ]] &&
        dpkg --compare-versions "$candidate" ge 4.9 ||
        fail 'Podman 4.9 or newer is unavailable from the enabled Ubuntu repositories.'
      DEBIAN_FRONTEND=noninteractive apt-get "${apt_options[@]}" -o DPkg::Lock::Timeout=30 \
        install -y --no-remove --no-install-recommends podman
      ;;
    almalinux)
      dnf -y --setopt=timeout=20 --setopt=retries=2 --setopt=install_weak_deps=False \
        install podman netavark aardvark-dns
      ;;
    *) fail 'Install Podman 4.9 or newer from a supported OS repository.' ;;
  esac
fi

version=$("${podman[@]}" --version)
if ! [[ $version =~ ^podman[[:space:]]version[[:space:]]([0-9]+)\.([0-9]+) ]] ||
   (( BASH_REMATCH[1] < 4 || (BASH_REMATCH[1] == 4 && BASH_REMATCH[2] < 9) )); then
  fail "Podman 4.9 or newer is required. Detected: $version"
fi

image_status=0
"${podman[@]}" image exists "$image" || image_status=$?
case "$image_status" in
  0) printf 'Hosting terminal image is already available.\n'; exit 0 ;;
  1) ;;
  *) fail "Could not check the local image store (exit $image_status)." ;;
esac

printf 'Downloading the hosting terminal image from %s.\n' "$upstream"
image_id=$(timeout --kill-after=5s 120s "${podman[@]}" pull --quiet --tls-verify=true "$upstream") ||
  fail 'Could not download the Alpine shell image. Check registry access and free disk space.'
[[ $image_id =~ ^(sha256:)?[0-9a-f]{64}$ ]] || fail 'Podman did not return the downloaded image ID.'
"${podman[@]}" tag "$image_id" "$image"
"${podman[@]}" image exists "$image"
printf 'Hosting terminal image installed as %s.\n' "$image"
