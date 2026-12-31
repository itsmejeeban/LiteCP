const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, '../web/system-snapshots.js'), 'utf8');
const flush = () => new Promise(setImmediate);

function element(children = {}) {
  return {
    textContent: '', value: '',
    classList: {toggle() {}},
    closest() { return this; },
    querySelector(selector) { return children[selector]; },
    querySelectorAll() { return []; },
    insertAdjacentHTML() {},
    after(next) { this.next = next; },
    removeAttribute(name) { delete this[name]; }
  };
}

function setup(savedDestinations = []) {
  const create = element();
  const storage = Object.assign(element(), {options: ['local','remote','remote-only'].map(value => ({value})), value: 'local'});
  const bar = Object.assign(element(), {max: 100});
  const progressText = element();
  const progress = element({progress: bar, p: progressText});
  const uploadInput = Object.assign(element(), {files: [], value: ''});
  const uploadForm = element({'input[type=file]': uploadInput,button: element()});
  uploadForm.append = child => { uploadForm.progress = child; };
  const uploadBar = element();
  const uploadStatus = element();
  const uploadPercent = element();
  const uploadProgress = element({
    progress: uploadBar, '#snapshotUploadStatus': uploadStatus, '[data-snapshot-upload-percent]': uploadPercent
  });
  const status = element();
  const list = element(), remoteList = element();
  const createView = Object.assign(element(), {append() {}});
  const restoreView = Object.assign(element(), {hidden: true});
  const selection = () => element({'[data-select-all]': element(), '[data-selection-count]': element(), '[data-delete-selected]': element()});
  const localBar = selection(), remoteBar = selection(), historyBar=selection();
  const settingsFields = [
    'name', 'protocol', 'host', 'port', 'bucket', 'username', 'password', 'remotePath',
    'hostKeySha256', 'frequency', 'cron', 'scheduleStorage', 'localRetention', 'remoteRetention'
  ];
  const settings = Object.assign(element({'[type=submit]': element()}), {reset() {}, elements: Object.fromEntries(settingsFields.map(name => [name, element()]))});
  settings.elements.frequency.options = [{value: '0 2 * * *'}, {value: '0 * * * *'}];
  const manualTarget=element(), restoreTarget=element(), scheduleTarget=element();
  const targetForm=Object.assign(element({'[type=submit]':element(),'[data-target-heading]':element()}),{
    reset(){}, elements:Object.fromEntries(settingsFields.map(name=>[name,element()]))
  });
  const targetList=element(), editor=element(), destinationsView=element();
  const config = element({
    form: settings,
    '[data-schedule-target]':scheduleTarget, '[data-schedule-required]':element(),
    '[data-settings-status]': element()
  });
  const scheduleView=Object.assign(element(),{append(node){this.child=node;}});
  const historyView=element(),historyTable=element(),historyType=element(),historyState=element(),historyCount=element();
  let historyItems=[];
  const card = element({
    '[data-snapshot-view="schedule"]':scheduleView, '[data-snapshot-view="history"]':historyView,
    '[data-history-table]':historyTable, '[data-history-type]':historyType, '[data-history-state]':historyState,
    '[data-history-count]':historyCount, '[data-history-refresh]':element(),
    '[data-snapshot-view="create"]': createView,
    '[data-snapshot-view="restore"]': restoreView,
    '[data-snapshot-selection="history"]': historyBar,
    '[data-snapshot-selection="local"]': localBar,
    '[data-snapshot-selection="remote"]': remoteBar,
    '[data-snapshot-transfer]': element(),
    '[data-snapshot-remote-list]': remoteList,
    '[data-snapshot-remote-path]': element(),
    '[data-snapshot-scan-status]': element(),
    '[data-snapshot-scan]': element(),
    '[data-snapshot-create]': create,
    '[data-snapshot-storage]': storage,
    '[data-snapshot-remote-required]': element(),
    '[data-target-form]':targetForm,'[data-target-list]':targetList,
    '[data-manual-target]':manualTarget,'[data-restore-target]':restoreTarget,
    '[data-snapshot-view="add-destination"]':editor,'[data-snapshot-view="destinations"]':destinationsView,
    '[data-snapshot-status]': status,
    '[data-snapshot-list]': list,
    '[data-snapshot-refresh]': element(),
    '[data-snapshot-upload]': uploadForm
  });

  const responses = [];
  const timers = [];
  const errors = [];
  const requests = [];
  const confirmations = [], restores=[], retrievals=[], inspections=[];
  let answer="";
  const deleted = [];
  const uploads = [];
  const targetRequests = [], scans=[], actions=[];
  let snapshotDestination=savedDestinations[0], savedSchedule = {}, tick;
  const remoteItems = ['a.zip', 'b.zip', 'other.zip'], remoteDeleted = [], failures = new Set();
  let snapshots = [{name: 'snapshot.zip', size: 1024, createdAt: '2026-12-18T21:07:50Z'}];
  let confirmDelete = false, storageChoice=null;
  const historyDeletes=[];
  const location = {hash: ''};
  const window = {
    LiteCPFeatures: {},
    addEventListener() {},
    LiteCPDialogs: {select:async()=>storageChoice,prompt: async message => { confirmations.push(message); return answer; },confirm: async message => { confirmations.push(message); return confirmDelete; }},
    LiteCP: {
      escapeHTML: String,
      formatDateTime(value, options) {
        assert.equal(value, '2026-12-18T21:07:50Z');
        assert.equal(options.year, 'numeric');
        return 'Dec 18, 2026, 9:07 PM UTC';
      },
      handleError: error => errors.push(error.message),
      async api(url, options) {
        if(url.endsWith('/settings?history=1'))return {items:historyItems.map(item=>({...item})),limit:200};
        if(options?.method==='DELETE'&&options.body.historySize){
          const {name,destinationID,historySize,confirm}=options.body;
          assert.equal(confirm,true);
          assert.equal(url,destinationID?'/api/system-snapshots/remote':'/api/system-snapshots');
          historyDeletes.push([name,destinationID||'local',historySize]);
          if(failures.has(name))throw new Error('Size changed');
          const item=historyItems.find(item=>item.name===name);
          if(destinationID){
            assert.equal(destinationID,item.destinationID);
            item.remoteRemoved=true;
            delete item.deleteRemoteLocation;
            if(item.source==='remote')delete item.source;
          }else if(item.deleteRemoteLocation)item.source='remote';
          else delete item.source;
          return {};
        }
        if (url.endsWith('/settings')) {
          if (options?.method === 'POST') {
            if(options.body.action==='schedule'){
              savedSchedule = options.body;
              snapshotDestination = savedDestinations.find(d=>d.id===options.body.destinationID)||snapshotDestination;
            } else actions.push(options.body);
          }
          return {...savedSchedule, destinations:savedDestinations, destination: snapshotDestination};
        }
        if (url.split('?')[0].endsWith('/remote')) {
          if(options?.method==='POST'){
            retrievals.push([url,options.body.name]);
            return {name:'remote-validated.zip',preview:{sites:2,databases:1,mailboxes:3}};
          }
          scans.push(url);
          if (options?.method === 'DELETE') {
            assert.equal(options.body.confirm, true);
            assert.equal(options.body.destinationID, 'target');
            remoteDeleted.push(options.body.name);
            remoteItems.splice(remoteItems.indexOf(options.body.name), 1);
          }
          return {items: remoteItems, destinationID: url.split('destinationID=')[1]||'target', deletable: remoteItems.filter(name => name !== 'other.zip')};
        }
        if (options?.method === 'POST') {
          if(url.endsWith('/inspect')){inspections.push(options.body.name);return {sites:2,databases:1,mailboxes:3};}
          if(url.endsWith('/restore')){restores.push(options.body.name);return {message:'Starting restore'};}
          targetRequests.push(options.body.destinationID); requests.push(options.body.storage);
          return new Promise((resolve, reject) => { window.post = {resolve, reject}; });
        }
        if (options?.method === 'DELETE') {
          assert.equal(url, '/api/system-snapshots');
          assert.equal(options.body.confirm, true);
          if (failures.has(options.body.name)) throw new Error('File in use');
          deleted.push(options.body.name);
          snapshots = snapshots.filter(item => item.name !== options.body.name);
          return {};
        }
        if (url.endsWith('?status=1')) {
          const response = responses.shift();
          if (response instanceof Error) throw response;
          return response;
        }
        assert.equal(url, '/api/system-snapshots');
        return {items: snapshots};
      }
    }
  };
  const document = {
    querySelector: () => ({append() {}}),
    createElement: tag => tag==='div' ? progressPanels.shift() : ({article: card, section: config})[tag]
  };
  const progressPanels = [progress, uploadProgress];
  class UploadRequest {
    constructor() { this.upload = {}; uploads.push(this); }
    open(method, url) { this.method = method; this.url = url; }
    send(data) { this.data = data; }
  }
  vm.runInNewContext(source, {
    window, document, location, setInterval(callback) { tick = callback; }, setTimeout: callback => timers.push(callback),
    XMLHttpRequest: UploadRequest, FormData: class extends Map { append(name, value) { this.set(name, value); } }
  });
  return {
    scheduleView,historyView,historyTable,historyType,historyState,historyCount,historyItems,refreshHistory:card.querySelector('[data-history-refresh]'),
    create, progress, bar, progressText, status, list, errors, requests, confirmations, deleted,
    manualTarget, restoreTarget, scheduleTarget, storage, targetRequests, settings, scans, actions, editor, destinationsView, targetList, targetForm,
    createView, restoreView, localBar, remoteBar, remoteList, remoteDeleted, failures,
    configure(destination) { snapshotDestination = {id:'target',name:'Storage',...destination}; savedDestinations=[snapshotDestination]; },
    schedule: () => savedSchedule,
    settingsStatus: config.querySelector('[data-settings-status]'),
    transfer: card.querySelector('[data-snapshot-transfer]'),
    async tick(response) {
      if (response) responses.push(response);
      await tick();
    },
    removeLocal() { snapshots = []; },
    add(names) { snapshots.push(...names.map(name => ({name, size: 100}))); },
    confirm(value) { confirmDelete = value; },
    restores,retrievals,inspections,historyDeletes,
    allHistory:historyBar.querySelector('[data-select-all]'),
    deleteHistory:historyBar.querySelector('[data-delete-selected]'),
    chooseStorage(choice){storageChoice=choice;},
    selectHistory(item,single=false){
      const value=JSON.stringify([item.name,item.size,item.source,item.destinationID,item.deleteRemoteLocation]);
      if(single)return historyTable.onclick({target:{closest:()=>({dataset:{historyDelete:value}})}});
      historyTable.onchange({target:{closest:()=>({value,checked:true})}});
    },
    restore(snapshotInspect,destination='',size='',confirmation=''){
      answer=confirmation;
      return card.onclick({target:{closest:()=>({dataset:{snapshotInspect,destination,size}})}});
    },
    uploadForm, uploadInput, uploadProgress, uploadBar, uploadStatus, uploadPercent, uploads,
    startUpload() {
      uploadInput.files = [{name: 'local.zip'}];
      uploadInput.value = 'local.zip';
      return uploadForm.onsubmit({preventDefault() {}});
    },
    finishUpload() {
      snapshots.push({name: 'uploaded.zip', size: 2048});
      const request = uploads.at(-1);
      request.status = 201;
      request.response = {name: 'uploaded.zip'};
      request.onload();
    },
    async clickDelete(confirm) {
      confirmDelete = confirm;
      const button = {dataset: {snapshotDelete: 'snapshot.zip'}, closest() { return {remove() {}}; }};
      await list.onclick({target: {closest: selector => selector === '[data-snapshot-delete]' ? button : null}});
    },
    async navigate(response, route = 'system-snapshot/restore') {
      responses.push(response);
      location.hash = '#' + route;
      window.LiteCPFeatures.navigate(route);
      await flush();
    },
    async start() {
      const request = create.onclick();
      assert.equal(progress.hidden, false);
      assert.match(progressText.textContent, /Requesting/);
      assert.equal(create.disabled, true);
      window.post.resolve({});
      await request;
    },
    async rejectStart(message) {
      const request = create.onclick();
      window.post.reject(new Error(message));
      await request;
    },
    async poll(response) {
      responses.push(response);
      assert.equal(timers.length, 1);
      timers.shift()();
      await flush();
    }
  };
}

