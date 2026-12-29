(() => {
 'use strict';
 const cp=window.LiteCP,esc=cp.escapeHTML,page=document.querySelector('[data-page-view="backups"]');
 const panel=document.createElement('article');panel.id='backupRestoreInventory';panel.className='panel';
 panel.innerHTML='<div class="panel-head"><div><h2>Available backups</h2><p>Verified local website archives and recorded remote backups.</p></div><button type="button" class="button button-secondary" data-restore-refresh>Refresh</button></div><div class="settings-body"><p role="status" data-restore-status>Open Restore to check available backups.</p><div data-restore-warnings></div><div class="table-scroll" data-restore-list></div></div>';
 page.append(panel);
 const tools=document.createElement('div');tools.className='settings-body restore-tools';
 tools.innerHTML=`
  <div class="button-row">
   <button type="button" class="button button-secondary" data-backup-tab="available">Available backups</button>
   <button type="button" class="button button-secondary" data-backup-tab="failed">Failed backups</button>
  </div>
  <div class="restore-filters">
   <label class="field"><span>Search website</span><input type="search" data-backup-search placeholder="Search by domain"></label>
   <label class="field"><span>Storage location</span><select data-backup-storage aria-label="Storage location"></select></label>
   <button type="button" class="button button-secondary" data-clear-backup-filters>Clear filters</button>
  </div>
  <p role="status" data-backup-summary></p>
  <div data-backup-failures hidden></div>`;
 panel.querySelector('.panel-head').after(tools);
 const search=tools.querySelector('[data-backup-search]'),storage=tools.querySelector('[data-backup-storage]');
 const list=panel.querySelector('[data-restore-list]'),failed=tools.querySelector('[data-backup-failures]');
 let tab='available',items=[],loadPromise=null,inventoryGeneration=0;
 let running=false,confirming=false,deleting=false;
 const failedSelection=new Set();
 const actionLocked=()=>running||confirming||deleting;
 const canInspect=backup=>backup?.websiteExists&&(!backup.inspectionSiteId||!cp.state()?.accessRole);
 const protocolName=value=>value==='b2'?'Backblaze B2':(value||'').toUpperCase();
 const failedJobs=()=> (cp.state()?.backups||[]).filter(b=>/fail|error|interrupt/i.test(b.status));

 // ZIP manifests historically provided the destination ID in "destination".
 // History entries use a display name there. Keep IDs distinct even on the same host.
 function locationFor(b,destinations,isFailure=false){
  const zip=b.kind==='website-zip';
  const id=b.destinationId||(zip?b.destination:'');
  const saved=destinations.get(id);
  const name=saved?.name||b.destinationName||b.destination||id||'Unknown destination';
  const scheme=b.remoteLocation?.split(':')[0];
  const protocol=scheme==='https'?'b2':scheme||saved?.protocol||'';
  const remote=isFailure?!!(id||b.destinationName):!!b.remote;
  return {
   local:isFailure?!remote:!!b.local,remote,protocol,
   key:id?'id:'+id:'name:'+name,
   label:[name,protocolName(protocol),saved?.host!==name?saved?.host:''].filter(Boolean).join(' · ')
  };
 }

 function updateStorageOptions(){
  const previous=storage.value;
  const destinations=new Map((cp.state()?.backupDestinations||[]).map(d=>[d.id,d]));
  const protocols=new Map(),targets=new Map();
  function add(location){
   if(!location.remote)return;
   if(location.protocol)protocols.set('protocol:'+location.protocol,protocolName(location.protocol));
   targets.set(location.key,location.label);
  }
  for(const d of destinations.values())add(locationFor({destinationId:d.id,remote:true},destinations));
  for(const b of items)add(locationFor(b,destinations));
  for(const b of failedJobs())add(locationFor(b,destinations,true));
  const group=(title,options)=>options.size?
    '<optgroup label="'+title+'">'+[...options].sort((a,b)=>a[1].localeCompare(b[1]))
     .map(([key,label])=>'<option value="'+esc(key)+'">'+esc(label)+'</option>').join('')+'</optgroup>':'';
  storage.innerHTML='<option value="">All storage</option><option value="local">Local server</option><option value="remote">All remote storage</option>'+
   (tab==='available'?'<option value="both">Local + remote</option>':'')+
   group('Remote storage types',protocols)+group('Remote destinations',targets);
  const basic=previous==='local'||previous==='remote'||(previous==='both'&&tab==='available');
  storage.value=basic||targets.has(previous)||protocols.has(previous)?previous:'';
 }

 function matchesStorage(location){
  switch(storage.value){
   case '':return true;
   case 'local':return location.local;
   case 'remote':return location.remote;
   case 'both':return location.local&&location.remote;
   default:return location.remote&&(storage.value===location.key||storage.value==='protocol:'+location.protocol);
  }
 }

 function storageCell(b,location,isFailure=false){
  const lines=[];
  if(location.local)lines.push('Local server');
  if(location.remote||(!isFailure&&b.remoteRecorded)){
   const note=!location.remote?' (unavailable)':!isFailure&&b.kind==='website-zip'?' (recorded)':'';
   lines.push('Remote · '+esc(location.label)+note);
  }
  const paths=isFailure?[]:[location.local&&b.localPath,(location.remote||b.remoteRecorded)&&b.remoteLocation].filter(Boolean);
  const details=paths.length?'<details><summary>View '+(paths.length===1?'path':'paths')+'</summary>'+
    paths.map(path=>'<code>'+esc(path)+'</code>').join('')+'</details>':'';
  return '<td class="restore-storage">'+lines.join('<br>')+details+'</td>';
 }

 function availableRow({b,i,location}){
  return `<tr>
   <td><strong>${esc(b.domain)}</strong><br><small>${esc(b.name)}</small></td>
   <td>${esc(cp.formatDateTime(b.createdAt))}</td><td>${cp.formatBytes(b.size)}</td>
   ${storageCell(b,location)}
   <td><div class="backup-restore-action">
    <button type="button" class="button button-primary" data-restore-index="${i}">Restore</button>
    ${canInspect(b)?`<button type="button" class="button button-secondary" data-inspect-backup-index="${i}">Inspect components</button>`:''}
    <button type="button" class="button danger" data-delete-backup-index="${i}" aria-label="Delete backup ${esc(b.name)} for ${esc(b.domain)}">Delete</button>
    ${b.websiteExists?'':'<small>Website will be created automatically</small>'}
   </div></td></tr>`;
 }

 function filterBackups(resetPage=false){
  const query=search.value.trim().toLowerCase(),isFailure=tab==='failed';
  const destinations=new Map((cp.state()?.backupDestinations||[]).map(d=>[d.id,d]));
  const source=isFailure?failedJobs():items;
  // Keep the inventory index for restore, inspect and delete, even on later pages.
  const matches=source.map((b,i)=>({b,i,location:locationFor(b,destinations,isFailure)}))
   .filter(({b,location})=>matchesStorage(location)&&
    [b.domain,b.name].some(value=>(value||'').toLowerCase().includes(query)));
  list.hidden=isFailure;
  failed.hidden=!isFailure;
  panel.querySelector('[data-restore-warnings]').hidden=true;
  tools.querySelectorAll('[data-backup-tab]').forEach(button=>{
   const active=button.dataset.backupTab===tab;
   button.setAttribute('aria-pressed',String(active));
   button.classList.toggle('button-primary',active);
   button.classList.toggle('button-secondary',!active);
  });
  tools.querySelector('[data-clear-backup-filters]').disabled=!storage.value&&!search.value;
  tools.querySelector('[data-backup-summary]').textContent=matches.length+' of '+source.length+
   (isFailure?' failed backups. Storage shows the intended target.':' available backups. Only remote backups recorded by this installation are included.');
  if(resetPage)window.LiteCPListPagination?.reset?.(isFailure?failed:list);
  if(!isFailure){
   list.innerHTML=matches.length?'<table class="data-table"><thead><tr><th>Website / backup</th><th>Created</th><th>Size</th><th>Storage</th><th>Action</th></tr></thead><tbody>'+
    matches.map(availableRow).join('')+'</tbody></table>':
    (items.length?'<p>No backups match these filters.</p>':'<p>No available restorable backups found.</p>');
   syncActions();
   return;
  }
  const rows=matches.map(item=>item.b);
  const visible=new Set(rows.map(b=>b.id));
  for(const id of failedSelection)if(!visible.has(id))failedSelection.delete(id);
  failed.innerHTML=`<div class="button-row">
    <label><input type="checkbox" data-select-failed-all> Select all matching backups</label>
    <span>${failedSelection.size} selected</span>
    <button type="button" class="button button-primary" data-retry-selected>Retry selected</button>
    <button type="button" class="button button-secondary" data-cancel-selection>Cancel selection</button>
   </div>
   ${rows.length?`<table class="data-table"><thead><tr><th>Website</th><th>Failed at</th><th>Target storage</th><th>Details</th><th>Action</th></tr></thead>
    <tbody>${matches.map(({b,location})=>`<tr>
     <td><input type="checkbox" data-select-failed="${esc(b.id)}" aria-label="Select failed backup for ${esc(b.domain)}" ${failedSelection.has(b.id)?'checked':''}> ${esc(b.domain)}</td>
     <td>${esc(b.failedAt&&!b.failedAt.startsWith('0001-')?cp.formatDateTime(b.failedAt):'Not recorded (older backup)')}</td>
     ${storageCell(b,location,true)}
     <td>${esc(b.failureReason||b.status)}</td>
     <td><button type="button" class="button button-secondary" data-retry-backup="${esc(b.id)}">Retry backup</button></td>
    </tr>`).join('')}</tbody></table>`:'<p>No matching failed backups.</p>'}
   <h3>Storage verification failures across all destinations</h3>
   <p>Retry verification checks existing archives. Verify host keys before updating a saved fingerprint.</p>
   ${esc(panel.querySelector('[data-restore-warnings]').textContent)}
   <p><button type="button" class="button button-secondary" data-retry-verification>Retry verification</button></p>`;
  const all=failed.querySelector('[data-select-failed-all]');
  all.checked=rows.length>0&&rows.every(b=>failedSelection.has(b.id));
  all.indeterminate=rows.some(b=>failedSelection.has(b.id))&&!all.checked;
  failed.querySelectorAll('button,input').forEach(control=>control.disabled=actionLocked());
  failed.querySelector('[data-retry-selected]').disabled=actionLocked()||!failedSelection.size;
  failed.querySelector('[data-cancel-selection]').disabled=actionLocked()||!failedSelection.size;
 }

 tools.addEventListener('input',event=>{if(event.target.matches('[data-backup-search]'))filterBackups(true);});
 tools.addEventListener('change',event=>{
  if(event.target.matches('[data-backup-storage]')){filterBackups(true);return;}
  if(actionLocked())return;
  if(event.target.matches('[data-select-failed]')){
   if(event.target.checked)failedSelection.add(event.target.dataset.selectFailed);else failedSelection.delete(event.target.dataset.selectFailed);
  }else if(event.target.matches('[data-select-failed-all]')){
   tools.querySelectorAll('[data-select-failed]').forEach(input=>{
    if(event.target.checked)failedSelection.add(input.dataset.selectFailed);else failedSelection.delete(input.dataset.selectFailed);
   });
  }else return;
  filterBackups();
 });
 async function retrySelected(){
  if(actionLocked()||!failedSelection.size)return;
  const backups=(cp.state()?.backups||[]).filter(b=>failedSelection.has(b.id));
  const sites=new Map();
  for(const backup of backups)if(!sites.has(backup.siteId))sites.set(backup.siteId,backup);
  deleting=true;syncActions();filterBackups();
  const runStartedAt=new Date().toISOString();let queued=0;const errors=[];
  try{
   for(const backup of sites.values()){
    try{
     await cp.api('/api/backups',{method:'POST',body:{siteId:backup.siteId,destinationId:backup.destinationId||'',runStartedAt}});
     queued++;
     for(const row of backups)if(row.siteId===backup.siteId)failedSelection.delete(row.id);
    }catch(error){errors.push(backup.domain+': '+error.message);}
   }
   await cp.refresh();
   cp.showToast('Backup retries',queued+' website(s) queued. '+errors.length+' failed.'+(errors.length?' '+errors.join(' | '):''),errors.length?'error':'info');
  }catch(error){cp.handleError(error);}
  finally{deleting=false;syncActions();filterBackups();}
 }

 tools.addEventListener('click',async event=>{
  if(event.target.closest('[data-clear-backup-filters]')){search.value='';storage.value='';filterBackups(true);return;}
  if(event.target.closest('[data-cancel-selection]')){if(!actionLocked()){failedSelection.clear();filterBackups();}return;}
  if(event.target.closest('[data-retry-selected]'))return retrySelected();
  const choice=event.target.closest('[data-backup-tab]');if(choice){tab=choice.dataset.backupTab;updateStorageOptions();filterBackups(true);return;}
  if(event.target.closest('[data-retry-verification]')){await refreshInventory();return;}
  const retry=event.target.closest('[data-retry-backup]');if(!retry||actionLocked())return;
  const backup=(cp.state()?.backups||[]).find(b=>b.id===retry.dataset.retryBackup);if(!backup)return;
  deleting=true;syncActions();retry.disabled=true;
  try{await cp.api('/api/backups',{method:'POST',body:{siteId:backup.siteId,destinationId:backup.destinationId||''}});await cp.refresh();cp.showToast('Backup queued',backup.domain+' was queued for retry.');filterBackups();}
  catch(error){cp.handleError(error);}finally{deleting=false;syncActions();filterBackups();}
 });
 updateStorageOptions();
 function syncActions(){panel.querySelectorAll('[data-restore-index],[data-inspect-backup-index],[data-delete-backup-index],[data-restore-refresh]').forEach(button=>{button.disabled=actionLocked();});}
 async function load(){
  if(loadPromise)return loadPromise;
  const generation=inventoryGeneration,status=panel.querySelector('[data-restore-status]');
  status.textContent='Checking local and remote storage...';
  const request=(async()=>{try{
   const data=await cp.api('/api/backups/restorable');
   if(generation!==inventoryGeneration)return;
   items=data.items||[];
   updateStorageOptions();
   panel.querySelector('[data-restore-warnings]').textContent=(data.warnings||[]).join(' | ');
   filterBackups();
   status.textContent='';
  }catch(error){if(generation===inventoryGeneration)status.textContent='Could not check backups: '+error.message;}})();
  loadPromise=request;
  try{await request;}finally{if(loadPromise===request)loadPromise=null;syncActions();}
 }
 async function refreshInventory(){inventoryGeneration++;if(loadPromise)await loadPromise;await load();}
 async function deleteBackup(value){
  if(actionLocked())return;
  const selected={...value},remote=selected.remoteRecorded===true||selected.remote===true;
  const kind=selected.kind||'history';
  if(kind!=='history'&&kind!=='website-zip'){cp.handleError(new Error('Unsupported backup type.'));return;}
  const storage=[selected.local?'local storage':'',remote?'remote storage ('+(selected.destination||'saved destination')+')':''].filter(Boolean).join(' and ');
  confirming=true;syncActions();let confirmed;
  try{confirmed=await window.LiteCPDialogs.confirm(`Permanently delete ${selected.name} for ${selected.domain} from ${storage||'its recorded storage'}? This removes this backup and its recorded copies. Live website files, databases and other backups will be kept.`,{title:'Delete backup',confirmText:'Delete backup',danger:true});}
  catch(error){cp.handleError(error);return;}
  finally{confirming=false;syncActions();}
  if(!confirmed)return;
  deleting=true;inventoryGeneration++;syncActions();
  const status=panel.querySelector('[data-restore-status]');status.textContent='Deleting selected backup...';
  try{
   if(kind==='history')await cp.api('/api/backups/item?id='+encodeURIComponent(selected.id)+'&remote='+remote,{method:'DELETE'});
   else await cp.api('/api/website-backups?siteId='+encodeURIComponent(selected.siteId),{method:'DELETE',body:{id:selected.id,confirm:true,removeRemote:remote}});
   cp.showToast('Backup deleted',selected.name+' was deleted from its selected storage.','success');
   try{await cp.refresh();}catch(error){cp.handleError(error);}
   await refreshInventory();
  }catch(error){status.textContent='Could not delete backup: '+error.message;cp.handleError(error);}
  finally{deleting=false;syncActions();}
 }
 const progress=document.createElement('dialog');progress.className='fm-dialog';document.body.append(progress);
 async function restore(b){if(actionLocked())return;
 confirming=true;syncActions();let confirmed;
 try{confirmed=await window.LiteCPDialogs.confirm(b.websiteExists===false?`Create ${b.domain} and restore this backup? If this domain now exists, its current data will be replaced after creating a recovery backup.`:`Restore ${b.domain} from this backup? Current website files and supported application databases will be replaced. A recovery backup is created first.`,{title:'Restore website',confirmText:'Restore and replace',danger:true});}finally{confirming=false;syncActions();}
 if(!confirmed)return;
 running=true;syncActions();progress.innerHTML='<header><h2>Restore progress</h2></header><div class="fm-dialog-body"><p role="status" data-progress>Requesting restore...</p><progress aria-label="Restore in progress"></progress><p data-result></p><button type="button" class="button button-secondary" data-close disabled>Close</button></div>';progress.showModal();progress.querySelector('[data-close]').onclick=()=>progress.close();
 try{
 let job=await cp.api('/api/backups/restore-direct',{method:'POST',body:{id:b.id,siteID:b.siteId,kind:b.kind||'history',confirm:true,confirmDomain:b.domain}});
 while(['queued','running','review','restoring','committing'].includes(job.status)){
 progress.querySelector('[data-progress]').textContent=(job.stage||'restore')+': '+job.message;
 await new Promise(resolve=>setTimeout(resolve,2500));job=await cp.api('/api/backups/restore-direct?id='+encodeURIComponent(job.id));
 }
 progress.querySelector('[data-progress]').textContent=job.message;
 const complete=job.status==='restored',review=job.status==='restored-review';progress.querySelector('[data-result]').textContent=complete?'Restore finished. Verify the website before use.':review?'Files and databases were restored, but verification needs review. Check the reported problem before using the website.':'Restore did not complete. Existing data and recovery files were retained.';
 cp.showToast(complete?'Restore finished':review?'Restore needs review':'Restore requires attention',job.message,complete?'success':'error');await cp.refresh();if(location.hash==='#backups/restore')await load();
 }catch(error){progress.querySelector('[data-result]').textContent=error.message;cp.handleError(error);}finally{running=false;syncActions();progress.querySelector('progress').remove();progress.querySelector('[data-close]').disabled=false;}}
 progress.addEventListener('cancel',event=>{if(running)event.preventDefault();});
 panel.addEventListener('click',event=>{
  if(actionLocked())return;
  if(event.target.closest('[data-restore-refresh]'))return load();
  const remove=event.target.closest('[data-delete-backup-index]');
  if(remove){const selected=items[Number(remove.dataset.deleteBackupIndex)];if(selected)return deleteBackup(selected);return;}
  const inspect=event.target.closest('[data-inspect-backup-index]');
  if(inspect){
   const selected=items[Number(inspect.dataset.inspectBackupIndex)];
   if(canInspect(selected)){
     const detail={id:selected.id,siteId:selected.siteId};
     if(selected.inspectionSiteId){
       detail.retainedSiteId=selected.siteId;
       detail.siteId=selected.inspectionSiteId;
     }
     window.dispatchEvent(new CustomEvent(selected.kind==='website-zip'?'litecp:restore-website-zip':'litecp:restore-history',{detail}));
   }
   return;
  }
  const button=event.target.closest('[data-restore-index]');if(button&&items[Number(button.dataset.restoreIndex)])return restore(items[Number(button.dataset.restoreIndex)]);
 });
 // History and website ZIP actions use the same focused restore flow.
 window.LiteCPBackupRestore=restore;
 const previous=window.LiteCPFeatures.navigate;window.LiteCPFeatures.navigate=function(...args){previous?.apply(this,args);if(location.hash==='#backups/restore')load();};
 window.addEventListener('hashchange',()=>{if(location.hash==='#backups/restore')load();});if(location.hash==='#backups/restore')load();
})();
