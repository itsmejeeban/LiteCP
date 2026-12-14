(() => {
  "use strict";

  const cp = window.LiteCP;
  const dashboard = document.getElementById("hostingDashboard");
  const technology = document.getElementById("hostingTechnology");
  const usage = document.getElementById("hostingUsage");
  const usageFields = { files: "sizes", database: "databaseSizes", backups: "backupSizes" };
  let pendingUsage = null;

  function setUsage(name, value) {
    usage.querySelector(`[data-usage="${name}"]`).textContent = value;
  }

  async function loadUsage(state, siteId) {
    if (pendingUsage === state) return;
    pendingUsage = state;
    usage.setAttribute("aria-busy", "true");
    for (const name of Object.keys(usageFields)) setUsage(name, "Calculating…");

    try {
      const result = await cp.api(`/api/sites/sizes?siteId=${encodeURIComponent(siteId)}`);
      if (pendingUsage !== state || cp.state() !== state) return;
      for (const [name, field] of Object.entries(usageFields)) {
        const bytes = result?.[field]?.[siteId];
        setUsage(name, Number.isFinite(bytes) && bytes >= 0 ? cp.formatBytes(bytes) : "Unavailable");
      }
    } catch {
      if (pendingUsage === state && cp.state() === state) {
        for (const name of Object.keys(usageFields)) setUsage(name, "Unavailable");
      }
    } finally {
      if (pendingUsage === state) {
        pendingUsage = null;
        usage.removeAttribute("aria-busy");
      }
    }
  }

  cp.hostingTools.hosting = state => {
    const site = state?.accessRole === "hosting" ? state.sites?.[0] : null;
    dashboard.classList.toggle("hidden", !site);
    if (!site) return;

    const stack = Array.isArray(state.technology) && state.technology.length
      ? state.technology
      : [{ label: "PHP runtime", value: site.phpVersion ? `PHP ${site.phpVersion}` : "Unavailable" }];
    technology.innerHTML = stack.map(({ label, value }) =>
      `<div><dt>${cp.escapeHTML(label)}</dt><dd>${cp.escapeHTML(value)}</dd></div>`).join("");
    setUsage("database-count", (state.databases?.length || 0).toLocaleString());
    void loadUsage(state, site.id);
    cp.loadHostingTrafficSummary?.(state);
  };

  const state = cp.state();
  if (state?.accessRole === "hosting" && dashboard.closest(".page").classList.contains("active")) {
    cp.hostingTools.hosting(state);
  }
})();