test('automatic destination is independent of manual storage and survives saved destination setup', async () => {
  const page = setup([{id:'saved', name:'Remote', protocol:'sftp', host:'storage.example.test', port:'22', remotePath:'/store'}]);
  await page.navigate({state:'idle'}, 'system-snapshot/schedule');
  assert.equal(page.createView.hidden, true);
  assert.equal(page.scheduleView.hidden,false);
  assert.equal(page.scheduleView.child.querySelector('form'),page.settings);
  assert.equal(page.restoreView.hidden, true);
  const form = page.settings, f = form.elements;
  assert.equal(f.localRetention.value, '0');
  assert.equal(f.remoteRetention.value, '0');
  f.frequency.value = '0 2 * * *';
  f.frequency.onchange();
  f.localRetention.value = '3';
  f.scheduleStorage.value = 'remote-only';
  f.scheduleStorage.onchange();
  f.remoteRetention.value = '14';
  assert.equal(page.scheduleTarget.value,'saved');
  assert.equal(f.scheduleStorage.value, 'remote-only');
  assert.equal(f.cron.value, '0 2 * * *');
  assert.equal(f.localRetention.value, '3');
  assert.equal(f.remoteRetention.value, '14');
  assert.equal(page.schedule().remoteRetention, undefined);
  for (const mode of ['remote-only', 'remote', 'local']) {
    f.scheduleStorage.value = mode;
    f.scheduleStorage.onchange();
    assert.equal(f.localRetention.disabled, mode === 'remote-only');
    assert.equal(f.remoteRetention.disabled, mode === 'local');
    await form.onsubmit({preventDefault() {}});
    assert.equal(page.schedule().scheduleStorage, mode);
    assert.equal(page.schedule().enabled, true);
    assert.equal(page.schedule().localRetention, 3);
    assert.equal(page.schedule().remoteRetention, 14);
    assert.equal(page.storage.value, 'local');
  }
  await page.navigate({state:'idle'});
  assert.equal(page.createView.hidden, true);
  assert.equal(page.restoreView.hidden, false);
  assert.deepEqual(page.errors, []);
});

