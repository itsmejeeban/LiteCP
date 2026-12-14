(() => {
  "use strict";
  const cp = window.LiteCP;
  const container = document.getElementById("hostingTrafficSummary");
  if (!container) return;

  const dayMs = 24 * 60 * 60 * 1000;
  const dayLabel = new Intl.DateTimeFormat(undefined, { weekday: "short", timeZone: "UTC" });
  const count = value => value.toLocaleString();
  const siteID = state => state?.accessRole === "hosting" ? state.sites?.[0]?.id || "" : "";
  let request = 0;
  let pendingSite = "";

  function chart(report) {
    const start = Date.parse(report.from);
    if (Date.parse(report.to) - start !== 7 * dayMs || !Array.isArray(report.points)) return "";
    const requests = new Map(report.points.map(point => [point.time, Math.max(0, point.requests || 0)]));
    const days = Array.from({ length: 7 }, (_, index) => {
      const date = new Date(start + index * dayMs);
      return { date, key: date.toISOString().slice(0, 10) };
    });
    const peak = Math.max(1, ...days.map(day => requests.get(day.key) || 0));
    const bars = days.map(({ date, key }) => {
      const amount = requests.get(key) || 0;
      const height = Math.ceil(amount / peak * 100);
      const label = cp.escapeHTML(`${key} · ${count(amount)} recorded requests`);
      return `<li title="${label}" aria-label="${label}">
        <span class="hosting-traffic-bar" aria-hidden="true" style="--traffic-height: ${height}%"></span>
        <span aria-hidden="true">${cp.escapeHTML(dayLabel.format(date))}</span>
      </li>`;
    }).join("");
    return `<p class="hosting-traffic-caption">Daily requests</p>
      <ol class="hosting-traffic-chart" aria-label="Recorded requests by day">${bars}</ol>`;
  }

  cp.loadHostingTrafficSummary = async state => {
    const assignedSite = siteID(state);
    if (assignedSite && assignedSite === pendingSite) return;
    const token = ++request;
    pendingSite = assignedSite;
    if (!assignedSite) {
      container.replaceChildren();
      return;
    }

    const current = () => request === token && siteID(cp.state()) === assignedSite;
    container.textContent = "Loading traffic analytics…";
    try {
      const query = new URLSearchParams({ siteId: assignedSite, range: "7", group: "daily" });
      const report = await cp.api(`/api/sites/traffic?${query}`);
      if (!current()) return;
      const metrics = report?.summary;
      if (![metrics?.requests, metrics?.pageviews, metrics?.bytes, metrics?.requestBytes, metrics?.errors].every(Number.isFinite)) {
        container.textContent = "Traffic analytics are unavailable.";
        return;
      }

      const values = [
        ["Requests", count(metrics.requests)],
        ["Estimated pageviews", count(metrics.pageviews)],
        ["Bandwidth sent", cp.formatBytes(metrics.bytes)],
        ["Request bytes received", cp.formatBytes(metrics.requestBytes)],
        ["Error rate", metrics.requests ? `${(metrics.errors / metrics.requests * 100).toFixed(1)}%` : "—"]
      ];
      const note = report.warning
        ? "Traffic collection is incomplete. Figures reflect available logs."
        : metrics.requests ? "" : "No requests recorded in this period.";
      container.innerHTML = `<dl class="hosting-metrics">${values.map(([label, value]) =>
        `<div><dt>${label}</dt><dd>${cp.escapeHTML(value)}</dd></div>`).join("")}</dl>
        ${metrics.requests ? chart(report) : ""}
        ${note ? `<p class="hosting-dashboard-note">${note}</p>` : ""}`;
    } catch {
      if (current()) container.textContent = "Traffic analytics are unavailable.";
    } finally {
      if (request === token) pendingSite = "";
    }
  };
})();
