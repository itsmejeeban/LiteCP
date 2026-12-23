(() => {
 'use strict';
 const cp=window.LiteCP,esc=cp.escapeHTML,page=document.createElement('section');
 page.className='page';page.dataset.pageView='php-settings';
 if(location.hash==='#php-settings')page.classList.add('active');
 page.innerHTML='<div class="page-heading"><h1>PHP.ini Settings</h1></div><article class="panel"><form class="settings-body website-tool-picker" data-picker><label class="field"><span>Website</span><select required aria-label="Website for PHP settings"></select></label><button class="button button-primary">Open settings</button></form><form class="settings-body" data-editor hidden><p data-context></p><p>Settings affect this website only. Saving reloads the PHP runtime and may affect websites using the same runtime. A legacy runtime may restart. Fields show the current value. Clear a text field or select the default option to inherit the runtime setting.</p><div class="form-grid" data-fields></div><details><summary>Advanced custom PHP.ini settings</summary><label class="field"><span>Custom directives (one per line)</span><textarea name="custom" rows="7" maxlength="8192" spellcheck="false" placeholder="max_file_uploads = 50&#10;session.cookie_httponly = On"></textarea></label><p>Use directive = value. Protected security, file-path and extension-loader settings cannot be changed here.</p><details><summary>Supported custom directives</summary><p data-supported-custom></p></details></details><details data-worker-settings><summary>PHP-FPM worker environment and subprocesses</summary><p data-worker-access-message hidden></p><div data-worker-controls hidden><p data-worker-isolation></p><fieldset><legend>Worker environment variables</legend><p>Set values for this website. Leave a field blank to remove its website override.</p><div class="settings-grid" data-worker-environment></div></fieldset><fieldset><legend>Disable PHP subprocess functions</legend><p>Select functions to disable for this website. Administrator and server-wide restrictions still apply.</p><p data-worker-runtime></p><div class="settings-grid" data-worker-functions></div></fieldset></div></details><button class="button button-primary">Save PHP settings</button></form><p class="settings-body" data-status role="status"></p></article>';
 document.querySelector('.main-content').append(page);
 const link=document.createElement('a');link.className='nav-item';link.dataset.page='php-settings';link.href='#php-settings';link.innerHTML='<img src="logo-php.svg" width="22" height="20" alt=""><span>PHP.ini Settings</span>';link.onclick=e=>{e.preventDefault();cp.navigate('php-settings')};document.querySelector('.nav').append(link);
 const picker=page.querySelector('[data-picker]'),select=picker.querySelector('select'),editor=page.querySelector('[data-editor]'),status=page.querySelector('[data-status]'),worker=editor.querySelector('[data-worker-settings]'),workerControls=worker.querySelector('[data-worker-controls]');let active='',generation=0,busy=false;
 let privateTools;
 try {
  privateTools=window.LiteCPPHPWorkerTools?.setup(editor);
 } catch (error) {
  console.error('Could not initialize PHP worker tools.', error);
 }
 const labels={memory_limit:'Memory limit (MiB)',upload_max_filesize:'Maximum upload size (MiB)',post_max_size:'Maximum POST size (MiB)',max_execution_time:'Execution timeout (seconds)',max_input_time:'Input timeout (seconds)',max_input_vars:'Maximum input variables',display_errors:'Display PHP errors',log_errors:'Log PHP errors','date.timezone':'PHP time zone'};
 function render(){const old=select.value;select.innerHTML=(cp.state()?.sites||[]).map(s=>`<option value="${esc(s.id)}">${esc(s.domain)}</option>`).join('');if([...select.options].some(o=>o.value===old))select.value=old;picker.querySelector('button').disabled=busy||!select.options.length;if(active&&!cp.state()?.sites?.some(site=>site.id===active)){generation++;active='';editor.hidden=true;status.textContent='Website no longer exists.';}}
 function renderField(key,data){
  const override=data.settings?.[key]||'';
  const fallback=data.defaults?.[key]??'';
  const source=data.defaultsVerified?'Runtime default':'LiteCP fallback';
  const value=override||fallback;
  const inherited=override?'':`<small class="muted">${source}</small>`;
  const kind=key==='display_errors'||key==='log_errors';
  const control=kind
   ? `<select name="${key}"><option value="">${source} (${esc(fallback)})</option><option ${override==='On'?'selected':''}>On</option><option ${override==='Off'?'selected':''}>Off</option></select>`
   : `<input name="${key}" maxlength="100" value="${esc(value)}"${override?'':` data-inherited="${esc(value)}"`}>${inherited}`;
  return `<label class="field"><span>${labels[key]}</span>${control}</label>`;
 }
 function renderWorkerSettings(data, access) {
  const canEdit = !!data && access !== 'restricted';
  workerControls.hidden = !canEdit;
  const accessMessage = worker.querySelector('[data-worker-access-message]');
  accessMessage.hidden = canEdit;
  accessMessage.textContent = '';
  const environmentFields = worker.querySelector('[data-worker-environment]');
  const functionFields = worker.querySelector('[data-worker-functions]');
  if (!canEdit) {
   accessMessage.textContent = access === 'restricted'
    ? 'These settings are available to the panel owner and to hosting users for their assigned website.'
    : 'Worker settings are unavailable. Check for LiteCP updates.';
   environmentFields.innerHTML = '';
   functionFields.innerHTML = '';
   worker.querySelector('[data-worker-isolation]').textContent = '';
   worker.querySelector('[data-worker-runtime]').textContent = '';
   return;
  }
  worker.querySelector('[data-worker-isolation]').textContent = data.clearEnvironment
   ? 'PHP-FPM clears the inherited service environment before adding these variables.'
   : 'PHP-FPM inherits the service environment.';
  environmentFields.innerHTML = (data.environmentNames || []).map(name => {
   const ownerValue = data.ownerEnvironment?.[name];
   const label = `<span><code>${esc(name)}</code></span>`;
   if (ownerValue !== undefined) {
    return `<div class="field">${label}<code>${esc(ownerValue)}</code><small>Set by the panel administrator</small></div>`;
   }
   return `<label class="field">${label}<input data-worker-variable="${esc(name)}" value="${esc(data.environment?.[name] ?? '')}" maxlength="512" autocomplete="off" spellcheck="false"></label>`;
  }).join('');
  const functions = data.subprocessFunctions || [];
  const disabled = new Set(data.disabledFunctions || []);
  const runtimeDisabled = Array.isArray(data.runtimeDisabledFunctions)
   ? functions.filter(name => data.runtimeDisabledFunctions.includes(name))
   : null;
  worker.querySelector('[data-worker-runtime]').textContent = runtimeDisabled === null
   ? 'LiteCP could not verify the runtime’s disabled subprocess functions.'
   : runtimeDisabled.length
    ? 'The runtime disables ' + runtimeDisabled.join(', ') + '.'
    : 'The runtime reports no disabled functions from this list.';
  if (data.ownerDisabledFunctions?.length) {
   worker.querySelector('[data-worker-runtime]').textContent += ' The panel administrator disables ' + data.ownerDisabledFunctions.join(', ') + ' for this website.';
  }
  functionFields.innerHTML = functions.map(name =>
   `<p><label><input type="checkbox" value="${esc(name)}" data-worker-function${disabled.has(name) ? ' checked' : ''}> <code>${esc(name)}</code></label></p>`
  ).join('');
 }
 function readWorkerSettings() {
  const environment = Object.fromEntries(
   [...worker.querySelectorAll('[data-worker-variable]')]
    .filter(input => input.value !== '')
    .map(input => [input.dataset.workerVariable, input.value])
  );
  const disabledFunctions = [...worker.querySelectorAll('[data-worker-function]:checked')].map(input => input.value);
  return {environment, disabledFunctions};
 }
 async function open(id){if(busy)return;const seq=++generation;active='';editor.hidden=true;renderWorkerSettings();privateTools?.render();status.textContent='Loading…';try{const data=await cp.api('/api/sites/php-settings?siteId='+encodeURIComponent(id));if(seq!==generation)return;const site=cp.state().sites.find(s=>s.id===id);if(!site)throw Error('Website not found');active=id;page.querySelector('[data-context]').textContent=site.domain+' · PHP '+data.version;page.querySelector('[data-fields]').innerHTML=Object.keys(labels).map(key=>renderField(key,data)).join('');editor.elements.custom.value=Object.entries(data.customSettings||{}).sort(([a],[b])=>a.localeCompare(b)).map(([k,v])=>k+' = '+v).join('\n');page.querySelector('[data-supported-custom]').textContent=Object.keys(data.supportedCustom||{}).sort().join(', ');renderWorkerSettings(data.worker,data.workerAccess);privateTools?.render(data,id);editor.hidden=false;status.textContent='';}catch(e){if(seq===generation)status.textContent=e.message;}}
 picker.onsubmit=e=>{e.preventDefault();open(select.value)};
 select.onchange=()=>{generation++;active='';editor.hidden=true;renderWorkerSettings();privateTools?.render();status.textContent='';};
 editor.onsubmit=async e=>{e.preventDefault();if(busy||!active)return;busy=true;const id=active,settings={};let saved=false;for(const key of Object.keys(labels)){const field=editor.elements.namedItem(key),value=field.value.trim();if(value&&value!==field.dataset.inherited)settings[key]=value}editor.querySelectorAll('input,select,textarea,button').forEach(control=>control.disabled=true);select.disabled=true;picker.querySelector('button').disabled=true;status.textContent='Applying settings…';try{
  const body = {settings, custom: editor.elements.custom.value};
  if (!workerControls.hidden) {
   body.worker = readWorkerSettings();
   if (typeof privateTools !== 'undefined' && privateTools) body.worker.customEnvironment = privateTools.variables();
  }
  await cp.api('/api/sites/php-settings?siteId='+encodeURIComponent(id), {method:'PUT', body});
  saved=true;
 }catch(e){status.textContent=e.message}finally{busy=false;editor.querySelectorAll('input,select,textarea,button').forEach(control=>control.disabled=false);select.disabled=false;picker.querySelector('button').disabled=busy||!select.options.length;if(active&&!cp.state()?.sites?.some(site=>site.id===active)){generation++;active='';editor.hidden=true;status.textContent='Website no longer exists.';}else if(saved){await open(id);if(active===id)status.textContent='PHP settings saved.';}}};
 document.querySelector('#sitesTable').addEventListener('click',e=>{const b=e.target.closest('[data-site-php-settings]');if(!b)return;cp.navigate('php-settings');render();select.value=b.dataset.sitePhpSettings;open(select.value);});
 cp.hostingTools['php-settings']=state=>{
   render();
   const id=state.sites[0]?.id;
   if(id)open(id);
 };
 const previous=window.LiteCPFeatures.render;window.LiteCPFeatures.render=state=>{previous(state);render();};render();
 if(location.hash==='#php-settings'&&cp.state()?.accessRole==='hosting')cp.navigate('php-settings',false);
})();
