const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const script = fs.readFileSync(path.join(__dirname, "hosting-dashboard-traffic.js"), "utf8");
const report = {
  summary: { requests: 250, pageviews: 120, bytes: 2048, requestBytes: 1024, errors: 5 },
  points: [{ time: "2026-12-10", requests: 250 }],
  from: "2026-12-08T00:00:00Z",
  to: "2026-12-15T00:00:00Z"
};

function fixture(api) {
  const container = {
    innerHTML: "",
    set textContent(value) { this.innerHTML = value; },
    replaceChildren() { this.innerHTML = ""; }
  };
  const customer = id => ({ accessRole: "hosting", sites: [{ id }] });
  let state = customer("assigned + site");
  const cp = { api, state: () => state, escapeHTML: String, formatBytes: value => `${value / 1024} KB` };
  vm.runInNewContext(script, { window: { LiteCP: cp }, document: { getElementById: () => container }, URLSearchParams });
  return {
    container,
    load: () => cp.loadHostingTrafficSummary(state),
    switchSite: id => { state = customer(id); },
    signOut: () => { state = null; }
  };
}

test("the dashboard requests only the assigned website's seven-day analytics", async () => {
  const card = fixture(async path => {
    const request = new URL(path, "https://local.test");
    assert.equal(request.pathname, "/api/sites/traffic");
    assert.deepEqual(Object.fromEntries(request.searchParams), {
      siteId: "assigned + site", range: "7", group: "daily"
    });
    return report;
  });
  await card.load();
  assert.match(card.container.innerHTML, /<dt>Requests<\/dt><dd>250<\/dd>/);
  assert.match(card.container.innerHTML, /<dt>Bandwidth sent<\/dt><dd>2 KB<\/dd>/);
  assert.match(card.container.innerHTML, /<dt>Request bytes received<\/dt><dd>1 KB<\/dd>/);
  assert.match(card.container.innerHTML, /<dt>Error rate<\/dt><dd>2\.0%<\/dd>/);
  assert.match(card.container.innerHTML, /2026-12-10 · 250 recorded requests/);
  assert.equal([...card.container.innerHTML.matchAll(/class="hosting-traffic-bar"/g)].length, 7);
});

test("loading, empty history, and collection errors have distinct states", async () => {
  const empty = { summary: { requests: 0, pageviews: 0, errors: 0, bytes: 0, requestBytes: 0 } };
  const zero = fixture(async () => empty);
  const task = zero.load();
  assert.match(zero.container.innerHTML, /Loading traffic analytics/);
  await task;
  assert.match(zero.container.innerHTML, /No requests recorded in this period/);
  assert.doesNotMatch(zero.container.innerHTML, /hosting-traffic-chart/);

  const failed = fixture(async () => { throw new Error("collector stopped"); });
  await failed.load();
  assert.equal(failed.container.innerHTML, "Traffic analytics are unavailable.");
});

test("a previous session's report cannot render in another hosting session", async () => {
  let resolvePrevious;
  const previous = new Promise(resolve => { resolvePrevious = resolve; });
  const card = fixture(path => path.includes("assigned+") ? previous : Promise.resolve(report));
  const oldLoad = card.load();
  card.switchSite("next site");
  await card.load();
  resolvePrevious({ summary: { requests: 99, pageviews: 0, errors: 0, bytes: 0, requestBytes: 0 } });
  await oldLoad;
  assert.match(card.container.innerHTML, /<dt>Requests<\/dt><dd>250<\/dd>/);
  card.signOut();
  await card.load();
  assert.equal(card.container.innerHTML, "");
});