test('retention values load independently, reject invalid counts and allow unlimited storage', async () => {
  const page = setup();
  Object.assign(page.schedule(), {scheduleStorage:'remote',localRetention:4,remoteRetention:30});
  await page.navigate({state:'idle'}, 'system-snapshot/schedule');
  const form = page.settings, f = form.elements;
  assert.equal(f.localRetention.value, '4');
  assert.equal(f.remoteRetention.value, '30');
  for (const bad of ['', '-1', '3.5', '10001']) {
    f.localRetention.value = bad;
    await form.onsubmit({preventDefault() {}});
    assert.match(page.settingsStatus.textContent, /whole number/);
    assert.equal(page.schedule().localRetention, 4);
    assert.equal(page.schedule().remoteRetention, 30);
  }
  f.localRetention.value = '0';
  f.remoteRetention.value = '10000';
  await form.onsubmit({preventDefault() {}});
  assert.equal(page.schedule().localRetention, 0);
  assert.equal(page.schedule().remoteRetention, 10000);
  assert.deepEqual(page.deleted, []);
  assert.deepEqual(page.remoteDeleted, []);
  assert.deepEqual(page.errors, []);
});

test('background upload locks destructive actions and refreshes after verified remote-only cleanup', async () => {
  const page = setup();
  page.configure({protocol:'sftp',host:'storage.example.test',port:22,remotePath:'/store'});
  Object.assign(page.schedule(), {pending:'snapshot.zip',uploadStatus:'Uploading snapshot'});
  await page.navigate({state:'complete',action:'create'});
  assert.equal(page.create.disabled,true);
  assert.equal(page.localBar.querySelector('[data-select-all]').disabled,true);
  assert.equal(page.remoteBar.querySelector('[data-select-all]').disabled,true);
  await page.clickDelete(true);
  assert.deepEqual(page.confirmations,[]);
  page.removeLocal();
  Object.assign(page.schedule(), {pending:'',uploadStatus:'Uploaded successfully; stored on remote server only'});
  await page.tick();
  assert.equal(page.create.disabled,false);
  assert.match(page.list.innerHTML,/No system snapshots yet/);
  assert.match(page.transfer.textContent,/remote server only/);
});

