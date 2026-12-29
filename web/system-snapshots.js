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
  </nav>
  <div class="settings-body">
   <p role="status" data-snapshot-status></p>
   <p role="status" data-snapshot-transfer></p>
   <section data-snapshot-view="create">
    <h2>Create now</h2>
    <p>Back up LiteCP settings, websites, databases, mail and managed configuration in one ZIP while services stay running.</p>
    <div class="snapshot-inline">
     <label class="field"><span>Save snapshot to</span><select data-snapshot-storage>${storageOptions}</select></label>
     <button class="button button-primary" data-snapshot-create>Create system snapshot</button>
    </div>
    <p data-snapshot-remote-required hidden role="status">Choose a saved destination or enter remote storage details below before creating a remote snapshot.</p>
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
    <p data-snapshot-remote-path></p>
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
   <h3>Automatic snapshots</h3>
   <div class="snapshot-settings-grid snapshot-schedule">
    <label class="field"><span>Frequency</span><select name="frequency">
     <option value="">Disabled</option><option value="0 * * * *">Hourly</option>
     <option value="0 2 * * *">Daily at 02:00</option><option value="0 2 * * 0">Weekly on Sunday at 02:00</option>
     <option value="0 2 1 * *">Monthly on day 1 at 02:00</option><option value="custom">Custom schedule</option>
    </select></label>
    <label class="field"><span>Schedule (server time zone)</span><input name="cron" placeholder="0 2 * * *"></label>
    <label class="field"><span>Save automatic snapshots to</span><select name="scheduleStorage">${storageOptions}</select></label>
   </div>
   <p>Remote-only runs need temporary local space for the full ZIP. LiteCP removes this copy only after verifying the uploaded file size.</p>
   <fieldset class="snapshot-retention">
    <legend>Snapshot retention</legend>
    <div class="snapshot-settings-grid">
     <label class="field"><span>Local snapshots to keep</span><input name="localRetention" type="number" inputmode="numeric" min="0" max="${maxRetention}" step="1" value="0" required aria-describedby="snapshotRetentionHelp"></label>
     <label class="field"><span>Remote snapshots to keep</span><input name="remoteRetention" type="number" inputmode="numeric" min="0" max="${maxRetention}" step="1" value="0" required aria-describedby="snapshotRetentionHelp"></label>
    </div>
    <p id="snapshotRetentionHelp"><strong>0 keeps all.</strong> After a successful scheduled run, LiteCP keeps the newest snapshots in each selected location and deletes older automatic snapshots there. Manual snapshots, recovery copies and snapshots created before this upgrade are excluded.</p>
   </fieldset>
   <h3>Snapshot remote storage</h3>
   <p>Stored separately from website backups. Leave Host empty if you only need local storage. A blank SFTP fingerprint trusts the first detected key. Later key changes are rejected.</p>
   <div data-snapshot-saved-picker hidden>
    <div class="snapshot-inline">
     <label class="field"><span>Saved backup destination</span><select data-snapshot-saved-destination><option value="">Select a destination</option></select></label>
     <button type="button" class="button button-secondary" data-snapshot-use-saved>Use for snapshots</button>
    </div>
   </div>
   <div class="snapshot-settings-grid">
    <label class="field"><span>Name</span><input name="name" value="Snapshot storage"></label>
    <label class="field"><span>Protocol</span><select name="protocol"><option value="sftp">SFTP</option><option value="ftps">FTPS</option><option value="ftp">FTP (unencrypted)</option></select></label>
    <label class="field"><span>Host</span><input name="host" placeholder="backup.example.com"></label>
    <label class="field"><span>Port</span><input name="port" type="number" min="1" max="65535" value="22" required></label>
    <label class="field"><span>Username</span><input name="username" autocomplete="off"></label>
    <label class="field"><span>Password</span><input name="password" type="password" autocomplete="new-password" placeholder="Leave blank to keep saved password"></label>
    <label class="field"><span>Remote folder</span><input name="remotePath" value="/litecp-system-snapshots"></label>
    <label class="field"><span>SFTP host-key fingerprint (optional)</span><input name="hostKeySha256" placeholder="Leave blank to detect automatically"></label>
   </div>
   <div class="feature-actions"><button class="button button-primary" type="submit">Save snapshot settings</button></div>
   <p role="status" data-settings-status></p>
  </form>`;
 createView.append(config);
 const settings=config.querySelector('form'), fields=settings.elements;
 const settingsStatus=config.querySelector('[data-settings-status]');
 const storage=card.querySelector('[data-snapshot-storage]'), remoteRequired=card.querySelector('[data-snapshot-remote-required]');
 const savedPicker=card.querySelector('[data-snapshot-saved-picker]'), savedDestination=card.querySelector('[data-snapshot-saved-destination]');
 const useSaved=card.querySelector('[data-snapshot-use-saved]');
 const destinationFields=['name','protocol','host','port','username','remotePath','hostKeySha256'];
 let hasSavedDestinations=false, settingsLoaded=false, settingsVersion=0, lastScheduledRun='';
 function syncSnapshotControls(){
  const needsDestination=storage.value!=='local'&&!remoteConfigured;
  const locked=busy||jobRunning||!!pending;
  createButton.disabled=locked||needsDestination;
  remoteRequired.hidden=!needsDestination;
  savedPicker.hidden=!hasSavedDestinations||remoteConfigured||(!needsDestination&&fields.scheduleStorage.value==='local');
  scanButton.disabled=busy||scanning||!remoteConfigured;
  card.querySelector('[data-snapshot-refresh]').disabled=busy;
  uploadForm.querySelector('button').disabled=busy;
  useSaved.disabled=locked||!savedDestination.value;
  settings.querySelector('[type=submit]').disabled=locked||!settingsLoaded;
  fields.cron.disabled=!fields.frequency.value;
  fields.cron.required=!!fields.frequency.value;
  fields.localRetention.disabled=fields.scheduleStorage.value==='remote-only';
  fields.remoteRetention.disabled=fields.scheduleStorage.value==='local';
  for(const control of card.querySelectorAll('[data-snapshot-delete],[data-snapshot-inspect],[data-snapshot-fetch]'))control.disabled=locked||(scanning&&remoteList.contains(control));
  localSelection.sync();
  remoteSelection.sync();
 }
 async function loadSettings(populate=true,keepSchedule=false){
  const version=++settingsVersion;
  const c=await cp.api('/api/system-snapshots/settings');
  if(version!==settingsVersion)return;
  remoteConfigured=!!c.destination?.host;
  const d=c.destination;
  const host=remoteConfigured&&d.host.includes(':')?'['+d.host+']':d?.host;
  const nextLocation=remoteConfigured?`${(d.protocol||'sftp').toUpperCase()} · ${host}:${d.port}${d.remotePath}`:'';
  if(remoteLocation!==nextLocation)clearRemote();
  remoteLocation=nextLocation;
  card.querySelector('[data-snapshot-remote-path]').textContent=remoteLocation||'Configure remote storage under Create system snapshot to see remote ZIPs.';
  const scheduled=lastScheduledRun&&lastScheduledRun!==c.lastRun;
  lastScheduledRun=c.lastRun||'';
  const finished=pending&&!c.pending;
  pending=c.pending||'';
  if(populate){
   const choices=c.savedDestinations||[];
   hasSavedDestinations=choices.length>0;
   const selected=savedDestination.value;
   savedDestination.innerHTML='<option value="">Select a destination</option>'+choices.map(d=>`<option value="${esc(d.id)}">${esc(d.name===d.host?d.name:d.name+' · '+d.host)}</option>`).join('');
   savedDestination.value=choices.some(d=>d.id===selected)?selected:'';
   if(remoteConfigured){
    for(const name of destinationFields)fields[name].value=String(d[name]??'');
   }else{
    settings.reset();
   }
   if(!keepSchedule){
    fields.cron.value=c.cron||'';
    fields.frequency.value=c.enabled?([...fields.frequency.options].some(o=>o.value===c.cron)?c.cron:'custom'):'';
    fields.scheduleStorage.value=c.scheduleStorage||(remoteConfigured?'remote':'local');
    for(const name of retentionFields){
     fields[name].defaultValue=String(c[name]??0);
     fields[name].value=fields[name].defaultValue;
    }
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
 savedDestination.onchange=syncSnapshotControls;
 useSaved.onclick=()=>{if(useSaved.disabled)return;return work(async()=>{
  await cp.api('/api/system-snapshots/settings',{method:'POST',body:{useSavedDestination:savedDestination.value}});
  fields.password.value='';
  clearRemote();
  await loadSettings(true,true);
  settingsStatus.textContent='Remote storage is ready. Save snapshot settings to apply any schedule changes.';
 });};
 fields.frequency.onchange=()=>{
  if(fields.frequency.value!=='custom')fields.cron.value=fields.frequency.value;
  syncSnapshotControls();
 };
 fields.cron.oninput=()=>{fields.frequency.value='custom';};
 fields.protocol.onchange=()=>{fields.port.value=fields.protocol.value==='sftp'?'22':'21';};
 settings.oninput=()=>{settingsStatus.textContent='';};
 settings.onsubmit=e=>{
  e.preventDefault();
  if(!settingsLoaded||pending||jobRunning)return;
  return work(async()=>{
   const destination=Object.fromEntries(destinationFields.map(name=>[name,fields[name].value.trim()]));
   destination.port=Number(destination.port);
   const body={destination,password:fields.password.value,enabled:!!fields.frequency.value,cron:fields.cron.value.trim(),scheduleStorage:fields.scheduleStorage.value};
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
   fields.password.value='';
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
   const fetch=remote&&e.target.closest('[data-snapshot-fetch]');
   if(fetch)return work(async()=>{
    status.textContent='Retrieving and validating remote snapshot…';
    await cp.api('/api/system-snapshots/remote',{method:'POST',body:{name:fetch.dataset.snapshotFetch}});
    await refreshLocalSnapshots();
    status.textContent='Remote snapshot downloaded and validated. Choose Inspect & restore in the local list to confirm replacement.';
   });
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
   const result=await cp.api('/api/system-snapshots/remote');
   if(request!==scanSequence)return;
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
      <button class="button button-secondary" data-snapshot-fetch="${esc(name)}">Retrieve & restore</button>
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
  if(!monitoring){
   updateSnapshotJob(await cp.api('/api/system-snapshots?status=1'));
   if(jobRunning)monitor();
  }
  await loadSettings(!createView.hidden||!settingsLoaded);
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
   const result=await cp.api('/api/system-snapshots',{method:'POST',body:{storage}});
   if(storage!=='local')pending=result.name;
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
 card.onclick=e=>{const b=e.target.closest('[data-snapshot-inspect]');if(!b)return;work(async()=>{const name=b.dataset.snapshotInspect;status.textContent='Validating snapshot...';const preview=await cp.api('/api/system-snapshots/inspect',{method:'POST',body:{name}});const confirmation=await window.LiteCPDialogs.prompt(`Replace this server's managed LiteCP data with ${name}? Includes ${preview.sites} websites, ${preview.databases} databases and ${preview.mailboxes} mailboxes. Administrator credentials will change to those in the snapshot.`, '',{title:'Restore entire LiteCP',label:'Type RESTORE ENTIRE LITECP',required:true,confirmText:'Restore snapshot'});if(confirmation!=='RESTORE ENTIRE LITECP'){status.textContent='Restore cancelled.';return;}const result=await cp.api('/api/system-snapshots/restore',{method:'POST',body:{name,confirmation}});updateSnapshotJob({state:'queued',action:'restore'});status.textContent=result.message;monitor();});};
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
  if(location.hash==='#system-snapshot/restore')return 'restore';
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
  if(!view)return;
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
  if(!snapshotView()||busy||monitoring)return;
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
