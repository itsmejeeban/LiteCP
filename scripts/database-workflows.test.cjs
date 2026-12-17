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
