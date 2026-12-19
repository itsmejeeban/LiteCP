#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
action=$1 version=$2 job=$3 config=$4
exec >"$job/output.log" 2>&1
trap 'code=$?; printf "%s\n" "$code" > "$job/result.tmp" && mv -f -- "$job/result.tmp" "$job/result"' EXIT

# Snapshot restore can replace website assignments while the panel is stopped.
install -d -m 0700 /var/backups/litecp/system-snapshots /var/lib/litecp/system-updates
exec 8>>/var/backups/litecp/system-snapshots/operation.lock
flock -n 8 || { echo 'Wait for the current system snapshot operation to finish.' >&2; exit 1; }
exec 9>>/var/lib/litecp/system-updates/worker.lock
flock -n 9 || { echo 'Wait for the current system package update to finish.' >&2; exit 1; }

if [[ $action == uninstall ]]; then
    /usr/bin/python3 - "$config" "$version" <<'PY'
import json, sys

with open(sys.argv[1], encoding='utf-8') as stream:
    sites = json.load(stream).get('sites') or []
if sys.argv[2] == '8.3' or any(site.get('phpVersion') == sys.argv[2] for site in sites):
    sys.exit('This PHP version is required by a website or LiteCP.')
PY
fi

/bin/bash "$job/scripts/php-runtime.sh" "$action" "$version" "$job"
