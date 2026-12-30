(() => {
  "use strict";
  const cp = window.LiteCP;
  const esc = cp.escapeHTML;
  const app = document.querySelector("#appView");
  const panel = document.createElement("article");
  panel.id = "alertsSettingsPanel";
  panel.className = "panel settings-card";
  panel.innerHTML = `<div class="panel-head"><div><h2>Administrator alerts</h2><p>Alerts are recorded even when email notifications are off.</p></div><button type="button" class="button button-secondary" data-alert-refresh>Refresh</button></div>
    <div class="settings-body">
      <div class="alerts-actions alerts-tabs" role="tablist" aria-label="Administrator alerts">
        <button type="button" role="tab" id="alertSettingsTab" aria-controls="alertSettingsView" aria-selected="true" class="button button-primary" data-alert-tab="settings">Alert settings</button>
        <button type="button" role="tab" id="alertHistoryTab" aria-controls="alertHistoryView" aria-selected="false" tabindex="-1" class="button button-secondary" data-alert-tab="history">View alerts</button>
      </div>
      <section id="alertSettingsView" role="tabpanel" aria-labelledby="alertSettingsTab">
        <p data-alert-status role="status" aria-live="polite"></p><form data-alert-settings hidden></form>
      </section>
      <section id="alertHistoryView" role="tabpanel" aria-labelledby="alertHistoryTab" hidden>
        <div class="alerts-filters">
          <label class="field"><span>Search alerts</span><input type="search" placeholder="Search by issue, category or detail" data-alert-search></label>
          <label class="field"><span>Email status</span><select data-alert-delivery>
            <option value="">All statuses</option><option value="sent">Sent</option><option value="failed">Failed</option>
            <option value="disabled">Email disabled</option><option value="muted">Category disabled</option>
            <option value="pending">Pending</option><option value="not-sent">Not sent</option>
          </select></label>
        </div>
        <div class="alerts-actions alerts-selection">
          <label><input type="checkbox" data-alert-select-all> Select all <span data-alert-matches></span></label>
          <span role="status" data-alert-count></span>
          <button type="button" class="button button-secondary" data-alert-clear disabled>Clear selection</button>
          <button type="button" class="button button-danger" data-alert-delete-selected disabled>Delete selected</button>
        </div>
        <p data-alert-history-status role="status" aria-live="polite"></p>
        <ol data-alert-list></ol>
        <nav class="list-pagination" aria-label="Alert pages" hidden>
          <label>Per page <select data-alert-size><option>10</option><option>25</option><option>50</option><option>100</option></select></label>
          <span role="status" data-alert-range></span>
          <div><button type="button" class="button button-secondary" data-page-prev>Previous</button><button type="button" class="button button-secondary" data-page-next>Next</button></div>
        </nav>
      </section>
    </div>`;
  document.querySelector('[data-page-view="settings"] .settings-grid').append(panel);
  const form = panel.querySelector("form");
  const status = panel.querySelector("[data-alert-status]");
  const settingsView = panel.querySelector("#alertSettingsView");
  const historyView = panel.querySelector("#alertHistoryView");
  const tabs = panel.querySelectorAll("[data-alert-tab]");
  const historyStatus = historyView.querySelector("[data-alert-history-status]");
  const list = historyView.querySelector("[data-alert-list]");
  const search = historyView.querySelector("[data-alert-search]");
  const delivery = historyView.querySelector("[data-alert-delivery]");
  const selectAll = historyView.querySelector("[data-alert-select-all]");
  const clear = historyView.querySelector("[data-alert-clear]");
  const remove = historyView.querySelector("[data-alert-delete-selected]");
  const size = historyView.querySelector("[data-alert-size]");
  const prev = historyView.querySelector("[data-page-prev]");
  const next = historyView.querySelector("[data-page-next]");
  const historyPath = "/api/operations/alert-history";
  const selected = new Set();
  let items = [], matches = [], page = 1;
  let viewingHistory = false;
  let busy = false;
  let dirty = false;
  let wasVisible = false;

  function switchField(name, label, description, checked) {
    return `<label class="alerts-rule"><span class="alerts-rule-copy"><span>${esc(label)}</span>${description ? `<small>${esc(description)}</small>` : ""}</span><input type="checkbox" role="switch" name="${esc(name)}" ${checked ? "checked" : ""}><span class="alerts-switch" aria-hidden="true"></span></label>`;
  }
  function recipientField(value = "") {
    const row = document.createElement("div");
    row.className = "alerts-recipient";
    row.innerHTML = `<input type="email" name="recipient" aria-label="Alert recipient email" autocomplete="email" placeholder="admin@example.com" maxlength="254" value="${esc(value)}"><button type="button" class="button button-secondary" data-alert-remove>Remove</button>`;
    return row;
  }
  function recipientControls() {
    const rows = form.querySelectorAll(".alerts-recipient");
    rows.forEach(row => { row.querySelector("[data-alert-remove]").disabled = rows.length === 1; });
    form.querySelector("[data-alert-add]").disabled = rows.length >= 20;
  }
  function setBusy(value) {
    busy = value;
    // Keep the selected tab focusable while an asynchronous view is loading.
    panel.querySelectorAll('button:not([aria-selected="true"]), input, select').forEach(control => { control.disabled = value; });
    if (!value) {
      if (!form.hidden) recipientControls();
      if (viewingHistory) syncSelection();
    }
  }
  function render(data) {
    const settings = data.settings;
    form.innerHTML = `<div class="alerts-delivery">
      ${switchField("emailEnabled", "Email notifications", "", settings.emailEnabled)}
      <div class="alerts-addresses"><fieldset><legend>Recipient email addresses</legend><div data-alert-recipients></div><button type="button" class="button button-secondary" data-alert-add>Add email</button><small>Up to 20 email addresses.</small></fieldset>
      <label class="field"><span>Sender email address</span><input type="email" name="emailFrom" value="${esc(settings.emailFrom || "")}" placeholder="alerts@example.com" maxlength="254"><small>Use an address on a mail domain configured in LiteCP.</small></label></div></div>
      <fieldset class="alerts-events"><legend>Notify me about</legend><div class="alerts-event-list">${data.categories.map(category => switchField("event-" + category.id, category.label, category.description, settings.alertRules?.[category.id] !== false)).join("")}</div></fieldset>
      <div class="alerts-actions"><button type="submit" class="button button-primary">Save alerts</button><button type="button" class="button button-secondary" data-alert-test>Send test email</button><a href="#operations" class="button button-secondary">View operations</a></div>`;
    const recipients = settings.emailRecipients?.length ? settings.emailRecipients : [settings.emailTo || ""];
    recipients.forEach(value => form.querySelector("[data-alert-recipients]").append(recipientField(value)));
    form.hidden = false;
    recipientControls();
  }
  function readSettings(forTest = false) {
    const fields = new FormData(form);
    const recipients = [...new Set(fields.getAll("recipient").map(value => String(value).trim()).filter(Boolean))];
    const emailFrom = String(fields.get("emailFrom") || "").trim();
    const emailEnabled = fields.has("emailEnabled");
    if ((emailEnabled || forTest) && (!recipients.length || !emailFrom)) {
      throw new Error("Enter a sender and at least one recipient email address.");
    }
    const alertRules = {};
    form.querySelectorAll('input[name^="event-"]').forEach(input => {
      alertRules[input.name.slice(6)] = input.checked;
    });
    return {emailEnabled, emailRecipients: recipients, emailFrom, alertRules};
  }
  async function load() {
    if (busy) return;
    if (dirty) { status.textContent = "Save your changes before refreshing."; return; }
    setBusy(true);
    status.textContent = "Loading alert settings…";
    try {
      const data = await cp.api("/api/operations?alerts=1");
      render(data);
      status.textContent = "";
    } catch (error) {
      status.textContent = error.message;
    } finally {
      setBusy(false);
    }
  }
  async function save(test = false) {
    if (busy || !form.reportValidity()) return;
    let settings;
    try { settings = readSettings(test); }
    catch (error) { status.textContent = error.message; return; }
    setBusy(true);
    status.textContent = test ? "Sending test email…" : "Saving alerts…";
    try {
      await cp.api("/api/operations", {method: "POST", body: {action: test ? "test-email" : "alert-settings", settings}});
      if (!test) dirty = false;
      status.textContent = test ? "Test email accepted by the mail service. Check the recipient inboxes." : "Alert settings saved.";
    } catch (error) {
      status.textContent = error.message;
    } finally {
      setBusy(false);
    }
  }
  function timestamp(value) {
    if (!value || !Number.isFinite(Date.parse(value))) return "Time unavailable";
    return `<time datetime="${esc(value)}">${esc(cp.formatDateTime(value, {year:"numeric"}))}</time>`;
  }
  function historyRow(item) {
    const id = esc(item.id);
    const title = esc(item.title || item.categoryLabel || "Administrator alert");
    const result = {
      sent: "Email sent", failed: "Email failed", pending: "Email pending",
      disabled: "Email disabled", muted: "Category disabled"
    }[item.delivery] || "Not sent";
    const category = item.categoryLabel || item.category;
    const condition = {active:"Active", resolved:"Resolved", acknowledged:"Acknowledged"}[item.condition];
    const context = [condition, category === item.title ? "" : category].filter(Boolean).join(" · ");
    const severity = item.severity || "info";
    const link = /^[a-z0-9-]+(?:\/[a-z0-9-]+)*$/i.test(item.route || "") ? `<a href="#${esc(item.route)}">Open section</a>` : "";
    return `<li class="alerts-entry">
      <input type="checkbox" data-alert-id="${id}" aria-label="Select ${title}" ${selected.has(item.id) ? "checked" : ""}>
      <div class="alerts-issue">
        <div class="alerts-meta"><span class="badge" data-severity="${esc(severity)}">${esc(severity)}</span>${esc(context)}</div>
        <strong>${title}</strong>
        <p>${esc(item.detail || "No further details were recorded.")}</p>
        <div class="alerts-meta">${timestamp(item.createdAt)}${link}</div>
      </div>
      <div class="alerts-email" data-delivery="${esc(item.delivery)}">
        <strong>${esc(result)}</strong>
        ${item.emailedAt ? `<small>${timestamp(item.emailedAt)}</small>` : ""}
        ${item.delivery === "sent" ? "<small>Accepted by mail service</small>" : ""}
      </div>
      <button type="button" class="button button-danger" data-alert-delete="${id}" aria-label="Delete ${title}">Delete</button>
    </li>`;
  }
  function syncSelection() {
    historyView.querySelector("[data-alert-matches]").textContent = `(${matches.length})`;
    historyView.querySelector("[data-alert-count]").textContent = `${selected.size} selected`;
    selectAll.disabled = busy || !matches.length;
    selectAll.checked = matches.length > 0 && selected.size === matches.length;
    selectAll.indeterminate = selected.size > 0 && selected.size < matches.length;
    clear.disabled = remove.disabled = busy || !selected.size;
    prev.disabled = busy || page === 1;
    next.disabled = busy || page * Number(size.value) >= matches.length;
  }
  function showPage() {
    const range = window.LiteCPListPagination.ranges(matches.length, page, Number(size.value));
    page = range.page;
    historyView.querySelector(".list-pagination").hidden = matches.length === 0;
    historyView.querySelector("[data-alert-range]").textContent = `${range.start + 1}–${range.end} of ${matches.length} · Page ${page} of ${range.pages}`;
    list.innerHTML = matches.length
      ? matches.slice(range.start, range.end).map(historyRow).join("")
      : `<li class="alerts-empty">${items.length ? "No alerts match your filters." : "No alerts recorded yet."}</li>`;
    syncSelection();
  }
  function filterHistory() {
    // A filter change must never leave hidden selections in a delete request.
    selected.clear();
    page = 1;
    historyStatus.textContent = "";
    const query = search.value.trim().toLowerCase();
    matches = items.filter(item => (!delivery.value || item.delivery === delivery.value) &&
      (!query || [item.title, item.detail, item.categoryLabel, item.category, item.severity, item.condition].some(value => value?.toLowerCase().includes(query))));
    showPage();
  }
  async function loadHistory() {
    if (busy) return;
    setBusy(true);
    historyStatus.textContent = "Loading alerts…";
    try {
      const data = await cp.api(historyPath);
      if (!wasVisible) return;
      items = (data.items || []).sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt));
      filterHistory();
    } catch (error) {
      historyStatus.textContent = error.message;
    } finally {
      setBusy(false);
    }
  }
  async function deleteAlerts(ids) {
    if (busy || !ids.length || !wasVisible) return;
    setBusy(true);
    try {
      const single = ids.length === 1 && matches.find(item => item.id === ids[0]);
      const label = single ? `“${single.title || single.categoryLabel || "Administrator alert"}”` : `${ids.length} selected alerts across all pages`;
      const confirmed = await window.LiteCPDialogs.confirm(
        `Permanently delete ${label} from alert history? Monitoring, queued emails and the activity log will stay unchanged.`,
        {title:"Delete alert history", confirmText:ids.length === 1 ? "Delete alert" : `Delete ${ids.length} alerts`, danger:true, dismissOnNavigation:true}
      );
      if (!confirmed || !wasVisible) return;
      historyStatus.textContent = "Deleting alerts…";
      const result = await cp.api(historyPath, {method:"DELETE", body:{ids, confirm:true}});
      if (!wasVisible) return;
      if (result.deleted !== ids.length) throw new Error("Alert history changed. Refresh before trying again.");
      const removed = new Set(ids);
      items = items.filter(item => !removed.has(item.id));
      matches = matches.filter(item => !removed.has(item.id));
      for (const id of removed) selected.delete(id);
      showPage();
      historyStatus.textContent = `Deleted ${result.deleted} ${result.deleted === 1 ? "alert" : "alerts"} from history.`;
    } catch (error) {
      historyStatus.textContent = error.message;
    } finally {
      setBusy(false);
    }
  }
  search.addEventListener("input", filterHistory);
  delivery.addEventListener("change", filterHistory);
  size.addEventListener("change", () => { page = 1; showPage(); });
  prev.addEventListener("click", () => { page--; showPage(); });
  next.addEventListener("click", () => { page++; showPage(); });
  list.addEventListener("change", event => {
    const id = event.target.dataset.alertId;
    if (!id) return;
    if (event.target.checked) selected.add(id);
    else selected.delete(id);
    syncSelection();
  });
  list.addEventListener("click", event => {
    const button = event.target.closest("[data-alert-delete]");
    if (button) deleteAlerts([button.dataset.alertDelete]);
  });
  selectAll.addEventListener("change", () => {
    selected.clear();
    if (selectAll.checked) matches.forEach(item => selected.add(item.id));
    showPage();
  });
  clear.addEventListener("click", () => { selected.clear(); showPage(); });
  remove.addEventListener("click", () => deleteAlerts([...selected]));

  function changeTab(tab) {
    if (busy || tab.getAttribute("aria-selected") === "true") return;
    viewingHistory = tab.dataset.alertTab === "history";
    settingsView.hidden = viewingHistory;
    historyView.hidden = !viewingHistory;
    for (const button of tabs) {
      const active = button === tab;
      button.className = active ? "button button-primary" : "button button-secondary";
      button.setAttribute("aria-selected", String(active));
      button.tabIndex = active ? 0 : -1;
    }
    if (viewingHistory) loadHistory();
    else if (form.hidden) load();
  }
  tabs.forEach(tab => {
    tab.addEventListener("click", () => changeTab(tab));
    tab.addEventListener("keydown", event => {
      if (!["ArrowLeft","ArrowRight","Home","End"].includes(event.key)) return;
      event.preventDefault();
      const nextTab = tabs[event.key === "Home" ? 0 : event.key === "End" ? 1 : tab === tabs[0] ? 1 : 0];
      changeTab(nextTab);
      nextTab.focus();
    });
  });
  form.addEventListener("input", () => { dirty = true; });
  form.addEventListener("submit", event => { event.preventDefault(); save(); });
  panel.querySelector("[data-alert-refresh]").addEventListener("click", () => viewingHistory ? loadHistory() : load());
  form.addEventListener("click", event => {
    if (event.target.closest("[data-alert-add]")) {
      const row = recipientField();
      form.querySelector("[data-alert-recipients]").append(row);
      dirty = true;
      recipientControls();
      row.querySelector("input").focus();
    }
    if (event.target.closest("[data-alert-remove]")) {
      event.target.closest(".alerts-recipient").remove();
      dirty = true;
      recipientControls();
    }
    if (event.target.closest("[data-alert-test]")) save(true);
  });
  function activate() {
    const visible = location.hash === "#settings/alerts" && !app.classList.contains("hidden") && !cp.state()?.accessRole;
    if (visible && !wasVisible) {
      if (viewingHistory) loadHistory();
      else if (!dirty) load();
    }
    if (!visible && wasVisible) {
      items = [];
      matches = [];
      selected.clear();
      list.innerHTML = "";
      historyView.querySelector(".list-pagination").hidden = true;
      historyStatus.textContent = "";
      if (viewingHistory) syncSelection();
    }
    wasVisible = visible;
  }
  const navigate = window.LiteCPFeatures.navigate;
  window.LiteCPFeatures.navigate = id => { navigate?.(id); activate(); };
  window.addEventListener("hashchange", activate);
  new MutationObserver(activate).observe(app, {attributes: true, attributeFilter: ["class"]});
  activate();
})();
