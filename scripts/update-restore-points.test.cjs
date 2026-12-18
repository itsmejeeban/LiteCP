const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const code = fs.readFileSync('web/update-restore-points.js', 'utf8');
const apiPath = '/api/updates/restore-points';
const points = [{id: 'update-abcd1234', version: '6.0.14', savedAt: '2026-11-10T12:00:00Z', sizeBytes: 3000, state: 'verified', restorable: true}];

function fixture({accepted = true, warning = '', savedPoints = points, restoreResponse, restoreError} = {}) {
  const calls = [], prompts = [], events = [], listeners = new Map();
  const save = {}, limit = {}, refresh = {}, status = {};
  const list = {querySelectorAll: () => [], addEventListener(_event, listener) { this.click = listener; }};
  const form = {
    elements: {limit}, querySelector: () => save,
    addEventListener(_event, listener) { this.submit = listener; }
  };
  const elements = {
    '#updateRestoreRetentionForm': form,
    '#refreshUpdateRestorePoints': refresh,
    '#updateRestorePointsStatus': status,
    '#updateRestorePointsList': list
  };
  const app = {classList: {contains: () => false}};
  const card = {querySelector: selector => elements[selector]};
  refresh.addEventListener = () => {};
  const cp = {
    api: async (url, options) => {
      calls.push([url, options?.method, options?.body?.limit ?? options?.body?.confirm]);
      if (options?.method === 'PUT') return {limit: options.body.limit, points: [], warning};
      if (options?.method === 'DELETE') return {limit: 3, points: []};
      if (options?.method === 'POST') {
        if (restoreError) throw restoreError;
        return restoreResponse;
      }
      return {limit: 3, points:savedPoints};
    },
    escapeHTML: String, formatBytes: () => '3 KB', formatDateTime: () => 'Nov 10'
  };
  function emit(event) {
    events.push(event);
    listeners.get(event.type)?.(event);
  }
  vm.runInNewContext(code, {
    window: {
      LiteCP: cp, LiteCPFeatures: {}, addEventListener(type, callback) { listeners.set(type, callback); }, dispatchEvent: emit,
      LiteCPDialogs: {confirm: async (message, options) => {
        prompts.push([message, options.danger]);
        return accepted;
      }}
    },
    document: {querySelector: selector => selector === '#appView' ? app : card},
    location: {hash: '#settings/update'},
    MutationObserver: class {observe() {}}, Event, CustomEvent
  });
  return {calls, prompts, list, status, form, limit, events, emit};
}

const settled = () => new Promise(resolve => setImmediate(resolve));

test('lists saved update restore points and asks before permanently deleting one', async () => {
  const ui = fixture();
  await settled();
  assert.equal(ui.limit.value, 3);
  assert.match(ui.list.innerHTML, /LiteCP 6\.0\.14/);
  assert.match(ui.list.innerHTML, /3 KB/);
  const button = {dataset: {deletePoint: 'update-abcd1234'}};
  ui.list.click({target: {closest: () => button}});
  await settled();
  assert.deepEqual(ui.prompts, [['Permanently delete restore point update-abcd1234 and its recovery files?', true]]);
  assert.deepEqual(ui.calls, [[apiPath, undefined, undefined], [apiPath + '/update-abcd1234', 'DELETE', undefined]]);
  assert.equal(ui.status.textContent, 'Restore point deleted.');
});

test('lowering the limit requires confirmation and displays retention warnings', async () => {
  for (const accepted of [false, true]) {
    const ui = fixture({accepted, warning: 'Cleanup needs attention.'});
    await settled();
    ui.limit.valueAsNumber = 0;
    ui.form.submit({preventDefault() {}});
    await settled();
    assert.equal(ui.prompts.length, 1);
    if (accepted) {
      assert.deepEqual(ui.calls.at(-1), [apiPath, 'PUT', 0]);
      assert.equal(ui.status.textContent, 'Cleanup needs attention.');
    } else {
      assert.equal(ui.calls.length, 1);
      assert.equal(ui.limit.value, 3);
    }
  }
});

test('asks before restoring the saved binary and tracks the accepted worker', async () => {
  let resolveRestore;
  const restoreResponse = new Promise(resolve => { resolveRestore = resolve; });
  const ui = fixture({restoreResponse});
  await settled();
  assert.match(ui.list.innerHTML, /data-restore-point="update-abcd1234"[^>]*>Restore<\/button>[\s\S]+data-delete-point="update-abcd1234"/);
  ui.list.click({target: {closest: () => ({dataset: {restorePoint: points[0].id}})}});
  await settled();
  assert.match(ui.prompts[0][0], /restart using the saved panel binary/);
  assert.equal(ui.prompts[0][1], true);
  assert.deepEqual(ui.calls.at(-1), [apiPath + '/update-abcd1234/restore', 'POST', true]);
  assert.equal(ui.status.textContent, 'Requesting the LiteCP restore…');
  assert.equal(ui.events.length, 0);
  resolveRestore({state:'running',operation:'restore',version:'6.0.14'});
  await settled();
  assert.equal(ui.status.textContent, 'Restore requested. Follow the progress above.');
  assert.equal(ui.events[0].type, 'litecp:update-started');
  assert.equal(ui.events[0].detail.operation, 'restore');
  assert.equal(ui.limit.disabled, true);
  ui.emit(new Event('litecp:update-settled'));
  await settled();
  assert.equal(ui.limit.disabled, false);
  assert.deepEqual(ui.calls.at(-1), [apiPath, undefined, undefined]);
});

test('unavailable points cannot restore, and cancelling a valid point leaves it alone', async () => {
  const unavailable = {...points[0], id: 'update-missing1', restorable: false, state: 'earlier'};
  const ui = fixture({accepted: false, savedPoints: [points[0], unavailable]});
  await settled();
  assert.match(ui.list.innerHTML, /data-restore-point="update-missing1"[^>]*disabled[^>]*title="Recovery data is unavailable/);
  ui.list.click({target: {closest: () => ({dataset: {restorePoint: unavailable.id}})}});
  await settled();
  assert.equal(ui.prompts.length, 0);
  ui.list.click({target: {closest: () => ({dataset: {restorePoint: points[0].id}})}});
  await settled();
  assert.equal(ui.prompts.length, 1);
  assert.equal(ui.calls.length, 1);
});

test('a rejected restore requests a status recheck without reporting that it started', async () => {
  const ui = fixture({restoreError: new Error('Recovery data failed verification.')});
  await settled();
  ui.list.click({target: {closest: () => ({dataset: {restorePoint: points[0].id}})}});
  await settled();
  assert.equal(ui.status.textContent, 'Recovery data failed verification.');
  assert.deepEqual(ui.events.map(event => event.type), ['litecp:update-status-check']);
});