test('polling an automatic local job preserves unsaved changes to the schedule', async () => {
  const page = setup();
  Object.assign(page.schedule(),{lastRun:'2026-12-28T02:00:00Z',scheduleStorage:'local'});
  await page.navigate({state:'idle'},'system-snapshot/schedule');
  page.settings.elements.scheduleStorage.value='remote-only';
  page.settings.elements.localRetention.value='5';
  page.settings.elements.remoteRetention.value='20';
  page.schedule().lastRun='2026-12-29T02:00:00Z';
  page.schedule().pending='snapshot.zip';
  await page.tick({state:'running',action:'create'});
  assert.equal(page.create.disabled,true);
  assert.match(page.progressText.textContent,/Creating system snapshot/);
  await page.poll({state:'complete',action:'create'});
  assert.match(page.progressText.textContent,/retention/);
  assert.equal(page.create.disabled,true);
  Object.assign(page.schedule(), {pending:'',uploadStatus:'Local retention complete'});
  await page.tick();
  assert.equal(page.transfer.textContent,'Local retention complete');
  assert.equal(page.progress.hidden,true);
  assert.equal(page.create.disabled,false);
  assert.equal(page.settings.elements.scheduleStorage.value,'remote-only');
  assert.equal(page.settings.elements.localRetention.value,'5');
  assert.equal(page.settings.elements.remoteRetention.value,'20');
});

