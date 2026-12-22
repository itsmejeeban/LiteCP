const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),vm=require('node:vm');
const source=fs.readFileSync(require('node:path').join(__dirname,'../web/terminal.js'),'utf8');
function setup(requestFullscreen){
  const classes=new Set(),button={},feedback={textContent:''},status={textContent:'Use SSH'},listeners={};
  const panel={requestFullscreen,classList:{contains:c=>classes.has(c),toggle(c){if(classes.has(c)){classes.delete(c);return false;}classes.add(c);return true;}}};
  let resized=0,focused=0;
  const document={fullscreenElement:null,addEventListener:(name,fn)=>listeners[name]=fn};
  const code=source.slice(source.indexOf('function toggleExpandedTerminal()'),source.indexOf("document.addEventListener('fullscreenchange'"));
  vm.runInNewContext(code,{document,panel,feedback,status,fullscreen:button,closeMenu(){},resize:()=>resized++,terminal:{focus:()=>focused++}});
  return {button,feedback,status,classes,listeners,counts:()=>({resized,focused})};
}
test('denied native fullscreen falls back without overwriting connection status',async()=>{
  const h=setup(async()=>{throw Error('not granted');});await h.button.onclick();
  assert.ok(h.classes.has('terminal-expanded'));assert.equal(h.button.textContent,'Exit full screen');
  assert.equal(h.status.textContent,'Use SSH');assert.match(h.feedback.textContent,/browser window/);
  h.listeners.keydown({key:'Escape'});assert.equal(h.classes.size,0);assert.equal(h.button.textContent,'Full screen');
  assert.deepEqual(h.counts(),{resized:2,focused:2});
});
test('expanded mode exits with its button',async()=>{
  const h=setup(async()=>{throw Error('unsupported');});await h.button.onclick();await h.button.onclick();
  assert.equal(h.classes.size,0);assert.equal(h.feedback.textContent,'');
});
test('native fullscreen success does not enable fallback',async()=>{
  const h=setup(async()=>{});await h.button.onclick();assert.equal(h.classes.size,0);assert.equal(h.status.textContent,'Use SSH');
});

test("the terminal menu escapes the panel in page mode and stays visible at viewport edges", () => {
  const copy = {}, paste = {};
  let focusedWithoutScrolling = false;
  const menu = {
    style: {}, hidden: true,
    querySelector(selector) {
      if (selector.includes("copy")) return copy;
      if (selector.includes("paste")) return paste;
      return {focus: ({preventScroll}) => { focusedWithoutScrolling = preventScroll; }};
    },
    getBoundingClientRect() {
      return {
        width: Math.min(205, parseInt(this.style.maxWidth, 10)),
        height: Math.min(125, parseInt(this.style.maxHeight, 10))
      };
    }
  };
  const panel = {append(element) { element.parentElement = this; }};
  const body = {append(element) { element.parentElement = this; }};
  const document = {body, fullscreenElement: null, documentElement: {clientWidth: 800, clientHeight: 600}};
  const code = source.slice(source.indexOf("function openMenu("), source.indexOf("async function copySelection"));
  const openMenu = vm.runInNewContext(code + "\nopenMenu", {
    document, panel, menu, terminal: {hasSelection: () => false}, id: null
  });

  openMenu({clientX: 798, clientY: 598, preventDefault() {}});
  assert.equal(menu.parentElement, body);
  assert.equal(menu.hidden, false);
  assert.equal(menu.style.left, "587px");
  assert.equal(menu.style.top, "467px");
  assert.equal(copy.disabled, true);
  assert.equal(paste.disabled, true);
  assert.equal(focusedWithoutScrolling, true);

  document.fullscreenElement = panel;
  Object.assign(document.documentElement, {clientWidth: 190, clientHeight: 90});
  openMenu({clientX: 188, clientY: 88, preventDefault() {}});
  assert.equal(menu.parentElement, panel);
  assert.equal(menu.style.left, "8px");
  assert.equal(menu.style.top, "8px");
  assert.equal(menu.style.maxWidth, "174px");
  assert.equal(menu.style.maxHeight, "74px");
});

