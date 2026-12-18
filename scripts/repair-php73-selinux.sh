#!/usr/bin/env bash
# Prepare the PHP 7.3 compatibility runtime for SELinux.
set -Eeuo pipefail
[[ $EUID == 0 ]] || { echo 'Run as root.' >&2; exit 1; }
command -v selinuxenabled >/dev/null && selinuxenabled || exit 0
systemctl cat litecp-php73-fpm.service >/dev/null 2>&1 || exit 0

if [[ ${1:-} == --check ]]; then
  runtime=/run/litecp-php73
  [[ -S $runtime/health.sock ]] || { echo 'PHP 7.3 FPM health socket is missing.' >&2; exit 1; }
  probe=$(mktemp -d "$runtime/nginx-check.XXXXXX")
  config="$probe/server.conf"
  reload_probe=0
  cleanup_probe() {
    local result=$?
    rm -f -- "$config" "$config.tmp" || result=1
    if [[ $reload_probe == 1 ]]; then systemctl reload nginx || result=1; fi
    rm -f -- "$probe/http.sock" || result=1
    rmdir -- "$probe" || result=1
    exit "$result"
  }
  trap cleanup_probe EXIT
  trap 'exit 1' HUP INT TERM
  restorecon "$probe"
  # Use a private HTTP socket and an intentionally missing script. A PHP-FPM
  # 404 proves the Nginx worker completed a FastCGI request to this pool.
  cat > "$config.tmp" <<EOF
server {
    listen unix:$probe/http.sock;
    access_log off;
    location = / {
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME /var/empty/litecp/nginx-health-check.php;
        fastcgi_intercept_errors off;
        add_header X-LiteCP-FastCGI \$upstream_status always;
        fastcgi_pass unix:$runtime/health.sock;
    }
}
EOF
  restorecon "$config.tmp"
  mv -- "$config.tmp" "$config"
  nginx -t -e stderr
  reload_probe=1
  systemctl reload nginx
  for attempt in {1..10}; do
    if headers=$(curl --silent --noproxy '*' --max-time 1 --unix-socket "$probe/http.sock" \
        --dump-header - --output /dev/null http://localhost/) &&
        grep -qi '^X-LiteCP-FastCGI: 404[[:space:]]*$' <<< "$headers"; then
      echo 'Nginx to PHP 7.3 FastCGI connection verified.'
      exit 0
    fi
    sleep 0.2
  done
  echo 'Nginx could not verify PHP 7.3 FPM over its Unix socket. Review Nginx and SELinux audit logs.' >&2
  exit 1
fi

for tool in checkmodule semodule_package semodule semanage restorecon; do command -v "$tool" >/dev/null || { echo "Missing SELinux tool: $tool" >&2; exit 1; }; done
source "$(dirname -- "${BASH_SOURCE[0]}")/selinux-runtime.sh"
runtime_pattern=$(litecp_selinux_runtime_spec /run/litecp-php73)
work=$(mktemp -d /var/tmp/litecp-php73-selinux.XXXXXX)
cat > "$work/litecp_php73_runtime_nnp.te" <<'POLICY'
module litecp_php73_runtime_nnp 1.1;
require {
    type init_t;
    type container_runtime_t;
    type httpd_t;
    class process2 nnp_transition;
    class unix_stream_socket connectto;
}
allow init_t container_runtime_t:process2 nnp_transition;

# SELinux checks both the socket file label and the listening process domain.
allow httpd_t container_runtime_t:unix_stream_socket connectto;
POLICY
checkmodule -M -m -o "$work/litecp_php73_runtime_nnp.mod" "$work/litecp_php73_runtime_nnp.te"
semodule_package -o "$work/litecp_php73_runtime_nnp.pp" -m "$work/litecp_php73_runtime_nnp.mod"
semodule -i "$work/litecp_php73_runtime_nnp.pp"
folder=/etc/systemd/system/litecp-php73-fpm.service.d
install -d -m 0755 "$folder"
target="$folder/90-litecp-approved-selinux.conf"
if [[ -e $target ]]; then
 grep -qx 'SELinuxContext=system_u:system_r:container_runtime_t:s0' "$target" || { echo "Existing PHP 7.3 context retained; review $target" >&2; exit 1; }
else
 printf '[Service]\nSELinuxContext=system_u:system_r:container_runtime_t:s0\n' > "$target"
fi

semanage fcontext -a -t httpd_var_run_t "$runtime_pattern" 2>/dev/null ||
  semanage fcontext -m -t httpd_var_run_t "$runtime_pattern"
# RuntimeDirectory may be recreated at boot. Label it before PHP-FPM binds its
# sockets so each new site socket inherits the web runtime label.
cat > "$folder/91-litecp-php73-runtime-labels.conf" <<'EOF'
[Service]
ExecStartPre=+/usr/sbin/restorecon -R /run/litecp-php73
EOF
if [[ -d /run/litecp-php73 ]]; then restorecon -R /run/litecp-php73; fi
# Keep probe configuration on /run so an interrupted check cannot leave a
# stale Nginx listener pointing into a directory that disappears at reboot.
printf '%s\n' 'include /run/litecp-php73/nginx-check.*/server.conf;' > "$work/litecp-php73-health.conf"
install -m 0644 "$work/litecp-php73-health.conf" /etc/nginx/conf.d/litecp-php73-health.conf
restorecon /etc/nginx/conf.d/litecp-php73-health.conf
systemctl daemon-reload
echo "PHP 7.3 SELinux transition and socket labels prepared. Policy source retained in $work."
