(() => {
 const cp=window.LiteCP,esc=cp.escapeHTML;
 const dialog=document.createElement('dialog');dialog.className='fm-dialog';document.body.append(dialog);
 let siteID='',busy=false,preview=null,popupRequest=0,listRequest=0;
 const context=()=>({siteID,request:popupRequest});
 const current=active=>active.request===popupRequest&&active.siteID===siteID&&dialog.open;
 const endpoint=(suffix,activeSite=siteID)=>'/api/website-backups'+suffix+'?siteId='+encodeURIComponent(activeSite);
 const hosting=()=>cp.state()?.accessRole==='hosting';
 async function render(active){if(!current(active))return;const request=++listRequest;let data;try{data=await cp.api(endpoint('',active.siteID));}catch(error){if(current(active)&&request===listRequest)throw error;return;}if(!current(active)||request!==listRequest)return;const jobs=data.jobs||[];dialog.querySelectorAll('[data-backup-create]').forEach(button=>button.disabled=busy||jobs.some(job=>job.status==='running'));dialog.querySelector('[data-backup-list]').innerHTML=data.items.length?data.items.map(item=>`<div class="website-backup-row"><div class="website-backup-file"><strong>${esc(item.domain)}-${esc(item.id)}.zip</strong><small>${esc(cp.formatDateTime(item.createdAt))} | ${cp.formatBytes(item.size)} | ${item.remoteOnly?'Remote only':item.remotePath?'Local + remote':'Local'}</small></div><a class="button button-secondary" href="${endpoint('',active.siteID)}&id=${encodeURIComponent(item.id)}">Download</a><button type="button" class="button button-secondary" data-backup-inspect="${esc(item.id)}">Restore</button><button type="button" class="button button-ghost" data-backup-delete="${esc(item.id)}">Delete</button></div>`).join(''):'<p>No manual ZIP backups yet.</p>';dialog.querySelector('[data-backup-list]').insertAdjacentHTML('afterbegin',jobs.map(job=>`<p role="status"><strong>${esc(job.status)}</strong> — ${esc(job.message)}</p>`).join(''));}
 function review(value){
   preview=value;
   const state=cp.state();
   const customer=state.accessRole==='hosting';
   const sites=state.sites||[];
   const databases=state.databases||[];
   const siteOptions=sites.map(site=>`<option value="${esc(site.id)}" ${site.id===siteID?'selected':''}>${esc(site.domain)}</option>`).join('');
   const target=customer?`<input type="hidden" name="targetSiteID" value="${esc(siteID)}">`:
     `<label class="field"><span>Empty target website</span><select name="targetSiteID" required>${siteOptions}</select></label>`;
   const panel=dialog.querySelector('[data-backup-review]');
   panel.innerHTML=`<h3>Restore inspected backup</h3>
     <p>${value.files} files · ${cp.formatBytes(value.bytes)} · ${value.databases.length} SQL dump(s). Restore files and databases separately into empty targets. Update your application database credentials if they differ.</p>
     <form data-backup-files>${target}<button class="button button-primary" type="submit">Restore website files</button></form>
     ${!customer&&value.roots.includes('home')?`<form data-backup-home><label class="field">
       <span>Target website for other home directories</span><select name="targetSiteID" required>${siteOptions}</select></label>
       <p>Restore non-public folders separately. Existing files are never replaced.</p><button class="button button-secondary" type="submit">Restore other home directories</button></form>`:''}
     ${value.databases.length?`<form data-backup-database>
       <label class="field"><span>SQL dump</span><select name="sql" required>${value.databases.map(sql=>`<option>${esc(sql)}</option>`).join('')}</select></label>
       <label class="field"><span>Empty managed target database</span><select name="databaseID" required>${databases.map(database=>`<option value="${esc(database.id)}">${esc(database.name)}</option>`).join('')}</select></label>
       <label class="field"><span>Current target database password</span><input name="password" type="password" autocomplete="off" required></label>
       <button class="button button-secondary" type="submit">Restore selected database</button></form>
       <p class="feature-note">Repeat database restore for each SQL dump. A failed import resets only the previously empty target database. Tables in existing databases are rejected.</p>`:'<p>No databases are included in this backup.</p>'}`;
   panel.classList.remove('hidden');
 }
 async function busyAction(message,work){const active=context();if(busy||!current(active))return;busy=true;dialog.querySelectorAll('button,input,select').forEach(element=>element.disabled=true);const status=dialog.querySelector('[data-backup-status]');status.textContent=message;try{await work(status,active);}catch(error){if(current(active))status.textContent=error.message;}finally{if(current(active)){busy=false;dialog.querySelectorAll('button,input,select').forEach(element=>element.disabled=false);}}}
 async function openBackupDialog(event){
   const button=event.target.closest('[data-site-backup]');
   if(!button)return;
   const state=cp.state();
   const customer=hosting();
   siteID=button.dataset.siteBackup;
   if(customer&&(siteID!==state.sites[0]?.id||event.manualID||event.historyID))return;
   popupRequest++;
   busy=false;
   preview=null;
   const active=context();
   const destinations=customer?[]:state.backupDestinations||[];
   const summary=customer?'Back up your public website files and linked databases. Pause website changes while creating the ZIP.':
     'Back up all website home directories and registered databases. Generated backup repositories are excluded to prevent recursive backups. Archive sizes are compressed. Pause website changes while creating a backup.';
   dialog.innerHTML=`<header><h2>Website backups</h2><button type="button" data-backup-close aria-label="Close">&#215;</button></header>
     <div class="fm-dialog-body"><p>${summary}</p>
       <div class="feature-actions"><button type="button" class="button button-primary" data-backup-create="local">Create backup in local storage</button>
       ${destinations.length?`<button type="button" class="button button-primary" data-backup-create="remote">Create backup in remote storage</button>
         <button type="button" class="button button-primary" data-backup-create="both">Create backup in local and remote storage</button>`:''}</div>
       ${destinations.length?`<label class="field"><span>Remote destination</span><select data-backup-destination>${destinations.map(d=>`<option value="${esc(d.id)}">${esc(d.name)} (${esc(d.host)})</option>`).join('')}</select></label>`:''}
       ${customer?'':`<form data-backup-upload><label class="field"><span>Upload manual website ZIP</span><input type="file" name="backup" accept=".zip,application/zip" required><small>LiteCP nested ZIP format; up to 2 GiB uploaded and 8 GiB extracted. Files are inspected before restore.</small></label><button type="submit" class="button button-secondary">Upload and inspect</button></form>`}
       <p role="status" data-backup-status></p><div data-backup-list></div><section class="hidden" data-backup-review></section>
     </div>`;
   dialog.showModal();
   try{
     await render(active);
     if(event.manualID){
       const result=await cp.api(endpoint('/restore',active.siteID),{method:'POST',body:{action:'inspect',id:event.manualID}});
       if(current(active)){review(result);dialog.querySelector('[data-backup-status]').textContent='Backup inspected. Select restore targets below.';}
     }
     if(event.historyID){
       const result=await cp.api('/api/backups/item?id='+encodeURIComponent(event.historyID),{method:'POST',body:{}});
       if(current(active)){review(result);dialog.querySelector('[data-backup-status]').textContent='Backup inspected. Select empty restore targets below.';}
     }
   }catch(error){if(current(active))dialog.querySelector('[data-backup-status]').textContent=error.message;}
 }
 document.querySelector('#sitesTable').addEventListener('click',openBackupDialog);
 window.addEventListener('litecp:restore-website-zip',event=>openBackupDialog({target:{closest:()=>({dataset:{siteBackup:event.detail.siteId}})},manualID:event.detail.id}));
 window.addEventListener('litecp:restore-history',event=>openBackupDialog({target:{closest:()=>({dataset:{siteBackup:event.detail.siteId}})},historyID:event.detail.id}));
 dialog.addEventListener('cancel',event=>{if(busy)event.preventDefault();});
 dialog.addEventListener('submit',async event=>{event.preventDefault();if(busy)return;const form=event.target,data=new FormData(form);if(!form.reportValidity())return;
 if(form.matches('[data-backup-upload]')){const file=data.get('backup');if(!file||file.size>2*1024*1024*1024){dialog.querySelector('[data-backup-status]').textContent='Select a ZIP no larger than 2 GiB.';return;}await busyAction('Uploading and inspecting backup. Live data is unchanged...',async(status,active)=>{const result=await cp.api(endpoint('/upload',active.siteID),{method:'POST',body:data});if(!current(active))return;review(result);await render(active);if(!current(active))return;status.textContent='Backup uploaded and inspected. Select empty restore targets below.';form.reset();});return;}
 if(form.matches('[data-backup-home]')){if(!preview)return;const expected=context(),selectedPreview=preview,targetSiteID=data.get('targetSiteID');if(!await window.LiteCPDialogs.confirm('Restore non-public website directories? Existing files will not be replaced.'))return;if(!current(expected))return;await busyAction('Restoring home directories...',async(status,active)=>{await cp.api(endpoint('/restore',active.siteID),{method:'POST',body:{action:'home',stageID:selectedPreview.id,targetSiteID,confirm:true}});if(current(active))status.textContent='Home directories restored.';});return;}
 if(!preview)return;const files=form.matches('[data-backup-files]');if(!files&&!form.matches('[data-backup-database]'))return;
 const expected=context(),selectedPreview=preview;
 if(!await window.LiteCPDialogs.confirm(files?'Restore files into the selected EMPTY website? Existing files must be moved to Trash first. Database settings in the restored application may need updating.':'Restore the selected SQL into the selected EMPTY database? Existing tables are rejected. If import fails, that previously empty database may be reset.'))return;if(!current(expected))return;
 await busyAction('Restoring selected backup data...',async(status,active)=>{const result=await cp.api(endpoint('/restore',active.siteID),{method:'POST',body:{action:files?'files':'database',stageID:selectedPreview.id,targetSiteID:data.get('targetSiteID'),sql:data.get('sql'),databaseID:data.get('databaseID'),password:data.get('password'),confirm:true}});if(!current(active))return;if(form.elements.password)form.elements.password.value='';status.textContent=files?'Website files restored. Restore required databases and verify application credentials before use.':'Database restored. Verify application credentials; repeat for any additional SQL dumps.';await cp.refresh();});
 });
 dialog.addEventListener('click',async event=>{if(event.target.closest('[data-backup-close]')){if(!busy)dialog.close();return;}const create=event.target.closest('[data-backup-create]'),remove=event.target.closest('[data-backup-delete]'),inspect=event.target.closest('[data-backup-inspect]');if((!create&&!remove&&!inspect)||busy)return;const expected=context();if(remove&&!await window.LiteCPDialogs.confirm('Permanently delete this generated backup and its intermediate backup files? Live website files and databases will be kept.'))return;if(!current(expected))return;
 await busyAction(inspect?'Inspecting backup for restore...':create?'Starting background backup...':'Deleting selected backup...',async(status,active)=>{
   if(inspect){
     if(hosting()){
       const reviewPanel=dialog.querySelector('[data-backup-review]');
       preview=null;
       reviewPanel.classList.add('hidden');
       reviewPanel.replaceChildren();
       const result=await cp.api(endpoint('/restore',active.siteID),{method:'POST',body:{action:'inspect',id:inspect.dataset.backupInspect}});
       if(!current(active))return;
       review(result);
       reviewPanel.scrollIntoView({block:'nearest'});
       status.textContent='Backup inspected. Choose what to restore below.';
       return;
     }
     dialog.close();
     const site=(cp.state().sites||[]).find(value=>value.id===active.siteID);
     if(site)await window.LiteCPBackupRestore({id:inspect.dataset.backupInspect,siteId:site.id,domain:site.domain,kind:'website-zip'});
     return;
   }
   await cp.api(endpoint('',active.siteID),{method:create?'POST':'DELETE',body:create?{storage:create.dataset.backupCreate||'local',destinationId:dialog.querySelector('[data-backup-destination]')?.value||''}:{id:remove.dataset.backupDelete,confirm:true}});
   if(!current(active))return;
   status.textContent=create?'Backup started. It continues on the server if you leave this page.':hosting()?'Backup deleted.':'Backup deleted. Previously inspected stages remain available until explicitly removed under Migration.';
   const reviewPanel=dialog.querySelector('[data-backup-review]');
   if(hosting()&&remove){
     preview=null;
     reviewPanel.classList.add('hidden');
     reviewPanel.replaceChildren();
   }
   await render(active);
 });
 });
 setInterval(()=>{if(dialog.open&&!busy&&!document.hidden&&cp.state()&&(!hosting()||dialog.closest('.page.active')))render(context()).catch(()=>{});},3000);
 const previous=window.LiteCPFeatures.render;window.LiteCPFeatures.render=state=>{previous(state);document.querySelectorAll('#sitesTable [data-site-action="delete"]').forEach(button=>{if(button.parentElement.querySelector('[data-site-backup]'))return;const backup=document.createElement('button');backup.type='button';backup.dataset.siteBackup=button.dataset.id;backup.title='Website backups';backup.setAttribute('aria-label','Website backups');backup.innerHTML='<svg viewBox="0 0 24 24"><rect x="3" y="3" width="18" height="5" rx="1.5"/><path d="M5 8v11a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8M12 17v-6m-3 3 3-3 3 3"/></svg><span class="site-action-label">Backup</span>';button.parentElement.prepend(backup);});};if(cp.state())window.LiteCPFeatures.render(cp.state());
})();
