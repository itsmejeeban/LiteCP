const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const code=fs.readFileSync('web/update-notice.js','utf8');
const windowStub={addEventListener(){}};
async function render(result,ok=true){
 const label={textContent:''},notice={hidden:true,querySelector:()=>label,classList:{toggle(_name,hidden){notice.hidden=hidden;}}};
 const install={hidden:true,disabled:true,addEventListener(){}};
 const elements={'#updateNotice':notice,'#appView':{classList:{contains:()=>false}},'#installPanelUpdate':install};
 vm.runInNewContext(code,{window:windowStub,document:{querySelector:s=>elements[s]},MutationObserver:class{observe(){}},fetch:async()=>({ok,json:async()=>result}),Date,setInterval(){}});
 await new Promise(resolve=>setImmediate(resolve));return {notice,label,install};
}
test('new stable release displays a warning with the exact version and Settings Update link',async()=>{
 const {notice,label,install}=await render({checked:true,available:true,latest:'v0.5.2'});
 assert.equal(install.hidden,false);assert.equal(install.disabled,false);
 assert.equal(notice.hidden,false);assert.equal(label.textContent,'LiteCP 0.5.2 version available for update');assert.equal(notice.href,'#settings/update');
});
test('current version, unavailable checks and malformed versions do not show a warning',async()=>{
 for(const result of [{checked:true,available:false,latest:'v0.5.1'},{checked:false,available:true,latest:'v0.5.2'},{checked:true,available:true,latest:'<script>'}])assert.equal((await render(result)).notice.hidden,true);
 assert.equal((await render({},false)).notice.hidden,true);
 assert.equal((await render({},false)).install.hidden,true);
 assert.equal((await render({checked:true,available:false})).install.hidden,true);
});
test('update page displays the installed build revision',async()=>{
 const versions={textContent:''};
 const notice={hidden:true,querySelector:()=>({textContent:''}),classList:{toggle(){}}};
 const app={classList:{contains:()=>false}};
 const elements={'#updateNotice':notice,'#appView':app,'#panelUpdateVersions':versions};
 vm.runInNewContext(code,{window:windowStub,document:{querySelector:s=>elements[s]},MutationObserver:class{observe(){}},fetch:async()=>({ok:true,json:async()=>({current:'0.5.1',build:'c432478abcdef123',checked:true,available:false})}),Date,setInterval(){}});
 await new Promise(resolve=>setImmediate(resolve));
 assert.equal(versions.textContent,'Installed: 0.5.1 (build c432478abcde)');
});

test('inaccessible release reason is displayed on the update page',async()=>{
 const message={textContent:''},notice={querySelector:()=>({}),classList:{toggle(){}}};
 const elements={'#updateNotice':notice,'#appView':{classList:{contains:()=>false}},'#panelUpdateMessage':message};
 vm.runInNewContext(code,{window:windowStub,document:{querySelector:s=>elements[s]},MutationObserver:class{observe(){}},fetch:async()=>({ok:true,json:async()=>({checked:false,message:'No public stable release is accessible.'})}),Date,setInterval(){}});
 await new Promise(resolve=>setImmediate(resolve));
 assert.equal(message.textContent,'No public stable release is accessible.');
});

test('transient updater defines its own private Go cache paths',()=>{
 const worker=fs.readFileSync('scripts/update-panel.sh','utf8');
 assert.match(worker,/export GOPATH="\$work\/go" GOMODCACHE="\$work\/go\/pkg\/mod" GOCACHE="\$work\/go-build"/);
 assert.ok(worker.indexOf('export GOPATH=')<worker.indexOf('go build -p=1'));
});

