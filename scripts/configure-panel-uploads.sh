#!/usr/bin/env bash
# Restore the file manager's upload-only limits after shared proxy upgrades.
# Legacy standard panel configs receive the same dedicated location.
set -Eeuo pipefail
PANEL_CONFIG=${1:?Pass the LiteCP panel Nginx configuration path.}
[[ -f ${PANEL_CONFIG} ]] || { echo 'Panel Nginx configuration not found.' >&2; exit 1; }
UPLOAD_LOCATION=$(cat <<'EOF'
    location = /api/files/upload {
        client_max_body_size 0;
        client_body_timeout 86400s;
        proxy_pass @PANEL_UPSTREAM@;
        proxy_request_buffering off;
        proxy_http_version 1.1;
        proxy_set_header Host $host:$server_port;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto https;
        proxy_read_timeout 86400s;
        proxy_send_timeout 86400s;
    }
EOF
)
UPDATED=$(awk -v block="${UPLOAD_LOCATION}" '
function upload_start(line) { return line ~ /^[[:space:]]*location[[:space:]]+=[[:space:]]+\/api\/files\/upload[[:space:]]*\{[[:space:]]*$/ }
function root_start(line) { return line ~ /^[[:space:]]*location[[:space:]]+\/[[:space:]]*\{[[:space:]]*$/ }
FNR == NR {
    if (upload_start($0)) uploads++
    if (root_start($0)) { roots++; root_depth = 1; next }
    if (root_depth == 1 && $1 == "proxy_pass") {
        upstreams++
        if ($2 ~ /^https?:\/\/[^;[:space:]{}]+;$/ && (NF == 2 || $3 ~ /^#/)) upstream = $2
    }
    if (root_depth) {
        line = $0
        sub(/(^|[[:space:]])#.*$/, "", line)
        root_depth += gsub(/\{/, "", line) - gsub(/\}/, "", line)
    }
    next
}
FNR == 1 {
    if (uploads > 1 || (uploads == 0 && (roots != 1 || upstreams != 1 || !upstream))) exit 2
}
{
    if (upload_start($0)) { inside = 1; print; next }
    if (!uploads && root_start($0)) {
        for (i = 1; i <= block_lines; i++) {
            if (lines[i] ~ /@PANEL_UPSTREAM@/) print "        proxy_pass " upstream
            else print lines[i]
        }
    }
    if (inside && /^[[:space:]]*}[[:space:]]*$/) {
        for (i = 1; i <= 6; i++) if (!seen[key[i]]) print "        " key[i] " " value[i] ";"
        inside = 0
    } else if (inside) {
        # Fail closed for a custom nested block rather than rewriting its scope.
        if ($0 ~ /[{}]/) exit 2
        for (i = 1; i <= 6; i++) if ($1 == key[i]) {
            $0 = "        " key[i] " " value[i] ";"
            seen[key[i]] = 1
        }
    }
    print
}
BEGIN {
    block_lines = split(block, lines, "\n")
    key[1] = "client_max_body_size"; value[1] = "0"
    key[2] = "client_body_timeout"; value[2] = "86400s"
    key[3] = "proxy_read_timeout"; value[3] = "86400s"
    key[4] = "proxy_send_timeout"; value[4] = "86400s"
    key[5] = "proxy_request_buffering"; value[5] = "off"
    key[6] = "proxy_http_version"; value[6] = "1.1"
}
END { if (inside) exit 2 }
' "${PANEL_CONFIG}" "${PANEL_CONFIG}") || {
    echo 'Cannot safely identify the standard panel upload location or main proxy upstream; configuration left unchanged.' >&2
    exit 1
}
printf '%s\n' "${UPDATED}" > "${PANEL_CONFIG}"
