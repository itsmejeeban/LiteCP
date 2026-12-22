(() => {
 const cp=window.LiteCP,esc=cp.escapeHTML;let siteID='',busy=false,editing='',popupRequest=0,listRequest=0,connection=null,ready=false;
 const passivePorts = '50000-50049';
 const dialog=document.createElement('dialog');dialog.className='fm-dialog website-ftp-dialog';document.body.append(dialog);
 const context=()=>({siteID,request:popupRequest});
 const current=active=>active.request===popupRequest&&active.siteID===siteID&&dialog.open;
 function setControls() {
   dialog.querySelectorAll('button,input').forEach(control => control.disabled = busy || !ready);
   const form = dialog.querySelector('form');
   form.elements.username.disabled = busy || !ready || !!editing;
   dialog.querySelector('[data-ftp-generate-copy]').classList.toggle('hidden', !!editing);
   dialog.querySelector('[data-ftp-close]').disabled = busy;
 }
 function renderAccount(item, details) {
   return `<article class="ftp-account">
     <strong>${esc(item.username)}</strong>
     <dl class="ftp-details">
       <div><dt>Hostname</dt><dd>${esc(cp.state()?.system?.hostname || details.host)}</dd></div>
       <div><dt>IP address</dt><dd>${esc(details.host)}</dd></div>
       <div><dt>Port</dt><dd>${esc(details.port)}</dd></div>
       <div><dt>Connection</dt><dd>${esc(details.protocol)}</dd></div>
       <div><dt>Directory</dt><dd>${esc(item.directory || details.directory)}</dd></div>
     </dl>
     ${item.readOnly ? '<p>Managed by your hosting administrator.</p>' : `<div class="feature-actions">
       <button type="button" class="button button-secondary" data-ftp-edit="${esc(item.id)}" data-ftp-username="${esc(item.username)}">Edit password</button>
       <button type="button" class="button button-ghost" data-ftp-remove="${esc(item.id)}">Remove</button>
     </div>`}
   </article>`;
 }
 async function load(active) {
   if (!current(active)) return;
   const request = ++listRequest;
   let result;
   try {
     result = await cp.api('/api/website-ftp?siteId=' + encodeURIComponent(active.siteID));
   } catch (error) {
     if (current(active) && request === listRequest) throw error;
     return;
   }
   if (!current(active) || request !== listRequest) return;
   connection = result;
   ready = !!result.available;
   dialog.querySelector('[data-ftp-connection]').textContent = `${result.protocol} | ${result.host}:${result.port} | New account directory: ${result.directory}. Passive ports: ${passivePorts}. Verify the server certificate in your FTP client. Removing an account blocks new logins; existing connections may remain active until disconnected.`;
   dialog.querySelector('[data-ftp-list]').innerHTML = result.items.map(item => renderAccount(item, result)).join('') || '<p>No FTP accounts for this website.</p>';
   if (!result.available) {
     dialog.querySelector('[data-ftp-status]').textContent = cp.state()?.accessRole === 'hosting'
       ? 'FTPS is unavailable. Contact your hosting administrator.'
       : 'FTPS is not installed. Run scripts/install-ftp.sh on the server.';
   }
   setControls();
 }
 document.querySelector('#sitesTable').addEventListener('click', async event => {
   const button = event.target.closest('[data-site-ftp]');
   if (!button) return;
   siteID = button.dataset.siteFtp;
   connection = null;
   ready = false;
   popupRequest++;
   busy = false;
   editing = '';
   const active = context();
   dialog.innerHTML = `
     <header>
       <h2>Website FTP accounts</h2>
       <button type="button" data-ftp-close aria-label="Close">&#215;</button>
     </header>
     <div class="fm-dialog-body">
       <p data-ftp-connection></p>
       <form data-ftp-form>
         <label class="field">
           <span>Username</span>
           <span class="ftp-username-wrap">
             <input name="username" pattern="[a-z][a-z0-9_]{2,29}" maxlength="30" autocomplete="off" required>
             <button type="button" class="password-copy-button" data-ftp-copy-username aria-label="Copy username" title="Copy username">
               <svg viewBox="0 0 24 24" aria-hidden="true"><rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V4H4v12h4"/></svg>
             </button>
           </span>
           <button class="button button-secondary" type="button" data-ftp-generate="username">Generate username</button>
         </label>
         <label class="field">
           <span>Password</span>
           <input name="password" type="password" minlength="12" maxlength="128" autocomplete="new-password" required>
           <button class="button button-secondary" type="button" data-ftp-generate="password">Generate password</button>
         </label>
         <p role="status" data-ftp-status></p>
         <div class="feature-actions ftp-form-actions">
           <button class="button button-primary" type="submit">Create account</button>
           <button class="button button-ghost" type="reset">Cancel edit</button>
         </div>
         <button class="button button-primary ftp-generate-copy" type="button" data-ftp-generate-copy>Create FTP account &amp; copy details</button>
       </form>
       <div data-ftp-list></div>
     </div>`;
   window.LiteCPPasswordCopy.enhance(dialog.querySelector('input[name="password"]'));
   dialog.showModal();
   setControls();
   try {
     await load(active);
     if (current(active) && button.dataset.ftpInitialEdit) {
       const edit = [...dialog.querySelectorAll('[data-ftp-edit]')].find(item => item.dataset.ftpEdit === button.dataset.ftpInitialEdit);
       if (edit) edit.click();
     }
   } catch (error) {
     if (current(active)) dialog.querySelector('[data-ftp-status]').textContent = error.message;
   }
 });
 function secureRandom(length,alphabet){const values=new Uint32Array(length);const ceiling=Math.floor(4294967296/alphabet.length)*alphabet.length;let result='';while(result.length<length){crypto.getRandomValues(values);for(const value of values){if(value<ceiling)result+=alphabet[value%alphabet.length];if(result.length===length)break;}}return result;}
 function generateUsername() {
   return 'ftp_' + secureRandom(12, 'abcdefghijklmnopqrstuvwxyz0123456789');
 }

 function generatePassword() {
   return secureRandom(24, 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789!@#$%^&*_-+');
 }

 function credentialRows(username, password, details) {
   return [
     ['Username', username],
     ['Password', password],
     ['Hostname', cp.state()?.system?.hostname || details.host],
     ['IP address', details.host],
     ['FTP port', String(details.port)],
     ['Connection', details.protocol],
     ['Directory', details.directory],
     ['Passive ports', passivePorts]
   ];
 }

 dialog.addEventListener('click', event => {
   const button = event.target.closest('[data-ftp-generate]');
   if (!button || busy || !ready) return;
   const form = dialog.querySelector('form');
   const status = dialog.querySelector('[data-ftp-status]');
   if (button.dataset.ftpGenerate === 'username') {
     if (editing) return;
     form.elements.username.value = generateUsername();
     status.textContent = 'Username generated.';
   } else {
     form.elements.password.value = generatePassword();
     status.textContent = 'Strong password generated.';
   }
 });

 dialog.addEventListener('click', async event => {
   if (!event.target.closest('[data-ftp-generate-copy]') || busy || !ready || editing || !connection) return;
   const fields = dialog.querySelector('form').elements;
   const username = generateUsername();
   const password = generatePassword();
   fields.username.value = username;
   fields.password.value = password;
   dialog.querySelector('[data-ftp-status]').textContent = 'Creating FTP account…';
   await act('POST', {username, password}, {copy: true});
 });
 dialog.addEventListener('click',async event=>{if(!event.target.closest('[data-ftp-copy-username]'))return;const input=dialog.querySelector('form').elements.username;if(!input.value){cp.showToast('No username','Enter or generate a username first.');return;}try{await navigator.clipboard.writeText(input.value);cp.showToast('Copied','Username copied.');}catch{input.focus();input.select();cp.showToast('Copy unavailable','Select and copy the username manually.','error');}});
 dialog.addEventListener('cancel' ,event=>{if(busy)event.preventDefault();});
 dialog.addEventListener('reset', () => {
   editing = '';
   dialog.querySelector('[data-ftp-generate="username"]').classList.remove('hidden');
   dialog.querySelector('[data-ftp-status]').textContent = '';
   dialog.querySelector('form').querySelector('[type=submit]').textContent = 'Create account';
   setControls();
 });
 dialog.addEventListener('submit',async event=>{event.preventDefault();if(busy)return;const form=event.target;if(!form.reportValidity())return;await act(editing?'PUT':'POST',{id:editing,username:form.elements.username.value,password:form.elements.password.value});});
 async function act(method, body, {copy = false} = {}) {
   const active=context(),details=connection;
   if(busy||!ready||!current(active))return;
   busy=true;
   setControls();
   let copyResult;
   try{
     const rows = method === 'POST' && details ? credentialRows(body.username, body.password, details) : null;
     const request = cp.api('/api/website-ftp?siteId='+encodeURIComponent(active.siteID),{method,body});
     let clipboard;
     if (copy && rows) {
       clipboard = window.LiteCPPasswordCopy.copyRowsWhenReady(request.then(() => {
         if (!current(active)) throw new Error('FTP dialog changed before copying.');
         return rows;
       }));
     }
     await request;
     if(!current(active))return;
     dialog.querySelector('form').reset();
     dialog.querySelector('[data-ftp-status]').textContent='FTP account updated.';
     if(rows){
       const customer=cp.state()?.accessRole==='hosting';
       const inline=customer&&dialog.classList.contains('website-tool-inline');
       if(!inline)dialog.close();
       cp.showOneTimeCredentials('FTP account created', 'Save the password now. It is only shown once.', rows, customer);
       copyResult = clipboard;
       if(inline)await load(active);
     }else await load(active);
   }catch(error){if(current(active))dialog.querySelector('[data-ftp-status]').textContent=error.message;}
   finally{if(active.request===popupRequest&&active.siteID===siteID){busy=false;setControls();}}

   if (copyResult) {
     const copied = await copyResult;
     if (active.request !== popupRequest || active.siteID !== siteID) return;
     if (copied) cp.showToast('FTP details copied', 'The new account details are on your clipboard.');
     else cp.showToast('FTP account created', 'Automatic copy was unavailable. Use Copy credentials in the dialog.', 'info');
   }
 }
 dialog.addEventListener('click', async event => {
   if (busy) return;
   if (event.target.closest('[data-ftp-close]')) dialog.close();
   const edit = event.target.closest('[data-ftp-edit]');
   const remove = event.target.closest('[data-ftp-remove]');
   if (edit) {
     editing = edit.dataset.ftpEdit;
     const form = dialog.querySelector('form');
     form.elements.username.value = edit.dataset.ftpUsername;
     dialog.querySelector('[data-ftp-generate="username"]').classList.add('hidden');
     dialog.querySelector('[data-ftp-status]').textContent = '';
     form.elements.password.value = '';
     form.querySelector('[type=submit]').textContent = 'Save password';
     setControls();
     form.elements.password.focus();
   }
   if (remove) {
     const expected = context();
     if (await window.LiteCPDialogs.confirm('Remove this FTP login? Website files will be kept. Existing connections may remain active until disconnected.') && current(expected)) {
       await act('DELETE', {id: remove.dataset.ftpRemove, confirm: true});
     }
   }
 });
 const previous=window.LiteCPFeatures.render;window.LiteCPFeatures.render=state=>{previous(state);document.querySelectorAll('#sitesTable [data-site-action="delete"]').forEach(button=>{if(button.parentElement.querySelector('[data-site-ftp]'))return;const ftp=document.createElement('button');ftp.type='button';ftp.dataset.siteFtp=button.dataset.id;ftp.title='FTP accounts';ftp.setAttribute('aria-label','Manage website FTP accounts');ftp.innerHTML='<svg viewBox="0 0 24 24"><path d="M8 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h3M16 3h3a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-3M7 8h10m-3-3 3 3-3 3M17 16H7m3-3-3 3 3 3"/></svg><span class="site-action-label">FTP</span>';button.parentElement.prepend(ftp);});};if(cp.state())window.LiteCPFeatures.render(cp.state());
})();
