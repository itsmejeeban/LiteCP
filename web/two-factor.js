(() => {
 'use strict';const cp=window.LiteCP,page=document.createElement('section'),panel=document.createElement('article');page.className='page';page.dataset.pageView='two-factor';page.innerHTML='<div class="page-heading"><div><h1>2FA</h1><p>Protect administrator sign-in with an authenticator.</p></div></div>';document.querySelector('.main-content').append(page);panel.className='panel two-factor-panel';
 const link=document.createElement('a');link.className='nav-item';link.dataset.page='two-factor';link.href='#two-factor';link.innerHTML='<img src="assets/sidebar/admin-password.svg" alt="" width="20" height="20"><span>2FA</span>';link.onclick=event=>{event.preventDefault();cp.navigate('two-factor');};document.querySelector('[data-page="firewall"]').before(link);
 panel.innerHTML='<div class="panel-head"><h2>Administrator two-factor authentication</h2></div><form class="settings-body"><p data-mfa-state role="status">Checking enrollment…</p><label class="field"><span>Current administrator password</span><input type="password" name="password" autocomplete="current-password" required maxlength="1024"></label><label class="field" data-mfa-code hidden><span>Authenticator or recovery code</span><input name="code" autocomplete="one-time-code" maxlength="32" spellcheck="false"></label><p data-mfa-recovery-help hidden>To disable 2FA without your authenticator, enter your password and an unused recovery code. Use a different recovery code from the one used to sign in.</p><div data-mfa-enrollment hidden><img width="256" height="256" alt="Scan with your authenticator app"><p>Scan locally with Google Authenticator or Microsoft Authenticator, or enter this setup key:</p><code data-mfa-secret></code><p>Enter the six-digit code and your password, then select Enable 2FA.</p></div><div class="button-row"><button type="submit" class="button button-primary" value="setup">Set up authenticator</button><button type="submit" class="button button-primary" value="enable" hidden>Enable 2FA</button><button type="submit" class="button button-secondary" value="recovery" hidden>Replace recovery codes</button><button type="submit" class="button danger" value="disable" hidden>Disable 2FA</button></div><p data-mfa-message role="status"></p></form>';
 panel.insertAdjacentHTML('beforeend', `
   <section class="settings-body" data-mfa-recovery hidden>
     <h3>Save these recovery codes now</h3>
     <p>Each code works once with your password. Keep them offline. This change signed out all browsers. Wait for the next authenticator code before signing in.</p>
     <pre></pre>
     <div class="button-row">
       <button type="button" class="button button-secondary" data-mfa-download hidden>Download</button>
       <button type="button" class="button button-secondary" data-mfa-print hidden>Print</button>
       <button type="button" class="button button-primary" data-mfa-signin>I saved the codes — sign in</button>
     </div>
     <p data-mfa-export-error role="status" hidden></p>
   </section>`);
 page.append(panel);const form=panel.querySelector('form'),status=panel.querySelector('[data-mfa-state]'),message=panel.querySelector('[data-mfa-message]'),enrollment=panel.querySelector('[data-mfa-enrollment]');let pending=false;
 const saved = panel.querySelector('[data-mfa-recovery]');
 const codes = saved.querySelector('pre');
 const download = saved.querySelector('[data-mfa-download]');
 const print = saved.querySelector('[data-mfa-print]');
 const signIn = saved.querySelector('[data-mfa-signin]');
 const exportError = saved.querySelector('[data-mfa-export-error]');
 const recoveryTitle = 'LiteCP 2FA recovery codes';
 const recoveryHelp = 'Each code works once with your administrator password. Keep these codes offline.';

 function exportRecoveryCodes(action, errorText) {
   if (saved.hidden || !codes.textContent) return;
   exportError.hidden = true;
   try {
     action(codes.textContent);
   } catch {
     exportError.textContent = errorText;
     exportError.hidden = false;
   }
 }

 download.onclick = () => exportRecoveryCodes(text => {
   const file = new Blob([recoveryTitle, '\n', recoveryHelp, '\n\n', text, '\n'], {type: 'text/plain;charset=utf-8'});
   const url = URL.createObjectURL(file);
   const anchor = document.createElement('a');
   anchor.href = url;
   anchor.download = 'litecp-recovery-codes.txt';
   try {
     anchor.click();
   } finally {
     setTimeout(() => URL.revokeObjectURL(url), 1000);
   }
 }, 'Could not download the recovery codes.');

 print.onclick = () => exportRecoveryCodes(text => {
   if (document.body.classList.contains('mfa-printing')) return;
   const sheet = document.createElement('section');
   sheet.className = 'mfa-print-sheet';
   const heading = document.createElement('h1');
   const instructions = document.createElement('p');
   const list = document.createElement('pre');
   heading.textContent = recoveryTitle;
   instructions.textContent = recoveryHelp;
   list.textContent = text;
   sheet.append(heading, instructions, list);
   document.body.append(sheet);
   document.body.classList.add('mfa-printing');

   function clearPrintSheet() {
     sheet.remove();
     document.body.classList.remove('mfa-printing');
   }
   window.addEventListener('afterprint', clearPrintSheet, {once: true});
   try {
     window.print();
   } catch (error) {
     window.removeEventListener('afterprint', clearPrintSheet);
     clearPrintSheet();
     throw error;
   }
 }, 'Could not open the print dialog.');

 function showCode(mode){const field=panel.querySelector('[data-mfa-code]'),input=form.elements.code;field.hidden=mode==='setup';input.disabled=mode==='setup';input.required=mode!=='setup';field.querySelector('span').textContent=mode==='enable'?'Authenticator code':'Authenticator or unused recovery code';panel.querySelector('[data-mfa-recovery-help]').hidden=mode!=='enabled';}
 async function load(){if(pending)return;try{const state=await cp.api('/api/security/two-factor');showCode(state.enabled?'enabled':'setup');status.textContent=state.enabled?`Enabled · ${state.recoveryCodesRemaining} recovery codes remaining. New sign-ins always require a code.`:'Not enabled. Set up an authenticator to protect administrator access.';for(const button of form.querySelectorAll('[value]'))button.hidden=button.value==='enable'||(button.value==='setup'?state.enabled:!state.enabled);}catch(error){status.textContent=error.message;}}
 form.onsubmit=async event=>{event.preventDefault();if(pending)return;const action=event.submitter?.value;if(!action)return;
 if((action==='disable'||action==='recovery')&&!await window.LiteCPDialogs.confirm(action==='disable'?'Disable administrator two-factor authentication? All sessions will be signed out.':'Replace all existing recovery codes? Old codes will stop working and all sessions will be signed out.'))return;
 pending=true;form.querySelectorAll('button').forEach(button=>button.disabled=true);message.textContent='Verifying…';
 try{const result=await cp.api('/api/security/two-factor',{method:'POST',body:{action,password:form.elements.password.value,code:form.elements.code.value}});form.reset();message.textContent='';
 if(action==='setup'){showCode('enable');enrollment.hidden=false;panel.querySelector('[data-mfa-secret]').textContent=result.secret;if(!result.qr.startsWith('data:image/png;base64,'))throw Error('Invalid enrollment image');enrollment.querySelector('img').src=result.qr;form.querySelector('[value="enable"]').hidden=false;form.querySelector('[value="setup"]').hidden=true;}
 else {
   enrollment.hidden = true;
   enrollment.querySelector('img').removeAttribute('src');
   panel.querySelector('[data-mfa-secret]').textContent = '';
   form.hidden = true;
   const hasCodes = Boolean(result.recoveryCodes?.length);
   codes.textContent = hasCodes ? result.recoveryCodes.join('\n') : '';
   download.hidden = print.hidden = !hasCodes;
   exportError.hidden = true;
   if (!hasCodes) {
     saved.querySelector('h3').textContent = 'Two-factor authentication disabled';
     saved.querySelector('p').textContent = 'All browsers have been signed out. Sign in again with your administrator password.';
     signIn.textContent = 'Sign in';
   }
   saved.hidden = false;
 }
 }catch(error){message.textContent=error.message;}finally{pending=false;form.querySelectorAll('button').forEach(button=>button.disabled=false);}
 };
 signIn.onclick=()=>location.reload();const navigate=window.LiteCPFeatures.navigate;window.LiteCPFeatures.navigate=id=>{navigate?.(id);if(id==='two-factor')load();};
 window.addEventListener('hashchange',()=>{if(location.hash==='#two-factor')load();else if(!pending){form.reset();enrollment.hidden=true;enrollment.querySelector('img').removeAttribute('src');panel.querySelector('[data-mfa-secret]').textContent='';}});
 if(location.hash==='#two-factor')load();
})();
