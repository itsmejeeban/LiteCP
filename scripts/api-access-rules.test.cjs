const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const source = fs.readFileSync(__dirname + '/../web/api-access.js', 'utf8');
const sso = 'sso.admin_login';
const metrics = 'panel.overview.metrics.get';
const snapshots = ['panel.system_snapshots.get', 'panel.system_snapshots.post', 'panel.system_snapshots.restore.post'];
const flush = () => new Promise(resolve => setImmediate(resolve));

async function editRule(selected, {create = false, assigned = false, confirm = false} = {}) {
  const rule = {id: 'app', name: 'App', permissions: selected};
  const permissions = [sso, metrics, ...snapshots, 'sites.list', 'whmcs.admin_sso'].map(name =>
    ({name, group: 'Test', description: name}));
  permissions.push({name:'blocked', group:'Test', description:'Unavailable', unavailable:'Unsupported'});
  const requests = [], prompts = [];
  const credentials = assigned ? [{identifier:'app-key',ruleIds:[rule.id]}] : [];
  const window = {LiteCPFeatures: {}, LiteCPDialogs: {
    confirm: async message => { prompts.push(message); return confirm; }
  }, LiteCP: {
    escapeHTML: String,
    api: async (path, options) => {
      if (options) requests.push(options.body);
      return {rules: [rule], credentials, permissions};
    }
  }};
  const nodes = new Map();
  const querySelector = key => {
    if (!nodes.has(key)) nodes.set(key, {value: '', focus() {}, replaceChildren() {}, querySelector});
    return nodes.get(key);
  };
  const page = {dataset: {}, querySelector, querySelectorAll: () => []};
  const document = {
    querySelector: () => ({after() {}, insertAdjacentElement() {}}),
    createElement: tag => tag === 'section' ? page : {dataset: {}, setAttribute() {}}
  };
  let boxes;
  class FormData {
    get(name) { return rule[name]; }
    getAll(name) { return boxes.filter(box => !box.disabled && box.checked && name === 'permissions').map(box => box.value); }
  }
  vm.runInNewContext(source, {window, document, FormData, location: {hash: ''}});
  window.LiteCPFeatures.navigate('api-access');
  await flush();
  Object.defineProperty(querySelector('[data-api-editor]'), 'innerHTML', {
    set(html) {
      assert.match(html, /type="button"[^>]*data-api-select-roles>Select all roles/);
      boxes = [...html.matchAll(/name="permissions" value="([^"]+)"([^>]*)>/g)].map(([, value, attrs]) => {
        const label = {textContent: value, hidden: false};
        return {value, disabled: attrs.includes('disabled'), checked: attrs.includes('checked'), closest: () => label};
      });
    }
  });
  const group = {querySelectorAll: () => boxes.map(box => box.closest())};
  const form = querySelector('form');
  form.querySelectorAll = selector => selector === 'fieldset' ? [group] : boxes.filter(box => !box.disabled);
  page.onclick({target: {closest: () => ({dataset: create ? {apiNew:'rule'} : {apiEditRule: rule.id}, hasAttribute: () => false})}});
  return {
    count() { return querySelector('[data-api-selected-count]').textContent; },
    prompts, requests,
    roles: querySelector('[data-api-select-roles]'),
    filter(value) {
      const input = querySelector('[data-api-permission-search]');
      input.value = value;
      input.oninput({target: input});
    },
    check(value) {
      const box = boxes.find(item => item.value === value);
      assert.equal(box.closest().hidden, false);
      box.checked = true;
      form.onchange();
    },
    selectStandard() { querySelector('[data-api-select-all]').onclick(); },
    async save() {
      form.onsubmit({preventDefault() {}});
      await flush();
      assert.equal(requests[0].operation, 'save-rule');
      return requests[0].rule.permissions;
    }
  };
}

test('selecting snapshot GET and POST keeps SSO and metrics, leaving restore off', async () => {
  const editor = await editRule([sso, metrics]);
  editor.filter('SNAP');
  editor.check(snapshots[0]);
  editor.check(snapshots[1]);
  assert.equal(editor.count(), '4 selected (2 outside this search)');
  editor.filter('');
  assert.equal(editor.count(), '4 selected');
  assert.deepEqual(await editor.save(), [sso, metrics, snapshots[0], snapshots[1]]);
});

test('filtered selection adds snapshot access while preserving the existing SSO and metrics grants', async () => {
  const editor = await editRule([sso, metrics]);
  editor.filter('snapshot');
  editor.selectStandard();
  assert.deepEqual(await editor.save(), [sso, metrics, ...snapshots]);
});

test('selecting standard permissions never grants either administrator sign-in permission', async () => {
  const editor = await editRule([metrics]);
  editor.selectStandard();
  assert.deepEqual(await editor.save(), [metrics, ...snapshots, 'sites.list']);
});

test('Select all roles in a new rule confirms sign-in and skips unavailable permissions', async () => {
  const editor = await editRule([], {create:true, confirm:true});
  assert.equal(editor.roles.textContent, 'Select all roles');
  await editor.roles.onclick();
  assert.match(editor.prompts[0], /sso.admin_login.*whmcs.admin_sso/);
  assert.equal(editor.count(), '7 selected');
  assert.equal(editor.roles.textContent, 'Deselect all roles');
  assert.equal(editor.requests.length, 0);
  assert.deepEqual(await editor.save(), [sso, metrics, ...snapshots, 'sites.list', 'whmcs.admin_sso']);
});

test('cancelling Select all roles leaves the original rule unchanged', async () => {
  const editor = await editRule([sso,metrics]);
  await editor.roles.onclick();
  assert.equal(editor.prompts.length, 1);
  assert.equal(editor.count(), '2 selected');
  assert.deepEqual(await editor.save(), [sso, metrics]);
});

test('selecting and clearing matching roles preserves other selections', async () => {
  const editor = await editRule([sso, metrics]);
  editor.filter('snapshot');
  assert.equal(editor.roles.textContent, 'Select matching roles');
  await editor.roles.onclick();
  assert.equal(editor.count(), '5 selected (2 outside this search)');
  assert.equal(editor.roles.textContent, 'Deselect matching roles');
  await editor.roles.onclick();
  assert.equal(editor.prompts.length, 0);
  editor.filter('no-matches');
  assert.equal(editor.roles.disabled, true);
  editor.filter('');
  assert.equal(editor.roles.disabled, false);
  assert.deepEqual(await editor.save(), [sso,metrics]);
});

test('Select all respects the restriction on adding custom SSO to an assigned rule', async () => {
  const editor = await editRule([metrics], {assigned:true, confirm:true});
  await editor.roles.onclick();
  assert.deepEqual(await editor.save(), [metrics, ...snapshots, 'sites.list', 'whmcs.admin_sso']);
});

test('Deselect all clears the draft without saving it', async () => {
  const editor = await editRule([sso, metrics, ...snapshots, 'sites.list', 'whmcs.admin_sso']);
  await editor.roles.onclick();
  assert.equal(editor.count(), '0 selected');
  assert.equal(editor.roles.textContent, 'Select all roles');
  assert.equal(editor.requests.length, 0);
  assert.equal(editor.prompts.length, 0);
});
