#!/usr/bin/env bash
# Read-only post-install/update acceptance check. No service or data changes.
set -Eeuo pipefail
version=${1:?Expected version required}
fail() { printf 'LiteCP service check failed: %s\n' "$*" >&2; exit 1; }
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail 'expected a numeric major.minor.patch version.'
for unit in litecp.service litecp-broker.service litecp-broker.socket; do
  systemctl is-active --quiet "$unit" || fail "$unit is inactive. Check journalctl -u $unit."
done
[[ $(systemctl show litecp.service -p User --value) == litecp-web ]] || fail 'litecp.service must run as litecp-web.'
pid=$(systemctl show litecp.service -p MainPID --value) || fail 'could not read the web process MainPID.'
[[ $pid =~ ^[1-9][0-9]*$ ]] || fail 'no web process is running.'
expected_uid=$(id -u litecp-web) || fail 'could not read the litecp-web account UID.'
[[ $(awk '$1=="Uid:" {print $3}' "/proc/$pid/status") == "$expected_uid" ]] || fail 'web process effective UID does not match litecp-web.'
[[ $(awk '$1=="CapEff:" {print $2}' "/proc/$pid/status") == 0000000000000000 ]] || fail 'web process has effective capabilities or its status cannot be read.'
[[ $(awk '$1=="NoNewPrivs:" {print $2}' "/proc/$pid/status") == 1 ]] || fail 'web process is missing NoNewPrivileges protection.'
script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
bind=$(bash "$script_dir/panel-bind.sh") || fail 'could not read the internal listener address.'
response=$(curl --fail --silent --show-error --max-time 2 --noproxy '*' "http://$bind/api/version") ||
  fail "the internal listener at $bind did not answer /api/version. Check journalctl -u litecp.service."
if ! python3 -c 'import json,sys;sys.exit(json.load(sys.stdin).get("version")!=sys.argv[1])' "$version" <<< "$response" 2>/dev/null; then
  fail "/api/version at $bind did not return LiteCP $version. Check the running service and port ownership."
fi
