#!/usr/bin/env bash

litecp_prepare_mysql_repository() {
  local el_major=$1 release_revision=3 package=mysql84-community-release
  [[ "$el_major" != 9 ]] || release_revision=4
  litecp_install_repository_package "$el_major" "$package" \
    "https://dev.mysql.com/get/${package}-el${el_major}-${release_revision}.noarch.rpm" \
    --all mysql-8.4-lts-community mysql-tools-8.4-lts-community
}

litecp_require_repositories() {
  local package=$1 visibility=$2 repositories repo
  shift 2
  if ! repositories=$(LC_ALL=C dnf -q repolist "$visibility"); then
    fail "Could not list DNF repositories while checking $package. Check the DNF log before rerunning LiteCP."
  fi
  for repo in "$@"; do
    if ! awk -v id="$repo" '$1 == id { found = 1 } END { exit !found }' <<< "$repositories"; then
      fail "$package is registered, but DNF could not verify repository $repo ($visibility). Check /etc/yum.repos.d before rerunning LiteCP."
    fi
  done
}

litecp_install_repository_package() {
  local el_major=$1 package=$2 spec=$3
  shift 3
  local status attempt
  local -a retry_options=()
  if rpm -q "$package" >/dev/null 2>&1; then
    # A previous installer invocation may have crashed after committing the RPM.
    if [[ "$el_major" == 9 ]]; then
      litecp_require_repositories "$package" "$@"
    fi
    return 0
  fi

  for attempt in 1 2; do
    if dnf "${retry_options[@]}" install -y "$spec"; then
      if [[ "$el_major" == 9 ]]; then
        litecp_require_repositories "$package" "$@"
      fi
      return 0
    else
      status=$?
    fi
    if [[ "$el_major" != 9 || "$status" != 139 ]]; then
      return "$status"
    fi

    warn "DNF crashed while installing $package (exit 139). Checking the RPM database."
    if ! rpmdb --verifydb; then
      fail 'RPM database verification failed. Repair the host package database before rerunning LiteCP.'
    fi
    if rpm -q "$package" >/dev/null 2>&1; then
      litecp_require_repositories "$package" "$@"
      success "$package was installed and its repositories were verified after the DNF crash. Continuing installation."
      return 0
    fi
    if [[ "$attempt" == 1 ]]; then
      warn 'The RPM database is readable and the repository package was not installed. Retrying once with refreshed DNF metadata.'
      retry_options=(--refresh)
    fi
  done
  fail "DNF crashed again while installing $package. Check the DNF log and system crash records before rerunning LiteCP."
}
