const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "app.js"), "utf8");
const routes = source.slice(source.indexOf("  function operatorPageAllowed"), source.indexOf("  async function refreshWebsiteList"));
const websiteTools = ["applications", "website-dns", "website-redis", "website-cron", "hosting-php", "php-settings",
  "website-ftp", "website-backups", "website-ssl"];

test("the hosting sidebar lists each tool once with an accessible name", () => {
  const markup = fs.readFileSync(path.join(__dirname, "index.html"), "utf8");
  const sidebar = markup.match(/<nav\b[^>]*\bid="hostingNavigation"[^>]*>([\s\S]*?)<\/nav>/);
  assert.ok(sidebar);
  const targets = [...sidebar[1].matchAll(/\bdata-page-target="([^"]+)"\s+aria-label="[^"]+"/g)].map(([, route]) => route);
  assert.deepEqual(targets, ["hosting", "files", "databases", "website-traffic", ...websiteTools, "hosting-terminal"]);
  assert.doesNotMatch(markup, /\bid="hostingTools"/);
});

function hostingNavigation(hash) {
  const calls = [];
  const location = { hash };
  const context = vm.createContext({
    currentState: { accessRole: "hosting", sites: [{ id: "assigned-site" }] },
    document: { querySelector: () => ({ classList: { toggle() {} } }) },
    $: () => ({ value: "assigned-site" }),
    $$: () => [],
    location,
    history: {
      replaceState(_state, _title, next) { location.hash = next; },
      pushState(_state, _title, next) { location.hash = next; }
    },
    window: { scrollTo() {}, LiteCP: { hostingTools: {}, syncWebsiteTraffic() {} } },
    databaseSiteID: "",
    logTimer: 0,
    logRequest: 0,
    siteBandwidthTimer: 0,
    clearInterval() {},
    closeSidebar() {},
    loadFiles() { calls.push("files"); },
    loadDatabaseSizes() { calls.push("database sizes"); },
    renderDatabases() {}
  });
  vm.runInContext(routes, context);
  return { context, calls, location };
}

test("hosting navigation redirects server pages and another domain to My hosting", () => {
  const { context, calls, location } = hostingNavigation("#server-files");
  context.navigate("server-files", false);
  assert.equal(location.hash, "#hosting");
  for (const route of ["dashboard", "hosting-accounts", "settings/update", "backups", "terminal", "databases/other-site"]) {
    assert.equal(context.operatorPageAllowed("hosting", route), false, route);
    context.navigate(route);
    assert.equal(location.hash, "#hosting", route);
  }
  assert.deepEqual(calls, []);
});

test("the website terminal route is restricted to the assigned hosting account", () => {
  const { context, location } = hostingNavigation("#hosting");
  assert.equal(context.operatorPageAllowed(undefined, "hosting-terminal"), false);
  assert.equal(context.operatorPageAllowed("viewer", "hosting-terminal"), false);
  assert.equal(context.operatorPageAllowed("hosting", "terminal"), false);
  context.navigate("hosting-terminal");
  assert.equal(location.hash, "#hosting-terminal");
  context.currentState.sites = [];
  context.navigate("hosting-terminal");
  assert.equal(location.hash, "#hosting");
});

test("hosting database creation defaults to its assigned domain", () => {
  const { context, calls, location } = hostingNavigation("#hosting");
  context.navigate("databases");
  assert.equal(location.hash, "#databases");
  assert.equal(context.databaseSiteID, "assigned-site");
  context.navigate("files");
  assert.equal(location.hash, "#files");
  context.navigate("website-traffic");
  assert.equal(location.hash, "#website-traffic");
  assert.deepEqual(calls, ["database sizes", "files"]);
});

test("customer tools open on the assigned website", () => {
  const { context, calls, location } = hostingNavigation("#hosting");
  for (const route of websiteTools) {
    context.window.LiteCP.hostingTools[route] = state => calls.push(state.sites[0].id);
    context.navigate(route);
    assert.equal(location.hash, `#${route}`);
    assert.equal(calls.pop(), "assigned-site");
  }
  context.navigate("website-ftp/other-site");
  assert.equal(location.hash, "#hosting");
  assert.deepEqual(calls, []);
});

test("the hosting dashboard reads usage for the assigned website and preserves zero sizes", async () => {
  const values = new Map();
  const technology = {};
  const dashboard = { classList: { toggle() {} } };
  const usage = {
    setAttribute() {},
    removeAttribute() {},
    querySelector(selector) {
      return { set textContent(value) { values.set(selector, value); } };
    }
  };
  const state = {
    accessRole: "hosting",
    sites: [{ id: "assigned-site" }],
    databases: [{ id: "customer-db" }],
    technology: [{ label: "Web server", value: "Nginx" }]
  };
  const calls = [];
  let currentState = null;
  const cp = {
    hostingTools: {},
    escapeHTML: String,
    formatBytes: bytes => `${bytes} B`,
    state: () => currentState,
    loadHostingTrafficSummary: () => calls.push("traffic"),
    api: async url => {
      calls.push(url);
      return { sizes: { "assigned-site": 0, "another-site": 900 }, backupSizes: { "assigned-site": 512 } };
    }
  };
  const dashboardSource = fs.readFileSync(path.join(__dirname, "hosting-dashboard.js"), "utf8");
  vm.runInNewContext(dashboardSource, {
    window: { LiteCP: cp },
    document: { getElementById: id => ({ hostingDashboard: dashboard, hostingTechnology: technology, hostingUsage: usage })[id] }
  });
  currentState = state;
  cp.hostingTools.hosting(state);
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(calls, ["/api/sites/sizes?siteId=assigned-site", "traffic"]);
  assert.match(technology.innerHTML, /<dd>Nginx<\/dd>/);
  assert.equal(values.get('[data-usage="files"]'), "0 B");
  assert.equal(values.get('[data-usage="database"]'), "Unavailable");
  assert.equal(values.get('[data-usage="database-count"]'), "1");
  assert.equal(values.get('[data-usage="backups"]'), "512 B");
});