test('panel updater checks backup capacity before downtime and copies recovery data before binary replacement',()=>{
 const worker=fs.readFileSync('scripts/update-panel.sh','utf8');
 assert.match(worker,/data_kib=\$\(du -skx --exclude=website-storage\.ext4 -- "\$data_dir"/);
 assert.match(worker,/available_kib < data_kib \+ reserve_kib/);
 assert.match(worker,/check_recovery_space "\$work"[\s\S]*?\nsystemctl stop litecp[\s\S]*?\ntar --one-file-system --exclude=\.\/website-storage\.ext4 -C "\$data_dir" -cpf - \. \| tar -C "\$work\/panel-data" -xpf -[\s\S]*?\nbinary_install_started=1\r?\ninstall -m 0755/);
 assert.match(worker,/if \[\[ "\$binary_install_started" == 1 \]\]; then\r?\n\s+cp --preserve=mode "\$work\/previous-litecp"/);
});

test('panel updater applies restore point retention only after recording verified success',()=>{
 const worker=fs.readFileSync('scripts/update-panel.sh','utf8');
 const success=worker.slice(worker.indexOf('for attempt in $(seq 1 45)'));
 assert.match(success,/check-privilege-services\.sh[\s\S]*?status running "Applying restore point retention\."[\s\S]*?trap - ERR[\s\S]*?panel-restore-points\.py" finish "\$\{work##\*\/\}"[\s\S]*?status success/);
 assert.equal((worker.match(/panel-restore-points\.py/g)||[]).length,1);
});

test('network fetch failures explain connection and certificate checks',async()=>{
 const message={textContent:''},notice={querySelector:()=>({}),classList:{toggle(){}}};
 const elements={'#updateNotice':notice,'#appView':{classList:{contains:()=>false}},'#panelUpdateMessage':message};
 vm.runInNewContext(code,{window:windowStub,document:{querySelector:s=>elements[s]},MutationObserver:class{observe(){}},TypeError,fetch:async()=>{throw new TypeError('Failed to fetch');},Date,setInterval(){}});
 await new Promise(resolve=>setImmediate(resolve));
 assert.match(message.textContent,/connection and the panel HTTPS certificate/);
});

function statusPanel(fetch) {
 const label={textContent:''},notice={querySelector:()=>label,classList:{toggle(){},add(){}}};
 const install={hidden:true,disabled:true,addEventListener(){}};
 const checkButton={addEventListener(_type,callback){this.click=callback;}};
 const message={textContent:''},progress={hidden:true},percent={textContent:''},versions={textContent:''},progressLabel={textContent:''};
 const bar={removeAttribute(name){delete this[name];}};
 const timers=new Map(),listeners=new Map(),events=[];
 const elements={
  '#updateNotice':notice,'#appView':{classList:{contains:()=>false}},'#installPanelUpdate':install,
  '#checkUpdatesButton':checkButton,'#panelUpdateMessage':message,'#panelUpdateProgress':progress,
  '#panelUpdateBar':bar,'#panelUpdatePercent':percent,'#panelUpdateVersions':versions,'#panelUpdateProgressLabel':progressLabel
 };
 const window={addEventListener(type,callback){listeners.set(type,callback);},dispatchEvent(event){events.push(event.type);listeners.get(event.type)?.(event);}};
 vm.runInNewContext(code,{
  document:{querySelector:s=>elements[s]},MutationObserver:class{observe(){}},fetch,Date,Event,TypeError,
  window,setInterval(callback,ms){timers.set(ms,callback);},setTimeout(callback,ms){timers.set(ms,callback);}
 });
 return {install,checkButton,message,progress,percent,bar,versions,progressLabel,events,poll:()=>timers.get(4000)(),
  restore:()=>window.dispatchEvent(new CustomEvent('litecp:update-started',{detail:{operation:'restore'}}))};
}
const response=(data,status=200)=>({status,ok:status<400,json:async()=>data});
const afterRequests=()=>new Promise(resolve=>setImmediate(resolve));

test('update status explains a restart outage and sign-in, then reports the failed stage',async()=>{
 const history=[
  response({state:'running',completedStages:'3',message:'Restarting LiteCP and checking the new version.'}),
  response({},503),response({},401),
  response({state:'failed',completedStages:'3',message:'The update job stopped. Review the journal.'})
 ];
 const panel=statusPanel(async path=>path==='/api/updates/status'?history.shift():response({checked:true,available:true,latest:'v8.0.12'}));
 await afterRequests();
 assert.equal(panel.bar.value,75);
 assert.equal(panel.install.disabled,true);
 panel.poll();await afterRequests();
 assert.equal(panel.bar.value,undefined);
 assert.match(panel.message.textContent,/temporarily unavailable/);
 panel.poll();await afterRequests();
 assert.match(panel.message.textContent,/sign in to check the result/);
 panel.poll();await afterRequests();
 assert.equal(panel.bar.value,75);
 assert.equal(panel.percent.textContent,'75% · Stopped at stage 4 of 4');
 assert.equal(panel.message.textContent,'The update job stopped. Review the journal.');
 assert.equal(panel.install.disabled,false);
 assert.deepEqual(panel.events,['litecp:update-started','litecp:update-settled']);
});

test('initial status outage retries and release checks preserve the terminal failure',async()=>{
 let statusChecks=0,releaseChecks=0;
 const panel=statusPanel(async path=>{
  if(path==='/api/updates/status')return ++statusChecks===1?response({},502):response({state:'failed',completedStages:'3',message:'Update failed. Previous version restored.'});
  if(++releaseChecks===3)throw new TypeError('Failed to fetch');
  return response({checked:true,available:true,latest:'v8.0.12'});
 });
 await afterRequests();
 panel.poll();await afterRequests();
 assert.equal(panel.message.textContent,'Update failed. Previous version restored.');
 await panel.checkButton.click();
 assert.equal(panel.message.textContent,'Update failed. Previous version restored.');
 await panel.checkButton.click();
 assert.equal(panel.message.textContent,'Update failed. Previous version restored.');
});

test('an accepted restore monitors the worker and refreshes the downgraded panel version',async()=>{
 const history=[
  response({state:'idle'}),response({state:'running',operation:'restore',completedStages:'2'}),
  response({},401),response({state:'success',operation:'restore',completedStages:'4'})
 ];
 const panel=statusPanel(async path=>{
  if(path==='/api/updates/status')return history.shift();
  if(path.endsWith('?refresh=1'))return response({checked:true,available:true,latest:'v8.0.13',current:'8.0.12'});
  return response({checked:true,available:false,latest:'v8.0.13',current:'8.0.13'});
 });
 await afterRequests();
 panel.restore();
 assert.equal(panel.message.textContent,'Starting the LiteCP restore…');
 assert.equal(panel.progressLabel.textContent,'Restore stages completed');
 panel.poll();await afterRequests();
 assert.equal(panel.message.textContent,'LiteCP restore is running…');
 assert.equal(panel.bar.value,50);
 panel.poll();await afterRequests();
 assert.match(panel.message.textContent,/session ended during the restore/);
 panel.poll();await afterRequests();
 assert.equal(panel.message.textContent,'LiteCP was restored successfully.');
 assert.match(panel.versions.textContent,/Installed: 8\.0\.12/);
 assert.equal(panel.install.disabled,false);
 assert.deepEqual(panel.events,['litecp:update-started','litecp:update-settled']);
});
