const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

const historyPath = "/api/operations/alert-history";
function fixture(settings = {}, items = []) {
  class Element {
    constructor() {
      this.children = [];
      this.nodes = new Map();
      this.handlers = {};
      this.value = "";
      this.dataset = {};
      this.attributes = {};
      this.hidden = false;
      this.classList = {contains: () => false};
    }
    set innerHTML(value) {
      this.html = value;
      this.inputs = [...value.matchAll(/<input\b([^>]+)>/g)].map(match => {
        const attributes = match[1];
        return {
          name: attributes.match(/name="([^"]+)"/)?.[1],
          type: attributes.match(/type="([^"]+)"/)?.[1],
          value: attributes.match(/value="([^"]*)"/)?.[1] || "",
          checked: /\bchecked\b/.test(attributes),
          focus() {}
        };
      });
    }
    get innerHTML() { return this.html; }
    querySelector(selector) {
      if (selector === "input") return this.inputs[0];
      if (!this.nodes.has(selector)) this.nodes.set(selector, new Element());
      return this.nodes.get(selector);
    }
    querySelectorAll(selector) {
      if (selector === "[data-alert-tab]") return tabs;
      if (selector === ".alerts-recipient") return this.querySelector("[data-alert-recipients]").children;
      if (selector.startsWith("input[name")) return this.inputs.filter(input => input.name.startsWith("event-"));
      return [];
    }
    setAttribute(name, value) { this.attributes[name] = value; }
    getAttribute(name) { return this.attributes[name]; }
    focus() {}
    append(child) { child.parent = this; this.children.push(child); }
    addEventListener(name, callback) { this.handlers[name] = callback; }
    reportValidity() { return true; }
  }
  const panel = new Element();
  const form = panel.querySelector("form");
  const tabs = ["settings", "history"].map(name => {
    const tab = new Element();
    tab.dataset.alertTab = name;
    tab.setAttribute("aria-selected", String(name === "settings"));
    return tab;
  });
  const history = panel.querySelector("#alertHistoryView");
  history.hidden = true;
  const field = selector => history.querySelector(selector);
  field("[data-alert-size]").value = "10";
  const list = field("[data-alert-list]");
  const requests = [];
  const dialogs = [];
  const response = {
    settings: {emailEnabled: true, emailTo: "old@example.test", emailFrom: "alerts@example.test", ...settings},
    categories: [
      {id: "backup", label: "Backup failed", description: "Backup creation and upload failures."},
      {id: "resource", label: "Resource limit reached", description: "Website resource violations."}
    ]
  };
  class FormData {
    constructor(target) {
      this.inputs = [...target.inputs, ...target.querySelector("[data-alert-recipients]").children.flatMap(row => row.inputs)];
    }
    getAll(name) { return this.inputs.filter(input => input.name === name).map(input => input.value); }
    get(name) { return this.getAll(name)[0]; }
    has(name) { return this.inputs.some(input => input.name === name && input.checked); }
  }
  const state = {accessRole: ""};
  const window = {
    LiteCP: {
      state: () => state,
      escapeHTML: value => String(value ?? "").replaceAll("&","&amp;").replaceAll("<","&lt;").replaceAll('"',"&quot;"),
      formatDateTime: value => "Local " + value,
      api: async (path, options) => {
        requests.push({path, options});
        if (path !== historyPath) return response;
        if (options?.method !== "DELETE") return {items:items.slice(), limit:10000};
        if (window.deleteError) throw new Error(window.deleteError);
        items = items.filter(item => !options.body.ids.includes(item.id));
        return {deleted:options.body.ids.length};
      }
    },
    LiteCPDialogs: {confirm: async (message, options) => { dialogs.push({message, options}); return !!window.confirmDelete; }},
    LiteCPFeatures: {navigate() {}},
    addEventListener() {}
  };
  vm.runInNewContext(fs.readFileSync("web/list-pagination.js", "utf8"), {
    window, MutationObserver: class {observe() {}},
    document: {body:{}, querySelectorAll:() => [], addEventListener() {}}
  });
  vm.runInNewContext(fs.readFileSync("web/alerts-settings.js", "utf8"), {
    document: {createElement: tag => tag === "article" ? panel : new Element(), querySelector: () => new Element()},
    window, location: {hash: "#settings/alerts"}, MutationObserver: class {observe() {}},
    FormData, Set
  });
  const input = name => form.inputs.find(value => value.name === name);
  const click = attribute => form.handlers.click({target: {closest: selector => selector === attribute ? {} : null}});
  return {panel, form, requests, input, click, tabs, history, field, list, dialogs, window,
    select: (id, checked) => list.handlers.change({target:{dataset:{alertId:id}, checked}}),
    settle: () => new Promise(setImmediate), submit: () => form.handlers.submit({preventDefault() {}})};
}

