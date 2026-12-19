const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, '../web/system-snapshots.js'), 'utf8');
const flush = () => new Promise(setImmediate);

function element(children = {}) {
  return {
    textContent: '',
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
  const uploadForm = element({'input[type=file]': uploadInput});
  uploadForm.append = child => { uploadForm.progress = child; };
  const uploadBar = element();
  const uploadStatus = element();
  const uploadPercent = element();
  const uploadProgress = element({
    progress: uploadBar, '#snapshotUploadStatus': uploadStatus, '[data-snapshot-upload-percent]': uploadPercent
  });
  const status = element();
  const list = element();
  const settingsFields = [
    'name', 'protocol', 'host', 'port', 'bucket', 'username', 'password', 'remotePath',
    'hostKeySha256', 'frequency', 'cron'
  ];
  const settings = {insertAdjacentHTML() {}, elements: Object.fromEntries(settingsFields.map(name => [name, element()]))};
  const savedPicker = element();
  const savedDestination = element();
  const useSaved = element();
  const config = element({
    form: settings,
    '[data-snapshot-transfer]': element(),
    '[data-snapshot-remote-list]': element(),
    '[data-snapshot-scan]': element(),
    '[data-snapshot-host-label]': element(),
    '[data-snapshot-user-label]': element(),
    '[data-snapshot-password-label]': element(),
    '[data-snapshot-path-label]': element()
  });
  const card = element({
    '[data-snapshot-create]': create,
    '[data-snapshot-storage]': storage,
    '[data-snapshot-remote-required]': element(),
    '[data-snapshot-saved-picker]': savedPicker,
    '[data-snapshot-saved-destination]': savedDestination,
    '[data-snapshot-use-saved]': useSaved,
    '[data-snapshot-status]': status,
    '[data-snapshot-list]': list,
    '[data-snapshot-refresh]': element(),
    '[data-snapshot-upload]': uploadForm
  });
  card.querySelectorAll = () => [create];

  const responses = [];
  const timers = [];
  const errors = [];
  const requests = [];
  const confirmations = [];
  const deleted = [];
  const uploads = [];
  const savedChoices = [];
  let snapshotDestination;
  let snapshots = [{name: 'snapshot.zip', size: 1024, createdAt: '2026-12-18T21:07:50Z'}];
  let confirmDelete = false;
  const location = {hash: ''};
  const window = {
    LiteCPFeatures: {},
    addEventListener() {},
    LiteCPDialogs: {confirm: async message => { confirmations.push(message); return confirmDelete; }},
    LiteCP: {
      escapeHTML: String,
      formatDateTime(value, options) {
        assert.equal(value, '2026-12-18T21:07:50Z');
        assert.equal(options.year, 'numeric');
        return 'Dec 18, 2026, 9:07 PM UTC';
      },
      handleError: error => errors.push(error.message),
      async api(url, options) {
        if (url.endsWith('/settings')) {
          if (options?.method === 'POST') {
            savedChoices.push(options.body.useSavedDestination);
            snapshotDestination = savedDestinations.find(d => d.id === options.body.useSavedDestination);
          }
          return {savedDestinations, destination: snapshotDestination};
        }
        if (options?.method === 'POST') {
          requests.push(options.body.storage);
          return new Promise((resolve, reject) => { window.post = {resolve, reject}; });
        }
        if (options?.method === 'DELETE') {
          assert.equal(url, '/api/system-snapshots');
          assert.equal(options.body.confirm, true);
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
    window, document, location, setInterval() {}, setTimeout: callback => timers.push(callback),
    XMLHttpRequest: UploadRequest, FormData: class extends Map { append(name, value) { this.set(name, value); } }
  });
  return {
    create, progress, bar, progressText, status, list, errors, requests, confirmations, deleted,
    savedPicker, savedDestination, useSaved, storage, savedChoices,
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
    async navigate(response) {
      responses.push(response);
      location.hash = '#backups/system-snapshot';
      window.LiteCPFeatures.navigate('backups/system-snapshot');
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

test('snapshot rows show their creation date and time', async () => {
  const page = setup();
  await page.navigate({state: 'idle'});
  assert.match(page.list.innerHTML, /Created <time datetime="2026-12-18T21:07:50Z">Dec 18, 2026, 9:07 PM UTC<\/time>/);
});

test('remote mode stays selected while enabling a saved destination', async () => {
  const page = setup([{id: 'sftp-fixture', name: 'Storage', host: 'backup.example.test'}]);
  await page.navigate({state: 'idle'});
  assert.equal(page.savedPicker.hidden, true);
  page.storage.value = 'remote-only';
  page.storage.onchange();
  assert.equal(page.savedPicker.hidden, false);
  assert.equal(page.useSaved.disabled, true);
  assert.equal(page.create.disabled, true);
  page.savedDestination.value = 'sftp-fixture';
  page.savedDestination.onchange();
  await page.useSaved.onclick();
  assert.deepEqual(page.savedChoices, ['sftp-fixture']);
  assert.equal(page.savedPicker.hidden, true);
  assert.equal(page.create.disabled, false);
  assert.equal(page.storage.value, 'remote-only');
  await page.start();
  assert.deepEqual(page.requests, ['remote-only']);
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