function terminalSessions(role, hash, availability = {available: true}) {
  function element() {
    return {
      disabled: true, textContent: "", addEventListener() {}, setAttribute() {},
      after() {}, append() {}, getBoundingClientRect: () => ({width: 0})
    };
  }
  function terminalPanel(scope) {
    const controls = new Map();
    return {
      ...element(),
      dataset: {terminalScope: scope}, classList: {contains: () => false},
      querySelector(selector) {
        if (!controls.has(selector)) controls.set(selector, element());
        return controls.get(selector);
      }
    };
  }
  const owner = terminalPanel("owner"), hosting = terminalPanel("hosting");
  const calls = [], prompts = [], screens = [];
  const state = {accessRole: role, sites: [{id: "assigned"}]};
  const window = {
    LiteCP: {state: () => state}, addEventListener() {},
    LiteCPDialogs: {prompt: async message => {prompts.push(message); return "fixture-root-password";}}
  };
  const document = {
    querySelectorAll: () => [owner, hosting], createElement: element, addEventListener() {}
  };
  vm.runInNewContext(source, {
    document, window, location: {hash, protocol: "https:"}, clearTimeout, setTimeout: () => 1,
    ResizeObserver: class {observe() {}}, FitAddon: {FitAddon: class {}},
    Terminal: class {
      constructor() {this.resets = 0; screens.push(this);}
      loadAddon() {} open() {} attachCustomKeyEventHandler() {} onData() {} focus() {}
      reset() {this.resets++;}
    },
    fetch: async (url, options) => {
      calls.push({url, method: options.method || "GET", body: options.body});
      const value = url.endsWith("capabilities") ? availability :
        options.method === "POST" ? {id: "terminal-fixture"} : {closed: false, cursor: 0};
      return {ok: true, json: async () => value};
    }
  });
  return {owner, hosting, calls, prompts, screens, state, terminals: window.LiteCPTerminals};
}

test("hosting connects through its own capability and session endpoints without a password", async () => {
  const h = terminalSessions("hosting", "#hosting-terminal");
  await new Promise(setImmediate);
  const connect = h.hosting.querySelector('[data-terminal-connect]');
  assert.equal(connect.disabled, false);
  await connect.onclick();
  assert.deepEqual(h.calls, [
    {url: "/api/hosting-terminal/capabilities", method: "GET", body: undefined},
    {url: "/api/hosting-terminal/session", method: "POST", body: "{}"},
    {url: "/api/hosting-terminal/session?id=terminal-fixture&cursor=0", method: "GET", body: undefined}
  ]);
  assert.deepEqual(h.prompts, []);
  assert.equal(h.owner.querySelector('[data-terminal-connect]').disabled, true);
  h.terminals.navigate("files");
  assert.equal(h.calls.at(-1).url, "/api/hosting-terminal/session?id=terminal-fixture");
  assert.equal(h.calls.at(-1).method, "DELETE");
  assert.equal(h.screens[1].resets, 2);
});

test("hosting keeps Connect disabled when the isolated terminal is unavailable", async () => {
  const h = terminalSessions("hosting", "#hosting-terminal", {available: false, reason: "Hosting shell is unavailable"});
  await new Promise(setImmediate);
  const connect = h.hosting.querySelector('[data-terminal-connect]');
  assert.equal(connect.disabled, true);
  assert.equal(h.hosting.querySelector('[data-terminal-status]').textContent, "Hosting shell is unavailable");
  await connect.onclick();
  await h.owner.querySelector('[data-terminal-connect]').onclick();
  assert.equal(h.calls.length, 1);
  assert.deepEqual(h.prompts, []);
});

test("the owner terminal still requires its own password and resets on a role change", async () => {
  const h = terminalSessions(undefined, "#terminal");
  await new Promise(setImmediate);
  const connect = h.owner.querySelector('[data-terminal-connect]');
  await connect.onclick();
  assert.equal(h.prompts.length, 1);
  assert.deepEqual(h.calls.slice(0, 2), [
    {url: "/api/shell-capabilities", method: "GET", body: undefined},
    {url: "/api/terminal/session", method: "POST", body: '{"password":"fixture-root-password"}'}
  ]);
  h.state.accessRole = "hosting";
  h.terminals.navigate("hosting-terminal");
  assert.equal(h.calls.at(-1).url, "/api/hosting-terminal/capabilities");
  assert.equal(h.screens[0].resets, 2);
  await connect.onclick();
  assert.equal(h.prompts.length, 1);
});
