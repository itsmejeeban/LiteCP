const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const source = fs.readFileSync(__dirname + '/two-factor.js', 'utf8');
const recoveryCodes = ['fixture-code-one', 'fixture-code-two'];

function setup() {
  const downloads = [];
  class Element {
    constructor(tag) {
      this.tag = tag;
      this.dataset = {};
      this.children = [];
      this.nodes = new Map();
      this.textContent = '';
      this.innerHTML = '';
      this.classList = new Set();
      this.classList.contains = this.classList.has;
      this.classList.remove = this.classList.delete;
    }
    querySelector(selector) {
      if (!this.nodes.has(selector)) this.nodes.set(selector, new Element(selector));
      return this.nodes.get(selector);
    }
    querySelectorAll() { return []; }
    insertAdjacentHTML(_position, html) { this.innerHTML += html; }
    append(...children) {
      this.children.push(...children);
      for (const child of children) child.parent = this;
    }
    before() {}
    removeAttribute(name) { delete this[name]; }
    remove() { this.parent.children = this.parent.children.filter(child => child !== this); }
    click() { downloads.push({url: this.href, filename: this.download}); }
  }

  const document = new Element('document');
  const panel = new Element('article');
  document.body = new Element('body');
  document.createElement = tag => tag === 'article' ? panel : new Element(tag);
  const form = panel.querySelector('form');
  form.elements = {password: {value: 'fixture-password'}, code: {value: 'fixture-authenticator'}};
  form.reset = () => {};
  const saved = panel.querySelector('[data-mfa-recovery]');
  saved.hidden = true;
  const calls = [];
  const blobs = [];
  const revoked = [];
  const timers = [];
  const printed = [];
  let reloads = 0;
  const location = {hash: '', reload: () => reloads++};
  const window = Object.assign(new EventTarget(), {
    LiteCP: {api: async (path, {body}) => {
      calls.push(path);
      return body.action === 'disable' ? {} : {recoveryCodes};
    }},
    LiteCPFeatures: {},
    LiteCPDialogs: {confirm: async () => true},
    print: () => printed.push(document.body.children.find(child => child.className === 'mfa-print-sheet'))
  });
  const URL = {
    createObjectURL(blob) { blobs.push(blob); return 'blob:fixture'; },
    revokeObjectURL(url) { revoked.push(url); }
  };
  vm.runInNewContext(source, {window, document, location, Blob, URL, setTimeout: fn => timers.push(fn)});
  const submit = value => form.onsubmit({preventDefault() {}, submitter: {value}});
  return {body: document.body, panel, saved, calls, downloads, blobs, timers, revoked, printed, window, submit, reloads: () => reloads};
}

test('fresh recovery codes download locally and print on a separate sheet', async () => {
  const page = setup();
  assert.match(page.panel.innerHTML, /data-mfa-download hidden/);
  assert.match(page.panel.innerHTML, /data-mfa-print hidden/);
  await page.submit('enable');
  const download = page.saved.querySelector('[data-mfa-download]');
  const print = page.saved.querySelector('[data-mfa-print]');
  assert.equal(page.saved.hidden, false);
  assert.equal(download.hidden, false);
  assert.equal(print.hidden, false);

  download.onclick();
  assert.deepEqual(page.downloads, [{url: 'blob:fixture', filename: 'litecp-recovery-codes.txt'}]);
  assert.equal(page.blobs[0].type, 'text/plain;charset=utf-8');
  assert.match(await page.blobs[0].text(), /\n\nfixture-code-one\nfixture-code-two\n$/);
  page.timers[0]();
  assert.deepEqual(page.revoked, ['blob:fixture']);

  print.onclick();
  assert.equal(page.body.classList.contains('mfa-printing'), true);
  assert.equal(page.printed[0].children[2].tag, 'pre');
  assert.equal(page.printed[0].children[2].textContent, recoveryCodes.join('\n'));
  page.window.dispatchEvent(new Event('afterprint'));
  assert.equal(page.body.classList.contains('mfa-printing'), false);
  assert.equal(page.body.children.length, 0);
  assert.deepEqual(page.calls, ['/api/security/two-factor']);
});

test('replacing codes offers exports and disabling 2FA only offers sign-in', async () => {
  const replacement = setup();
  await replacement.submit('recovery');
  assert.equal(replacement.saved.querySelector('[data-mfa-download]').hidden, false);
  assert.equal(replacement.saved.querySelector('[data-mfa-print]').hidden, false);

  const disabled = setup();
  await disabled.submit('disable');
  const download = disabled.saved.querySelector('[data-mfa-download]');
  const print = disabled.saved.querySelector('[data-mfa-print]');
  const signIn = disabled.saved.querySelector('[data-mfa-signin]');
  assert.equal(download.hidden, true);
  assert.equal(print.hidden, true);
  assert.equal(signIn.textContent, 'Sign in');
  download.onclick();
  print.onclick();
  signIn.onclick();
  assert.equal(disabled.downloads.length, 0);
  assert.equal(disabled.printed.length, 0);
  assert.equal(disabled.reloads(), 1);
});
