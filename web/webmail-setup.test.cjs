const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync(__dirname + '/webmail-setup.js', 'utf8');

function setup() {
  let result, top = 0;
  const log = {
    textContent: '', clientHeight: 260,
    get scrollHeight() { return this.textContent.split('\n').length * 20; },
    get scrollTop() { return top; },
    set scrollTop(value) { top = Math.max(0, Math.min(value, this.scrollHeight - this.clientHeight)); }
  };
  const nodes = new Map([['[data-setup-log]', log]]);
  function querySelector(selector) {
    if (!nodes.has(selector)) nodes.set(selector, {classList: {toggle() {}}});
    return nodes.get(selector);
  }
  Object.assign(querySelector('form'), {elements: {hostname: {}, port: {}}, querySelector, querySelectorAll: () => []});
  const panel = {querySelector, querySelectorAll: () => [], closest: () => null};
  const location = {hash: '#dashboard'};
  const state = {system: {webmailAvailable: false, webmailUrl: ''}};
  const requests = [], events = [];
  let poll;
  const document = {createElement: () => panel, querySelector: () => ({append() {}}), addEventListener(name, fn) { this[name] = fn; }};
  const cp = {state: () => state, api: async path => { requests.push(path); return result; }};
  const window = {LiteCP: cp, LiteCPFeatures: {}, dispatchEvent(event) { events.push(event.detail); }};
  class CustomEvent { constructor(name, options) {this.detail = options.detail;} }
  vm.runInNewContext(source, {window, document, location, CustomEvent,
    clearTimeout() {poll = undefined;}, setTimeout(callback) {poll = callback;return 1;}});
  return {
    cp, state, requests, events, document,
    get poll() {return poll;},
    navigate(hash, response) {
      result = response;
      location.hash = hash;
      window.LiteCPFeatures.navigate(hash.split('/')[0].slice(1));
    },
    tick(response) { result = response;return poll(); },
    log, details: querySelector('[data-setup-details]'), status: querySelector('[data-setup-status]'),
    refresh(status, lines) {
      location.hash = '#email/configure-webmail';
      result = {status, configured: status==='complete', log: lines, stage: 'install'};
      return querySelector('[data-setup-refresh]').onclick();
    }
  };
}

const progress = Array(40).fill('Installing packages');
test('a failed setup reveals the Postfix error even when rollback messages follow it', async () => {
  const ui = setup();
  const lines = [...progress, 'Job for postfix.service failed because the control process exited with error code.',
    'Feature installation failed. Previous Nginx entry-point configuration restored.',
    'Installation downloads and working files retained at /var/backups/litecp/feature-install-example'];
  await ui.refresh('failed', lines);
  assert.match(ui.status.textContent, /Postfix failed to start/);
  assert.equal(ui.details.open, true);
  assert.equal(ui.log.textContent, lines.join('\n'));
  assert.equal(ui.log.scrollTop, ui.log.scrollHeight - ui.log.clientHeight);
});

const settle = () => new Promise(resolve => setImmediate(resolve));
const running = {status:'running', configured:false};
const complete = {status:'complete', configured:true, url:'https://mail.example.net:8444/'};
test('sidebar navigation keeps checking running setup without loading logs outside Configure Webmail', async () => {
  const ui = setup();
  ui.navigate('#email/configure-webmail', running);
  await settle();
  assert.equal(ui.state.system.webmailSetupRunning, true);
  ui.navigate('#email/delivery', running);
  await settle();
  await ui.tick(complete);
  assert.deepEqual(ui.requests, ['/api/mail/webmail-configure', '/api/mail/webmail-configure?statusOnly=1', '/api/mail/webmail-configure?statusOnly=1']);
  assert.equal(ui.state.system.webmailAvailable, true);
  assert.equal(ui.state.system.webmailUrl, complete.url);
  assert.equal(ui.state.system.webmailSetupRunning, false);
  assert.equal(ui.events.at(-1).configured, true);
  assert.equal(ui.poll, undefined);
  ui.navigate('#email/aliases', complete);
  assert.equal(ui.requests.length, 3);
});

test('another tab can complete setup while the Email page is open', async () => {
  const ui = setup();
  ui.navigate('#email/delivery', {status:'not-started',configured:false});
  await settle();
  ui.cp.api = async () => complete;
  ui.document.visibilitychange();
  await settle();
  assert.equal(ui.state.system.webmailAvailable, true);
  assert.equal(ui.state.system.webmailUrl, complete.url);
});

test('a background check retries a temporary failure and updates Overview when setup finishes', async () => {
  const ui = setup();
  ui.navigate('#email/configure-webmail', running);
  await settle();
  ui.navigate('#dashboard', running);
  await ui.tick(Promise.reject(new Error('temporarily disconnected')));
  assert.equal(ui.state.system.webmailSetupRunning, true);
  assert.equal(ui.requests.at(-1), '/api/mail/webmail-configure?statusOnly=1');
  await ui.tick(complete);
  assert.equal(ui.state.system.webmailAvailable, true);
  assert.equal(ui.events.at(-1).configured, true);
  assert.equal(ui.poll, undefined);
});

test('a late response cannot undo a newer setup result or a panel refresh', async () => {
  const ui = setup();
  let resolve;
  ui.navigate('#email/configure-webmail', new Promise(r => resolve = r));
  ui.navigate('#email/delivery', complete);
  await settle();
  resolve(running);
  await settle();
  assert.equal(ui.state.system.webmailAvailable, true);
  assert.equal(ui.poll, undefined);
  ui.navigate('#email/configure-webmail', new Promise(r => resolve = r));
  const fresh = {system: {webmailAvailable:true, webmailUrl:complete.url}};
  ui.cp.state = () => fresh;
  resolve({status:'not-started',configured:false});
  await settle();
  assert.equal(fresh.system.webmailAvailable, true);
  assert.equal(ui.events.length, 1);
});

test('limited roles do not call setup APIs', () => {
  const ui = setup();
  ui.state.accessRole = 'email';
  ui.navigate('#email/delivery', complete);
  ui.navigate('#email/configure-webmail', complete);
  ui.document.visibilitychange();
  assert.equal(ui.requests.length, 0);
});

test('running setup follows new lines, respects scrolling up, then reveals the final failure', async () => {
  const ui = setup();
  await ui.refresh('running', progress);
  await ui.refresh('running', [...progress, 'Checking services']);
  assert.equal(ui.log.scrollTop, ui.log.scrollHeight - ui.log.clientHeight);
  ui.log.scrollTop = 40;
  await ui.refresh('running', [...progress, 'Checking services', 'Checking TLS']);
  assert.equal(ui.log.scrollTop, 40);
  await ui.refresh('failed', [...progress, 'TLS verification failed']);
  assert.doesNotMatch(ui.status.textContent, /Postfix/);
  assert.equal(ui.log.scrollTop, ui.log.scrollHeight - ui.log.clientHeight);
});
