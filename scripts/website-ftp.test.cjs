const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const { webcrypto } = require('node:crypto');

function panel(api, { writeText = async () => {}, write, state = () => null } = {}) {
  let dialog;
  class Element {
    constructor(tag) {
      this.children = new Map();
      this.listeners = {};
      this.disabled = false;
      this.open = false;
      this.value = '';
      const classes = new Set();
      this.classList = {
        remove: name => classes.delete(name),
        add: name => classes.add(name),
        contains: name => classes.has(name),
        toggle: (name, force) => force ? classes.add(name) : classes.delete(name)
      };
      if (tag === 'form') this.elements = { username: new Element(), password: new Element() };
    }
    querySelector(key) { if (!this.children.has(key)) this.children.set(key, new Element(key === 'form' ? 'form' : 'button')); return this.children.get(key); }
    querySelectorAll() { return [this.querySelector('form').elements.username, this.querySelector('form').elements.password, this.querySelector('[type=submit]'), this.querySelector('[data-ftp-generate-copy]'), this.querySelector('[data-ftp-close]')]; }
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); }
    async dispatch(type, event) { await Promise.all((this.listeners[type] || []).map(fn => fn(event))); }
    showModal() { this.open = true; }
    close() { this.open = false; }
    reportValidity() { return true; }
    reset() { dialog.dispatch('reset', {}); this.elements.username.value = ''; this.elements.password.value = ''; }
    focus() {}
  }
  const table = new Element(); const credentials = []; const toasts = [];
  const document = { body: { append() {} }, createElement() { return dialog = new Element(); }, querySelector() { return table; }, querySelectorAll() { return []; } };
  const sandbox = vm.createContext({
    document, crypto: webcrypto, navigator: { clipboard: { writeText, write } }, Blob,
    ClipboardItem: class {
      constructor(data) { this.data = data; }
      getType(type) { return this.data[type]; }
    },
    window: {
      LiteCP: {
        api, escapeHTML: String, state,
        showOneTimeCredentials: (...args) => credentials.push(args),
        showToast: (...args) => toasts.push(args)
      },
      LiteCPFeatures: { render() {} }
    }
  });
  vm.runInContext(fs.readFileSync(path.join(__dirname, '../web/password-copy.js'), 'utf8'), sandbox);
  sandbox.window.LiteCPPasswordCopy.enhance = () => {};
  vm.runInContext(fs.readFileSync(path.join(__dirname, '../web/website-ftp.js'), 'utf8'), sandbox);
  return {
    dialog, credentials, toasts,
    open: () => table.dispatch('click', { target: { closest: () => ({ dataset: { siteFtp: 'selected' } }) } }),
    submit: () => dialog.dispatch('submit', { preventDefault() {}, target: dialog.querySelector('form') }),
    click: (selector, target = dialog.querySelector(selector)) => dialog.dispatch('click', {
      target: { closest: candidate => candidate === selector ? target : null }
    })
  };
}
const connection = available => ({ available, items: [], host: 'server.test', port: 21, protocol: 'FTPS', directory: '/home/selected' });

test('FTP cannot create before connection loads or when service is unavailable', async () => {
  let resolve; let writes = 0;
  const ui = panel((url, options) => options ? (++writes, Promise.resolve({})) : new Promise(done => resolve = done));
  const opening = ui.open();
  assert.equal(ui.dialog.querySelector('form').elements.username.disabled, true);
  await ui.submit(); assert.equal(writes, 0);
  resolve(connection(false)); await opening; await ui.submit();
  assert.equal(writes, 0);
  assert.equal(ui.dialog.querySelector('[data-ftp-close]').disabled, false);
});

test('FTP successful creation shows credentials without a fallible list refresh', async () => {
  let reads = 0;
  const ui = panel(async (url, options) => { if (options) return {}; if (++reads > 1) throw Error('list unavailable'); return connection(true); });
  await ui.open();
  const fields = ui.dialog.querySelector('form').elements;
  fields.username.value = 'ftp_test'; fields.password.value = 'test-only-password';
  await ui.submit();
  assert.equal(reads, 1); assert.equal(ui.credentials.length, 1);
  assert.equal(ui.credentials[0][2].find(row => row[0] === 'Password')[1], 'test-only-password');
  assert.equal(ui.dialog.open, false);
});

test('failed connection keeps FTP writes disabled', async () => {
  let writes = 0;
  const ui = panel(async (url, options) => { if (options) { writes++; return {}; } throw Error('offline'); });
  await ui.open(); await ui.submit();
  assert.equal(writes, 0);
  assert.equal(ui.dialog.querySelector('[data-ftp-status]').textContent, 'offline');
});

