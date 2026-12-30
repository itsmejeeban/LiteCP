const test = require('node:test'), assert = require('node:assert/strict'), fs = require('node:fs'), vm = require('node:vm');
const source = fs.readFileSync('web/email-tabs.js', 'utf8');

// Run the actual navigation and visibility handlers, including sidebar
// navigation via pushState, which doesn't trigger a browser hashchange.
function emailTabs() {
  const nodes = [], listeners = {};
  function element() {
    const node = {
      dataset: {}, classList: {add() {}, toggle(name, on) {node[name] = on;}},
      addEventListener() {}, append() {}, replaceWith() {}, matches: () => false,
      closest: () => node, setAttribute() {}, removeAttribute() {}, querySelector: element
    };
    nodes.push(node);
    return node;
  }
  const document = {createElement: element, querySelector: element};
  const location = {hash: '#dashboard'};
  let state;
  const features = {render() {}};
  const window = {
    LiteCP: {state: () => state}, LiteCPFeatures: features,
    addEventListener(key, fn) { listeners[key] = fn; }
  };
  vm.runInNewContext(source, {window, document, location});
  const notice = nodes.find(n => n.className?.includes('email-setup-notice'));
  return {
    notice,
    open(tab) {
      location.hash = '#email/' + tab;
      features.navigate('email');
      assert.deepEqual(nodes.filter(n => n.dataset.emailPanel && !n.hidden).map(n => n.dataset.emailPanel), [tab]);
    },
    render(next) {state = next; features.render(state);},
    status(result) {
      state.system.webmailSetupRunning = result.status === 'running';
      state.system.webmailAvailable = result.configured;
      listeners['litecp:webmail-status']({detail:result});
    }
  };
}

test('all mail tools stay accessible and show setup only for an unconfigured server', () => {
  const ui = emailTabs();
  for(const tab of ['create-mailbox','mailboxes','add-domain','create-alias','forward','domains','aliases','delivery','smtp-port-check','configure-webmail']) {
    ui.open(tab);
    ui.render({system:{webmailAvailable:false}});
    assert.equal(ui.notice.hidden, tab==='configure-webmail', tab);
    ui.render({system:{webmailAvailable:true}});
    assert.equal(ui.notice.hidden, true, tab);
  }
});

test('a fresh panel state supersedes a previous webmail status on Email Delivery', () => {
  const ui = emailTabs();
  ui.open('delivery');
  assert.equal(ui.notice.hidden, true);
  ui.render({system:{}});
  assert.equal(ui.notice.hidden, true);
  ui.status({configured:false,status:'running'});
  assert.equal(ui.notice.hidden, true);
  ui.status({configured:false,status:'failed'});
  assert.equal(ui.notice.hidden, false);
  ui.render({system:{webmailAvailable:true}});
  assert.equal(ui.notice.hidden, true);
  ui.open('mailboxes');
  assert.equal(ui.notice.hidden, true);
  ui.render({system:{webmailAvailable:false}});
  assert.equal(ui.notice.hidden, false);
  ui.status({configured:true,status:'complete'});
  assert.equal(ui.notice.hidden, true);
  ui.render({accessRole:'email',system:{webmailAvailable:false}});
  assert.equal(ui.notice.hidden, true);
});
