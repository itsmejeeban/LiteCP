(() => {
 'use strict';
 const cp=window.LiteCP, esc=cp.escapeHTML, page=document.querySelector('[data-page-view=backups]');
 const card=document.createElement('article');
 card.className='panel';
 card.id='systemSnapshotPanel';
 const storageOptions=`
  <option value="local">Local server only</option>
  <option value="remote-only">Remote storage only</option>
  <option value="remote">Remote storage + local copy</option>`;
 const selectionBar=scope=>`
  <div class="snapshot-selection" data-snapshot-selection="${scope}" hidden>
   <label><input type="checkbox" data-select-all aria-label="Select all ${scope} snapshots"> Select all</label>
   <span role="status" data-selection-count></span>
   <button type="button" class="button button-secondary danger" data-delete-selected disabled>Delete selected</button>
  </div>`;
 card.innerHTML=`
  <nav class="panel-head snapshot-tabs" aria-label="System snapshot sections">
   <a href="#system-snapshot/create" class="button button-secondary" data-snapshot-tab="create">Create system snapshot</a>
   <a href="#system-snapshot/restore" class="button button-secondary" data-snapshot-tab="restore">Restore system snapshot</a>
   <a href="#system-snapshot/add-destination" class="button button-secondary" data-snapshot-tab="add-destination">Add Remote Destination</a>
   <a href="#system-snapshot/destinations" class="button button-secondary" data-snapshot-tab="destinations">Remote Destinations</a>
   <a href="#system-snapshot/schedule" class="button button-secondary" data-snapshot-tab="schedule">Snapshot Schedule</a>
   <a href="#system-snapshot/history" class="button button-secondary" data-snapshot-tab="history">Snapshot History</a>
  </nav>
  <div class="settings-body">
   <p role="status" data-snapshot-status></p>
   <p role="status" data-snapshot-transfer></p>
   <section data-snapshot-view="create">
    <h2>Create now</h2>
    <p>Back up LiteCP settings, websites, databases, mail and managed configuration in one ZIP while services stay running.</p>
    <div class="snapshot-inline">
     <label class="field"><span>Save snapshot to</span><select data-snapshot-storage>${storageOptions}</select></label>
     <label class="field" hidden><span>Manual destination</span><select data-manual-target></select></label>
     <button class="button button-primary" data-snapshot-create>Create system snapshot</button>
    </div>
    <p data-snapshot-remote-required hidden role="status">Choose an existing snapshot destination or <a href="#system-snapshot/add-destination">add a remote destination</a>.</p>
   </section>
   <section data-snapshot-view="schedule" hidden></section>
   <section data-snapshot-view="history" hidden>
    <div class="snapshot-list-head"><h2>Snapshot History</h2><button type="button" class="button button-secondary" data-history-refresh>Refresh history</button></div>
    <p>Remote ZIPs stream through LiteCP to your browser without saving a copy on the server. To scan a remote folder, open <a href="#system-snapshot/restore">Restore system snapshot</a>.</p>
    <div class="snapshot-inline">
     <label class="field"><span>Run type</span><select data-history-type><option value="">All runs</option><option value="manual">Manual</option><option value="scheduled">Scheduled</option></select></label>
     <label class="field"><span>Status</span><select data-history-state><option value="">All statuses</option><option value="running">In progress</option><option value="complete">Completed</option><option value="warning">Warning</option><option value="failed">Failed</option></select></label>
    </div>
    <p role="status" data-history-count></p>
    ${selectionBar('history')}
    <div class="table-scroll" data-history-table></div>
   </section>
   <section data-snapshot-view="add-destination" hidden>
    <form data-target-form>
     <h2 data-target-heading>Add Remote Destination</h2>
     <p>Only system snapshots use these destinations. Choose a separate folder from website backups. A blank SFTP fingerprint trusts the first detected key.</p>
   <div class="snapshot-settings-grid">
    <label class="field"><span>Name</span><input name="name" maxlength="64" required placeholder="Snapshot storage"></label>
    <label class="field"><span>Protocol</span><select name="protocol"><option value="sftp">SFTP</option><option value="ftps">FTPS</option><option value="ftp">FTP (unencrypted)</option></select></label>
    <label class="field"><span>Host</span><input name="host" required placeholder="backup.example.com"></label>
    <label class="field"><span>Port</span><input name="port" type="number" min="1" max="65535" value="22" required></label>
    <label class="field"><span>Username</span><input name="username" required autocomplete="off"></label>
    <label class="field"><span>Password</span><input name="password" type="password" autocomplete="new-password" required></label>
    <label class="field"><span>Remote folder</span><input name="remotePath" required value="/litecp-system-snapshots"></label>
    <label class="field"><span>SFTP host-key fingerprint (optional)</span><input name="hostKeySha256" placeholder="Leave blank to detect automatically"></label>
   </div>
     <div class="feature-actions">
      <button type="submit" class="button button-primary">Save destination</button>
      <a href="#system-snapshot/destinations" class="button button-secondary">View destinations</a>
     </div>
    </form>
   </section>
   <section data-snapshot-view="destinations" hidden>
    <div class="snapshot-list-head"><h2>Remote Destinations</h2><a href="#system-snapshot/add-destination" class="button button-primary">Add Remote Destination</a></div>
    <p>These locations are for system snapshots only. Test connection creates missing folders if the account has permission. It does not upload a file.</p>
    <div data-target-list></div>
   </section>
   <section data-snapshot-view="restore" hidden>
    <h2>Restore from ZIP</h2>
    <p>Upload a ZIP or place it in <code>/var/backups/litecp/system-snapshots/</code>. Keep it private. It contains credentials and private keys.</p>
    <form data-snapshot-upload>
     <div class="snapshot-inline">
      <label class="field"><span>Snapshot ZIP</span><input type="file" accept=".zip" required></label>
      <button class="button button-secondary">Upload ZIP</button>
     </div>
    </form>
    <p>Restore replaces managed data and administrator settings after creating a recovery snapshot. Install matching OS, PHP and mail services first.</p>
    <div class="snapshot-list-head"><h3>Local snapshots</h3><button class="button button-secondary" data-snapshot-refresh>Refresh files</button></div>
    ${selectionBar('local')}
    <div data-snapshot-list></div>
    <div class="snapshot-list-head"><h3>Remote snapshots</h3><button class="button button-secondary" data-snapshot-scan>Scan remote storage</button></div>
    <label class="field"><span>Restore destination</span><select data-restore-target></select></label>
    <p data-snapshot-remote-path></p>
    <p>Download streams the ZIP to your browser. Restore keeps a validated local copy and asks for confirmation.</p>
    <p role="status" data-snapshot-scan-status></p>
    ${selectionBar('remote')}
    <div data-snapshot-remote-list></div>
   </section>
  </div>`;
 page.append(card);
 let busy=false, remoteConfigured=false, jobRunning=false, monitoring=false, creatingSnapshot=false;
 let pending='', remoteLocation='', remoteID='', scanning=false, scanSequence=0;
 const status=card.querySelector('[data-snapshot-status]'), transfer=card.querySelector('[data-snapshot-transfer]');
 const list=card.querySelector('[data-snapshot-list]'), remoteList=card.querySelector('[data-snapshot-remote-list]');
 const scanButton=card.querySelector('[data-snapshot-scan]'), scanStatus=card.querySelector('[data-snapshot-scan-status]');
 const createView=card.querySelector('[data-snapshot-view="create"]'), restoreView=card.querySelector('[data-snapshot-view="restore"]');
 const createButton=card.querySelector('[data-snapshot-create]');
 const creationProgress=document.createElement('div');
 creationProgress.className='snapshot-progress';
 creationProgress.hidden=true;
 creationProgress.innerHTML=`<progress max="100" aria-label="System snapshot creation" aria-describedby="snapshotCreationStatus"></progress><p id="snapshotCreationStatus" role="status"></p>`;
 createButton.after(creationProgress);
 const progressBar=creationProgress.querySelector('progress');
 const creationStatus=creationProgress.querySelector('p');
 const uploadForm=card.querySelector('[data-snapshot-upload]');
 const uploadInput=uploadForm.querySelector('input[type=file]');
 const uploadProgress=document.createElement('div');
 uploadProgress.className='snapshot-progress';
 uploadProgress.hidden=true;
 uploadProgress.innerHTML=`<progress max="100" aria-label="Snapshot ZIP upload" aria-describedby="snapshotUploadStatus"></progress><p><span id="snapshotUploadStatus" role="status"></span> <span data-snapshot-upload-percent aria-hidden="true"></span></p>`;
 uploadForm.append(uploadProgress);
 const uploadBar=uploadProgress.querySelector('progress');
 const uploadStatus=uploadProgress.querySelector('#snapshotUploadStatus');
 const uploadPercent=uploadProgress.querySelector('[data-snapshot-upload-percent]');

 function showCreationProgress(state,message){
  creationProgress.hidden=false;
  progressBar.hidden=state==='failed';
  if(state==='complete')progressBar.value=progressBar.max;
  else progressBar.removeAttribute('value');
  if(creationStatus.textContent!==message)creationStatus.textContent=message;
 }

 const config=document.createElement('section');
 config.className='snapshot-configuration';
 const maxRetention=10000;
 const retentionFields=['localRetention','remoteRetention'];
 config.innerHTML=`
  <form data-snapshot-settings>
   <h2>Snapshot Schedule</h2>
   <div class="snapshot-settings-grid snapshot-schedule">
    <label class="field"><span>Frequency</span><select name="frequency">
     <option value="">Disabled</option><option value="0 * * * *">Hourly</option>
     <option value="0 2 * * *">Daily at 02:00</option><option value="0 2 * * 0">Weekly on Sunday at 02:00</option>
     <option value="0 2 1 * *">Monthly on day 1 at 02:00</option><option value="custom">Custom schedule</option>
    </select></label>
    <label class="field"><span>Schedule (server time zone)</span><input name="cron" placeholder="0 2 * * *"></label>
    <label class="field"><span>Save automatic snapshots to</span><select name="scheduleStorage">${storageOptions}</select></label>
   </div>
   <label class="field" hidden><span>Automatic destination</span><select data-schedule-target></select></label>
   <p data-schedule-required hidden><a href="#system-snapshot/add-destination">Add a remote destination</a> before enabling remote snapshots.</p>
   <p>Remote-only runs need temporary local space for the full ZIP. LiteCP removes this copy only after verifying the uploaded file size.</p>
   <fieldset class="snapshot-retention">
    <legend>Snapshot retention</legend>
    <div class="snapshot-settings-grid">
     <label class="field"><span>Local snapshots to keep</span><input name="localRetention" type="number" inputmode="numeric" min="0" max="${maxRetention}" step="1" value="0" required aria-describedby="snapshotRetentionHelp"></label>
     <label class="field"><span>Remote snapshots to keep</span><input name="remoteRetention" type="number" inputmode="numeric" min="0" max="${maxRetention}" step="1" value="0" required aria-describedby="snapshotRetentionHelp"></label>
    </div>
    <p id="snapshotRetentionHelp"><strong>0 keeps all.</strong> After a successful scheduled run, LiteCP keeps the newest snapshots in each selected location and deletes older automatic snapshots there. Manual snapshots, recovery copies and snapshots created before this upgrade are excluded.</p>
   </fieldset>
   <div class="feature-actions"><button class="button button-primary" type="submit">Save snapshot settings</button></div>
   <p role="status" data-settings-status></p>
  </form>`;
 const scheduleView=card.querySelector('[data-snapshot-view="schedule"]');
 scheduleView.append(config);
 const historyView=card.querySelector('[data-snapshot-view="history"]');
 const historyTable=card.querySelector('[data-history-table]'),historyCount=card.querySelector('[data-history-count]');
 const historyType=card.querySelector('[data-history-type]'),historyState=card.querySelector('[data-history-state]');
 const refreshHistory=card.querySelector('[data-history-refresh]');
 let runs=[],historyRequest=0,historyLimit=0,historyLastRead=0;
 function remoteURL(id,size){
  return '/api/system-snapshots/remote?destinationID='+encodeURIComponent(id)+(size?'&size='+encodeURIComponent(size):'');
 }
 function snapshotActions(name,id='',size=0){
  const url=(id?remoteURL(id,size)+'&':'/api/system-snapshots?')+'download='+encodeURIComponent(name);
  return `<a class="button button-secondary" href="${esc(url)}" target="_blank" rel="noopener">Download</a>
   <button type="button" class="button button-secondary" data-snapshot-inspect="${esc(name)}" data-destination="${esc(id)}" data-size="${esc(String(size))}">Restore</button>`;
 }
 function historyActions(run){
  if(run.state!=='complete'&&run.state!=='warning')return '&mdash;';
  if(run.source==='local')return snapshotActions(run.name);
  if(run.source==='remote'&&run.destinationID)return snapshotActions(run.name,run.destinationID,run.size);
  return '<a href="#system-snapshot/restore">Check storage</a>';
 }
 const historyBar=card.querySelector('[data-snapshot-selection="history"]');
 const historyAll=historyBar.querySelector('[data-select-all]');
 const historyRemove=historyBar.querySelector('[data-delete-selected]');
 const historySelected=new Set();
 let historyChoices=new Map();
 // Preserve a selection across pagination and refresh only while the exact
 // same copies are eligible. Never expand a selection to a different target.
 function historyKey(run){
  if(!['complete','warning'].includes(run.state)||!run.size||(!run.deleteRemoteLocation&&run.source!=='local'))return '';
  return JSON.stringify([run.name,run.size,run.source,run.destinationID,run.deleteRemoteLocation]);
 }
 function syncHistorySelection(){
  const locked=busy||jobRunning||runs[0]?.state==='running'||refreshHistory.disabled;
  const total=historyChoices.size,n=historySelected.size;
  historyBar.hidden=!total;
  historyAll.checked=total>0&&n===total;
  historyAll.indeterminate=n>0&&n<total;
  historyAll.disabled=locked||!total;
  historyRemove.disabled=locked||!n;
  historyBar.querySelector('[data-selection-count]').textContent=`${n} of ${total} eligible runs selected across all filtered pages`;
  for(const box of historyTable.querySelectorAll('[data-history-pick]')){
   box.checked=historySelected.has(box.value);
   box.disabled=locked;
  }
  for(const button of historyTable.querySelectorAll('[data-history-delete]'))button.disabled=locked;
 }
 historyAll.onchange=()=>{
  historySelected.clear();
  if(historyAll.checked)for(const key of historyChoices.keys())historySelected.add(key);
  syncHistorySelection();
 };
 historyTable.onchange=e=>{
  const box=e.target.closest('[data-history-pick]');
  if(!box||!historyChoices.has(box.value))return;
  if(box.checked)historySelected.add(box.value);else historySelected.delete(box.value);
  syncHistorySelection();
 };
 historyTable.onclick=e=>{
  const button=e.target.closest('[data-history-delete]');
  if(button&&!button.disabled)return deleteHistory([button.dataset.historyDelete]);
 };
 historyRemove.onclick=()=>deleteHistory([...historySelected]);
 function deleteHistory(keys){
  if(busy||jobRunning||refreshHistory.disabled||runs[0]?.state==='running')return;
  const local=[],remote=[];
  for(const key of keys){
   const run=historyChoices.get(key);
   if(!run)return;
   if(run.deleteRemoteLocation&&run.destinationID)remote.push({key,run,id:run.destinationID,place:run.deleteRemoteLocation});
   if(run.source==='local')local.push({key,run,id:'',place:'Local server'});
  }
  if(!local.length&&!remote.length)return;
  return work(async()=>{
   let copies=remote.length?remote:local;
   if(local.length&&remote.length){
    const choice=await window.LiteCPDialogs.select('Choose which copies to delete. Unselected locations will be kept.',[
     {value:'',label:'Choose storage'},
     {value:'local',label:`Local only (${local.length})`},
     {value:'remote',label:`Remote only (${remote.length})`},
     {value:'both',label:`Local and remote (${local.length+remote.length})`}
    ],'',{title:'Delete snapshots',label:'Delete from',required:true,confirmText:'Review deletion',dismissOnNavigation:true});
    if(!choice)return;
    copies=choice==='local'?local:choice==='remote'?remote:[...remote,...local];
   }
   const places=new Map();
   for(const {place} of copies)places.set(place,(places.get(place)||0)+1);
   const totals=[...places].map(([place,n])=>`${place} (${n})`).join('\n');
   const names=[...new Set(copies.map(copy=>copy.run.name))];
   const preview=names.slice(0,8).join('\n')+(names.length>8?`\n... and ${names.length-8} more`:'');
   const label=copies.length===1?'1 ZIP':`${copies.length} ZIPs`;
   if(!await window.LiteCPDialogs.confirm(`Permanently delete ${label}?\n\n${totals}\n\n${preview}\n\nHistory records will be kept. Remote files are checked before deletion.`,
    {title:'Delete system snapshots',confirmText:'Delete '+label,danger:true,dismissOnNavigation:true}))return;
   const failed=[],warnings=[],retry=new Set();
   for(const [i,{key,run,id,place}] of copies.entries()){
    status.textContent=`Deleting ${i+1} of ${copies.length} from ${place}...`;
    const body={name:run.name,confirm:true,historySize:run.size};
    if(id)body.destinationID=id;
    try{
     const result=await cp.api('/api/system-snapshots'+(id?'/remote':''),{method:'DELETE',body});
     if(result?.warning)warnings.push(result.warning);
     historySelected.delete(key);
    }catch(error){
     retry.add(key);
     failed.push(`${run.name} (${place}) - ${error.message}`);
    }
   }
   for(const key of retry)historySelected.add(key);
   status.textContent=`Deleted ${copies.length-failed.length} of ${label}.`+
    (failed.length?` ${failed.length} failed. ${failed.slice(0,3).join(' / ')}`:'')+(warnings.length?' '+warnings[0]:'');
   await loadHistory();
  });
 }
 function renderHistory(){
  const states={running:'In progress',complete:'Completed',warning:'Warning',failed:'Failed'};
  const locations={local:'Local server','remote-only':'Remote only',remote:'Remote + local'};
  const filtered=runs.filter(run=>(!historyType.value||historyType.value===(run.automatic?'scheduled':'manual'))&&(!historyState.value||run.state===historyState.value));
  historyChoices=new Map(filtered.map(run=>[historyKey(run),run]).filter(([key])=>key));
  for(const key of historySelected)if(!historyChoices.has(key))historySelected.delete(key);
  historyCount.textContent=runs.length?`Showing ${filtered.length} of ${runs.length} runs. History keeps the latest ${historyLimit} finished runs.`:'No snapshot runs recorded yet. History starts with the first run after this update.';
  historyTable.innerHTML=filtered.length?`<table class="data-table"><thead><tr><th aria-label="Select snapshots"></th><th>Started</th><th>Run type</th><th>Snapshot</th><th>Requested storage</th><th>ZIP size</th><th>Status</th><th>Details</th><th>Actions</th></tr></thead>
   <tbody>${filtered.map(run=>{
    const key=historyKey(run);
    return `<tr>
    <td>${key?`<input type="checkbox" data-history-pick value="${esc(key)}" aria-label="Select snapshot ${esc(run.name)}">`:''}</td>
    <td>${esc(cp.formatDateTime(run.started,{year:'numeric'}))}</td>
    <td>${run.automatic?'Scheduled':'Manual'}</td>
    <td>${esc(run.name||'—')}</td>
    <td>${esc(locations[run.storage]||'Unknown')}${run.destination?'<br><small>'+esc(run.destination)+'</small>':''}</td>
    <td>${run.size>0?(run.size/1048576).toFixed(1)+' MB':'—'}</td>
    <td><strong>${esc(states[run.state]||'Unknown')}</strong></td>
    <td>${esc(run.detail||'')}${run.remoteRemoved?'<br><small>Remote copy deleted</small>':''}</td>
    <td><div class="snapshot-actions">${historyActions(run)}${key?`<button type="button" class="button button-secondary danger" data-history-delete="${esc(key)}" aria-label="Delete snapshot ${esc(run.name)}">Delete</button>`:''}</div></td>
   </tr>`;}).join('')}</tbody></table>`:'';
  syncSnapshotControls();
 }
 async function loadHistory(){
  const request=++historyRequest;
  refreshHistory.disabled=true;
  syncHistorySelection();
  try{
   const result=await cp.api('/api/system-snapshots/settings?history=1');
   if(request!==historyRequest||historyView.hidden)return;
   historyLastRead=Date.now();
   const next=result.items||[];
   if(historyLimit!==result.limit||JSON.stringify(runs)!==JSON.stringify(next)){
    runs=next;
    historyLimit=result.limit;
    renderHistory();
   }
  }catch(error){
   if(request===historyRequest&&!historyView.hidden){
    historyLimit=0;
    runs=[];
    historyChoices.clear();historySelected.clear();
    historyTable.innerHTML='';
    historyCount.textContent='Cannot load snapshot history. Refresh to try again.';
   }
  }finally{if(request===historyRequest){refreshHistory.disabled=busy;syncHistorySelection();}}
 }
 historyType.onchange=historyState.onchange=()=>{historySelected.clear();renderHistory();};
 refreshHistory.onclick=loadHistory;
 const settings=config.querySelector('form'), fields=settings.elements;
 const settingsStatus=config.querySelector('[data-settings-status]');
 const storage=card.querySelector('[data-snapshot-storage]'), remoteRequired=card.querySelector('[data-snapshot-remote-required]');
 const targetForm=card.querySelector('[data-target-form]'), targetList=card.querySelector('[data-target-list]');
 const manualTarget=card.querySelector('[data-manual-target]'), restoreTarget=card.querySelector('[data-restore-target]');
 const scheduleTarget=config.querySelector('[data-schedule-target]'), scheduleRequired=config.querySelector('[data-schedule-required]');
 const destinationFields=['name','protocol','host','port','username','remotePath','hostKeySha256'];
 let settingsLoaded=false, settingsVersion=0, lastScheduledRun='', targets=[], editingID='', nextEdit=null;
 const targetLocation=d=>d.protocol.toUpperCase()+' · '+(d.host.includes(':')?'['+d.host+']':d.host)+':'+d.port+d.remotePath;
 const targetLabel=d=>d.name+' · '+targetLocation(d);
 function showTargets(c){
  targets=c.destinations||[];
  const options=targets.map(d=>`<option value="${esc(d.id)}">${esc(targetLabel(d))}</option>`).join('');
  for(const select of [manualTarget,scheduleTarget,restoreTarget]){
   const selected=select.value;
   select.innerHTML=options||'<option value="">No snapshot destinations</option>';
   select.value=select!==scheduleTarget&&targets.some(d=>d.id===selected)?selected:c.destination?.id||'';
  }
  targetList.innerHTML=targets.length?targets.map(d=>`
   <div class="snapshot-row">
    <div class="snapshot-detail"><strong>${esc(d.name)}</strong>${c.enabled&&c.scheduleStorage!=='local'&&d.id===c.destination.id?' · Automatic snapshots':''}
     <div>${esc(d.protocol.toUpperCase())} · ${esc(d.username)}@${esc(d.host)}:${d.port} · ${esc(d.remotePath)}</div>
    </div>
    <div class="snapshot-actions">
     <button class="button button-secondary" data-target-action="test" data-id="${esc(d.id)}">Test connection</button>
     <button class="button button-secondary" data-target-action="edit" data-id="${esc(d.id)}">Edit</button>
     <button class="button button-danger" data-target-action="delete" data-id="${esc(d.id)}">Delete</button>
    </div>
   </div>`).join(''):'<p>No remote destinations for system snapshots yet.</p>';
 }
 function openTargetForm(d){
  targetForm.reset();
  editingID=d?.id||'';
  targetForm.querySelector('[data-target-heading]').textContent=d?'Edit Remote Destination':'Add Remote Destination';
  const inputs=targetForm.elements;
  if(d)for(const key of destinationFields)inputs[key].value=String(d[key]??'');
  inputs.password.value='';
  inputs.password.required=!d;
  inputs.password.placeholder=d?'Leave blank to keep the saved password':'';
 }
 targetForm.elements.protocol.onchange=()=>{
  const inputs=targetForm.elements;
  inputs.port.value=inputs.protocol.value==='sftp'?'22':'21';
  inputs.hostKeySha256.value='';
 };
 const saveTarget=body=>cp.api('/api/system-snapshots/settings',{method:'POST',body});
 targetForm.onsubmit=e=>{
  e.preventDefault();
  if(!settingsLoaded||pending||jobRunning)return;
  return work(async()=>{
   const inputs=targetForm.elements;
   const destination=Object.fromEntries(destinationFields.map(key=>[key,inputs[key].value.trim()]));
   destination.port=Number(destination.port);
   if(destination.protocol!=='sftp')destination.hostKeySha256='';
   await saveTarget({action:editingID?'edit':'add',destinationID:editingID,destination,password:inputs.password.value});
   openTargetForm(null);
   await loadSettings();
   status.textContent='Snapshot destination saved. Select it for manual snapshots, scheduled snapshots or restores.';
  });
 };
 targetList.onclick=e=>{
  const button=e.target.closest('[data-target-action]');
  if(!button||button.disabled)return;
  const {targetAction:action,id}=button.dataset, d=targets.find(t=>t.id===id);
  if(!d)return;
  if(action==='edit'){
   nextEdit=d;
   location.hash='#system-snapshot/add-destination';
   return;
  }
  return work(async()=>{
   if(action==='delete'&&!await window.LiteCPDialogs.confirm('Remove '+d.name+' from snapshot destinations? Remote ZIPs will stay on the server.',{title:'Remove snapshot destination',confirmText:'Delete',danger:true,dismissOnNavigation:true}))return;
   status.textContent=action==='test'?'Checking the remote folder and creating missing directories…':'Removing destination…';
   await saveTarget({action,destinationID:id});
   if(action==='delete')await loadSettings();
   status.textContent=action==='test'?'Connected to '+d.name+'. The remote folder is accessible.':'Snapshot destination removed. Remote ZIPs were kept.';
  });
 };
 function syncSnapshotControls(){
  const needsDestination=storage.value!=='local'&&!manualTarget.value;
  const locked=busy||jobRunning||(historyView.hidden?!!pending:runs[0]?.state==='running');
  createButton.disabled=locked||needsDestination;
  remoteRequired.hidden=!needsDestination;
  manualTarget.closest('label').hidden=storage.value==='local';
  scheduleTarget.closest('label').hidden=fields.scheduleStorage.value==='local';
  scheduleRequired.hidden=fields.scheduleStorage.value==='local'||!!scheduleTarget.value;
  for(const select of [manualTarget,scheduleTarget,restoreTarget])select.disabled=locked||!targets.length;
  targetForm.querySelector('[type=submit]').disabled=locked||!settingsLoaded;
  for(const button of targetList.querySelectorAll('button'))button.disabled=locked;
  scanButton.disabled=busy||scanning||!remoteConfigured;
  card.querySelector('[data-snapshot-refresh]').disabled=busy;
  uploadForm.querySelector('button').disabled=busy;
  settings.querySelector('[type=submit]').disabled=locked||!settingsLoaded||(!scheduleRequired.hidden&&!!fields.frequency.value);
  fields.cron.disabled=!fields.frequency.value;
  fields.cron.required=!!fields.frequency.value;
  fields.localRetention.disabled=fields.scheduleStorage.value==='remote-only';
  fields.remoteRetention.disabled=fields.scheduleStorage.value==='local';
  for(const control of card.querySelectorAll('[data-snapshot-delete],[data-snapshot-inspect]'))control.disabled=locked||(scanning&&remoteList.contains(control));
  historyType.disabled=historyState.disabled=busy;
  refreshHistory.disabled=busy;
  syncHistorySelection();
  localSelection.sync();
  remoteSelection.sync();
 }
 async function loadSettings(populate=true){
  const version=++settingsVersion;
  const c=await cp.api('/api/system-snapshots/settings');
  if(version!==settingsVersion)return;
  if(populate)showTargets(c);
  const d=targets.find(t=>t.id===restoreTarget.value);
  remoteConfigured=!!d?.host;
  const nextLocation=remoteConfigured?targetLocation(d):'';
  if(remoteLocation!==nextLocation)clearRemote();
  remoteLocation=nextLocation;
  card.querySelector('[data-snapshot-remote-path]').textContent=remoteLocation||'Add a snapshot remote destination to see remote ZIPs.';
  const scheduled=lastScheduledRun&&lastScheduledRun!==c.lastRun;
  lastScheduledRun=c.lastRun||'';
  const finished=pending&&!c.pending;
  pending=c.pending||'';
  if(populate){
    fields.cron.value=c.cron||'';
    fields.frequency.value=c.enabled?([...fields.frequency.options].some(o=>o.value===c.cron)?c.cron:'custom'):'';
    fields.scheduleStorage.value=c.scheduleStorage||(remoteConfigured?'remote':'local');
    for(const name of retentionFields){
     fields[name].defaultValue=String(c[name]??0);
     fields[name].value=fields[name].defaultValue;
    }
   settingsLoaded=true;
  }
  transfer.textContent=c.uploadStatus||'';
  if(finished&&creatingSnapshot&&!jobRunning)creationProgress.hidden=true;
  syncSnapshotControls();
  if(finished&&!populate&&!monitoring&&!restoreView.hidden&&!busy)await refreshSnapshotFiles();
  return scheduled;
 }
 storage.onchange=syncSnapshotControls;
 fields.scheduleStorage.onchange=syncSnapshotControls;
 restoreTarget.onchange=()=>{
  clearRemote();
  const d=targets.find(t=>t.id===restoreTarget.value);
  if(!d)return;
  remoteLocation=targetLocation(d);
  card.querySelector('[data-snapshot-remote-path]').textContent=remoteLocation;
  return scanRemote();
 };
 fields.frequency.onchange=()=>{
  if(fields.frequency.value!=='custom')fields.cron.value=fields.frequency.value;
  syncSnapshotControls();
 };
 fields.cron.oninput=()=>{fields.frequency.value='custom';};
 settings.oninput=()=>{settingsStatus.textContent='';};
 settings.onsubmit=e=>{
  e.preventDefault();
  if(!settingsLoaded||pending||jobRunning)return;
  return work(async()=>{
   if(fields.scheduleStorage.value!=='local'&&fields.frequency.value&&!scheduleTarget.value)return;
   const body={action:'schedule',destinationID:fields.scheduleStorage.value==='local'?'':scheduleTarget.value,enabled:!!fields.frequency.value,cron:fields.cron.value.trim(),scheduleStorage:fields.scheduleStorage.value};
   for(const name of retentionFields){
    const input=fields[name], count=Number(input.value);
    if(input.value.trim()&&Number.isInteger(count)&&count>=0&&count<=maxRetention)body[name]=count;
    else if(input.disabled)body[name]=Number(input.defaultValue);
    else{
     settingsStatus.textContent='Enter a whole number from 0 to 10,000 for snapshot retention.';
     return;
    }
   }
   await cp.api('/api/system-snapshots/settings',{method:'POST',body});
   clearRemote();
   await loadSettings();
   settingsStatus.textContent='Snapshot settings saved.';
  });
 };

 // Each list owns its selection, including rows hidden by pagination.
 function selection(scope,container){
  const remote=scope==='remote';
  const bar=card.querySelector(`[data-snapshot-selection="${scope}"]`);
  const all=bar.querySelector('[data-select-all]'), count=bar.querySelector('[data-selection-count]');
  const remove=bar.querySelector('[data-delete-selected]');
  const selected=new Set();
  let names=[];
  function sync(){
   const locked=busy||jobRunning||!!pending||(remote&&scanning);
   bar.hidden=!names.length;
   all.disabled=locked;
   all.checked=names.length>0&&selected.size===names.length;
   all.indeterminate=selected.size>0&&selected.size<names.length;
   remove.disabled=locked||!selected.size;
   const message=`${selected.size} of ${names.length} selected across all pages`;
   if(count.textContent!==message)count.textContent=message;
   for(const box of container.querySelectorAll('[data-snapshot-pick]')){
    box.checked=selected.has(box.value);
    box.disabled=locked;
   }
  }
  function reset(items){
   names=items;
   const available=new Set(items);
   for(const name of selected)if(!available.has(name))selected.delete(name);
   sync();
  }
  all.onchange=()=>{
   selected.clear();
   if(all.checked)for(const name of names)selected.add(name);
   sync();
  };
  container.onchange=e=>{
   const box=e.target.closest('[data-snapshot-pick]');
   if(!box||!names.includes(box.value))return;
   if(box.checked)selected.add(box.value);else selected.delete(box.value);
   sync();
  };
  function deleteSnapshots(files){
   if(!files.length||jobRunning||pending||busy||(remote&&(!remoteID||scanning)))return;
   const destinationID=remoteID;
   const place=remote?`remote storage (${remoteLocation})`:'local storage';
   const detail=files.length===1?`the ${scope} snapshot “${files[0]}”`:`${files.length} ${scope} snapshots`;
   const preview=files.length===1?'':`\n\n${files.slice(0,8).join('\n')}${files.length>8?`\n… and ${files.length-8} more`:''}`;
   return work(async()=>{
    const confirmed=await window.LiteCPDialogs.confirm(`Permanently delete ${detail} from ${place}? Copies in other locations will be kept.${preview}`,{
     title:'Delete system snapshots',confirmText:files.length===1?'Delete snapshot':`Delete ${files.length} snapshots`,danger:true,dismissOnNavigation:true
    });
    if(!confirmed)return;
    const failed=[], removed=new Set();
    for(const [index,name] of files.entries()){
     status.textContent=`Deleting ${index+1} of ${files.length} from ${place}…`;
     count.textContent=status.textContent;
     try{
      const body={name,confirm:true};
      if(remote)body.destinationID=destinationID;
      await cp.api('/api/system-snapshots'+(remote?'/remote':''),{method:'DELETE',body});
      selected.delete(name);
      removed.add(name);
     }catch(error){
      failed.push(`${name} — ${error.message}`);
      selected.add(name);
     }
    }
    const done=removed.size;
    for(const box of container.querySelectorAll('[data-snapshot-pick]'))if(removed.has(box.value))box.closest('.snapshot-row').remove();
    reset(names.filter(name=>!removed.has(name)));
    status.textContent=failed.length?`Deleted ${done} of ${files.length} from ${place}. ${failed.length} failed. ${failed.slice(0,3).join(' · ')}`:
     `Deleted ${done===1?files[0]:done+' snapshots'} from ${place}.`;
    try{await (remote?scanRemote():refreshLocalSnapshots());}
    catch(error){status.textContent+=' Could not refresh the list. Use Refresh files to try again.';cp.handleError(error);}
   });
  }
  remove.onclick=()=>deleteSnapshots([...selected]);
  container.onclick=e=>{
   const button=e.target.closest('[data-snapshot-delete]');
   if(button&&names.includes(button.dataset.snapshotDelete))return deleteSnapshots([button.dataset.snapshotDelete]);
  };
  return {sync,reset};
 }
 const localSelection=selection('local',list), remoteSelection=selection('remote',remoteList);
 function checkbox(scope,name){
  return `<input type="checkbox" data-snapshot-pick value="${esc(name)}" aria-label="Select ${scope} snapshot ${esc(name)}">`;
 }
 function deleteButton(scope,name){
  return `<button type="button" class="button button-secondary danger" data-snapshot-delete="${esc(name)}" aria-label="Delete ${scope} snapshot ${esc(name)}">Delete</button>`;
 }
 function clearRemote(){
  scanSequence++;
  scanning=false;
  remoteID='';
  remoteList.innerHTML='';
  scanStatus.textContent='';
  remoteSelection.reset([]);
 }
 async function scanRemote(){
  const request=++scanSequence;
  scanning=true;
  scanStatus.textContent='Scanning remote storage…';
  syncSnapshotControls();
  try{
   const result=await cp.api('/api/system-snapshots/remote?destinationID='+encodeURIComponent(restoreTarget.value));
   if(request!==scanSequence)return;
   if(result.destinationID!==restoreTarget.value)throw new Error('The snapshot destination changed. Refresh destinations and scan again.');
   if(remoteID!==result.destinationID)remoteSelection.reset([]);
   remoteID=result.destinationID;
   if(result.location){
    remoteLocation=result.location;
    card.querySelector('[data-snapshot-remote-path]').textContent=remoteLocation;
   }
   const deletable=new Set(remoteID?result.deletable:[]);
   remoteList.innerHTML=result.items.length?result.items.map(name=>`
    <div class="snapshot-row">
     ${deletable.has(name)?checkbox('remote',name):''}<strong>${esc(name)}</strong>
     <div class="snapshot-actions">
      ${snapshotActions(name,remoteID)}
      ${deletable.has(name)?deleteButton('remote',name):''}
     </div>
    </div>`).join(''):'<p>No ZIP snapshots found in the configured remote folder.</p>';
   remoteSelection.reset(result.items.filter(name=>deletable.has(name)));
   scanStatus.textContent=result.items.some(name=>!deletable.has(name))?'Only LiteCP system snapshot archives can be deleted from remote storage.':'';
  }catch(e){
   if(request!==scanSequence)return;
   clearRemote();
   scanStatus.textContent=e.message;
  }finally{
   if(request===scanSequence)scanning=false;
   syncSnapshotControls();
  }
 }
 scanButton.onclick=()=>{if(!scanButton.disabled)return scanRemote();};
 function updateSnapshotJob(job){
  jobRunning=job.state==='queued'||job.state==='running';
  syncSnapshotControls();
  if(jobRunning&&job.action==='create'&&!creatingSnapshot){
   creatingSnapshot=true;
   status.textContent='';
  }
  if(job.action==='restore'||job.state==='idle'){
   creatingSnapshot=false;
   creationProgress.hidden=true;
  }
  if(creatingSnapshot){
   if(job.state==='queued')showCreationProgress('queued','System snapshot queued.');
   if(job.state==='running')showCreationProgress('running',job.message||'Creating system snapshot. This continues in the background.');
   if(job.state==='complete')showCreationProgress(pending?'running':'complete',pending?'Snapshot ZIP created. Finishing storage and retention checks.':'System snapshot created.');
   if(job.state==='failed')showCreationProgress('failed',job.error||'Snapshot creation failed. Review the server log.');
   return;
  }
  if(jobRunning)status.textContent='System snapshot '+(job.action||'operation')+' in progress. This continues in the background.';
  else if(job.state==='failed')status.textContent=job.error||'Snapshot failed. Review the server log.';
  else if(job.state==='complete'&&job.action==='restore')status.textContent='System snapshot restored. Sign in again.';
 }
 function snapshotCreatedAt(value){
  if(!Number.isFinite(Date.parse(value)))return '<span>Creation time unavailable</span>';
  return `<span>Created <time datetime="${esc(value)}">${esc(cp.formatDateTime(value,{year:'numeric'}))}</time></span>`;
 }

 async function refreshLocalSnapshots(){
  const result=await cp.api('/api/system-snapshots');
  list.innerHTML=result.items.length?result.items.map(x=>`
   <div class="snapshot-row">
    ${checkbox('local',x.name)}
    <div class="snapshot-detail"><strong>${esc(x.name)}</strong>
     <div>${snapshotCreatedAt(x.createdAt)} · ${(x.size/1048576).toFixed(1)} MB</div>
    </div>
    <div class="snapshot-actions">
     <a class="button button-secondary" href="/api/system-snapshots?download=${encodeURIComponent(x.name)}">Download</a>
     <button class="button button-secondary" data-snapshot-inspect="${esc(x.name)}">Inspect & restore</button>
     ${deleteButton('local',x.name)}
    </div>
   </div>`).join(''):'<p>No system snapshots yet.</p>';
  localSelection.reset(result.items.map(item=>item.name));
  syncSnapshotControls();
 }
 async function refreshSnapshotFiles(){
  if(remoteConfigured)scanRemote();
  await refreshLocalSnapshots();
 }
 async function refresh(){
  if(!historyView.hidden)return loadHistory();
  if(!monitoring){
   updateSnapshotJob(await cp.api('/api/system-snapshots?status=1'));
   if(jobRunning)monitor();
  }
  await loadSettings();
  if(!restoreView.hidden)await refreshSnapshotFiles();
 }
 let refreshQueued=false;
 async function work(fn){
  if(busy)return;
  settingsVersion++;
  busy=true;
  syncSnapshotControls();
  try{await fn();}
  catch(e){status.textContent=e.message;cp.handleError(e);}
  finally{
   busy=false;
   syncSnapshotControls();
   if(refreshQueued){refreshQueued=false;if(snapshotView())work(refresh);}
  }
 }
 createButton.onclick=()=>work(async()=>{
  const storage=card.querySelector('[data-snapshot-storage]').value;
  status.textContent='';
  creatingSnapshot=true;
  showCreationProgress('queued','Requesting system snapshot…');
  try{
   const result=await cp.api('/api/system-snapshots',{method:'POST',body:{storage,destinationID:storage==='local'?'':manualTarget.value}});
   pending=result.name;
   transfer.textContent='';
  }catch(error){
   creatingSnapshot=false;
   showCreationProgress('failed',error.message);
   cp.handleError(error);
   return;
  }
  updateSnapshotJob({state:'queued',action:'create'});
  monitor();
 });
 card.querySelector('[data-snapshot-refresh]').onclick=()=>work(refresh);
 function setUploadPercent(percent){
  if(percent===null)uploadBar.removeAttribute('value');
  else uploadBar.value=percent;
  uploadPercent.textContent=percent===null?'':`${percent}%`;
 }
 function uploadSnapshot(file){
  const data=new FormData();
  data.append('snapshot',file);
  return new Promise((resolve,reject)=>{
   const xhr=new XMLHttpRequest();
   xhr.upload.onprogress=event=>{
    if(event.lengthComputable&&event.total>0)setUploadPercent(Math.min(100,Math.floor(event.loaded/event.total*100)));
   };
   xhr.upload.onload=()=>{
    setUploadPercent(100);
    uploadStatus.textContent='Upload sent. Waiting for the server to save the snapshot…';
   };
   xhr.onerror=()=>reject(new Error('The snapshot upload connection was interrupted.'));
   xhr.onabort=()=>reject(new Error('Snapshot upload cancelled.'));
   xhr.onload=()=>{
    if(xhr.status<200||xhr.status>=300){
     reject(new Error(xhr.response?.error||`Snapshot upload failed (HTTP ${xhr.status}).`));
    }else if(!xhr.response?.name){
     reject(new Error('Could not confirm that the server saved the snapshot.'));
    }else{
     resolve();
    }
   };
   xhr.open('POST','/api/system-snapshots/upload');
   xhr.responseType='json';
   xhr.send(data);
  });
 }
 uploadForm.onsubmit=event=>{
  event.preventDefault();
  return work(async()=>{
   const file=uploadInput.files[0];
   if(!file)return;
   uploadProgress.hidden=false;
   uploadBar.hidden=false;
   setUploadPercent(null);
   uploadStatus.textContent='Uploading snapshot ZIP…';
   uploadInput.disabled=true;
   try{
    await uploadSnapshot(file);
   }catch(error){
    uploadBar.hidden=true;
    setUploadPercent(null);
    uploadStatus.textContent=error.message;
    cp.handleError(error);
    return;
   }finally{
    uploadInput.disabled=false;
   }
   uploadInput.value='';
   setUploadPercent(100);
   uploadStatus.textContent='Snapshot uploaded. Choose Inspect & restore to continue.';
   try{await refreshLocalSnapshots();}
   catch(error){uploadStatus.textContent='Snapshot uploaded. Use Refresh files to update the list.';cp.handleError(error);}
  });
 };
 card.onclick=e=>{
  const button=e.target.closest('[data-snapshot-inspect]');
  if(!button||button.disabled)return;
  return work(async()=>{
   const {snapshotInspect:original,destination,size}=button.dataset;
   let name=original,preview;
   if(destination){
    status.textContent='Retrieving and validating remote snapshot...';
    const retrieved=await cp.api(remoteURL(destination,Number(size)),{method:'POST',body:{name:original}});
    if(!retrieved.name)throw new Error('Could not retrieve the selected snapshot.');
    name=retrieved.name;
    preview=retrieved.preview;
    if(!restoreView.hidden)await refreshLocalSnapshots();
   }
   status.textContent='Validating snapshot...';
   if(!preview)preview=await cp.api('/api/system-snapshots/inspect',{method:'POST',body:{name}});
   const confirmation=await window.LiteCPDialogs.prompt(`Replace this server's managed LiteCP data with ${original}? Includes ${preview.sites} websites, ${preview.databases} databases and ${preview.mailboxes} mailboxes. Administrator credentials will change to those in the snapshot.`,'',{title:'Restore entire LiteCP',label:'Type RESTORE ENTIRE LITECP',required:true,confirmText:'Restore snapshot'});
   if(confirmation!=='RESTORE ENTIRE LITECP'){
    status.textContent=destination?'Restore cancelled. The validated ZIP remains in Local snapshots as '+name+'.':'Restore cancelled.';
    return;
   }
   const result=await cp.api('/api/system-snapshots/restore',{method:'POST',body:{name,confirmation}});
   updateSnapshotJob({state:'queued',action:'restore'});
   status.textContent=result.message;
   monitor();
  });
 };
 async function monitor(){
  if(monitoring)return;
  monitoring=true;
  try{
   for(let i=0;i<1200;i++){
    await new Promise(resolve=>setTimeout(resolve,3000));
    let job;
    try{job=await cp.api('/api/system-snapshots?status=1');}
    catch{
     const message='Waiting for LiteCP to reconnect…';
     if(creatingSnapshot)showCreationProgress('running',message);
     else status.textContent=message;
     continue;
    }
    updateSnapshotJob(job);
    if(jobRunning)continue;
    if(job.state==='complete'){
     await loadSettings(false);
     if(!restoreView.hidden)await refreshSnapshotFiles();
    }
    return;
   }
   const message='Snapshot status polling timed out. Use Refresh files to check again.';
   if(creatingSnapshot)showCreationProgress('running',message);
   else status.textContent=message;
  }catch(error){cp.handleError(error);}finally{monitoring=false;}
 }

 function snapshotView(){
  if(cp.state&&(!cp.state()||cp.state().accessRole))return '';
  for(const view of ['restore','add-destination','destinations','schedule','history'])if(location.hash==='#system-snapshot/'+view)return view;
  return ['#system-snapshot/create','#backups/system-snapshot'].includes(location.hash)?'create':'';
 }
 let currentView='';
 function openView(){
  const view=snapshotView();
  if(view===currentView)return;
  currentView=view;
  if(view!=='restore'){
   clearRemote();
   localSelection.reset([]);
  }
  targetForm.elements.password.value='';
  scheduleView.hidden=view!=='schedule';
  historyView.hidden=view!=='history';
  if(historyView.hidden)historySelected.clear();
  transfer.hidden=view==='history';
  if(!view)return;
  card.querySelector('[data-snapshot-view="add-destination"]').hidden=view!=='add-destination';
  card.querySelector('[data-snapshot-view="destinations"]').hidden=view!=='destinations';
  if(view==='add-destination')openTargetForm(nextEdit);
  nextEdit=null;
  createView.hidden=view!=='create';
  restoreView.hidden=view!=='restore';
  for(const tab of card.querySelectorAll('[data-snapshot-tab]')){
   const active=tab.dataset.snapshotTab===view;
   tab.classList.toggle('button-primary',active);
   tab.classList.toggle('button-secondary',!active);
   if(active)tab.setAttribute('aria-current','page');else tab.removeAttribute('aria-current');
  }
  if(!busy){
   status.textContent='';
   settingsStatus.textContent='';
   work(refresh);
  }else refreshQueued=true;
 }
 setInterval(async()=>{
  if(!snapshotView()||busy)return;
  if(!historyView.hidden){
   if(!document.hidden&&!refreshHistory.disabled&&(runs[0]?.state==='running'||Date.now()-historyLastRead>=30000))await loadHistory();
   return;
  }
  if(monitoring)return;
  try{
   const scheduled=await loadSettings(false);
   if((!pending&&!scheduled)||busy||monitoring)return;
   const job=await cp.api('/api/system-snapshots?status=1');
   if(busy||monitoring||!snapshotView())return;
   if(job.state==='queued'||job.state==='running'){updateSnapshotJob(job);monitor();}
   else if(scheduled){
    updateSnapshotJob(job);
    if(!restoreView.hidden)await refreshSnapshotFiles();
   }
  }catch{/* Retry on the next poll without overwriting form edits. */}
 },5000);
 const previousNavigate=window.LiteCPFeatures.navigate;
 window.LiteCPFeatures.navigate=id=>{previousNavigate?.(id);openView();};
 window.addEventListener('hashchange',openView);
 openView();
})();