test('multi-delete is confirmed once, cancels safely and leaves failed local ZIPs selected', async () => {
  const page = setup();
  page.add(['second.zip','third.zip']);
  await page.navigate({state:'idle'});
  const all = page.localBar.querySelector('[data-select-all]');
  const remove = page.localBar.querySelector('[data-delete-selected]');
  all.checked = true;
  all.onchange();
  page.list.onchange({target: {closest: () => ({value:'second.zip',checked:false})}});
  assert.equal(all.indeterminate, true);
  await remove.onclick();
  assert.match(page.confirmations[0], /2 local snapshots/);
  assert.doesNotMatch(page.confirmations[0], /second.zip/);
  assert.deepEqual(page.deleted, []);
  page.confirm(true);
  page.failures.add('snapshot.zip');
  await remove.onclick();
  assert.deepEqual(page.deleted, ['third.zip']);
  assert.match(page.status.textContent, /1 of 2.*File in use/);
  assert.equal(all.indeterminate, true);
  page.failures.clear();
  await remove.onclick();
  assert.deepEqual(page.deleted, ['third.zip','snapshot.zip']);
  assert.equal(remove.disabled, true);
  assert.deepEqual(page.remoteDeleted, []);
});

test('remote Select all only removes eligible ZIPs on the scanned destination', async () => {
  const page = setup();
  page.configure({protocol:'sftp',host:'storage.example.test',port:22,remotePath:'/store'});
  page.add(['a.zip']);
  await page.navigate({state:'idle'});
  const all = page.remoteBar.querySelector('[data-select-all]');
  all.checked = true;
  all.onchange();
  page.confirm(true);
  await page.remoteBar.querySelector('[data-delete-selected]').onclick();
  assert.match(page.confirmations[0], /2 remote snapshots.*storage.example.test/);
  assert.deepEqual(page.remoteDeleted, ['a.zip','b.zip']);
  assert.deepEqual(page.deleted, []);
  assert.match(page.remoteList.innerHTML,/other\.zip/);
  assert.equal(page.remoteBar.hidden, true);
});

test('snapshot rows show their creation date and time', async () => {
  const page = setup();
  await page.navigate({state: 'idle'});
  assert.match(page.list.innerHTML, /Created <time datetime="2026-12-18T21:07:50Z">Dec 18, 2026, 9:07 PM UTC<\/time>/);
});

test('manual and restore destination choices are independent of the saved schedule',async()=>{
  const page=setup(['daily','other'].map(id=>({id,name:id,protocol:'sftp',host:id+'.example.test',remotePath:'/snapshots',port:22})));
  await page.navigate({state:'idle'},'backups/system-snapshot');
  assert.equal(page.scheduleTarget.value,'daily');
  page.storage.value='remote-only';
  page.storage.onchange();
  page.manualTarget.value='other';
  await page.start();
  assert.deepEqual(page.targetRequests,['other']);
  assert.equal(page.scheduleTarget.value,'daily');
  assert.deepEqual(page.errors,[]);
  const restore=setup(['daily','other'].map(id=>({id,name:id,protocol:'sftp',host:id+'.example.test',remotePath:'/snapshots',port:22})));
  await restore.navigate({state:'idle'});
  restore.restoreTarget.value='other';
  await restore.restoreTarget.onchange();
  assert.deepEqual(restore.scans,['/api/system-snapshots/remote?destinationID=daily','/api/system-snapshots/remote?destinationID=other']);
  assert.equal(restore.scheduleTarget.value,'daily');
});

test('snapshot destination form and list are separate from website backups',async()=>{
  const page=setup([{id:'daily',name:'Daily',protocol:'sftp',host:'daily.example.test',remotePath:'/snapshots',port:22}]);
  await page.navigate({state:'idle'},'system-snapshot/destinations');
  assert.equal(page.destinationsView.hidden,false);
  assert.equal(page.createView.hidden,true);
  assert.match(page.targetList.innerHTML,/daily.example.test/);
  await page.navigate({state:'idle'},'system-snapshot/add-destination');
  assert.equal(page.editor.hidden,false);
  assert.equal(page.destinationsView.hidden,true);
  const form=page.targetForm;
  Object.assign(form.elements.protocol,{value:'ftps'});
  form.elements.protocol.onchange();
  form.elements.host.value='new.example.test';
  form.elements.password.value='fixture';
  await form.onsubmit({preventDefault(){}});
  assert.equal(page.actions[0].action,'add');
  assert.equal(page.actions[0].destination.port,21);
  assert.equal(page.actions[0].destination.host,'new.example.test');
  assert.equal(form.elements.password.value,'');
  assert.deepEqual(page.errors,[]);
});

