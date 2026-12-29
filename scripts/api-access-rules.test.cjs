const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const source = fs.readFileSync(__dirname + '/../web/api-access.js', 'utf8');
const sso = 'sso.admin_login';
const metrics = 'panel.overview.metrics.get';
const snapshots = ['panel.system_snapshots.get', 'panel.system_snapshots.post', 'panel.system_snapshots.restore.post'];
const flush = () => new Promise(resolve => setImmediate(resolve));

async function editRule(selected) {
  const rule = {id: 'app', name: 'App', permissions: selected};
  const permissions = [sso, metrics, ...snapshots, 'sites.list', 'whmcs.admin_sso'].map(name =>
    ({name, group: 'Test', description: name}));
  const requests = [];
  const window = {LiteCPFeatures: {}, LiteCP: {
    escapeHTML: String,
    api: async (path, options) => {
      if (options) requests.push(options.body);
      return {rules: [rule], credentials: [], permissions};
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
    getAll(name) { return boxes.filter(box => box.checked && name === 'permissions').map(box => box.value); }
  }
  vm.runInNewContext(source, {window, document, FormData, location: {hash: ''}});
  window.LiteCPFeatures.navigate('api-access');
  await flush();
  Object.defineProperty(querySelector('[data-api-editor]'), 'innerHTML', {
    set(html) {
      boxes = [...html.matchAll(/name="permissions" value="([^"]+)"([^>]*)>/g)].map(([, value, attrs]) => {
        const label = {textContent: value, hidden: false};
        return {value, checked: attrs.includes('checked'), closest: () => label};
      });
    }
  });
  const group = {querySelectorAll: () => boxes.map(box => box.closest())};
  const form = querySelector('form');
  form.querySelectorAll = selector => selector === 'fieldset' ? [group] : boxes;
  page.onclick({target: {closest: () => ({dataset: {apiEditRule: rule.id}, hasAttribute: () => false})}});
  return {
    count() { return querySelector('[data-api-selected-count]').textContent; },
    filter(value) { querySelector('[data-api-permission-search]').oninput({target: {value}}); },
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
