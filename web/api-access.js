(() => {
 'use strict';
 const cp=window.LiteCP,esc=cp.escapeHTML,settings=document.querySelector('[data-page="settings"]');
 const link=document.createElement('a');link.className='nav-item';link.href='#api-access';link.dataset.page='api-access';link.setAttribute('aria-label','API');link.innerHTML='<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="8" cy="8" r="4"/><path d="m11 11 9 9m-4-4 3-3m-6 0 3-3"/></svg><span>API</span>';
 const activity=document.querySelector('[data-page="activities"]');(activity||settings).insertAdjacentElement(activity?'afterend':'beforebegin',link);link.onclick=e=>{e.preventDefault();cp.navigate('api-access');};
 const ssoDocumentation = `
  <h2>Administrator sign-in for PHP applications</h2>
  <p>As the signed-in panel owner, create a rule containing <code>sso.admin_login</code>. Add any other permissions your app needs in that rule or assign separate rules to the same credential. Restrict the credential to the PHP backend's outbound IP under Allowed IP addresses / CIDRs. API calls use the credential directly without a browser authenticator prompt.</p>
  <p>From your PHP backend, send <code>X-LiteCP-Identifier</code> and <code>X-LiteCP-Secret</code> on a verified HTTPS POST to <code>/api/v1</code>.</p>
  <pre>{"action":"sso.admin_login","parameters":{}}</pre>
  <p>In PHP, load the client settings from the server environment.</p>
  <pre>$panelOrigin = getenv('LITECP_PANEL_ORIGIN');
$identifier = getenv('LITECP_SSO_IDENTIFIER');
$secret = getenv('LITECP_SSO_SECRET');</pre>
  <p>On HTTP 200, open <code>/api/sso#TICKET</code> on the configured panel origin using the returned <code>ticket</code>. The response field <code>expiresIn</code> is 60 seconds. The ticket can be used once. LiteCP asks for an authenticator code when the panel owner has two-factor enabled.</p>
  <p>Keep the credential on the PHP backend. Revoke it under API Credential to block new and pending sign-ins.</p>
  <p><a href="https://github.com/itsmejeeban/LiteCP/blob/main/docs/sso-integration.md">SSO API reference, cURL, and runnable PHP example</a></p>`;
 const page=document.createElement('section');page.className='page api-access-page';page.dataset.pageView='api-access';page.innerHTML=`<div class="page-heading"><div><h1>API</h1><p>Create credentials and permission rules for external integrations and provisioning modules.</p></div><button class="button button-secondary" data-api-refresh>Refresh</button></div><article class="panel"><div class="panel-head"><div role="tablist" aria-label="API management"><button class="button button-primary" role="tab" id="api-credentials-tab" aria-controls="api-credentials-panel" aria-selected="true" data-api-tab="credentials">API Credential</button><button class="button button-secondary" role="tab" id="api-rules-tab" aria-controls="api-rules-panel" aria-selected="false" data-api-tab="rules" tabindex="-1">API Rule</button><button class="button button-secondary" role="tab" id="api-documentation-tab" aria-controls="api-documentation-panel" aria-selected="false" data-api-tab="documentation" tabindex="-1">API Documentation</button></div></div><div class="settings-body"><p role="status" data-api-status></p><form data-whmcs-sso-form><label class="api-choice"><input type="checkbox" name="trustWHMCS"><span>Trust WHMCS administrator SSO</span></label><p>Disabled by default. When enabled, WHMCS can start sign-in for the panel owner. LiteCP still asks for an authenticator code when the owner has two-factor enabled. Restrict the dedicated credential to the WHMCS server IP.</p><button class="button button-secondary" type="submit">Save SSO setting</button></form><div data-api-editor></div><section role="tabpanel" id="api-credentials-panel" aria-labelledby="api-credentials-tab"><div class="feature-actions"><button class="button button-primary" data-api-new="credential">Generate New API Credential</button></div><label class="field"><span>Search credentials</span><input data-api-search placeholder="Identifier, description, administrator or rule"></label><div data-api-credentials></div></section><section role="tabpanel" id="api-rules-panel" aria-labelledby="api-rules-tab" hidden><div class="feature-actions"><button class="button button-primary" data-api-new="rule">Create API Rule</button></div><p>Rules grant only the selected actions. Changes apply immediately to every assigned credential.</p><div data-api-rules></div></section><section role="tabpanel" id="api-documentation-panel" aria-labelledby="api-documentation-tab" hidden><h2>API connection and provisioning guide</h2><p>POST JSON to <code>/api/v1</code> over HTTPS. Send <code>X-LiteCP-Identifier</code> and <code>X-LiteCP-Secret</code> headers. Browser sessions cannot authorize this endpoint. For uploads, downloads and streaming bodies, POST to /api/v1/request with X-LiteCP-Action and the same credential headers.</p><pre>{"action":"sites.list","parameters":{}}</pre><p>Use action permissions from API Rule. Credentials have panel-wide access for their permitted actions, including powerful server controls when explicitly granted. Use separate credentials for each integration. Enter IP addresses or CIDRs to restrict access. Custom SSO credentials require a source IP restriction. Each credential defaults to 60 requests per minute.</p><p>The catalog below lists every permission and its action. Use the existing panel endpoint’s query and body fields. API secrets are shown once and stored as a hash. Revocation is immediate. Snapshots include these settings; review API access before exposing a restored server.</p>${ssoDocumentation}<h2>Full API action catalog</h2><div data-api-catalog></div></section></div></article>`;
 document.querySelector('[data-page-view="settings"]').after(page);
 let data={rules:[],credentials:[],permissions:[],adminUser:''},busy=false,activeTab='credentials';
 const status=page.querySelector('[data-api-status]'),editor=page.querySelector('[data-api-editor]');
 function setTab(tab){activeTab=tab;page.querySelectorAll('[data-api-tab]').forEach(b=>{const selected=b.dataset.apiTab===tab;b.setAttribute('aria-selected',String(selected));b.tabIndex=selected?0:-1;b.classList.toggle('button-primary',selected);b.classList.toggle('button-secondary',!selected);});page.querySelector('#api-credentials-panel').hidden=tab!=='credentials';page.querySelector('#api-rules-panel').hidden=tab!=='rules';page.querySelector('#api-documentation-panel').hidden=tab!=='documentation';editor.replaceChildren();}
 const ruleNames=c=>c.ruleIds.map(id=>data.rules.find(r=>r.id===id)?.name||'Missing rule').join(', ');
 const date=value=>value?cp.formatDateTime(value):'Never';
 function render(){
  page.querySelector('[name="trustWHMCS"]').checked=!!data.trustWHMCSAdminSSO;
  page.querySelector("[data-api-catalog]").innerHTML=data.permissions.map(p=>`<div><code>${esc(p.name)}</code> — ${esc(p.description)}${p.unavailable?` <strong>${esc(p.unavailable)}</strong>`:""}</div>`).join("");
  const search=page.querySelector('[data-api-search]').value.toLowerCase();const items=data.credentials.filter(c=>[c.identifier,c.description,c.adminUser,ruleNames(c)].join(' ').toLowerCase().includes(search));
  page.querySelector('[data-api-credentials]').innerHTML=items.length?`<div class="api-table-wrap"><table><thead><tr><th>Identifier</th><th>Description</th><th>Admin User</th><th>Rules</th><th>Status / expiry</th><th>Last Access</th><th>Actions</th></tr></thead><tbody>${items.map(c=>{const expired=c.expiresAt&&Date.parse(c.expiresAt)<=Date.now();return `<tr><td><code>${esc(c.identifier)}</code></td><td>${esc(c.description)}</td><td>${esc(c.adminUser)}</td><td>${esc(ruleNames(c))}</td><td>${!c.enabled?'Revoked / disabled':expired?'Expired':'Enabled'}<small>${c.expiresAt?esc(date(c.expiresAt)):'No expiry'}</small></td><td>${esc(date(c.lastAccess))}<small>${esc(c.lastIP||'')}</small></td><td><div class="api-credential-actions"><button class="button button-secondary" data-api-edit-credential="${esc(c.identifier)}">Edit</button> <button class="button button-danger" data-api-revoke="${esc(c.identifier)}" ${!c.enabled?'disabled':''}>Revoke</button> <button class="button button-danger" data-api-delete-credential="${esc(c.identifier)}">Delete</button></div></td></tr>`}).join('')}</tbody></table></div>`:'<p>No matching API credentials. Create an API Rule first, then generate a credential.</p>';
  page.querySelector('[data-api-rules]').innerHTML=data.rules.length?`<div class="api-table-wrap"><table><thead><tr><th>Rule Name</th><th>Description</th><th>Permissions</th><th>Actions</th></tr></thead><tbody>${data.rules.map(r=>`<tr><td>${esc(r.name)}</td><td>${esc(r.description)}</td><td><details><summary>${r.permissions.length} actions</summary>${r.permissions.map(p=>`<div><code>${esc(p)}</code></div>`).join('')}</details></td><td><button class="button button-secondary" data-api-edit-rule="${esc(r.id)}">Edit</button> <button class="button button-danger" data-api-remove-rule="${esc(r.id)}">Remove</button></td></tr>`).join('')}</tbody></table></div>`:'<p>No API rules yet.</p>';
 }
 async function load(){data=await cp.api('/api/access');render();}
 async function work(fn){if(busy)return;busy=true;page.querySelectorAll('button').forEach(b=>b.disabled=true);try{await fn();}catch(e){status.textContent=e.message;cp.handleError(e);}finally{busy=false;page.querySelectorAll('button').forEach(b=>b.disabled=false);render();}}
 function checklist(name,items,selected=[]){return items.map(i=>`<label class="api-choice"><input type="checkbox" name="${name}" value="${esc(i.value)}" ${selected.includes(i.value)?'checked':''} ${i.disabled?'disabled':''}><span>${esc(i.label)}</span></label>`).join('');}
 function openRule(id){
  const r=data.rules.find(rule=>rule.id===id)||{name:'',description:'',permissions:[]};
  const signIn=['sso.admin_login','whmcs.admin_sso'];
  const assignedWithoutSSO=id && !r.permissions.includes('sso.admin_login') &&
   data.credentials.some(c=>c.ruleIds.includes(id));
  function permissionItem(p){
   const reason=p.unavailable || (assignedWithoutSSO && p.name==='sso.admin_login'
    ? 'This rule is already assigned. Create a separate SSO rule and assign it to the intended credential.' : '');
   return {value:p.name,label:p.description+' ('+p.name+')'+(reason?' \u2014 '+reason:''),disabled:!!reason};
  }
  editor.innerHTML=`<form data-api-rule-form class="api-editor">
   <h2>${id?'Edit':'Create'} API Rule</h2>
   <label class="field"><span>Rule name</span><input name="name" required maxlength="100" value="${esc(r.name)}"></label>
   <label class="field"><span>Description</span><input name="description" maxlength="500" value="${esc(r.description)}"></label>
   <label class="field"><span>Search permissions</span><input type="search" data-api-permission-search placeholder="Backup, FTP, resource limit, security, settings&hellip;"></label>
   <div class="api-role-actions">
    <button type="button" class="button button-secondary" data-api-select-roles>Select all roles</button>
    <button type="button" class="button button-secondary" data-api-select-all>Select standard permissions</button>
    <small data-api-selected-count role="status"></small>
   </div>
   <small>Selection applies to visible permissions. Standard permissions skip administrator sign-in. Saving changes affects every credential using this rule.</small>
   ${[...new Set(data.permissions.map(p=>p.group))].map(group=>`<fieldset><legend>${esc(group)}</legend>${checklist('permissions',data.permissions.filter(p=>p.group===group).map(permissionItem),r.permissions)}</fieldset>`).join('')}
   <div class="feature-actions"><button class="button button-primary" type="submit">Save rule</button><button class="button button-secondary" type="button" data-api-cancel>Cancel</button></div>
  </form>`;
  const form=editor.querySelector('form');form.onsubmit=e=>{e.preventDefault();work(async()=>{const f=new FormData(form);await cp.api('/api/access',{method:'POST',body:{operation:'save-rule',rule:{id:id||'',name:f.get('name'),description:f.get('description'),permissions:f.getAll('permissions')}}});editor.replaceChildren();await load();status.textContent='API rule saved.';});};
  const boxes=[...form.querySelectorAll('[name=permissions]:not(:disabled)')];
  const count=form.querySelector('[data-api-selected-count]');
  const roles=form.querySelector('[data-api-select-roles]');
  const standard=form.querySelector('[data-api-select-all]');
  const searchInput=form.querySelector('[data-api-permission-search]');
  const visibleBoxes=()=>boxes.filter(box=>!box.closest('.api-choice').hidden);
  const isStandard=box=>!signIn.includes(box.value);
  function updateSelection(){
   const selected=boxes.filter(box=>box.checked);
   const hidden=selected.filter(box=>box.closest('.api-choice').hidden).length;
   count.textContent=selected.length+' selected'+(hidden?' ('+hidden+' outside this search)':'');
   const visible=visibleBoxes();
   const regular=visible.filter(isStandard);
   roles.disabled=!visible.length;
   standard.disabled=!regular.length;
   roles.textContent=(visible.length && visible.every(box=>box.checked)?'Deselect':'Select')+
    (searchInput.value.trim()?' matching roles':' all roles');
   standard.textContent=regular.length && regular.every(box=>box.checked)?'Deselect standard permissions':'Select standard permissions';
  }
  form.onchange=updateSelection;
  async function toggleRoles(includeSignIn){
   const targets=visibleBoxes().filter(box=>includeSignIn || isStandard(box));
   const checked=!targets.every(box=>box.checked);
   const added=targets.filter(box=>!isStandard(box) && !box.checked);
   if(added.length && !await window.LiteCPDialogs.confirm(
    'This selection includes panel owner sign-in access ('+added.map(box=>box.value).join(', ')+'). Review the selected permissions before saving the rule.',
    {title:'Include administrator sign-in?',confirmText:'Include sign-in',dismissOnNavigation:true}
   ))return;
   targets.forEach(box=>box.checked=checked);
   updateSelection();
  }
  roles.onclick=()=>toggleRoles(true);
  standard.onclick=()=>toggleRoles(false);
  searchInput.oninput=e=>{
   const search=e.target.value.trim().toLowerCase();
   form.querySelectorAll('fieldset').forEach(group=>{
    const labels=[...group.querySelectorAll('.api-choice')];
    labels.forEach(label=>label.hidden=!label.textContent.toLowerCase().includes(search));
    group.hidden=labels.every(label=>label.hidden);
   });
   updateSelection();
  };
  updateSelection();
  form.querySelector('input').focus();
 }
 function openCredential(id){if(!data.rules.length){setTab('rules');status.textContent='Create an API Rule before generating credentials.';return;}const c=data.credentials.find(c=>c.identifier===id)||{description:'',ruleIds:[],allowedIPs:[],enabled:true,rateLimit:60};
  editor.innerHTML=`<form data-api-credential-form class="api-editor"><h2>${id?'Edit':'Generate new'} API Credential</h2><label class="field"><span>Description</span><input name="description" required maxlength="200" value="${esc(c.description)}"></label><label class="field"><span>Admin User</span><input readonly value="${esc(c.adminUser||data.adminUser)}"></label><fieldset><legend>API rules</legend>${checklist('rules',data.rules.map(r=>({value:r.id,label:r.name})),c.ruleIds)}</fieldset><label class="field"><span>Allowed IP addresses / CIDRs (one per line, required for custom SSO)</span><textarea name="allowedIPs" rows="3" placeholder="203.0.113.10&#10;2001:db8::/64">${esc(c.allowedIPs.join('\n'))}</textarea></label><label class="field"><span>Requests per minute</span><input type="number" name="rateLimit" min="1" max="600" required value="${c.rateLimit}"></label><label class="field"><span>Expiry date (optional, UTC, expires at start of day)</span><input type="date" name="expiresAt" value="${c.expiresAt?esc(c.expiresAt.slice(0,10)):''}"></label><label class="field"><span>Status</span><select name="enabled"><option value="true" ${c.enabled?'selected':''}>Enabled</option><option value="false" ${!c.enabled?'selected':''}>Disabled</option></select></label><p>All selected rules apply together across all websites. Custom SSO requires a restricted source IP for the entire credential. The secret is shown only once. Use HTTPS and keep it private.</p><div class="feature-actions"><button class="button button-primary" type="submit">${id?'Save credential':'Generate credential'}</button><button class="button button-secondary" type="button" data-api-cancel>Cancel</button></div></form>`;
  const form=editor.querySelector('form');form.dataset.credentialId=id||'';form.onsubmit=e=>{e.preventDefault();work(async()=>{const f=new FormData(form),expires=f.get('expiresAt'),result=await cp.api('/api/access',{method:'POST',body:{operation:id?'save-credential':'create-credential',credential:{identifier:id||'',description:f.get('description'),ruleIds:f.getAll('rules'),allowedIPs:String(f.get('allowedIPs')).split(/[\s,]+/).filter(Boolean),rateLimit:Number(f.get('rateLimit')),expiresAt:expires?new Date(expires+'T00:00:00Z').toISOString():null,enabled:f.get('enabled')==='true'}}});editor.replaceChildren();await load();status.textContent=id?'Credential saved.':'Credential generated. Save the secret now.';if(result.secret)cp.showOneTimeCredentials('API credential generated','Save this secret now. It cannot be displayed again.',[['Identifier',result.identifier],['Secret',result.secret],['Endpoint',location.origin+'/api/v1']]);});};form.querySelector('input').focus();
 }
 page.onclick=e=>{
  const b=e.target.closest('button');if(!b||busy)return;if(b.dataset.apiTab){setTab(b.dataset.apiTab);return;}if(b.hasAttribute('data-api-cancel')){editor.replaceChildren();return;}if(b.hasAttribute('data-api-refresh')){work(load);return;}if(b.dataset.apiNew==='rule'||b.dataset.apiEditRule){openRule(b.dataset.apiEditRule);return;}if(b.dataset.apiNew==='credential'||b.dataset.apiEditCredential){openCredential(b.dataset.apiEditCredential);return;}
  if(b.dataset.apiDeleteCredential){
   const id=b.dataset.apiDeleteCredential;
   const label=data.credentials.find(credential=>credential.identifier===id)?.description||id;
   work(async()=>{
    const confirmed=await window.LiteCPDialogs.confirm(`Permanently delete “${label}”? Any integrations using it will lose access immediately.`,{
     title:'Delete API credential',confirmText:'Delete credential',danger:true,dismissOnNavigation:true
    });
    if(!confirmed)return;
    await cp.api('/api/access',{method:'POST',body:{operation:'delete-credential',id}});
    if(editor.querySelector('[data-api-credential-form]')?.dataset.credentialId===id)editor.replaceChildren();
    await load();
    status.textContent='API credential deleted.';
   });
   return;
  }
  if(b.dataset.apiRevoke||b.dataset.apiRemoveRule)work(async()=>{const revoke=!!b.dataset.apiRevoke;if(!await window.LiteCPDialogs.confirm(revoke?'Revoke this credential immediately? Its current secret will no longer authorize API calls.':'Remove this API rule? Assigned rules cannot be removed.'))return;await cp.api('/api/access',{method:'POST',body:{operation:revoke?'revoke-credential':'remove-rule',id:b.dataset.apiRevoke||b.dataset.apiRemoveRule}});await load();status.textContent=revoke?'API credential revoked.':'API rule removed.';});
 };
 page.querySelector('[role=tablist]').onkeydown=e=>{if(!['ArrowLeft','ArrowRight','Home','End'].includes(e.key))return;e.preventDefault();const tabs=['credentials','rules','documentation'],index=tabs.indexOf(activeTab);setTab(e.key==='Home'?tabs[0]:e.key==='End'?tabs[tabs.length-1]:tabs[(index+(e.key==='ArrowRight'?1:-1)+tabs.length)%tabs.length]);page.querySelector('[aria-selected=true]').focus();};
 page.querySelector('[data-whmcs-sso-form]').onsubmit=e=>{e.preventDefault();const enabled=e.currentTarget.elements.trustWHMCS.checked;work(async()=>{await cp.api('/api/access',{method:'POST',body:{operation:'save-whmcs-sso',trustWHMCSAdminSSO:enabled}});await load();status.textContent=enabled?'Trusted WHMCS SSO enabled. LiteCP requires the authenticator code when two-factor is enabled.':'Trusted WHMCS SSO disabled.';});};
 page.querySelector('[data-api-search]').oninput=render;
 const previous=window.LiteCPFeatures.navigate;window.LiteCPFeatures.navigate=id=>{previous?.(id);if(id==='api-access')work(load);};
 if(location.hash==='#api-access')cp.navigate('api-access',false);
})();
