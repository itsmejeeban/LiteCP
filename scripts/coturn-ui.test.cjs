const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const source = fs.readFileSync("web/coturn.js", "utf8");
const tick = () => new Promise(resolve => setImmediate(resolve));

const config = {
  hostname:"turn.example.test", realm:"turn.example.test", publicIP:"192.0.2.2", listenIP:"10.0.0.1",
  port:3478, tlsPort:5349, relayMin:53000, relayMax:54000
};

function fixture({role, demo, confirmed = true, status = {}, reply} = {}) {
  const state = {
    supported:true, installed:true, managed:true, running:true, enabled:true, config,
    stats:{connections:0, received:3, sent:4}, logs:["<unsafe>"], urls:["turn:turn.example.test:3478"],
    ...status
  };
  function node() {
    return {
      textContent:"", classList:{toggle() {}},
      addEventListener(type, listener) { this[type] = listener; },
      remove() {this.isConnected = false;},
      replaceChildren() {this.innerHTML = "";},
      querySelector(key) {return elements[key];}
    };
  }
  const page = node(), card = node();
  const elements = {
    '[data-page-view="coturn"]':page, "#servicesGrid":{append(item){item.isConnected = true;}},
    ".coturn-result": node(), ".coturn-private": node(), small: node(), pre: node(), form: node()
  };
  const calls = [], paths = [], prompts = [], document = node();
  document.createElement = () => card;
  const window = node();
  window.LiteCP = {
    state:() => ({accessRole:role}), demo, escapeHTML:value=>String(value).replaceAll("<","&lt;"),
    formatDateTime:String, formatBytes:n => n + " B", showToast(){},
    async api(path, options) {
      paths.push(path);
      if (!options) {calls.push("GET");return state;}
      assert.equal(options.method, "POST");
      calls.push(JSON.parse(JSON.stringify(options.body)));
      return reply?.(options.body.action) || {message:"Done"};
    }
  };
  window.LiteCPDialogs = {async confirm(text) {prompts.push(text);return confirmed;}};
  let expire;
  vm.runInNewContext(source, {window, document, setTimeout:fn=>{expire=fn;}, clearTimeout(){}});
  const ui = window.LiteCPCoturn;
  window.LiteCP.navigate = ui.navigate;
  return {
    page, card, elements, document, calls, paths, prompts, expire:()=>expire(),
    async open(route="coturn") {ui.navigate(route);await tick();},
    click(action, target=page) {return target.click({target:{closest:()=>({dataset:{coturn:action}})}});},
    submit(approveFirewall, changes={}) {
      const inputs = Object.entries({...config,...changes}).map(([key,value])=>[key,{
        value:String(value), type:typeof value==="number" ? "number" : "text"
      }]);
      return elements.form.submit({preventDefault(){},currentTarget:{
        reportValidity:()=>true, elements:{...Object.fromEntries(inputs),approveFirewall:{checked:approveFirewall}}
      }});
    }
  };
}

test("Coturn is available through Services and Server Environment", async () => {
  const html = fs.readFileSync("web/index.html","utf8");
  assert.match(html,/href="#coturn" data-page="coturn" data-owner-action/);
  assert.match(fs.readFileSync("web/sidebar-groups.js","utf8"),/id:"environment".*"coturn"/);
  const f = fixture();
  await f.open("services");
  assert.match(f.card.innerHTML,/Coturn.*WebRTC/);
  await f.click("stop",f.card);
  assert.deepEqual(f.calls,["GET",{action:"stop"},"GET"]);
  await f.click("open",f.card);
  await tick();
  assert.match(f.page.innerHTML,/Test Connection/);
  assert.match(f.page.innerHTML,/&lt;unsafe>/);
  assert.match(f.page.innerHTML,/Active relays.*<dd>0<\/dd>/);
  assert.match(f.page.innerHTML,/3 B/);
  await f.click("test");
  assert.deepEqual(f.calls.at(-1), {action:"test"});
  assert.deepEqual(f.paths,["/api/coturn?summary=1","/api/coturn","/api/coturn?summary=1","/api/coturn","/api/coturn"]);
});

test("Coturn blocks non-owner sessions, demo installs and externally managed packages", async () => {
  for(const opts of [{role:"hosting"},{role:"viewer"},{demo:true}]){
    const f=fixture(opts);
    await f.open("services");
    await f.open();
    assert.deepEqual(f.calls,[]);
    assert.doesNotMatch(f.page.innerHTML || "",/data-coturn-config/);
  }
  for(const status of [{supported:false},{managed:false}]){
    const f=fixture({status});
    await f.open();
    assert.doesNotMatch(f.page.innerHTML,/data-coturn-config|data-coturn="secret"|data-coturn="uninstall"/);
  }
});