test('one click creates the account once and copies its exact credentials after confirmation', async () => {
  const writes = [];
  const clipboard = [];
  let resolveCreation;
  const creation = new Promise(resolve => { resolveCreation = resolve; });
  let clipboardStarted = false;
  const ui = panel(async (url, options) => {
    if (!options) return connection(true);
    writes.push(options);
    return creation;
  }, {
    write: async ([item]) => {
      clipboardStarted = true;
      const value = await item.getType('text/plain');
      clipboard.push(await value.text());
    },
    state: () => ({ system: { hostname: 'ftps.example.test' } })
  });
  await ui.open();
  const first = ui.click('[data-ftp-generate-copy]');
  assert.equal(clipboardStarted, true);
  assert.equal(clipboard.length, 0);
  assert.equal(ui.dialog.querySelector('[data-ftp-generate-copy]').disabled, true);
  const { username, password } = ui.dialog.querySelector('form').elements;
  const expectedUsername = username.value;
  const expectedPassword = password.value;
  assert.match(expectedUsername, /^ftp_[a-z0-9]{12}$/);
  assert.equal(expectedPassword.length, 24);
  await ui.click('[data-ftp-generate-copy]');
  await ui.submit();
  assert.equal(writes.length, 1);
  assert.equal(writes[0].method, 'POST');
  assert.equal(writes[0].body.username, expectedUsername);
  assert.equal(writes[0].body.password, expectedPassword);

  resolveCreation({});
  await first;
  assert.deepEqual(clipboard, [[
    'Username: ' + expectedUsername,
    'Password: ' + expectedPassword,
    'Hostname: ftps.example.test',
    'IP address: server.test',
    'FTP port: 21',
    'Connection: FTPS',
    'Directory: /home/selected',
    'Passive ports: 50000-50049'
  ].join('\n')]);
  assert.equal(ui.credentials.length, 1);
  assert.equal(ui.toasts[0][0], 'FTP details copied');
  assert.equal(ui.dialog.open, false);
});

test('clipboard denial leaves the created account and its one-time credentials available', async () => {
  const writes = [];
  const ui = panel(async (url, options) => {
    if (!options) return connection(true);
    writes.push(options);
    return {};
  }, {
    writeText: async () => { throw Error('Clipboard denied'); },
    state: () => ({ accessRole: 'hosting' })
  });
  await ui.open();
  await ui.click('[data-ftp-generate-copy]');
  assert.equal(writes.length, 1);
  assert.equal(ui.credentials.length, 1);
  assert.equal(ui.credentials[0][2].find(row => row[0] === 'Password')[1], writes[0].body.password);
  assert.equal(ui.credentials[0][3], true);
  assert.equal(ui.dialog.open, false);
  assert.match(ui.toasts[0][1], /Use Copy credentials/);
});

test('hosting FTP lists administrator-managed logins with their home and without management actions', async () => {
  const ui = panel(async () => ({
    ...connection(true),
    directory: '/home/selected/public_html',
    items: [{id: 'admin', username: 'administrator_ftp', directory: '/home/selected', readOnly: true}]
  }), {state: () => ({accessRole: 'hosting'})});
  await ui.open();
  const list = ui.dialog.querySelector('[data-ftp-list]').innerHTML;
  assert.match(list, /administrator_ftp/);
  assert.match(list, /Directory<\/dt><dd>\/home\/selected<\/dd>/);
  assert.match(list, /Managed by your hosting administrator/);
  assert.doesNotMatch(list, /data-ftp-(edit|remove)/);
});

test('hosting create and copy keeps the inline page open and refreshes the accounts list', async () => {
  const items = [];
  const ui = panel(async (_url, options) => {
    if (options) {
      items.push({id: 'generated', username: options.body.username, directory: '/home/selected/public_html'});
      return {};
    }
    return {...connection(true), items};
  }, {state: () => ({accessRole: 'hosting'})});
  await ui.open();
  ui.dialog.classList.add('website-tool-inline');
  await ui.click('[data-ftp-generate-copy]');
  assert.equal(ui.dialog.open, true);
  assert.equal(ui.credentials.length, 1);
  const list = ui.dialog.querySelector('[data-ftp-list]').innerHTML;
  assert.match(list, new RegExp(items[0].username));
  assert.match(list, /data-ftp-edit="generated"/);
  assert.match(list, /data-ftp-remove="generated"/);
});

test('creation failure retains the generated fields and never copies them', async () => {
  const clipboard = [];
  const ui = panel(async (url, options) => {
    if (options) throw Error('FTP creation failed');
    return connection(true);
  }, {
    write: async ([item]) => {
      const value = await item.getType('text/plain');
      clipboard.push(await value.text());
    }
  });
  await ui.open();
  await ui.click('[data-ftp-generate-copy]');
  const { username, password } = ui.dialog.querySelector('form').elements;
  assert.match(username.value, /^ftp_[a-z0-9]{12}$/);
  assert.equal(password.value.length, 24);
  assert.equal(clipboard.length, 0);
  assert.equal(ui.credentials.length, 0);
  assert.equal(ui.toasts.length, 0);
  assert.equal(ui.dialog.querySelector('[data-ftp-status]').textContent, 'FTP creation failed');
  assert.equal(ui.dialog.querySelector('[data-ftp-generate-copy]').disabled, false);
  assert.equal(ui.dialog.open, true);
});

test('generate and copy is unavailable until FTPS loads and during password edits', async () => {
  let available = false;
  const clipboard = [];
  const ui = panel(async () => connection(available), { writeText: async value => clipboard.push(value) });
  const button = ui.dialog.querySelector('[data-ftp-generate-copy]');
  const opening = ui.open();
  assert.equal(button.disabled, true);
  await ui.click('[data-ftp-generate-copy]');
  await opening;
  assert.equal(button.disabled, true);
  await ui.click('[data-ftp-generate-copy]');
  available = true;
  await ui.open();
  assert.equal(button.disabled, false);
  await ui.click('[data-ftp-edit]', { dataset: { ftpEdit: 'existing', ftpUsername: 'ftp_existing' } });
  assert.equal(button.classList.contains('hidden'), true);
  await ui.click('[data-ftp-generate-copy]');
  assert.equal(ui.dialog.querySelector('form').elements.username.value, 'ftp_existing');
  assert.equal(clipboard.length, 0);
  await ui.dialog.dispatch('reset', {});
  assert.equal(button.classList.contains('hidden'), false);
});
