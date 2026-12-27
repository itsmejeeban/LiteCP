const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const vm = require('node:vm');

const source = fs.readFileSync(__dirname + '/whmcs-sso.js', 'utf8');
const html = fs.readFileSync(__dirname + '/sso.html', 'utf8');
const ticket = 'a'.repeat(43);
const challenge = 'b'.repeat(43);
const flush = () => new Promise(resolve => setImmediate(resolve));

function setup(pathname, hash, responses) {
  const events = [];
  class Element {
    constructor(id) {
      this.id = id;
      this.listeners = new Map();
      this.attributes = new Map();
      this.hidden = id === 'sso-factor-form';
      this.disabled = false;
      this.value = '';
      this.textContent = '';
    }

    addEventListener(name, listener) { this.listeners.set(name, listener); }
    setAttribute(name, value) { this.attributes.set(name, value); }
    removeAttribute(name) { this.attributes.delete(name); }
    focus() { events.push({focus: this.id}); }
  }
  const elements = new Map();
  const document = {
    getElementById(id) {
      if (!elements.has(id)) elements.set(id, new Element(id));
      return elements.get(id);
    }
  };
  const calls = [];
  vm.runInNewContext(source, {
    document,
    location: {
      hash,
      pathname,
      replace: path => events.push({navigate: path})
    },
    history: {
      replaceState: (_state, _title, path) => events.push({clear: path})
    },
    async fetch(path, options) {
      const body = JSON.parse(options.body);
      calls.push({path, options, body});
      events.push({post: path});
      assert.ok(responses.length, 'unexpected request');
      const answer = await responses.shift();
      return {status: answer.status, json: async () => answer.body};
    }
  });
  const form = elements.get('sso-factor-form');
  const input = elements.get('sso-factor-code');
  return {
    elements,
    events,
    calls,
    form,
    input,
    status: elements.get('sso-status'),
    error: elements.get('sso-factor-error'),
    submit: elements.get('sso-factor-submit'),
    send(code) {
      input.value = code;
      return form.listeners.get('submit')({preventDefault() {}});
    }
  };
}

test('both challenge pages show masked server details and clear six digits on submit', async () => {
  for (const path of ['/api/whmcs/sso', '/api/sso']) {
    const page = setup(path, '#' + ticket, [
      {status: 202, body: {twoFactorRequired: true, challenge, maskedHostname: 'we***', maskedIP: '192.0.***.***'}},
      {status: 200, body: {ok: true}}
    ]);
    await flush();
    assert.equal(page.elements.get('sso-server').textContent, 'Server hostname: we***\nServer IP: 192.0.***.***');
    const displayed = () => Array.from({length: 6}, (_, i) => page.elements.get('digit-' + i).textContent).join('');
    page.input.value = '012345';
    page.input.listeners.get('input')();
    assert.equal(displayed(), '012345');
    await page.send('012345');
    assert.equal(displayed(), '');
  }
});

test('both launch addresses clear the fragment and keep one-click sign-in', async () => {
  for (const path of ['/api/whmcs/sso', '/api/sso']) {
    const page = setup(path, '#' + ticket, [{status: 200, body: {ok: true}}]);
    await flush();
    assert.deepEqual(page.events, [{clear: path}, {post: path}, {navigate: '/'}]);
    assert.equal(page.form.hidden, true);
    const [call] = page.calls;
    assert.deepEqual(call.body, {ticket});
    assert.equal(call.options.method, 'POST');
    assert.equal(call.options.credentials, 'same-origin');
    assert.equal(call.options.cache, 'no-store');
    assert.equal(call.options.redirect, 'error');
    assert.equal(call.options.headers['Content-Type'], 'application/json');
  }
});

test('a pending challenge keeps the browser on LiteCP and accepts only an authenticator code', async () => {
  let finishVerification;
  const attempt = new Promise(resolve => { finishVerification = resolve; });
  const page = setup('/api/sso', '#' + ticket, [
    {status: 202, body: {twoFactorRequired: true, challenge}},
    attempt,
    {status: 200, body: {ok: true}}
  ]);
  await flush();
  assert.equal(page.form.hidden, false);
  assert.deepEqual(page.events.at(-1), {focus: 'sso-factor-code'});
  assert.equal(page.events.some(event => event.navigate), false);

  await page.send('recovery-code');
  assert.equal(page.calls.length, 1);
  assert.match(page.error.textContent, /six-digit authenticator/);

  const first = page.send('012345');
  assert.equal(page.submit.disabled, true);
  assert.equal(page.input.value, '');
  await page.send('123456');
  assert.equal(page.calls.length, 2);
  finishVerification({status: 401, body: {twoFactorRequired: true, error: 'Use a fresh code.'}});
  await first;
  assert.equal(page.form.hidden, false);
  assert.equal(page.submit.disabled, false);
  assert.equal(page.error.textContent, 'Use a fresh code.');
  assert.equal(page.input.attributes.get('aria-invalid'), 'true');
  assert.equal(page.events.some(event => event.navigate), false);

  await page.send('987654');
  assert.deepEqual(page.calls.map(call => call.body), [
    {ticket},
    {code: '012345', challenge},
    {code: '987654', challenge}
  ]);
  assert.ok(page.calls.every(call => call.path === '/api/sso'));
  assert.deepEqual(page.events.at(-1), {navigate: '/'});
});

test('missing and expired challenges direct users back to the launch app', async () => {
  const missing = setup('/api/whmcs/sso', '#invalid', []);
  assert.deepEqual(missing.events, [{clear: '/api/whmcs/sso'}, {focus: 'sso-status'}]);
  assert.equal(missing.calls.length, 0);
  assert.match(missing.status.textContent, /WHMCS/);

  const missingChallenge = setup('/api/sso', '#' + ticket, [
    {status: 202, body: {twoFactorRequired: true}}
  ]);
  await flush();
  assert.equal(missingChallenge.form.hidden, true);
  assert.match(missingChallenge.status.textContent, /app that opened LiteCP/);

  const expired = setup('/api/whmcs/sso', '#' + ticket, [
    {status: 202, body: {twoFactorRequired: true, challenge}},
    {status: 401, body: {error: 'Expired'}}
  ]);
  await flush();
  await expired.send('012345');
  assert.equal(expired.form.hidden, true);
  assert.match(expired.status.textContent, /WHMCS/);
  assert.equal(expired.events.some(event => event.navigate), false);

  const unrelated = setup('/sso.html', '#' + ticket, []);
  assert.equal(unrelated.calls.length, 0);
  assert.match(unrelated.status.textContent, /unavailable/);
});

test('the landing page provides a labeled, accessible authenticator form', () => {
  assert.match(html, /<form[^>]*id="sso-factor-form"[^>]*hidden/);
  assert.match(html, /<label for="sso-factor-code">Authenticator code<\/label>/);
  assert.match(html, /inputmode="numeric" pattern="\[0-9\]\{6\}"/);
  assert.match(html, /autocomplete="one-time-code"/);
  assert.match(html, /id="sso-factor-error" role="alert"/);
  assert.match(html, /id="sso-status" role="status"/);
});

test('rate-limited sign-in tells the user to wait', async () => {
  const page = setup('/api/sso', '#' + ticket, [
    {status: 202, body: {twoFactorRequired: true, challenge}},
    {status: 429, body: {error: 'Too many attempts'}}
  ]);
  await flush();
  await page.send('012345');
  assert.equal(page.form.hidden, true);
  assert.match(page.status.textContent, /Wait before trying again/);
  assert.equal(page.events.some(event => event.navigate), false);
});