test("firewall management requires opt-in with the exact ports shown before installation", async () => {
  const status = {installed:false, managed:false};
  for(const approved of [false,true]){
    const f=fixture({status});
    await f.open();
    assert.match(f.page.innerHTML,/Install Coturn/);
    assert.doesNotMatch(f.page.innerHTML,/name="approveFirewall"[^>]*checked/);
    await f.submit(approved);
    if (approved) assert.match(f.prompts[0],/3478\/UDP.*3478\/TCP.*5349\/TCP.*53000.*54000\/UDP/);
    else assert.match(f.prompts[0],/remain unchanged/);
    assert.deepEqual(f.calls[1],{action:"install",config,approveFirewall:approved});
  }
  const f=fixture({status,confirmed:false});
  await f.open();
  await f.submit(true);
  assert.deepEqual(f.calls,["GET"]);
});

test("invalid ranges are rejected and changes send only supported config fields", async () => {
  const f=fixture();
  await f.open();
  await f.submit(true,{port:53005});
  await f.submit(true,{relayMax:53002});
  assert.deepEqual(f.calls,["GET"]);
  await f.submit(true,{port:4000,extra:"ignored"});
  assert.deepEqual(f.calls[1],{action:"configure",config:{...config,port:4000},approveFirewall:true});
});

test("secrets require confirmation and are removed on timeout or backgrounding", async () => {
  const denied=fixture({confirmed:false});
  await denied.open();
  await denied.click("secret");
  assert.deepEqual(denied.calls,["GET"]);
  const f=fixture({reply:()=>({secret:"sample",username:"name",password:"short",expiresAt:"expiry"})});
  await f.open();
  await f.click("credentials");
  assert.deepEqual(JSON.parse(f.elements.pre.textContent),{urls:["turn:turn.example.test:3478"],username:"name",credential:"short"});
  f.expire();
  assert.equal(f.elements.pre.textContent,"");
  await f.click("secret");
  assert.equal(f.elements.pre.textContent,"sample");
  f.document.hidden=true;
  f.document.visibilitychange();
  assert.equal(f.elements.pre.textContent,"");
});

test("a late credential response cannot repopulate a hidden page", async () => {
  let complete;
  const f=fixture({reply:()=>new Promise(done=>{complete=done;})});
  await f.open();
  const request=f.click("secret");
  await tick();
  await f.open("dashboard");
  complete({secret:"sample"});
  await request;
  assert.equal(f.elements.pre.textContent,"");
  assert.equal(f.page.innerHTML,"");
});

test("destructive actions require confirmation", async () => {
  const f=fixture({confirmed:false});
  await f.open();
  for (const action of ["stop","restart","update","disable","uninstall"]) await f.click(action);
  assert.deepEqual(f.calls,["GET"]);
  assert.equal(f.prompts.length,5);
});

test("Coturn installation is optional and discloses public IP detection and repository setup", async () => {
  const f=fixture({status:{installed:false, managed:false}});
  await f.open();
  assert.match(f.page.innerHTML,/optional and not installed by default/);
  assert.match(f.page.innerHTML,/api\.ipify\.org/);
  assert.match(f.page.innerHTML,/Install and enable Coturn/);
  assert.deepEqual(f.calls,["GET"]);
  await f.submit(false);
  assert.match(f.prompts[0],/Universe on Ubuntu.*EPEL.*AlmaLinux/);
});

test("disabled Coturn requires Enable before starting or testing and keeps configuration accessible", async () => {
  const f=fixture({status:{enabled:false,running:false}});
  await f.open();
  assert.match(f.page.innerHTML,/data-coturn="enable">Enable/);
  for (const action of ["start","restart","test"]) {
    assert.ok(f.page.innerHTML.includes('data-coturn="'+action+'" disabled'));
    await f.click(action);
  }
  assert.deepEqual(f.calls,["GET"]);
  await f.submit(false);
  assert.match(f.prompts[0],/keeps Coturn disabled/);
  assert.deepEqual(f.calls[1],{action:"configure",config,approveFirewall:false});
  await f.click("enable");
  assert.match(f.prompts[1],/automatic startup after reboot/);
  assert.deepEqual(f.calls[3],{action:"enable"});
});

test("Disable is separate from a temporary Stop and requires confirmation", async () => {
  const f=fixture();
  await f.open();
  assert.match(f.page.innerHTML,/data-coturn="disable">Disable/);
  await f.click("disable");
  assert.match(f.prompts[0],/keeps your settings, shared secret and firewall rules/);
  assert.deepEqual(f.calls[1],{action:"disable"});
});

test("managed port changes cannot skip approval", async () => {
  const f=fixture({status:{firewall:true}});
  await f.open();
  await f.submit(false,{port:4444});
  assert.deepEqual(f.calls,["GET"]);
  await f.submit(true,{port:4444});
  assert.deepEqual(f.calls[1],{action:"configure",config:{...config,port:4444},approveFirewall:true});
});
