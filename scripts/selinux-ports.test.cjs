const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs');
test('the candidate installer and guarded enforcement run the private vault check',()=>{
 const enable=fs.readFileSync('scripts/enable-selinux.sh','utf8');
 const check=enable.indexOf('python3 -I "$script_dir/repair-cockpit-vault.py"');
 assert.ok(check>=0 && check<enable.indexOf('setenforce 1'));
 const installer=fs.readFileSync('scripts/install-privilege-services.sh','utf8');
 assert.ok(installer.includes('python3 -I "$source_dir/scripts/repair-cockpit-vault.py"'));
 for (const path of ['scripts/install.sh','scripts/update-panel.sh','scripts/deploy-published-update.sh']){
  assert.match(fs.readFileSync(path,'utf8'),/install-privilege-services\.sh"$/m);
 }
});
test('installer and guarded repair label both LiteCP HTTP listeners',()=>{
 for(const file of ['scripts/install.sh','scripts/enable-selinux.sh']){
  const source=fs.readFileSync(file,'utf8');
  assert.match(source,/for port in 4321 9091; do/);
  assert.match(source,/semanage port -a -t http_port_t -p tcp "\$port"/);
  assert.match(source,/semanage port -m -t http_port_t -p tcp "\$port"/);
 }
 const script=fs.readFileSync('scripts/enable-selinux.sh','utf8');
 assert.ok(script.indexOf('for port in 4321 9091')<script.indexOf('setenforce 1'));
 assert.match(script,/nginx -t -e stderr/);
 assert.match(script,/Nginx reload failed under SELinux enforcement/);
 assert.match(script,/Previously active service \$unit failed verification/);
 assert.match(script,/--on-active=5m/);
 assert.match(script,/trap rollback EXIT/);
});

test('installer enables SELinux after services are verified and uses guarded acceptance',()=>{
 const installer=fs.readFileSync('scripts/install.sh','utf8');
 const enable='bash "${SCRIPT_DIR}/enable-selinux.sh" "${LITECP_VERSION}" "${PHP_UNITS[@]}"';
 assert.ok(installer.includes(enable));
 assert.ok(installer.indexOf(enable)>installer.indexOf('bash "${SCRIPT_DIR}/check-privilege-services.sh"'));
 assert.match(installer,/command -v selinuxenabled >\/dev\/null && selinuxenabled/);
 const script=fs.readFileSync('scripts/enable-selinux.sh','utf8');
 assert.ok(script.indexOf('bash "$script_dir/check-privilege-services.sh"')>script.indexOf('setenforce 1'));
 assert.ok(script.indexOf('bash "$script_dir/check-privilege-services.sh"')<script.indexOf("sed -i -E"));
});

test('successful SELinux enforcement clears the rollback timer before exit cleanup', () => {
 const script = fs.readFileSync('scripts/enable-selinux.sh', 'utf8').replace(/\r\n/g, '\n');
 assert.match(script, /^systemctl stop "\$guard\.timer"\nguard_started=0\ncommitted=1$/m);
 assert.match(script, /if \[\[ "\$guard_started" == 1 \]\]; then systemctl stop "\$guard\.timer"/);
});

test('PHP 7.3 socket labels are applied before each runtime start',()=>{
 const repair=fs.readFileSync('scripts/repair-php73-selinux.sh','utf8');
 const installer=fs.readFileSync('scripts/install.sh','utf8');
 const labelSetup=installer.indexOf('bash "${SOURCE_DIR}/scripts/repair-php73-selinux.sh"');
 assert.match(repair,/source .*\/selinux-runtime\.sh"/);
 assert.match(repair,/runtime_pattern=\$\(litecp_selinux_runtime_spec \/run\/litecp-php73\)/);
 assert.match(repair,/semanage fcontext -a -t httpd_var_run_t "\$runtime_pattern"/);
 assert.match(repair,/ExecStartPre=\+\/usr\/sbin\/restorecon -R \/run\/litecp-php73/);
 assert.match(repair,/allow httpd_t container_runtime_t:unix_stream_socket connectto;/);
 assert.ok(labelSetup>=0&&labelSetup<installer.indexOf('systemctl enable --now nginx'));
});

test('update and webmail installers use the policy path for runtime labels', () => {
 for (const path of ['scripts/install-features.sh', 'scripts/repair-webmail-runtime.sh']) {
  const source = fs.readFileSync(path, 'utf8');
  assert.match(source, /source .*\/selinux-runtime\.sh"/);
  assert.match(source, /runtime_pattern=\$\(litecp_selinux_runtime_spec \/run\/litecp-webmail\)/);
  assert.match(source, /semanage fcontext -a -t httpd_var_run_t "\$runtime_pattern"/);
  assert.match(source, /restorecon -R \/run\/litecp-webmail/);
 }
 const worker = fs.readFileSync('scripts/update-panel.sh', 'utf8');
 for (const script of ['repair-php73-selinux.sh', 'repair-webmail-runtime.sh']) {
  assert.ok(worker.includes(`bash "$work/source/scripts/${script}"`));
 }
});

test('installer verifies an actual Nginx to PHP 7.3 response while enforcing',()=>{
 const installer=fs.readFileSync('scripts/install.sh','utf8');
 const enable=fs.readFileSync('scripts/enable-selinux.sh','utf8');
 const repair=fs.readFileSync('scripts/repair-php73-selinux.sh','utf8');
 const check='bash "$script_dir/repair-php73-selinux.sh" --check';
 assert.match(installer,/SELinux is already enforcing[^\n]*\n[\s\S]*?bash "\$\{SCRIPT_DIR\}\/repair-php73-selinux\.sh" --check/);
 assert.ok(enable.indexOf(check)>enable.indexOf('setenforce 1'));
 assert.ok(enable.indexOf(check)<enable.indexOf('Saving persistent enforcement configuration'));
 assert.match(repair,/include \/run\/litecp-php73\/nginx-check\.\*\/server\.conf;/);
 assert.match(repair,/config="\$probe\/server\.conf"/);
 assert.match(repair,/listen unix:\$probe\/http\.sock;/);
 assert.match(repair,/fastcgi_pass unix:\$runtime\/health\.sock;/);
 assert.match(repair,/add_header X-LiteCP-FastCGI \\\$upstream_status always;/);
 assert.match(repair,/grep -qi '\^X-LiteCP-FastCGI: 404/);
 assert.match(repair,/trap cleanup_probe EXIT/);
});