test('manual creation shows indeterminate progress until the server completes', async () => {
  const page = setup();
  assert.equal(page.progress.hidden, true);
  assert.equal(page.create.next, page.progress);
  await page.start();
  assert.deepEqual(page.requests, ['local']);
  assert.match(page.progressText.textContent, /queued/);
  assert.equal(page.bar.value, undefined);
  await page.poll({state: 'running', action: 'create'});
  assert.match(page.progressText.textContent, /Creating system snapshot/);
  assert.equal(page.bar.value, undefined);
  await page.poll({state: 'complete', action: 'create'});
  assert.equal(page.bar.value, 100);
  assert.equal(page.progressText.textContent, 'System snapshot created.');
  assert.equal(page.create.disabled, false);
  await page.navigate({state: 'idle'});
  assert.match(page.list.innerHTML, /snapshot\.zip/);
});

test('returning to a running creation restores progress through connection failures', async () => {
  const page = setup();
  await page.navigate({state: 'queued'});
  assert.match(page.status.textContent, /in progress/);
  await page.poll({state: 'running', action: 'create'});
  assert.equal(page.progress.hidden, false);
  assert.equal(page.status.textContent, '');
  assert.equal(page.create.disabled, true);
  await page.poll(new Error('offline'));
  assert.match(page.progressText.textContent, /reconnect/);
  assert.equal(page.bar.hidden, false);
  await page.poll({state: 'failed', error: 'Out of storage'});
  assert.equal(page.progressText.textContent, 'Out of storage');
  assert.equal(page.bar.hidden, true);
  assert.equal(page.create.disabled, false);
});

test('a rejected create request shows the error and allows a retry', async () => {
  const page = setup();
  await page.rejectStart('Snapshot storage is unavailable');
  assert.equal(page.bar.hidden, true);
  assert.equal(page.progressText.textContent, 'Snapshot storage is unavailable');
  assert.equal(page.create.disabled, false);
  assert.deepEqual(page.errors, ['Snapshot storage is unavailable']);
});

test('a restore keeps its status separate from the creation progress bar', async () => {
  const page = setup();
  await page.navigate({state: 'running', action: 'restore'});
  assert.equal(page.progress.hidden, true);
  assert.match(page.status.textContent, /restore in progress/);
  await page.poll({state: 'complete', action: 'restore'});
  assert.equal(page.progress.hidden, true);
  assert.match(page.status.textContent, /restored/);
});

test('the local Delete action names the ZIP, waits for confirmation, and refreshes the list', async () => {
  const page = setup();
  await page.navigate({state: 'idle'});
  assert.match(page.list.innerHTML, /data-snapshot-delete="snapshot\.zip"/);
  await page.clickDelete(false);
  assert.match(page.confirmations[0], /local snapshot.*snapshot\.zip/);
  assert.deepEqual(page.deleted, []);
  await page.clickDelete(true);
  assert.deepEqual(page.deleted, ['snapshot.zip']);
  assert.match(page.status.textContent, /Deleted snapshot\.zip from local storage/);
  assert.match(page.list.innerHTML, /No system snapshots yet/);
});

test('the local Delete action is blocked during snapshot creation', async () => {
  const page = setup();
  await page.navigate({state: 'running', action: 'create'});
  await page.clickDelete(true);
  assert.deepEqual(page.confirmations, []);
  assert.deepEqual(page.deleted, []);
});

test('the upload reports transferred bytes and waits for the saved snapshot response', async () => {
  const page = setup();
  assert.equal(page.uploadProgress.hidden, true);
  assert.equal(page.uploadForm.progress, page.uploadProgress);
  const uploading = page.startUpload();
  const xhr = page.uploads[0];
  assert.equal(xhr.method, 'POST');
  assert.equal(xhr.url, '/api/system-snapshots/upload');
  assert.equal(xhr.data.get('snapshot').name, 'local.zip');
  assert.equal(page.uploadProgress.hidden, false);
  assert.equal(page.uploadInput.disabled, true);
  xhr.upload.onprogress({lengthComputable: false, loaded: 256, total: 0});
  assert.equal(page.uploadBar.value, undefined);
  xhr.upload.onprogress({lengthComputable: true, loaded: 256, total: 1024});
  assert.equal(page.uploadBar.value, 25);
  assert.equal(page.uploadPercent.textContent, '25%');
  xhr.upload.onload();
  assert.equal(page.uploadBar.value, 100);
  assert.match(page.uploadStatus.textContent, /Waiting for the server/);
  assert.equal(page.uploadInput.disabled, true);
  page.finishUpload();
  await uploading;
  assert.match(page.uploadStatus.textContent, /Snapshot uploaded/);
  assert.match(page.list.innerHTML, /uploaded\.zip/);
  assert.equal(page.uploadInput.disabled, false);
  assert.equal(page.uploadInput.value, '');
});

