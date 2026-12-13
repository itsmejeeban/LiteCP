(() => {
  "use strict";
  const cp = window.LiteCP;
  const esc = cp.escapeHTML;
  const labels = { node: "Node.js", python: "Python", ruby: "Ruby" };
  const commands = {
    node: ["node server.js", "npm ci --omit=dev"],
    python: ["python -m gunicorn --bind 0.0.0.0:8080 app:app", "pip install -r requirements.txt"],
    ruby: ["bundle exec puma -b tcp://0.0.0.0:8080", "bundle config set --local path .bundle && bundle install"]
  };
  const nav = document.createElement("a");
  nav.className = "nav-item";
  nav.href = "#applications";
  nav.dataset.page = "applications";
  nav.innerHTML = '<svg viewBox="0 0 24 24"><path d="M8 5 2 12l6 7M16 5l6 7-6 7M14 3l-4 18"/></svg><span>Application Hosting</span>';
  document.querySelector('[data-page="websites"]').after(nav);
  nav.onclick = event => { event.preventDefault(); cp.navigate("applications"); };

  const page = document.createElement("section");
  page.className = "page";
  page.dataset.pageView = "applications";
  page.innerHTML = `<div class="page-heading"><div><h1>Application Hosting</h1><p data-application-context></p></div><button class="button button-secondary" id="applicationsRefresh">Refresh</button></div>
    <p class="feature-note" data-application-note></p>
    <p id="applicationStatus" role="status"></p>
    <div class="application-hosting-grid" id="applicationFeatures"></div>
    <article class="panel hidden" id="applicationFormPanel"><div class="panel-head"><h2 id="applicationFormTitle">Configure application</h2></div>
      <form class="settings-body" id="applicationHostingForm">
        <div class="two-column-fields"><label class="field"><span>Website</span><select name="siteID" id="applicationWebsite" required></select></label>
          <label class="field"><span id="applicationVersionLabel">Runtime version</span><select name="version" id="applicationVersion" required></select></label></div>
        <label class="field"><span>Startup command</span><input name="command" id="applicationCommand" maxlength="2048" required><small>Runs inside the isolated application container, from your website directory (/app). Use a production application server. Store secrets in protected application configuration files.</small></label>
        <label class="field"><span>Dependency setup command (optional)</span><input name="setupCommand" id="applicationSetup" maxlength="2048"><small>Runs before a new deployment. Network access is available for package downloads. Use trusted dependencies. Setup may change your uploaded application files.</small></label>
        <button class="button button-primary" type="submit">Save configuration</button>
      </form>
    </article>
    <article class="panel"><div class="panel-head"><h2>Configured applications</h2></div><div id="applicationList" class="table-scroll"></div></article>
    <article class="panel hidden" id="applicationLogsPanel"><div class="panel-head"><h2>Application logs</h2></div><pre class="feature-output" id="applicationLogs"></pre></article>`;
  document.querySelector(".main-content").append(page);
  const $ = selector => page.querySelector(selector);
  const form = $("#applicationHostingForm");
  const status = $("#applicationStatus");
  const formPanel = $("#applicationFormPanel");
  const logPanel = $("#applicationLogsPanel");
  let catalogue = null;
  let language = "node";
  let loading = null;
  let mutating = false;
  let scope = "";

  function scopeKey(state = cp.state()) {
    return state ? JSON.stringify([state.username, state.accessRole, state.accessRole === "hosting" ? state.sites[0]?.id : ""]) : "";
  }

  function orderedVersions(key) {
    return [...(catalogue.versions[key] || [])].sort((a, b) => a.localeCompare(b, undefined, { numeric: true }));
  }

  function render() {
    if (!catalogue) return;
    const state = cp.state();
    const hosting = state?.accessRole === "hosting";
    const site = hosting ? state.sites[0] : null;
    const items = hosting ? catalogue.items.filter(item => item.siteId === site?.id) : catalogue.items;
    const available = Object.keys(labels).filter(key => !hosting || catalogue.enabled?.[key]);
    const applicationEnabled = items.some(item => item.application.enabled);
    $("[data-application-context]").textContent = hosting ? site?.domain || "" : "Manage Node.js, Python and Ruby runtimes for your hosted websites.";
    $("[data-application-note]").textContent = hosting
      ? site?.appType !== "regular" ? "Application runtimes are available for Regular PHP/HTML websites."
        : applicationEnabled ? "Disable the application before you edit its configuration."
          : "Save your configuration before uploading source files. Applications must listen on 0.0.0.0:8080."
      : "Create a Regular PHP/HTML website and save its application configuration before uploading source. Applications must listen on 0.0.0.0:8080 (PORT=8080). Images download when you start an app. Limits per app are 256 MiB memory, 1 CPU, and 128 processes. On Low Memory servers, builds and other heavy jobs run one at a time. Running applications still consume memory concurrently; add RAM for multiple apps or memory-intensive dependency setup.";
    if (!catalogue.enabled?.[language]) formPanel.classList.add("hidden");
    $("#applicationFeatures").innerHTML = available.map(key => {
      const enabled = catalogue.enabled?.[key];
      const toggle = hosting ? "" : `<button class="button button-secondary" data-runtime-toggle="${key}">${enabled ? "Disable" : "Enable"} hosting</button>`;
      const canConfigure = enabled && (!hosting || (site?.appType === "regular" && !applicationEnabled));
      return `<article class="panel"><div class="settings-body"><h2>${labels[key]} Hosting</h2>
        ${hosting ? "" : `<p><span class="badge ${enabled ? "success" : ""}">${enabled ? "Enabled" : "Disabled"}</span></p>`}
        <p class="feature-note">Supported versions · ${orderedVersions(key).map(esc).join(" · ")}</p>
        <div class="feature-actions">${toggle}${canConfigure ? `<button class="button button-primary" data-runtime-configure="${key}">${hosting ? "Configure application" : "Configure website"}</button>` : ""}</div>
      </div></article>`;
    }).join("") || "<p>Your administrator can make application runtimes available for this website.</p>";

    $("#applicationList").innerHTML = items.length ? `<table class="data-table"><thead><tr><th>Website</th><th>Runtime</th><th>Status</th><th>Actions</th></tr></thead><tbody>
      ${items.map(item => {
        const { language: key, version, enabled } = item.application;
        const actions = (hosting ? [
          ["start", enabled ? "Start" : "Enable"], ["stop", "Stop"], ["disable", "Disable"], ["logs", "Logs"]
        ].filter(([name]) => name === "logs" || (enabled ? name === "disable" || (item.status === "running" ? name === "stop" : name === "start") : name === "start")) : [
          ["start", "Start"], ["stop", "Stop"], ["disable", "Disable website runtime"], ["logs", "Logs"]
        ]);
        const edit = `<button class="button button-secondary" data-app-edit="${esc(item.siteId)}" ${hosting && (enabled || !catalogue.enabled?.[key]) ? "disabled" : ""}>${hosting ? "Edit" : "Configure"}</button>`;
        const controls = catalogue.enabled?.[key] ? actions.map(([action, text]) => `<button class="button button-secondary" data-app-action="${action}" data-app-site="${esc(item.siteId)}">${text}</button>`).join("") : "";
        return `<tr><td>${esc(item.domain)}</td><td>${labels[key]} ${esc(version)}</td><td><span class="badge ${item.status === "running" ? "success" : ""}">${esc(item.status)}</span></td>
          <td><div class="feature-actions">${edit}${controls}</div></td></tr>`;
      }).join("")}</tbody></table>` : '<div class="empty-state"><p>No applications configured.</p></div>';
  }

  async function load() {
    const key = scopeKey();
    if (!key) return;
    if (key !== scope) {
      scope = key;
      catalogue = null;
      formPanel.classList.add("hidden");
      form.reset();
      logPanel.classList.add("hidden");
      $("#applicationLogs").textContent = "";
      $("#applicationList").replaceChildren();
      $("#applicationFeatures").replaceChildren();
      $("[data-application-context]").textContent = "";
      $("[data-application-note]").textContent = "";
      status.textContent = "Loading applications…";
    }
    if (loading?.key === key) return loading.promise;
    const request = { key };
    loading = request;
    request.promise = (async () => {
      try {
        const next = await cp.api("/api/application-hosting");
        if (loading !== request || scopeKey() !== key) return;
        if (!next?.versions || !Array.isArray(next.items)) throw new Error("Application status could not be read. Refresh to retry.");
        catalogue = next;
        render();
        if (!mutating) status.textContent = "";
      } catch (error) {
        if (loading === request && scopeKey() === key) status.textContent = error.message;
      } finally {
        if (loading === request) loading = null;
      }
    })();
    return request.promise;
  }

  function configure(key, item) {
    if (!catalogue.enabled?.[key]) return;
    language = key;
    const state = cp.state();
    const sites = state.sites.filter(site => site.appType === "regular");
    $("#applicationFormTitle").textContent = `${labels[key]} configuration`;
    $("#applicationVersionLabel").textContent = `${labels[key]} version`;
    form.elements.siteID.innerHTML = sites.map(site => `<option value="${esc(site.id)}">${esc(site.domain)}</option>`).join("");
    const versions = orderedVersions(key);
    form.elements.version.innerHTML = versions.map(version => `<option>${esc(version)}</option>`).join("");
    form.elements.siteID.value = item?.siteId || sites[0]?.id || "";
    form.elements.version.value = item?.application.version || versions[versions.length - 1] || "";
    if (!form.elements.version.value) form.elements.version.selectedIndex = versions.length - 1;
    form.elements.command.value = item?.application.command ?? commands[key][0];
    form.elements.setupCommand.value = item?.application.setupCommand ?? commands[key][1];
    formPanel.classList.remove("hidden");
    formPanel.scrollIntoView({ behavior: "smooth" });
  }

  async function mutate(body) {
    const key = scopeKey();
    if (mutating || !key || key !== scope) return;
    mutating = true;
    status.textContent = body.action === "logs" ? "Loading application logs…" :
      "Applying application change… Image or dependency downloads can take several minutes.";
    const controls = [...page.querySelectorAll("button,input,select")].map(control => [control, control.disabled]);
    controls.forEach(([control]) => { control.disabled = true; });
    try {
      const result = await cp.api("/api/application-hosting", { method: "POST", body });
      if (scopeKey() !== key) return;
      if (body.action === "logs") {
        logPanel.classList.remove("hidden");
        $("#applicationLogs").textContent = result.logs || "No application log output yet.";
        logPanel.scrollIntoView({ behavior: "smooth" });
        status.textContent = "";
        return;
      }
      if (body.action === "configure") formPanel.classList.add("hidden");
      status.textContent = "Application action completed.";
      await cp.refresh();
      await load();
    } catch (error) {
      if (scopeKey() === key) {
        status.textContent = error.message;
        await load();
      }
    } finally {
      mutating = false;
      controls.forEach(([control, disabled]) => { control.disabled = disabled; });
    }
  }

  page.addEventListener("click", async event => {
    const button = event.target.closest("[data-runtime-toggle],[data-runtime-configure],[data-app-edit],[data-app-action]");
    const state = cp.state();
    if (!button || !catalogue || mutating || !state) return;
    const hosting = state.accessRole === "hosting";
    const { runtimeToggle, runtimeConfigure, appEdit, appAction, appSite } = button.dataset;
    if (runtimeToggle && !hosting) {
      const enabled = !catalogue.enabled?.[runtimeToggle];
      if (await window.LiteCPDialogs.confirm(`${enabled ? "Enable" : "Disable"} ${labels[runtimeToggle]} hosting?`)) {
        await mutate({ action: "feature", language: runtimeToggle, enabled, confirm: true });
      }
    }
    if (runtimeConfigure) configure(runtimeConfigure);
    const item = catalogue.items.find(entry => entry.siteId === (appEdit || appSite));
    if (!item || (hosting && item.siteId !== state.sites[0]?.id)) return;
    if (appEdit) configure(item.application.language, item);
    if (appAction) {
      const messages = {
        start: "Starting runs the configured setup and startup commands.",
        stop: "Stopping interrupts application traffic.",
        disable: "Disabling stops the runtime and puts the website in maintenance mode. Your uploaded files are kept."
      };
      const question = `${button.textContent.trim()} ${labels[item.application.language]} for ${item.domain}? ${messages[appAction] || ""}`;
      if (appAction === "logs" || await window.LiteCPDialogs.confirm(question, { dismissOnNavigation: true })) {
        await mutate({ action: appAction, language: item.application.language, siteID: item.siteId, confirm: true });
      }
    }
  });

  form.onsubmit = async event => {
    event.preventDefault();
    if (!form.reportValidity()) return;
    const { siteID, version, command, setupCommand } = form.elements;
    await mutate({ action: "configure", language, siteID: siteID.value, version: version.value, command: command.value, setupCommand: setupCommand.value });
  };
  $("#applicationsRefresh").onclick = load;
  cp.hostingTools.applications = load;
  const previousNavigate = window.LiteCPFeatures.navigate;
  window.LiteCPFeatures.navigate = page => { previousNavigate?.(page); if (page === "applications") load(); };
  if (location.hash === "#applications" && cp.state()) cp.navigate("applications", false);
})();
