const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const source = fs.readFileSync('web/app.js', 'utf8');
const handler = source.slice(source.indexOf('  async function handlePHPChange('), source.indexOf('  async function handleServiceAction('));

async function switchPHP(version, answers) {
  const state = {
    sites: [{id:'site', phpVersion:'8.4', domain:'example.test'}],
    databases: [
      {id:'old', username:'old', siteId:'site', legacyAuth:true},
      {id:'first', username:'first_user', name:'primary', siteId:'site'},
      {id:'other', username:'unrelated', siteId:'another'},
      {id:'second', username:'second_user', name:'secondary', siteId:'site'}
    ]
  };
  const prompts = [], requests = [];
  const context = {
    currentState: state,
    window: {LiteCPFeatures: {askPassword: async message => {
      prompts.push(message);
      return answers.shift();
    }}},
    api: async (path, options) => {
      if (path === '/api/state') return state;
      requests.push(JSON.parse(JSON.stringify(options.body)));
    },
    showToast() {}, renderSites() {}, renderAll() {}, handleError(err) {throw err;}
  };
  const run = vm.runInNewContext(handler + '\nhandlePHPChange', context);
  await run({target:{closest: () => ({dataset:{id:'site'}, value:version})}});
  return {prompts, requests};
}

test('legacy PHP prompts only for this website’s incompatible databases and submits by ID', async () => {
  const {prompts, requests} = await switchPHP('7.4', ['first-secret','second-secret']);
  assert.equal(prompts.length, 2);
  assert.match(prompts[0], /first_user.*primary/);
  assert.match(prompts[1], /second_user.*secondary/);
  assert.deepEqual(requests, [{id:'site', version:'7.4', databasePasswords:{first:'first-secret',second:'second-secret'}}]);
});

test('cancelling a later password prompt sends no partial conversion request', async () => {
  const {requests} = await switchPHP('7.3', ['first-secret', null]);
  assert.deepEqual(requests, []);
});

test('modern PHP changes send no database credentials', async () => {
  const {prompts, requests} = await switchPHP('8.5', []);
  assert.deepEqual(prompts, []);
  assert.deepEqual(requests, [{id:'site', version:'8.5'}]);
});
