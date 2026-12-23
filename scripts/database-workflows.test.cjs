const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const path=require('node:path');
const source=fs.readFileSync(path.join(__dirname,'../web/app.js'),'utf8');
const createSource=source.slice(source.indexOf('  async function createDatabase('),source.indexOf('  async function handleDatabaseAction('));

test('creating a database refreshes sizes after showing one-time credentials',async()=>{
  const calls=[],button={disabled:false};
  const form={querySelector:()=>null,reset(){},dispatchEvent(){}};
  const sandbox={databaseSiteID:'site',FormData:class{get(name){return {name:'db',username:'user',password:'test-only'}[name];}},Event:class{},$:()=>button,api:async url=>url==='/api/state'?{}:{host:'localhost',database:{name:'db',username:'user'},password:'test-only'},renderAll(){},showOneTimeCredentials(){calls.push('credentials');},loadDatabaseSizes(force){calls.push(force);},handleError(error){throw error;}};
  const create=vm.runInNewContext(createSource+';createDatabase',sandbox);
  await create({preventDefault(){},currentTarget:form});
  assert.deepEqual(calls,['credentials',true]);assert.equal(button.disabled,false);
});

function databaseWorkflow(api, clipboard) {
  const submit = {disabled: false};
  const controls = {
    '[data-database-create-and-copy]': {disabled: false},
    '[data-database-copy-status]': {textContent: ''},
    '[data-database-form-error]': {textContent: ''}
  };
  const calls = {credentials: [], errors: [], events: [], resets: 0, toasts: []};
  const form = {
    values: {name: 'db_generated', username: 'user_generated', password: 'test-only-password'},
    querySelector: selector => controls[selector],
    reset() { calls.resets++; },
    dispatchEvent(event) { calls.events.push(event.type); }
  };
  const sandbox = vm.createContext({
    window: {}, navigator: {clipboard}, Blob,
    ClipboardItem: class {
      constructor(data) { this.data = data; }
      getType(type) { return this.data[type]; }
    },
    databaseSiteID: 'site', currentState: null, api,
    FormData: class {
      constructor(sourceForm) { this.values = sourceForm.values; }
      get(name) { return this.values[name]; }
    },
    Event: class { constructor(type) { this.type = type; } },
    $: () => submit,
    renderAll() {},
    loadDatabaseSizes() {},
    showOneTimeCredentials: (...args) => calls.credentials.push(args),
    showToast: (...args) => calls.toasts.push(args),
    handleError: error => calls.errors.push(error.message)
  });
  vm.runInContext(fs.readFileSync(path.join(__dirname,'../web/password-copy.js'),'utf8'), sandbox);
  const create = vm.runInContext(createSource + ';createDatabase', sandbox);
  const copyButton = controls['[data-database-create-and-copy]'];
  return {
    submit, copyButton, calls, form,
    error: controls['[data-database-form-error]'],
    createAndCopy: () => create({preventDefault() {}, currentTarget: form, submitter: copyButton})
  };
}

const confirmedDatabase = {
  host: 'localhost', database: {name: 'db_confirmed', username: 'user_confirmed'}, password: 'confirmed-test-only-password'
};

test('one submission creates the database and copies the API-confirmed credentials once', async () => {
  const writes = [], copied = [];
  let resolveCreation, clipboardStarted = false;
  const creation = new Promise(resolve => { resolveCreation = resolve; });
  const ui = databaseWorkflow(async (url, options) => {
    if (!options) return {};
    writes.push(options);
    return creation;
  }, {
    write: async ([item]) => {
      clipboardStarted = true;
      const data = await item.getType('text/plain');
      copied.push(await data.text());
    }
  });
  const pending = ui.createAndCopy();
  assert.equal(clipboardStarted, true);
  assert.equal(copied.length, 0);
  assert.equal(ui.submit.disabled, true);
  assert.equal(ui.copyButton.disabled, true);
  await ui.createAndCopy();
  assert.equal(writes.length, 1);
  assert.deepEqual({...writes[0].body}, {siteId: 'site', ...ui.form.values});

  resolveCreation(confirmedDatabase);
  await pending;
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(copied, [
    'Host: localhost\nDatabase: db_confirmed\nUsername: user_confirmed\nPassword: confirmed-test-only-password'
  ]);
  assert.deepEqual(ui.calls.events, ['database-created']);
  assert.equal(ui.calls.credentials[0][2][3][1], confirmedDatabase.password);
  assert.equal(ui.calls.toasts[0][0], 'Database details copied');
  assert.equal(ui.copyButton.disabled, false);
});

