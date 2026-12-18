#!/usr/bin/env bash
# SELinux policy can treat /run as an alias of /var/run even though the real
# systemd runtime directory and restorecon target both live under /run.
litecp_selinux_runtime_spec() {
  local runtime="$1" prefix
  prefix=$(set -o pipefail; LC_ALL=C semanage fcontext -l |
    awk 'NF == 3 && $1 == "/run" && $2 == "=" { target = $3 } END { print target == "/var/run" ? "/var/run" : "/run" }') || {
    echo 'Could not read SELinux file context equivalences.' >&2
    return 1
  }
  printf '%s%s(/.*)?\n' "$prefix" "${runtime#/run}"
}