test("Alerts loads automatically and carries a legacy recipient into the new form", async () => {
  const ui = fixture();
  await ui.settle();
  assert.equal(ui.requests[0].path, "/api/operations?alerts=1");
  assert.equal(ui.form.hidden, false);
  assert.equal(ui.form.querySelector("[data-alert-recipients]").children[0].inputs[0].value, "old@example.test");
  assert.equal(ui.input("event-backup").checked, true);
});

test("Alerts saves multiple recipient addresses and an explicit disabled event", async () => {
  const ui = fixture({emailRecipients: ["first@example.test"], alertRules: {resource: false}});
  await ui.settle();
  ui.click("[data-alert-add]");
  ui.form.querySelector("[data-alert-recipients]").children[1].inputs[0].value = "second@example.test";
  ui.input("event-backup").checked = false;
  ui.submit();
  await ui.settle();
  const body = JSON.parse(JSON.stringify(ui.requests[1].options.body));
  assert.equal(body.action, "alert-settings");
  assert.deepEqual(body.settings.emailRecipients, ["first@example.test", "second@example.test"]);
  assert.deepEqual(body.settings.alertRules, {backup: false, resource: false});
  assert.equal(body.settings.emailEnabled, true);
  assert.match(ui.panel.querySelector("[data-alert-status]").textContent, /saved/);
});

test("Alerts prevents email delivery with missing addresses and permits disabling delivery", async () => {
  const ui = fixture({emailTo: "", emailFrom: ""});
  await ui.settle();
  ui.submit();
  await ui.settle();
  assert.equal(ui.requests.length, 1);
  assert.match(ui.panel.querySelector("[data-alert-status]").textContent, /sender and at least one/);
  ui.input("emailEnabled").checked = false;
  ui.submit();
  await ui.settle();
  assert.equal(ui.requests[1].options.body.settings.emailEnabled, false);
});

test("Test email uses draft recipients without saving notification rules", async () => {
  const ui = fixture();
  await ui.settle();
  ui.click("[data-alert-test]");
  await ui.settle();
  assert.equal(ui.requests[1].options.body.action, "test-email");
  assert.deepEqual(Array.from(ui.requests[1].options.body.settings.emailRecipients), ["old@example.test"]);
  assert.match(ui.panel.querySelector("[data-alert-status]").textContent, /accepted by the mail service/);
});

function historyItems() {
  return Array.from({length:13}, (_, i) => ({
    id:"alert-" + i, title:"Issue " + i, detail:i ? "Archive could not be read" : "Administrator signed in",
    categoryLabel:i ? "Backup" : "Sign-in", severity:i ? "critical" : "info",
    createdAt:new Date(Date.UTC(2026, 7, i + 1)).toISOString(), delivery:i ? "disabled" : "sent"
  }));
}

test("View alerts shows the newest incidents even with email off and preserves unsaved settings", async () => {
  const items = historyItems();
  Object.assign(items[12],{detail:'<img src=x onerror="bad">', route:"javascript:bad"});
  Object.assign(items[11],{delivery:"sent", condition:"resolved", emailedAt:items[12].createdAt});
  const ui = fixture({emailEnabled:false}, items);
  await ui.settle();
  ui.input("emailFrom").value = "draft@example.test";
  ui.form.handlers.input();
  ui.tabs[1].handlers.click();
  await ui.settle();
  assert.equal(ui.requests[1].path, historyPath);
  assert.equal(ui.history.hidden, false);
  assert.equal(ui.tabs[1].getAttribute("aria-selected"), "true");
  assert.equal(ui.list.inputs.length,10);
  assert.match(ui.list.innerHTML, /Email disabled/);
  assert.match(ui.list.innerHTML, /&lt;img/);
  assert.doesNotMatch(ui.list.innerHTML, /<img|javascript:bad/);
  assert.match(ui.list.innerHTML, /Accepted by mail service/);
  assert.match(ui.list.innerHTML, /Resolved · Backup/);
  assert.match(ui.list.innerHTML, /Archive could not be read/);
  assert.match(ui.list.innerHTML, /Local 2026-08-13/);
  assert.ok(ui.list.innerHTML.indexOf("Issue 12") < ui.list.innerHTML.indexOf("Issue 11"));
  ui.tabs[0].handlers.click();
  assert.equal(ui.history.hidden, true);
  assert.equal(ui.input("emailFrom").value,"draft@example.test");
  assert.equal(ui.requests.length,2);
});