test('failed database creation keeps the generated fields and does not write credentials', async () => {
  const copied = [];
  const ui = databaseWorkflow(async () => { throw Error('Database creation failed'); }, {
    write: async ([item]) => {
      const data = await item.getType('text/plain');
      copied.push(await data.text());
    }
  });
  await ui.createAndCopy();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(copied.length, 0);
  assert.equal(ui.calls.resets, 0);
  assert.equal(ui.calls.credentials.length, 0);
  assert.equal(ui.form.values.password, 'test-only-password');
  assert.equal(ui.error.textContent, 'Database creation failed');
  assert.equal(ui.copyButton.disabled, false);
});

test('clipboard and list refresh failures still show the created database credentials', async () => {
  const ui = databaseWorkflow(async (url, options) => {
    if (options) return confirmedDatabase;
    throw Error('Database list unavailable');
  }, {
    writeText: async () => { throw Error('Clipboard denied'); }
  });
  await ui.createAndCopy();
  assert.equal(ui.calls.credentials.length, 1);
  assert.equal(ui.calls.credentials[0][2][3][1], confirmedDatabase.password);
  assert.deepEqual(ui.calls.events, ['database-created']);
  assert.deepEqual(ui.calls.errors, []);
  assert.ok(ui.calls.toasts.some(([, message]) => message.includes('Use Copy credentials')));
  assert.ok(ui.calls.toasts.some(([title]) => title === 'Database list refresh failed'));
});

test('size refresh requested during an old query runs again for the newly created database',async()=>{
  const code=source.slice(source.indexOf('  let databaseSizes ='),source.indexOf('  function renderDatabases()'));
  const pending=[];
  const load=vm.runInNewContext(code+';loadDatabaseSizes',{api:()=>new Promise(resolve=>pending.push(resolve)),renderDatabases(){},showToast(){}});
  const first=load();await load(true);assert.equal(pending.length,1);
  pending[0]({sizes:{old:1}});await first;assert.equal(pending.length,2);
  pending[1]({sizes:{old:1,new:0}});await new Promise(resolve=>setImmediate(resolve));
});

test('assigning a standalone database refreshes its website and preserves the credentials', async () => {
  const code = source.slice(source.indexOf('  async function assignDatabaseWebsite('), source.indexOf('  async function createFirewallRule('));
  const database = {id: 'db', name: 'sample', username: 'sample_user'};
  const sites = [{id: 'z', domain: 'z.example.test'}, {id: 'a', domain: 'a.example.test'}];
  const calls = [];
  const button = {disabled: false};
  const sandbox = vm.createContext({
    currentState: {databases: [database], sites}, siteDatabaseSizes: {a: 12},
    window: {LiteCPDialogs: {select: async (message, choices, selected) => {
      assert.match(message, /sample/);
      assert.equal(selected, '');
      assert.equal(JSON.stringify(choices.map(choice => choice.value)), '["","a","z"]');
      return 'a';
    }}},
    async api(url, options) {
      calls.push(url);
      if (url === '/api/state') throw Error('State refresh temporarily unavailable');
      assert.equal(options.method, 'PUT');
      assert.equal(JSON.stringify(options.body), '{"id":"db","siteId":"a"}');
      return {database: {...database, siteId: 'a', domain: 'a.example.test'}};
    },
    renderAll: () => calls.push('render'),
    loadSiteSizes: force => { assert.equal(force, true); calls.push('sizes'); },
    showToast() {}
  });
  await vm.runInContext(code + ';assignDatabaseWebsite', sandbox)(database, button);
  assert.equal(sandbox.currentState.databases[0].domain, 'a.example.test');
  assert.equal(sandbox.currentState.databases[0].username, 'sample_user');
  assert.deepEqual(calls, ['/api/databases/website', '/api/state', 'render', 'sizes']);
  assert.equal(button.disabled, false);
});

