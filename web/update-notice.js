(() => {
 "use strict";
 const $=s=>document.querySelector(s),notice=$('#updateNotice'),label=notice.querySelector('span'),app=$('#appView');
 const checkButton=$('#checkUpdatesButton'),install=$('#installPanelUpdate'),versions=$('#panelUpdateVersions'),message=$('#panelUpdateMessage');
 const progress=$('#panelUpdateProgress'),bar=$('#panelUpdateBar'),percent=$('#panelUpdatePercent'),progressLabel=$('#panelUpdateProgressLabel');
 function showProgress(result){
  if(!progress||!bar||!percent)return;
  progress.hidden=!['running','success','failed'].includes(result.state);
  if(progressLabel)progressLabel.textContent=operation==='restore'?'Restore stages completed':'Update stages completed';
  const steps=result.state==='success'?4:result.completedStages;
  const count=steps==null?NaN:Number(steps);
  if(Number.isInteger(count)&&count>=0&&count<=4){
   const value=count*25;
   bar.value=value;
   percent.textContent=value+'%';
   if(result.state==='failed')percent.textContent+=count<4?` · Stopped at stage ${count+1} of 4`:result.operation==='restore'?' · Restore failed':' · Update failed';
  }else{bar.removeAttribute('value');percent.textContent='';}
 }
 let checking=false,checkQueued=false,last=0,latest='',updateState='idle',operation='update',polling=false,statusQueued=false,retryStatus=false,starting=false,installRequest=0;
 function say(text){if(message)message.textContent=text;}
 function syncInstall(){if(install){install.hidden=!latest;install.disabled=starting||updateState==='running'||!latest;}}
 function statusUnavailable(needsSignIn=false){
  if(updateState!=='running')return;
  showProgress({state:'running'});
  const label=operation==='restore'?'Restore':'Update';
  say(needsSignIn?`Your session ended during the ${operation}. Reload the page and sign in to check the result.`:`${label} status is temporarily unavailable. Checking again…`);
 }
 async function status(){
  if(!install||app.classList.contains('hidden')||app.classList.contains('hosting-session')||polling||starting)return;
  const request=installRequest;
  polling=true;
  try{
   const response=await fetch('/api/updates/status',{credentials:'same-origin',cache:'no-store'});
   if(request!==installRequest)return;
   if(!response.ok){
    retryStatus=response.status===429||response.status>=500;
    statusUnavailable(response.status===401);
    return;
   }
   const result=await response.json();
   if(request!==installRequest)return;
   retryStatus=false;
   if(!['idle','running','success','failed'].includes(result.state))return;
   const wasRunning=updateState==='running';
   updateState=result.state;
   operation=result.operation==='restore'?'restore':'update';
   showProgress(result);
   if(!wasRunning&&updateState==='running')window.dispatchEvent(new Event('litecp:update-started'));
   if(wasRunning&&updateState!=='running')window.dispatchEvent(new Event('litecp:update-settled'));
   if(wasRunning&&updateState==='success'){
    latest='';notice.classList.add('hidden');check(true);
   }
   const fallback={running:`LiteCP ${operation} is running…`,success:operation==='restore'?'LiteCP was restored successfully.':'LiteCP was updated successfully.',failed:`The LiteCP ${operation} failed. Review the update journal before retrying.`};
   if(updateState!=='idle')say(result.message||fallback[updateState]);
   syncInstall();
  }catch{
   if(request!==installRequest)return;
   retryStatus=true;
   statusUnavailable();
  }finally{
   polling=false;
   if(statusQueued){statusQueued=false;status();}
  }
 }
 async function check(force=false){
  if(app.classList.contains('hidden')||app.classList.contains('hosting-session')||(!force&&Date.now()-last<300000))return;
  if(checking){if(force)checkQueued=true;return;}
  checking=true;if(checkButton)checkButton.disabled=true;
  try {
   const response=await fetch(force?'/api/updates?refresh=1':'/api/updates',{credentials:'same-origin',cache:'no-store'});
   if(!response.ok)throw new Error('Could not check for updates. Try again shortly.');
   const result=await response.json();last=Date.now();
   const available=result.checked&&result.available&&/^v?\d+\.\d+\.\d+$/.test(result.latest);
   latest=available?result.latest:'';
   notice.classList.toggle('hidden',!available);
   if(available){label.textContent=`LiteCP ${result.latest.replace(/^v/,'')} version available for update`;notice.href='#settings/update';}
   if(versions)versions.textContent=`Installed: ${result.current}${/^[a-f0-9]{7,40}$/i.test(result.build||'')?' (build '+result.build.slice(0,12)+')':''}${result.latest?' · Latest stable release: '+result.latest:''}`;
   if(updateState==='idle'&&!starting)say(!result.checked?(result.message||'The release service is unavailable. Try again later.'):available?'A new LiteCP version is ready to install.':'No newer stable LiteCP release is available.');
   syncInstall();
  }catch(error){
   latest='';notice.classList.toggle('hidden',true);syncInstall();
   if(updateState==='idle'&&!starting)say(error instanceof TypeError?'Could not reach the panel. Check your connection and the panel HTTPS certificate, then try again.':error.message);
  }finally{
   checking=false;if(checkButton)checkButton.disabled=false;
   if(checkQueued){checkQueued=false;check(true);}
  }
 }
 checkButton?.addEventListener('click',()=>check(true));
 install?.addEventListener('click',async()=>{
  if(!latest||updateState==='running'||starting)return;
  const selected=latest;
  if(!await window.LiteCPDialogs.confirm(`Install LiteCP ${selected}? The panel will restart and you may need to sign in again. Installing a missing PHP extension may reload the affected PHP-FPM service. Recovery copies from verified updates follow the retention limit in Restore Points.`,{title:'Update LiteCP',confirmText:'Update LiteCP'}))return;
  if(selected!==latest||updateState==='running'||starting)return;
  starting=true;installRequest++;syncInstall();
  try{
   await window.LiteCP.api('/api/updates/install',{method:'POST',body:{version:selected}});
   operation='update';updateState='running';showProgress({state:'running',completedStages:0});say('Starting the LiteCP update…');
   window.dispatchEvent(new Event('litecp:update-started'));setTimeout(status,1500);
  }
  catch(error){retryStatus=true;say(error.message);}
  finally{starting=false;syncInstall();}
 });
 window.addEventListener('litecp:update-started',event=>{
  if(event.detail?.operation!=='restore'||updateState==='running')return;
  installRequest++;
  operation='restore';updateState='running';showProgress({state:'running',completedStages:0});say('Starting the LiteCP restore…');
  syncInstall();setTimeout(status,1500);
 });
 window.addEventListener('litecp:update-status-check',()=>{
  if(polling)statusQueued=true;else status();
 });
 notice.addEventListener?.('click',event=>{event.preventDefault();window.LiteCP.navigate('settings/update');});
 new MutationObserver(()=>{check();status();}).observe(app,{attributes:true,attributeFilter:['class']});
 setInterval(()=>check(),300000);setInterval(()=>{if(updateState==='running'||retryStatus)status();},4000);check();status();
})();
