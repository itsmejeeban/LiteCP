const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('web/app.js', 'utf8');
const renderer = source.slice(source.indexOf('  function canConvertWebsiteToWHMCS(site)'), source.indexOf('  function renderSSLStatusIcon(site)'));
const escapeHTML = value => String(value).replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const context = {escapeHTML, currentState:{}};
vm.createContext(context);
vm.runInContext(renderer, context);
test('enabled application icons reflect the active execution runtime', () => {
  for (const [language, name] of [['node','Node.js'],['python','Python'],['ruby','Ruby']]) {
    const html = context.renderApplicationLogo({appType:'regular', application:{enabled:true,language,version:'<test>'}});
    assert.ok(html.includes(`runtime-${language}.svg`));
    assert.ok(html.includes(`alt="${name} logo"`));
    assert.ok(html.includes('&lt;test&gt;'));
  }
});
test('disabled or unrecognized runtimes retain the application icon', () => {
  assert.match(context.renderApplicationLogo({appType:'wordpress',application:{enabled:false,language:'node'}}), /logo-wordpress/);
  assert.match(context.renderApplicationLogo({appType:'regular',application:{enabled:true,language:'__proto__'}}), /logo-php/);
  assert.match(context.renderApplicationLogo({appType:'whmcs'}), /logo-whmcs/);
});

test('the administrator can open WHMCS conversion from a regular PHP application badge', () => {
  const site = {id:'site"one', domain:'a&b.test', appType:'regular', phpVersion:'7.4'};
  const html = context.renderApplicationLogo(site);
  assert.match(html, /data-site-action="convert-whmcs"/);
  assert.match(html, /data-id="site&quot;one"/);
  assert.match(html, /aria-label="Convert a&amp;b\.test to WHMCS"/);
  assert.doesNotMatch(context.renderApplicationLogo({...site, appType:'whmcs'}), /data-site-action=/);
  assert.doesNotMatch(context.renderApplicationLogo({...site, application:{enabled:true,language:'node'}}), /data-site-action=/);
  assert.doesNotMatch(context.renderApplicationLogo({...site, application:{enabled:false,language:'node'}}), /data-site-action=/);

  for (const accessRole of ['hosting', 'websites']) {
    const restricted = {escapeHTML, currentState:{accessRole}};
    vm.runInNewContext(renderer, restricted);
    assert.doesNotMatch(restricted.renderApplicationLogo(site), /data-site-action=/);
  }
});

test('WHMCS conversion confirms adoption and enables default cron without changing PHP', async () => {
  const site = {id:'site-one', domain:'a.test', appType:'regular', phpVersion:'7.4'};
  const calls = [];
  let accepted = false, confirmation = '';
  const conversion = {
    escapeHTML, currentState:{sites:[site]},
    window:{LiteCPDialogs:{confirm:async message => { confirmation = message; return accepted; }}},
    api:async (path, options) => { calls.push([path, options]); return {sites:[]}; },
    showToast() {}, renderAll() {}, handleError(error) { throw error; }
  };
  const handler = source.slice(source.indexOf('  async function handleSiteAction(event)'), source.indexOf('  async function handlePHPChange(event)'));
  vm.runInNewContext(renderer + handler, conversion);
  const button = {dataset:{id:site.id,siteAction:'convert-whmcs'}};
  const event = {target:{closest:() => button}};
  await conversion.handleSiteAction(event);
  assert.match(confirmation, /keep PHP 7\.4/);
  assert.equal(calls.length, 0);
  accepted = true;
  await conversion.handleSiteAction(event);
  assert.deepEqual(JSON.parse(JSON.stringify(calls)), [
    ['/api/sites/convert-whmcs', {method:'POST',body:{id:site.id,enableCron:true}}],
    ['/api/state', null]
  ]);
  assert.equal(button.disabled, false);
});
