const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

function navigation(accessRole = '') {
  const elements = new Map();
  class Element {
    children = [];
    dataset = {};
    attributes = {};
    classes = new Set();
    classList = {
      add: name => this.classes.add(name),
      toggle: (name, on) => on ? this.classes.add(name) : this.classes.delete(name)
    };
    set className(value) { this.classes = new Set(value.split(' ')); }
    setAttribute(key, value) { this.attributes[key] = value; }
    getAttribute(key) { return this.attributes[key]; }
    removeAttribute(key) { delete this.attributes[key]; }
    querySelector(selector) { return node(selector); }
    closest() { return this; }
    matches() { return false; }
    append(...items) { this.children.push(...items); }
    replaceWith(...items) { node('sidebar').append(...items); }
  }
  function node(key) {
    if (!elements.has(key)) elements.set(key, new Element());
    return elements.get(key);
  }
  const page = node('[data-page-view="backups"]');
  page.dataset.pageView = 'backups';
  const location = {hash: '#dashboard'};
  const window = {LiteCP: {}, LiteCPFeatures: {}, scrollTo() {}, addEventListener() {}};
  const context = vm.createContext({
    window, location, history: {pushState(a, b, hash) { location.hash = hash; }},
    document: {querySelector: node, createElement: () => new Element()},
    currentState: {accessRole}, $$: selector => selector === '[data-page-view]' ? [page] : [],
    closeSidebar() {}, clearInterval() {}, logTimer: 0, logRequest: 0, siteBandwidthTimer: 0
  });
  const app = fs.readFileSync('web/app.js', 'utf8');
  const routes = app.slice(app.indexOf('  function operatorPageAllowed('), app.indexOf('  function syncWordPressSetup('));
  vm.runInContext(routes + '\nwindow.LiteCP.navigate = navigate;', context);
  vm.runInContext(fs.readFileSync('web/backup-tabs.js', 'utf8'), context);
  const [backups, snapshot] = node('sidebar').children;
  const visible = () => page.children.filter(item => !item.classes.has('hidden')).map(item => item.dataset.backupPanel);
  return {backups, snapshot, location, page, visible, navigate: window.LiteCP.navigate};
}

test('System Snapshot has independent sidebar links, one shared panel and a working legacy link', () => {
  const ui = navigation();
  const [toggle, submenu] = ui.snapshot.children;
  assert.equal(toggle.getAttribute('aria-expanded'), 'false');
  assert.equal(ui.backups.children[1].children.length, 6);
  assert.deepEqual(submenu.children.map(link => link.href), ['#system-snapshot/create', '#system-snapshot/restore', '#system-snapshot/add-destination', '#system-snapshot/destinations', '#system-snapshot/schedule', '#system-snapshot/history']);
  for (const link of submenu.children) {
    link.onclick({preventDefault() {}});
    assert.equal(ui.location.hash, link.href);
    assert.equal(ui.page.classes.has('active'), true);
    assert.equal(toggle.getAttribute('aria-expanded'), 'true');
    assert.equal(link.getAttribute('aria-current'), 'page');
    assert.deepEqual(ui.visible(), ['system-snapshot']);
  }
  ui.navigate('backups/restore');
  assert.deepEqual(ui.visible(), ['restore']);
  assert.equal(toggle.classes.has('active'), false);
  ui.navigate('backups/system-snapshot');
  assert.deepEqual(ui.visible(), ['system-snapshot']);
  assert.equal(submenu.children[0].getAttribute('aria-current'), 'page');
});

test('website backup operators cannot navigate to system snapshot controls', () => {
  const ui = navigation('backups');
  ui.navigate('backups/create');
  assert.deepEqual(ui.visible(), ['create']);
  for (const route of ['system-snapshot/create', 'system-snapshot/restore', 'system-snapshot/add-destination', 'system-snapshot/destinations', 'system-snapshot/schedule', 'system-snapshot/history', 'backups/system-snapshot']) {
    ui.navigate(route);
    assert.equal(ui.location.hash, '#dashboard');
    assert.equal(ui.page.classes.has('active'), false);
    assert.deepEqual(ui.visible(), []);
  }
});

test('hosting users are kept on their own home page for snapshot routes', () => {
  const ui = navigation('hosting');
  for (const route of ['system-snapshot/create', 'system-snapshot/restore', 'system-snapshot/add-destination', 'system-snapshot/destinations', 'system-snapshot/schedule', 'system-snapshot/history', 'backups/system-snapshot']) {
    ui.navigate(route);
    assert.equal(ui.location.hash, '#hosting');
    assert.equal(ui.page.classes.has('active'), false);
    assert.deepEqual(ui.visible(), []);
  }
});