test('the hosting database table links its assigned databases to phpMyAdmin', () => {
  const code = source.slice(source.indexOf('  function renderDatabaseWebsite('), source.indexOf('  function renderFirewall()'));
  const table = {};
  const sandbox = {
    currentState: {
      accessRole: 'hosting',
      sites: [{id: 'owned', domain: 'owned.example'}],
      databases: [
        {id: 'owned-db', siteId: 'owned', name: 'owned_db', username: 'owned_user'},
        {id: 'other-db', siteId: 'other', name: 'other_db', username: 'other_user'}
      ]
    },
    databaseSiteID: 'owned',
    document: {querySelector: () => null},
    $: selector => selector === '#databaseSearch' ? {value: ''} : table,
    icons: {},
    escapeHTML: String,
    databaseSizes: {},
    databaseSizesLoading: false,
    formatDate: () => ''
  };
  vm.runInNewContext(code + ';renderDatabases()', sandbox);
  assert.match(table.innerHTML, /<button[^>]+data-database-action="open" data-id="owned-db"[^>]+>owned_db<\/button>/);
  assert.doesNotMatch(table.innerHTML, /other-db/);
});

test('phpMyAdmin opens for hosting and administrators without putting credentials in the browser', async () => {
  const code = source.slice(source.indexOf('  async function handleDatabaseAction('), source.indexOf('  async function assignDatabaseWebsite('));
  for (const accessRole of ['hosting', undefined]) {
    const calls = [];
    const fields = [];
    const tab = {opener: {}, focus() { calls.push('focus'); }, close() { assert.fail('unexpected close'); }};
    const form = {
      append(field) { fields.push(field); },
      submit() { calls.push('submit'); },
      remove() { calls.push('remove'); }
    };
    const sandbox = {
      currentState: {accessRole, databases: [{id: 'owned-db', username: 'server-managed-user'}]},
      demoMode: false,
      window: {open(url, target) { assert.equal(url, 'about:blank'); calls.push(target); return tab; }},
      document: {createElement: tag => tag === 'form' ? form : {}, body: {append: child => assert.equal(child, form)}},
      async api(url, options) {
        calls.push(url);
        assert.equal(options.method, 'POST');
        assert.equal(JSON.stringify(options.body), '{"id":"owned-db"}');
        return {ticket: 'single-use-ticket'};
      },
      handleError(error) { throw error; }
    };
    const action = vm.runInNewContext(code + ';handleDatabaseAction', sandbox);
    await action({target: {closest: () => ({dataset: {databaseAction: 'open', id: 'owned-db'}})}});
    assert.match(calls[0], /^litecp_pma_/);
    assert.equal(form.target, calls[0]);
    assert.equal(form.method, 'POST');
    assert.equal(form.action, '/api/phpmyadmin/sign-on.php');
    assert.equal(tab.opener, null);
    if (accessRole === 'hosting') {
      assert.deepEqual(fields, [{type: 'hidden', name: 'id', value: 'owned-db'}]);
      assert.deepEqual(calls.slice(1), ['submit', 'remove', 'focus']);
    } else {
      assert.deepEqual(fields, [{type: 'hidden', name: 'ticket', value: 'single-use-ticket'}]);
      assert.deepEqual(calls.slice(1), ['/api/databases/phpmyadmin', 'submit', 'remove', 'focus']);
    }
  }
});