test('upload errors keep the selected ZIP available for retry', async () => {
  const page = setup();
  const firstAttempt = page.startUpload();
  const rejected = page.uploads[0];
  rejected.upload.onload();
  rejected.status = 507;
  rejected.response = {error: 'Not enough storage for this ZIP.'};
  rejected.onload();
  await firstAttempt;
  assert.equal(page.uploadStatus.textContent, 'Not enough storage for this ZIP.');
  assert.equal(page.uploadBar.hidden, true);
  assert.equal(page.uploadPercent.textContent, '');
  assert.equal(page.uploadInput.disabled, false);
  assert.equal(page.uploadInput.value, 'local.zip');
  const retry = page.uploadForm.onsubmit({preventDefault() {}});
  assert.equal(page.uploadBar.hidden, false);
  const interrupted = page.uploads[1];
  interrupted.onerror();
  await retry;
  assert.match(page.uploadStatus.textContent, /connection was interrupted/);
  assert.equal(page.uploadInput.disabled, false);
});

test('snapshot history displays run outcomes and filters by trigger and status',async()=>{
 const page=setup();
 await page.navigate({state:'idle'},'system-snapshot/history');
 assert.equal(page.historyView.hidden,false);
 assert.equal(page.scheduleView.hidden,true);
 assert.match(page.historyCount.textContent,/No snapshot runs/);
 const started='2026-12-18T21:07:50Z';
 page.historyItems.push({name:'first.zip',automatic:true,started,storage:'remote-only',destination:'Example storage',size:1048576,state:'complete',detail:'Verified'},
  {name:'second.zip',automatic:false,started,storage:'local',state:'failed',detail:'Capture failed'});
 await page.refreshHistory.onclick();
 assert.match(page.historyTable.innerHTML,/Example storage/);
 assert.match(page.historyTable.innerHTML,/1.0 MB/);
 page.historyType.value='manual';page.historyType.onchange();
 assert.doesNotMatch(page.historyTable.innerHTML,/first.zip/);
 assert.match(page.historyTable.innerHTML,/Capture failed/);
 page.historyState.value='complete';page.historyState.onchange();
 assert.equal(page.historyTable.innerHTML,'');
 assert.match(page.historyCount.textContent,/0 of 2/);
});

test('history links to the correct source and restore uses the validated local name only after confirmation',async()=>{
 const page=setup();
 const started='2026-12-18T21:07:50Z';
 page.historyItems.push(
  {started,name:'first.zip',source:'remote',destinationID:'other',storage:'remote-only',size:100,state:'complete'},
  {started,name:'second.zip',source:'local',storage:'remote',size:100,state:'warning'},
  {started,name:'failed.zip',storage:'remote',state:'failed'},
  {started,name:'expired.zip',storage:'local',state:'complete'});
 await page.navigate({state:'idle'},'system-snapshot/history');
 const html=page.historyTable.innerHTML;
 assert.match(html,/remote\?destinationID=other&size=100&download=first.zip/);
 assert.match(html,/system-snapshots\?download=second.zip/);
 assert.equal((html.match(/>Restore<\/button>/g)||[]).length,2);
 assert.equal((html.match(/>Download<\/a>/g)||[]).length,2);
 assert.match(html,/Check storage/);
 await page.restore('second.zip');
 assert.deepEqual(page.inspections,['second.zip']);
 assert.deepEqual(page.restores,[]);
 await page.restore('first.zip','other','100','RESTORE ENTIRE LITECP');
 assert.deepEqual(page.retrievals,[['/api/system-snapshots/remote?destinationID=other&size=100','first.zip']]);
 assert.match(page.confirmations.at(-1),/first.zip.*2 websites/);
 assert.deepEqual(page.restores,['remote-validated.zip']);
 assert.deepEqual(page.errors,[]);
});

test('remote inventory offers download and restore separately and cancellation keeps the validated ZIP',async()=>{
 const page=setup([{id:'target',name:'Remote',host:'remote.test',port:22,protocol:'sftp',remotePath:'/snapshots'}]);
 await page.navigate({state:'idle'});
 assert.match(page.remoteList.innerHTML,/remote\?destinationID=target&download=a.zip/);
 assert.match(page.remoteList.innerHTML,/data-snapshot-inspect="a.zip" data-destination="target"/);
 await page.restore('a.zip','target','0');
 assert.deepEqual(page.restores,[]);
 assert.match(page.status.textContent,/cancelled.*remote-validated.zip/);
 assert.deepEqual(page.errors,[]);
});

