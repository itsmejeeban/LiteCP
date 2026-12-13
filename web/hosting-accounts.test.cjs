const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "app.js"), "utf8");
const routes = source.slice(source.indexOf("  function operatorPageAllowed"), source.indexOf("  async function refreshWebsiteList"));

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
  for (const route of ["applications", "website-dns", "website-redis", "website-cron", "hosting-php", "php-settings", "website-ftp", "website-backups", "website-ssl"]) {
    context.window.LiteCP.hostingTools[route] = state => calls.push(state.sites[0].id);
    context.navigate(route);
    assert.equal(location.hash, `#${route}`);
    assert.equal(calls.pop(), "assigned-site");
  }
  context.navigate("website-ftp/other-site");
  assert.equal(location.hash, "#hosting");
  assert.deepEqual(calls, []);
});
