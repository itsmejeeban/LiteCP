(() => {
  "use strict";
  const cp=window.LiteCP,page=document.querySelector('[data-page-view="email"]');
  const forward=document.createElement('form');forward.id='emailForwardForm';forward.className='panel';
  forward.innerHTML=`<div class="panel-head"><div><h2>Email Forward</h2><p>Forward one address or set up a catch-all for a mail domain.</p></div></div>
    <div class="settings-body">
      <label class="field"><span>Source email address</span>
        <input type="email" name="source" placeholder="sales@example.com" pattern="(?:[*]|[^@*]+)@[^@*]+" required autocomplete="off">
        <small>Use a domain in Mail Domains. Enter <code>*@example.com</code> to forward only unmatched addresses. Existing mailboxes and exact forwards take priority.</small>
      </label>
      <label class="field"><span>Forward to</span><input type="email" name="destination" placeholder="owner@example.net" required autocomplete="off"></label>
      <div class="option-card">
        <label><input type="checkbox" name="keepCopy" aria-labelledby="forwardCopyLabel" aria-describedby="forwardCopyHint" disabled>
          <span><span id="forwardCopyLabel">Keep a copy in the inbox</span><span class="feature-note" id="forwardCopyHint">Enter an existing mailbox as the source to use this option.</span></span>
        </label>
      </div>
      <div class="feature-actions"><button type="submit" class="button button-primary">Add forward</button><button type="button" class="button button-secondary" data-view-forwards>View forwards</button></div>
      <p role="status" data-forward-status></p>
    </div>`;
  page.append(forward);
  let editingForward='';
  const copyChoice=forward.querySelector('[name="keepCopy"]'),copyHint=forward.querySelector('#forwardCopyHint');
  function syncCopyChoice(){
    const source=(forward.elements?.source?.value||'').trim().toLowerCase();
    const mailbox=(cp.state()?.mailboxes||[]).some(item=>item.address.toLowerCase()===source);
    // If the source changes, require an explicit opt-out before saving a normal forward.
    copyChoice.disabled=!mailbox && !copyChoice.checked;
    copyHint.textContent=mailbox
      ? 'New mail will stay in this mailbox and a copy will go to the forwarding address.'
      : copyChoice.checked
        ? 'Enter an existing mailbox or clear this option to forward without keeping a copy.'
        : 'Enter an existing mailbox as the source to use this option.';
    return mailbox;
  }
  function updateCopyChoice(){
    forward.querySelector('[data-forward-status]').textContent='';
    syncCopyChoice();
  }
  forward.querySelector('[name="source"]').addEventListener('input',updateCopyChoice);
  copyChoice.addEventListener('change',updateCopyChoice);
  const forwardList=document.createElement('article');forwardList.className='panel';
  forward.append(forwardList);
  function renderForwards(){
    syncCopyChoice();
    const values=cp.state()?.mailAliases||[],esc=cp.escapeHTML;
    forwardList.innerHTML='<div class="panel-head"><h2>Email forwards</h2></div>'+ (values.length?'<div class="table-scroll"><table class="data-table"><thead><tr><th>Source email</th><th>Forward to</th><th>Actions</th></tr></thead><tbody>'+values.map(item=>`<tr><td>${esc(item.source)}${item.keepCopy?' <small>(Inbox + forward)</small>':item.source.startsWith('*@')?' <small>(Catch-all)</small>':''}</td><td>${esc(item.destination)}</td><td><span class="row-actions"><button type="button" class="button button-secondary" data-edit-forward="${esc(item.id)}">Edit</button><button type="button" class="button button-danger" data-delete-forward="${esc(item.id)}">Delete</button></span></td></tr>`).join('')+'</tbody></table></div>':'<div class="settings-body">No email forwards yet.</div>');
  }
  function resetForward(){editingForward='';forward.reset();copyChoice.checked=false;updateCopyChoice();forward.querySelector('[type="submit"]').textContent='Add forward';forward.querySelector('[data-view-forwards]').textContent='View forwards';}
  forward.querySelector('[data-view-forwards]').onclick=()=>{if(editingForward){resetForward();return;}forwardList.scrollIntoView({behavior:'smooth',block:'nearest'});};
  forwardList.addEventListener('click',async event=>{
    const edit=event.target.closest('[data-edit-forward]'),remove=event.target.closest('[data-delete-forward]');
    const id=edit?.dataset.editForward||remove?.dataset.deleteForward;
    const item=(cp.state()?.mailAliases||[]).find(value=>value.id===id);if(!item)return;
    if(edit){
      editingForward=id;
      forward.elements.source.value=item.source;
      forward.elements.destination.value=item.destination;
      copyChoice.checked=!!item.keepCopy;
      updateCopyChoice();
      forward.querySelector('[type="submit"]').textContent='Save changes';
      forward.querySelector('[data-view-forwards]').textContent='Cancel edit';
      forward.elements.source.focus();
      return;
    }
    if(remove){if(!await window.LiteCPDialogs.confirm(`Delete the forward from ${item.source} to ${item.destination}?`,{title:'Delete email forward',confirmText:'Delete'}))return;remove.disabled=true;try{await cp.api('/api/mail/aliases/'+encodeURIComponent(id),{method:'DELETE'});if(editingForward===id)resetForward();await cp.refresh();renderForwards();cp.showToast('Email forward deleted','The forwarding rule was removed.');}catch(error){cp.handleError(error);remove.disabled=false;}}
  });
  forward.addEventListener('submit',async event=>{
    event.preventDefault();if(!forward.reportValidity())return;
    const button=forward.querySelector('[type="submit"]'),status=forward.querySelector('[data-forward-status]');
    if(button.disabled)return;
    const mailbox=syncCopyChoice(),keepCopy=!!copyChoice.checked;
    if(mailbox!==keepCopy){
      status.textContent=mailbox ? 'Select “Keep a copy in the inbox” to forward mail from an existing mailbox.' : copyHint.textContent;
      copyChoice.focus();
      return;
    }
    button.disabled=true;status.textContent='Saving forward...';
    const data=new FormData(forward);
    try{
      const wasEditing=!!editingForward,source=String(data.get('source')).trim().toLowerCase();
      await cp.api('/api/mail/aliases'+(editingForward?'/'+encodeURIComponent(editingForward):''),{method:editingForward?'PUT':'POST',body:{source,destination:String(data.get('destination')).trim(),keepCopy}});
      resetForward();status.textContent=wasEditing?'Email forward updated.':'Email forward created.';
      const message=keepCopy?'New mail will stay in the inbox and a copy will be forwarded.':source.startsWith('*@')?'Only mail for unmatched addresses will be forwarded.':'Incoming mail will be forwarded to the destination.';
      await cp.refresh();renderForwards();cp.showToast(wasEditing?'Email forward updated':'Email forward created',message);
    }catch(error){status.textContent='Forward could not be saved: '+error.message;cp.handleError(error);}
    finally{button.disabled=false;}
  });
  const entries=[['create-mailbox','Create Mailbox','#mailboxForm'],['mailboxes','Mailboxes','#mailboxesTable'],['add-domain','Add Mail Domain','#mailDomainForm'],['create-alias','Create Alias','#mailAliasForm'],['forward','Email Forward','#emailForwardForm'],['domains','Mail Domains','#mailDomainsTable'],['aliases','Aliases','#mailAliasesTable'],['delivery','Email Delivery','#mailDeliveryPanel'],['smtp-port-check','SMTP Port Check','#smtpPortCheckPanel'],['configure-webmail','Configure Webmail','#webmailSetupPanel']];
  const parent=document.querySelector('.nav-item[data-page="email"]'),group=document.createElement('div'),toggle=document.createElement('button'),submenu=document.createElement('nav');
  group.className='sidebar-feature-group';parent.replaceWith(group);toggle.type='button';toggle.className='nav-item sidebar-group-toggle';toggle.setAttribute('aria-controls','emailSubmenu');toggle.innerHTML='<img src="assets/sidebar/email.svg" alt="" width="22" height="22"><span>Email</span><svg class="sidebar-group-chevron" viewBox="0 0 24 24" aria-hidden="true"><path d="m7 10 5 5 5-5"/></svg>';
  submenu.id='emailSubmenu';submenu.className='settings-submenu hidden';submenu.setAttribute('aria-label','Email sections');group.append(toggle,submenu);
  const expand=open=>{submenu.classList.toggle('hidden',!open);toggle.setAttribute('aria-expanded',String(open));};toggle.onclick=()=>expand(toggle.getAttribute('aria-expanded')!=='true');
  for(const entry of entries){
    const panel=document.createElement('section');panel.className='email-tab-panel hidden';panel.dataset.emailPanel=entry[0];
    if(entry[2]){const node=document.querySelector(entry[2]);panel.append(node.matches('form')?node:node.closest('.panel'));}
    page.append(panel);entry.panel=panel;
    const link=document.createElement('a');link.className='nav-item';link.href='#email/'+entry[0];link.textContent=entry[1];link.onclick=event=>{event.preventDefault();cp.navigate('email/'+entry[0]);};submenu.append(link);entry.link=link;
  }
  page.querySelector('.mail-form-grid').classList.add('hidden');page.querySelector('.stacked-panels').classList.add('email-dns-only');
  const setupNotice=document.createElement('article');setupNotice.className='panel email-setup-notice hidden';
  setupNotice.innerHTML='<div class="settings-body"><h2>Webmail is not configured</h2><p data-email-setup-message>Mail tools remain available. Configure webmail if you want browser-based mailbox access.</p><div class="feature-actions"><button class="button button-primary" type="button">Configure webmail</button></div></div>';
  page.append(setupNotice);
  setupNotice.querySelector('button').onclick=()=>cp.navigate('email/configure-webmail');
  function syncSetupNotice(){
    const state=cp.state(),system=state?.system;
    const canConfigure=state && !state.accessRole && system?.webmailAvailable===false && !system.webmailSetupRunning;
    const mailTool=/^#email(?:\/|$)/.test(location.hash) && location.hash!=='#email/configure-webmail';
    setupNotice.classList.toggle('hidden',!mailTool || !canConfigure);
  }
  window.addEventListener('litecp:webmail-status',syncSetupNotice);
  let lastRoute='';function sync(){renderForwards();const route=location.hash.slice(1),active=route==='email'||route.startsWith('email/'),selected=entries.find(entry=>entry[0]===route.split('/')[1])||entries[0];
    syncSetupNotice();
    toggle.classList.toggle('active',active);for(const entry of entries){const current=active&&entry===selected;entry.panel.classList.toggle('hidden',!current);entry.link.classList.toggle('active',current);if(current)entry.link.setAttribute('aria-current','page');else entry.link.removeAttribute('aria-current');}
    if(active){page.querySelector('h1').textContent=selected[1];if(route!==lastRoute)expand(true);}
    if(route!==lastRoute)document.querySelector('#mailDNSPanel').classList.add('hidden');lastRoute=route;
  }
  const navigate=window.LiteCPFeatures.navigate;window.LiteCPFeatures.navigate=id=>{navigate?.(id);sync();};
  const render=window.LiteCPFeatures.render;window.LiteCPFeatures.render=state=>{render(state);sync();};
  window.addEventListener('hashchange',sync);expand(false);sync();
})();