function historyRun(name,fields={}){
 return {name,started:'2026-12-18T21:07:50Z',size:1024,storage:'local',source:'local',state:'complete',...fields};
}
test('history Delete selects a location, requires confirmation and preserves the opposite copy',async()=>{
 const p=setup();
 const run=historyRun('both.zip',{storage:'remote',destinationID:'second',deleteRemoteLocation:'SFTP remote.test:22/vault'});
 p.historyItems.push(run);
 await p.navigate({},'system-snapshot/history');
 assert.match(p.historyTable.innerHTML,/>Delete<\/button>/);
 await p.selectHistory(run,true);
 assert.equal(p.confirmations.length,0);
 p.chooseStorage('remote');
 await p.selectHistory(run,true);
 assert.match(p.confirmations[0],/remote.test:22\/vault/);
 assert.deepEqual(p.historyDeletes,[]);
 p.confirm(true);
 await p.selectHistory(run,true);
 assert.deepEqual(p.historyDeletes,[['both.zip','second',1024]]);
 assert.match(p.historyTable.innerHTML,/Remote copy deleted/);
 assert.match(p.historyTable.innerHTML,/system-snapshots\?download=both.zip/);
 assert.equal(p.historyItems.length,1);
 assert.deepEqual(p.errors,[]);
});
test('history Select all spans filtered pages, skips ineligible rows and allows partial retry',async()=>{
 const p=setup();
 for(let i=0;i<13;i++)p.historyItems.push(historyRun('job'+i+'.zip',{automatic:true}));
 p.historyItems.push(historyRun('failed.zip',{automatic:true,state:'failed'}),historyRun('expired.zip',{automatic:true,source:''}),historyRun('manual.zip'));
 await p.navigate({},'system-snapshot/history');
 p.selectHistory(p.historyItems.at(-1));
 assert.equal(p.allHistory.indeterminate,true);
 p.historyType.value='scheduled';p.historyType.onchange();
 assert.equal(p.deleteHistory.disabled,true);
 p.allHistory.checked=true;p.allHistory.onchange();
 p.failures.add('job4.zip');p.confirm(true);
 await p.deleteHistory.onclick();
 assert.equal(p.historyDeletes.length,13);
 assert.equal(p.historyDeletes.every(([name])=>name.startsWith('job')),true);
 assert.match(p.status.textContent,/12 of 13 ZIPs.*Size changed/);
 assert.equal(p.deleteHistory.disabled,false);
 p.failures.clear();await p.deleteHistory.onclick();
 assert.equal(p.historyDeletes.length,14);
 assert.equal(p.historyDeletes.at(-1)[0],'job4.zip');
 assert.equal(p.deleteHistory.disabled,true);
 assert.deepEqual(p.errors,[]);
});
test('multiple history selections delete only the explicitly chosen copies at each destination',async()=>{
 for(const scope of ['both','local','remote']){
  const p=setup();
  for(const id of ['one','two'])p.historyItems.push(historyRun(id+'.zip',{storage:'remote',destinationID:id,deleteRemoteLocation:'SFTP '+id}));
  await p.navigate({},'system-snapshot/history');
  p.historyItems.forEach(item=>p.selectHistory(item));
  p.chooseStorage(scope);p.confirm(true);
  await p.deleteHistory.onclick();
  const locations=p.historyDeletes.map(row=>row[1]);
  assert.deepEqual(locations,scope==='both'?['one','two','local','local']:scope==='local'?['local','local']:['one','two']);
  assert.equal(p.historyItems.length,2);
  assert.deepEqual(p.errors,[]);
 }
});
test('history clears stale selections on target changes and locks deletion during a job',async()=>{
 const p=setup();
 const run=historyRun('remote.zip',{storage:'remote-only',source:'remote',destinationID:'old',deleteRemoteLocation:'Remote'});
 p.historyItems.push(run);
 await p.navigate({},'system-snapshot/history');
 p.selectHistory(run);
 run.destinationID='changed';
 await p.refreshHistory.onclick();
 assert.equal(p.deleteHistory.disabled,true);
 p.historyItems.unshift(historyRun('active.zip',{state:'running'}));
 await p.refreshHistory.onclick();
 p.confirm(true);await p.selectHistory(run,true);
 assert.equal(p.allHistory.disabled,true);
 assert.deepEqual(p.historyDeletes,[]);
});
