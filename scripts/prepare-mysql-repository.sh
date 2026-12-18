#!/usr/bin/env bash

litecp_prepare_mysql_repository() {
  local el_major=$1 release_revision=3 package=mysql84-community-release
  local url status repositories attempt
  local -a retry_options=()
  [[ "$el_major" != 9 ]] || release_revision=4
  url="https://dev.mysql.com/get/${package}-el${el_major}-${release_revision}.noarch.rpm"
  if rpm -q "$package" >/dev/null 2>&1; then
    return 0
  fi

  info "Enabling Oracle's official MySQL 8.4 repository for Enterprise Linux ${el_major}"
  for attempt in 1 2; do
    if dnf "${retry_options[@]}" install -y "$url"; then
      return 0
    else
      status=$?
    fi
    if [[ "$el_major" != 9 || "$status" != 139 ]]; then
      return "$status"
    fi

    warn 'DNF crashed while installing the MySQL repository RPM (exit 139). Checking the RPM database.'
    if ! rpmdb --verifydb; then
      fail 'RPM database verification failed. Repair the host package database before rerunning LiteCP.'
    fi
    if rpm -q "$package" >/dev/null 2>&1; then
      # DNF can exit after RPM has committed the package. Verify the
      # repository definitions LiteCP will enable before proceeding.
      if repositories=$(LC_ALL=C dnf -q repolist --all) &&
        grep -Eq '^mysql-8\.4-lts-community[[:space:]]' <<< "$repositories" &&
        grep -Eq '^mysql-tools-8\.4-lts-community[[:space:]]' <<< "$repositories"; then
        success 'The MySQL 8.4 repository package was installed before DNF exited. Continuing installation.'
        return 0
      fi
      fail 'The MySQL repository RPM is registered, but DNF could not verify its MySQL 8.4 repository definitions. Check /etc/yum.repos.d and the DNF crash log before rerunning LiteCP.'
    fi
    if [[ "$attempt" == 1 ]]; then
      warn 'The RPM database is readable and the repository package was not installed. Retrying once with refreshed DNF metadata.'
      retry_options=(--refresh)
    fi
  done
  fail 'DNF crashed again during MySQL repository setup. Check the DNF log and system crash records before rerunning LiteCP.'
}