test("Bulk selection spans pages and selects only matching alerts after filters change", async () => {
  const ui = fixture({}, historyItems());
  await ui.settle();
  ui.tabs[1].handlers.click();
  await ui.settle();
  const all = ui.field("[data-alert-select-all]");
  const remove = ui.field("[data-alert-delete-selected]");
  ui.select("alert-12", true);
  ui.field("[data-page-next]").handlers.click();
  ui.select("alert-0", true);
  assert.equal(ui.field("[data-alert-count]").textContent,"2 selected");
  assert.equal(all.indeterminate,true);
  ui.field("[data-alert-clear]").handlers.click();
  assert.equal(remove.disabled,true);
  ui.select("alert-0", true);
  const search = ui.field("[data-alert-search]");
  search.value = "archive";
  search.handlers.input();
  assert.equal(remove.disabled,true);
  all.checked = true;
  all.handlers.change();
  assert.equal(ui.field("[data-alert-count]").textContent,"12 selected");
  ui.field("[data-page-next]").handlers.click();
  assert.equal(ui.list.inputs.length,2);
  assert.ok(ui.list.inputs.every(row => row.checked));
  await remove.handlers.click();
  assert.equal(ui.requests.length,2);
  assert.equal(ui.dialogs[0].options.danger,true);
  assert.match(ui.dialogs[0].message,/12 selected alerts/);
  ui.window.confirmDelete = true;
  await remove.handlers.click();
  const request = ui.requests[2];
  assert.equal(request.path,historyPath);
  assert.equal(request.options.method,"DELETE");
  assert.equal(request.options.body.confirm,true);
  assert.deepEqual(Array.from(request.options.body.ids),historyItems().slice(1).reverse().map(item => item.id));
  assert.match(ui.list.innerHTML,/No alerts match/);
  search.value = "";
  search.handlers.input();
  assert.equal(ui.list.inputs.length,1);
  assert.match(ui.list.innerHTML,/Administrator signed in/);
});

test("An unsuccessful single delete keeps the record and unrelated selections intact", async () => {
  const ui = fixture({}, historyItems());
  await ui.settle();
  ui.tabs[1].handlers.click();
  await ui.settle();
  const delivery = ui.field("[data-alert-delivery]");
  delivery.value = "disabled";
  delivery.handlers.change();
  assert.equal(ui.field("[data-alert-matches]").textContent,"(12)");
  ui.select("alert-11",true);
  const singleDelete = () => ui.list.handlers.click({target:{closest:() => ({dataset:{alertDelete:"alert-12"}})}});
  ui.window.confirmDelete = true;
  ui.window.deleteError = "Alert history changed. Refresh.";
  singleDelete();
  await ui.settle();
  assert.deepEqual(Array.from(ui.requests[2].options.body.ids),["alert-12"]);
  assert.match(ui.field("[data-alert-history-status]").textContent,/Refresh/);
  assert.match(ui.list.innerHTML,/Issue 12/);
  ui.window.deleteError = "";
  singleDelete();
  await ui.settle();
  assert.doesNotMatch(ui.list.innerHTML,/Issue 12/);
  assert.equal(ui.field("[data-alert-count]").textContent,"1 selected");
  assert.equal(ui.list.inputs[0].checked,true);
});

test("Keyboard tabs display delivery outcomes and preserve settings even when history is empty", async () => {
  const items = historyItems().slice(0, 4);
  ["muted", "failed", "not-sent", "pending"].forEach((delivery, i) => { items[i].delivery = delivery; });
  const ui = fixture({}, items);
  await ui.settle();
  ui.tabs[0].handlers.keydown({key:"ArrowRight",preventDefault() {}});
  await ui.settle();
  for (const label of ["Category disabled", "Email failed", "Not sent", "Email pending"]) {
    assert.ok(ui.list.innerHTML.includes(label));
  }
  const all = ui.field("[data-alert-select-all]");
  all.checked = true;
  all.handlers.change();
  ui.window.confirmDelete = true;
  await ui.field("[data-alert-delete-selected]").handlers.click();
  assert.match(ui.list.innerHTML,/No alerts recorded/);
  assert.equal(all.disabled,true);
  assert.equal(ui.field(".list-pagination").hidden,true);
  ui.tabs[1].handlers.keydown({key:"Home",preventDefault() {}});
  assert.equal(ui.tabs[0].getAttribute("aria-selected"),"true");
  assert.equal(ui.input("emailEnabled").checked,true);
});
