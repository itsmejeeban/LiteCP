(() => {
 const cp=window.LiteCP,esc=cp.escapeHTML,page=document.querySelector('[data-page-view=backups]');
 const card=document.createElement('article');card.className='panel';card.id='systemSnapshotPanel';
 card.innerHTML=`<div class="panel-head"><h2>System Snapshot</h2></div><div class="settings-body"><p>Back up LiteCP settings, websites, databases, mail and managed configuration in one ZIP while services stay running.</p><label class="field"><span>Save snapshot to</span><select data-snapshot-storage><option value="local">Local server only</option><option value="remote">Remote storage + local copy</option><option value="remote-only">Remote storage only</option></select></label><button class="button button-primary" data-snapshot-create>Create system snapshot</button><hr><h3>Restore a snapshot</h3><p>Upload a ZIP or place it in <code>/var/backups/litecp/system-snapshots/</code>.</p><form data-snapshot-upload><label class="field"><span>Snapshot ZIP</span><input type="file" accept=".zip" required></label><button class="button button-secondary">Upload ZIP</button></form><div class="feature-actions"><button class="button button-secondary" data-snapshot-refresh>Refresh files</button></div><div data-snapshot-list></div><p role="status" data-snapshot-status></p><p>Restore replaces managed data and administrator settings. A recovery snapshot is saved first. Install matching OS, PHP and mail services on the destination before restoring. Keep this ZIP private: it contains sensitive data.</p></div>`;
 page.append(card);let busy=false,remoteConfigured=false,jobRunning=false,monitoring=false,creatingSnapshot=false;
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
 const config=document.createElement('section');config.className='snapshot-configuration';
 config.innerHTML=`<hr><h3>Snapshot remote storage</h3><p>Configured separately from website backups. Leave Host empty for local snapshots only. Remote-only snapshots use temporary local space until upload succeeds. A blank SFTP fingerprint trusts the first detected key; later key changes are rejected.</p><form data-snapshot-settings><div class="snapshot-settings-grid"><label class="field"><span>Name</span><input name="name" value="Snapshot storage"></label><label class="field"><span>Protocol</span><select name="protocol"><option value="sftp">SFTP</option><option value="ftps">FTPS</option><option value="ftp">FTP (unencrypted)</option></select></label><label class="field"><span>Host</span><input name="host" placeholder="backup.example.com"></label><label class="field"><span>Port</span><input name="port" type="number" min="1" max="65535" value="22" required></label><label class="field"><span>Username</span><input name="username" autocomplete="off"></label><label class="field"><span>Password</span><input name="password" type="password" autocomplete="new-password" placeholder="Leave blank to keep saved password"></label><label class="field"><span>Remote folder</span><input name="remotePath" value="/litecp-system-snapshots"></label><label class="field"><span>SFTP host-key fingerprint (optional)</span><input name="hostKeySha256" placeholder="Leave blank to detect automatically"></label><label class="field"><span>Automatic snapshots</span><select name="frequency"><option value="">Disabled</option><option value="0 * * * *">Hourly</option><option value="0 2 * * *">Daily at 02:00</option><option value="0 2 * * 0">Weekly on Sunday at 02:00</option><option value="0 2 1 * *">Monthly on day 1 at 02:00</option><option value="custom">Custom schedule</option></select></label><label class="field"><span>Schedule (server time zone)</span><input name="cron" placeholder="0 2 * * *"></label></div><div class="feature-actions"><button class="button button-primary">Save snapshot settings</button><button type="button" class="button button-secondary" data-snapshot-scan>Scan remote storage</button></div></form><p role="status" data-snapshot-transfer></p><div data-snapshot-remote-list></div>`;
 creationProgress.after(config);
 const settings=config.querySelector('form'),transfer=config.querySelector('[data-snapshot-transfer]'),remoteList=config.querySelector('[data-snapshot-remote-list]');
 const storage=card.querySelector('[data-snapshot-storage]');
 storage.closest('label').insertAdjacentHTML('afterend',`<p data-snapshot-remote-required hidden role="status">Choose a saved backup destination or save one under Snapshot remote storage below.</p><div data-snapshot-saved-picker hidden><div class="snapshot-settings-grid"><label class="field"><span>Saved backup destination</span><select data-snapshot-saved-destination><option value="">Select a destination</option></select></label><div class="feature-actions"><button type="button" class="button button-secondary" data-snapshot-use-saved>Use for snapshots</button></div></div></div>`);
 const remoteRequired=card.querySelector('[data-snapshot-remote-required]');
 const savedPicker=card.querySelector('[data-snapshot-saved-picker]');
 const savedDestination=card.querySelector('[data-snapshot-saved-destination]');
 const useSaved=card.querySelector('[data-snapshot-use-saved]');
 let hasSavedDestinations=false;
 function syncSnapshotControls(){
  const needsDestination=storage.value!=='local'&&!remoteConfigured;
  createButton.disabled=busy||jobRunning||needsDestination;
  remoteRequired.hidden=!needsDestination;
  savedPicker.hidden=!needsDestination||!hasSavedDestinations;
  for(const button of list.querySelectorAll('[data-snapshot-delete]'))button.disabled=busy||jobRunning;
  config.querySelector('[data-snapshot-scan]').disabled=busy||!remoteConfigured;
  useSaved.disabled=busy||jobRunning||!savedDestination.value;
 }
 async function loadSettings(populate=true){
  const c=await cp.api('/api/system-snapshots/settings');
  remoteConfigured=!!c.destination?.host;
  if(populate){
   const choices=c.savedDestinations||[];
   hasSavedDestinations=choices.length>0;
   const selected=savedDestination.value;
   savedDestination.innerHTML='<option value="">Select a destination</option>'+choices.map(d=>`<option value="${esc(d.id)}">${esc(d.name===d.host?d.name:d.name+' · '+d.host)}</option>`).join('');
   savedDestination.value=choices.some(d=>d.id===selected)?selected:'';
   if(c.destination?.host){
    for(const name of ['name','protocol','host','port','username','remotePath','hostKeySha256'])settings.elements[name].value=c.destination[name]??'';
   }
   settings.elements.cron.value=c.cron||'';
   settings.elements.frequency.value=c.enabled?([...settings.elements.frequency.options].some(o=>o.value===c.cron)?c.cron:'custom'):'';
  }
  syncSnapshotControls();
  transfer.textContent=c.uploadStatus||(!remoteConfigured?'Use a saved backup destination or save a snapshot destination to enable remote snapshots.':'');
  return c;
 }
 storage.onchange=syncSnapshotControls;
 savedDestination.onchange=syncSnapshotControls;
 useSaved.onclick=()=>{if(useSaved.disabled)return;return work(async()=>{
  await cp.api('/api/system-snapshots/settings',{method:'POST',body:{useSavedDestination:savedDestination.value}});
  settings.elements.password.value='';
  remoteList.innerHTML='';
  await loadSettings();
  status.textContent='Remote storage is ready. Create the snapshot to upload it.';
 });};
 settings.elements.frequency.onchange=()=>{if(settings.elements.frequency.value!=='custom')settings.elements.cron.value=settings.elements.frequency.value;};
 settings.elements.protocol.onchange=()=>{settings.elements.port.value=settings.elements.protocol.value==='sftp'?'22':'21';};
 settings.onsubmit=e=>{e.preventDefault();work(async()=>{const destination={};for(const name of ['name','protocol','host','username','remotePath','hostKeySha256'])destination[name]=settings.elements[name].value.trim();destination.port=Number(settings.elements.port.value);await cp.api('/api/system-snapshots/settings',{method:'POST',body:{destination,password:settings.elements.password.value,enabled:!!settings.elements.frequency.value,cron:settings.elements.cron.value.trim()}});settings.elements.password.value='';status.textContent='Snapshot settings saved.';await loadSettings();});};
 async function scanRemote(){transfer.textContent='Scanning remote storage...';const result=await cp.api('/api/system-snapshots/remote');remoteList.innerHTML=result.items.length?'<h3>Remote snapshots</h3>'+result.items.map(name=>`<div class="snapshot-row"><strong>${esc(name)}</strong><span>Remote storage</span><button class="button button-secondary" data-snapshot-fetch="${esc(name)}">Retrieve & restore</button></div>`).join(''):'<p>No ZIP snapshots found in the configured remote folder.</p>';transfer.textContent=result.items.length+' remote snapshot(s) found.';}
 config.querySelector('[data-snapshot-scan]').onclick=()=>work(scanRemote);
 remoteList.onclick=e=>{const button=e.target.closest('[data-snapshot-fetch]');if(!button)return;work(async()=>{status.textContent='Retrieving and validating remote snapshot...';const result=await cp.api('/api/system-snapshots/remote',{method:'POST',body:{name:button.dataset.snapshotFetch}});await refresh();status.textContent='Remote snapshot downloaded and validated. Choose Inspect & restore in the local list to confirm replacement.';});};

 const status=card.querySelector('[data-snapshot-status]'),list=card.querySelector('[data-snapshot-list]');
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
   if(job.state==='complete')showCreationProgress('complete','System snapshot created.');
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
  list.innerHTML=result.items.length?result.items.map(x=>`<div class="snapshot-row"><strong>${esc(x.name)}</strong>${snapshotCreatedAt(x.createdAt)}<span>Local · ${(x.size/1048576).toFixed(1)} MB</span><a class="button button-secondary" href="/api/system-snapshots?download=${encodeURIComponent(x.name)}">Download</a><button class="button button-secondary" data-snapshot-inspect="${esc(x.name)}">Inspect & restore</button><button type="button" class="button button-secondary danger" data-snapshot-delete="${esc(x.name)}" aria-label="Delete local snapshot ${esc(x.name)}">Delete</button></div>`).join(''):'<p>No system snapshots yet.</p>';
  syncSnapshotControls();
 }
 async function refreshSnapshotFiles(populateSettings=true){
  const cfg=await loadSettings(populateSettings);
  await refreshLocalSnapshots();
  if(cfg.destination?.host){try{await scanRemote();}catch(e){transfer.textContent=e.message;}}
 }
 async function refresh(){
  if(!monitoring){
   updateSnapshotJob(await cp.api('/api/system-snapshots?status=1'));
   if(jobRunning)monitor();
  }
  await refreshSnapshotFiles();
 }
 async function work(fn){if(busy)return;busy=true;card.querySelectorAll('button').forEach(b=>b.disabled=true);try{await fn();}catch(e){status.textContent=e.message;cp.handleError(e);}finally{busy=false;card.querySelectorAll('button').forEach(b=>b.disabled=false);syncSnapshotControls();}}
 createButton.onclick=()=>work(async()=>{
  const storage=card.querySelector('[data-snapshot-storage]').value;
  status.textContent='';
  creatingSnapshot=true;
  showCreationProgress('queued','Requesting system snapshot…');
  try{
   await cp.api('/api/system-snapshots',{method:'POST',body:{storage}});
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
 list.onclick=e=>{
  const button=e.target.closest('[data-snapshot-delete]');
  if(!button||jobRunning)return;
  const name=button.dataset.snapshotDelete;
  return work(async()=>{
   const confirmed=await window.LiteCPDialogs.confirm(`Permanently delete the local snapshot “${name}”?`,{
    title:'Delete system snapshot',confirmText:'Delete snapshot',danger:true,dismissOnNavigation:true
   });
   if(!confirmed)return;
   await cp.api('/api/system-snapshots',{method:'DELETE',body:{name,confirm:true}});
   button.closest('.snapshot-row')?.remove();
   status.textContent=`Deleted ${name} from local storage.`;
   try{await refreshLocalSnapshots();}
   catch(error){status.textContent+=' Could not refresh the list. Use Refresh files to try again.';cp.handleError(error);}
  });
 };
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
    if(job.state==='complete')refreshSnapshotFiles(false).catch(cp.handleError);
    return;
   }
   const message='Snapshot status polling timed out. Use Refresh files to check again.';
   if(creatingSnapshot)showCreationProgress('running',message);
   else status.textContent=message;
  }finally{monitoring=false;}
 }
 setInterval(()=>{if(location.hash==='#backups/system-snapshot'&&!busy)loadSettings(false).catch(()=>{});},5000);
 const previousNavigate=window.LiteCPFeatures.navigate;window.LiteCPFeatures.navigate=id=>{previousNavigate?.(id);if(location.hash==='#backups/system-snapshot')work(refresh);};
 window.addEventListener('hashchange',()=>{if(location.hash==='#backups/system-snapshot')work(refresh);});if(location.hash==='#backups/system-snapshot')work(refresh);
})();
