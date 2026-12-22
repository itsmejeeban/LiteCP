(() => {
  "use strict";
  const cp = window.LiteCP;
  const page = document.querySelector('[data-page-view="hosting-accounts"]');
  const form = document.querySelector("#hostingAccountForm");
  const table = document.querySelector("#hostingAccountTable");
  const status = document.querySelector("#hostingAccountStatus");
  const submit = form.querySelector('button[type="submit"]');
  const escape = cp.escapeHTML;
  let accounts = [];
  let generation = 0;
  let busy = false;

  function active() {
    const state = cp.state();
    return state && !state.accessRole && page.classList.contains("active");
  }

  function syncControls() {
    submit.disabled = busy || !form.elements.siteId.value;
    table.querySelectorAll("button").forEach(button => { button.disabled = busy; });
  }

  function render() {
    const taken = new Set(accounts.map(account => account.siteId));
    const sites = cp.state().sites.filter(site => !taken.has(site.id));
    const picker = form.elements.siteId;
    const previous = picker.value;
    picker.innerHTML = sites.length
      ? sites.map(site => `<option value="${escape(site.id)}">${escape(site.domain)}</option>`).join("")
      : '<option value="">No websites available</option>';
    if (sites.some(site => site.id === previous)) picker.value = previous;
    picker.disabled = !sites.length;
    table.innerHTML = accounts.length
      ? `<table class="data-table"><thead><tr><th>Website</th><th>Username</th><th>Status</th><th>Actions</th></tr></thead><tbody>
        ${accounts.map(account => `<tr>
          <td>${escape(account.domain)}</td>
          <td>${escape(account.username)}</td>
          <td><span class="badge ${account.enabled ? "success" : ""}">${account.enabled ? "Enabled" : "Disabled"}</span></td>
          <td><div class="hosting-account-actions">
            <button type="button" class="button button-secondary" data-hosting-id="${escape(account.id)}" data-hosting-action="reset-password">Reset password</button>
            <button type="button" class="button button-secondary" data-hosting-id="${escape(account.id)}" data-hosting-action="set-enabled">${account.enabled ? "Disable" : "Enable"}</button>
            <button type="button" class="button button-danger" data-hosting-id="${escape(account.id)}" data-hosting-action="remove">Remove</button>
          </div></td>
        </tr>`).join("")}</tbody></table>`
      : '<div class="empty-state"><p>No hosting accounts yet.</p></div>';
    syncControls();
  }

  async function load() {
    if (!active()) return;
    const request = ++generation;
    status.textContent = "Loading hosting accounts…";
    try {
      const result = await cp.api("/api/hosting-accounts");
      if (request !== generation || !active()) return;
      accounts = result.items || [];
      render();
      status.textContent = "";
    } catch (error) {
      if (request === generation && active()) status.textContent = error.message;
    }
  }

  function showCredentials(title, result) {
    cp.showOneTimeCredentials(title, "Save these credentials now and give them to the domain owner privately.", [
      ["Username", result.username],
      ["Password", result.password]
    ], true);
  }

  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (!active() || busy) return;
    const fields = new FormData(form);
    const siteId = fields.get("siteId");
    if (!siteId) return;
    busy = true;
    syncControls();
    try {
      const result = await cp.api("/api/hosting-accounts", { method: "POST", body: {
        action: "create", siteId, username: fields.get("username").trim(), password: fields.get("password")
      }});
      if (!cp.state() || cp.state().accessRole) return;
      form.reset();
      showCredentials("Hosting account created", result);
      await load();
    } catch (error) {
      if (active()) status.textContent = error.message;
    } finally {
      form.elements.password.value = "";
      busy = false;
      syncControls();
    }
  });

  table.addEventListener("click", async event => {
    const button = event.target.closest("[data-hosting-action]");
    if (!button || !active() || busy) return;
    const account = accounts.find(item => item.id === button.dataset.hostingId);
    if (!account) return;
    const action = button.dataset.hostingAction;
    const body = { action, id: account.id };
    busy = true;
    syncControls();
    try {
      if (action === "reset-password") {
        const password = await window.LiteCPDialogs.prompt(`Reset the password for ${account.username}. This signs out its active sessions.`, "", {
          title: "Reset hosting password", label: "New password", type: "password", confirmText: "Reset password",
          maxLength: 128, placeholder: "Leave blank to generate", hint: "Use at least 12 characters for a custom password.",
          dismissOnNavigation: true, generatePassword: window.LiteCPFeatures?.generatePassword, passwordActions: true
        });
        if (password === null || !active()) return;
        body.password = password;
      } else if (action === "remove") {
        const confirmed = await window.LiteCPDialogs.confirm(`Remove the sign-in for ${account.username} on ${account.domain}? This revokes its panel access. Website data is kept.`, {
          title: "Remove hosting account", confirmText: "Remove account", danger: true, dismissOnNavigation: true
        });
        if (!confirmed || !active()) return;
      } else {
        body.enabled = !account.enabled;
      }
      const result = await cp.api("/api/hosting-accounts", { method: "POST", body });
      if (!cp.state() || cp.state().accessRole) return;
      if (action === "reset-password") showCredentials("Hosting password reset", result);
      await load();
    } catch (error) {
      if (active()) status.textContent = error.message;
    } finally {
      busy = false;
      syncControls();
    }
  });

  window.LiteCPHostingAccounts = {
    load,
    reset() {
      generation++;
      accounts = [];
      form.reset();
      form.elements.siteId.replaceChildren();
      status.textContent = "";
      table.replaceChildren();
      syncControls();
    }
  };
  if (active()) load();
})();
