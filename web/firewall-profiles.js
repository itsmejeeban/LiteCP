(() => {
  "use strict";
  const cp = window.LiteCP;
  const page = document.querySelector('[data-page-view="firewall"]');
  const panel = document.createElement("article");
  panel.className = "panel firewall-profiles-panel";
  panel.innerHTML = `
    <div class="panel-head">
      <div><h2>Firewall profiles</h2><p>Applying a profile replaces the current custom rules. Required-port rules are managed separately.</p></div>
      <div class="feature-actions" data-profile-toolbar></div>
    </div>
    <div class="settings-body" data-profile-list></div>
    <input type="file" accept=".json,application/json" hidden>
  `;
  page.querySelector(".management-grid").before(panel);
  const toolbar = panel.querySelector("[data-profile-toolbar]");
  const list = panel.querySelector("[data-profile-list]");
  const picker = panel.querySelector('input[type="file"]');
  const endpoint = "/api/firewall/profiles";
  let loading;
  let busy = false;

  function button(label, action, style = "secondary") {
    const control = document.createElement("button");
    control.type = "button";
    control.className = "button button-" + style;
    control.textContent = label;
    control.addEventListener("click", action);
    return control;
  }

  const create = button("Create profile", () => editor({name: "", rules: []}), "primary");
  const capture = button("Copy current rules", async () => {
    capture.disabled = true;
    try {
      const {current} = await cp.api(endpoint);
      editor({name: "", rules: current});
    } catch (error) {
      cp.handleError(error);
    } finally {
      capture.disabled = false;
    }
  });
  const importButton = button("Import JSON", () => picker.click());
  toolbar.append(create, capture, importButton);
  create.disabled = capture.disabled = importButton.disabled = true;

  function render(profiles) {
    list.replaceChildren();
    if (!profiles.length) {
      const text = document.createElement("p");
      text.textContent = "No saved firewall profiles.";
      list.append(text);
      return;
    }
    const table = document.createElement("table");
    table.className = "data-table";
    table.innerHTML = "<thead><tr><th>Profile</th><th>Custom rules</th><th>Actions</th></tr></thead><tbody></tbody>";
    const body = table.tBodies[0];
    for (const profile of profiles) {
      const row = body.insertRow();
      row.insertCell().textContent = profile.name;
      row.insertCell().textContent = profile.rules.length;
      const actions = document.createElement("div");
      actions.className = "feature-actions";
      actions.append(
        button("Apply", () => apply(profile), "primary"),
        button("Edit", () => editor(profile)),
        button("Copy", () => editor({name: "Copy of " + profile.name, rules: profile.rules})),
        button("Export JSON", () => download(profile)),
        button("Delete", () => remove(profile), "danger")
      );
      row.insertCell().append(actions);
    }
    list.append(table);
  }

  function load() {
    if (loading) return loading;
    list.setAttribute("aria-busy", "true");
    loading = cp.api(endpoint).then(result => {
      render(result.profiles);
      create.disabled = capture.disabled = importButton.disabled = false;
    }).catch(error => {
      list.replaceChildren(document.createTextNode(error.message), button("Retry", load));
    }).finally(() => {
      list.setAttribute("aria-busy", "false");
      loading = null;
    });
    return loading;
  }

  async function change(action, profile, message) {
    if (busy) return;
    busy = true;
    panel.inert = true;
    try {
      await cp.api(endpoint, {method: "POST", body: {action, id: profile.id}});
      cp.showToast(message, profile.name);
      if (action === "apply") await cp.refresh().catch(cp.handleError);
      await load();
    } catch (error) {
      cp.handleError(error);
    } finally {
      panel.inert = false;
      busy = false;
    }
  }

  async function apply(profile) {
    if (busy || !await window.LiteCPDialogs.confirm(
      `Replace the current custom firewall rules with ${profile.rules.length} rules from “${profile.name}”?`,
      {title: "Apply firewall profile", confirmText: "Apply profile"}
    )) return;
    await change("apply", profile, "Firewall profile applied");
  }

  async function remove(profile) {
    if (busy || !await window.LiteCPDialogs.confirm(
      `Delete the saved profile “${profile.name}”? Current rules stay active.`,
      {title: "Delete firewall profile", confirmText: "Delete profile", danger: true}
    )) return;
    await change("delete", profile, "Firewall profile deleted");
  }

  function download({version, name, rules}) {
    const file = new Blob([JSON.stringify({version, name, rules}, null, 2) + "\n"], {type: "application/json"});
    const url = URL.createObjectURL(file);
    const link = document.createElement("a");
    link.href = url;
    link.download = "litecp-firewall-" + (name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "") || "profile") + ".json";
    link.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  picker.addEventListener("change", async () => {
    const file = picker.files[0];
    picker.value = "";
    if (!file) return;
    try {
      if (file.size > 1048576) throw new Error("The firewall profile must be smaller than 1 MiB.");
      const profile = JSON.parse(await file.text());
      if (profile?.version !== 1 || typeof profile.name !== "string" || !Array.isArray(profile.rules) ||
          profile.rules.some(rule => !rule || typeof rule !== "object" || Array.isArray(rule))) {
        throw new Error("Choose a version 1 LiteCP firewall profile JSON file.");
      }
      editor({name: profile.name, rules: profile.rules});
    } catch (error) {
      cp.handleError(error);
    }
  });

  function ruleEditor(rule, rows) {
    const row = document.createElement("fieldset");
    row.className = "panel settings-body two-column-fields";
    row.innerHTML = `
      <legend>Custom rule</legend>
      <label class="field"><span>Direction</span><select name="direction" required><option value="inbound">Inbound</option><option value="outbound">Outbound</option></select></label>
      <label class="field"><span>Action</span><select name="action" required><option value="allow">Allow</option><option value="deny">Deny</option></select></label>
      <label class="field"><span>Port</span><input name="port" type="number" min="1" max="65535" required></label>
      <label class="field"><span>Protocol</span><select name="protocol" required><option value="tcp">TCP</option><option value="udp">UDP</option></select></label>
      <label class="field field-span"><span data-address-label>Source IP / CIDR</span><textarea name="address" rows="2" placeholder="any, an IP address, or a CIDR" required></textarea></label>
      <label class="field field-span"><span>Label</span><input name="label" maxlength="64"></label>
      <label class="field field-span"><span>Remarks</span><textarea name="remarks" maxlength="500" rows="2"></textarea></label>
      <div class="feature-actions field-span"></div>
    `;
    const field = name => row.querySelector('[name="' + name + '"]');
    field("direction").value = rule.direction ?? "inbound";
    field("action").value = rule.action ?? "allow";
    field("protocol").value = rule.protocol ?? "tcp";
    field("port").value = rule.port ?? "";
    field("label").value = rule.label ?? "";
    field("remarks").value = rule.remarks ?? "";
    field("address").value = (rule.direction === "outbound" ? rule.destination : rule.source) || "any";
    const labelAddress = () => {
      row.querySelector("[data-address-label]").textContent = field("direction").value === "outbound" ? "Destination IP / CIDR" : "Source IP / CIDR";
    };
    field("direction").addEventListener("change", labelAddress);
    labelAddress();
    row.querySelector(".feature-actions").append(button("Remove rule", () => row.remove()));
    rows.append(row);
    return row;
  }

  function editor(profile) {
    if (document.querySelector(".firewall-profile-editor[open]")) return;
    const dialog = document.createElement("dialog");
    dialog.className = "fm-dialog firewall-profile-editor";
    dialog.setAttribute("aria-labelledby", "firewallProfileTitle");
    dialog.innerHTML = `
      <form>
        <header><h2 id="firewallProfileTitle"></h2></header>
        <div class="fm-dialog-body">
          <label class="field"><span>Profile name</span><input name="name" maxlength="80" required autofocus></label>
          <div class="firewall-profile-rule-list"></div>
          <div class="feature-actions" data-add-rule></div>
          <p role="alert" class="fm-error" hidden></p>
        </div>
        <footer><button class="button button-primary" type="submit">Save profile</button><button class="button button-secondary" type="button" data-cancel>Cancel</button></footer>
      </form>
    `;
    const form = dialog.querySelector("form");
    const rows = dialog.querySelector(".firewall-profile-rule-list");
    const errorBox = dialog.querySelector('[role="alert"]');
    const cancel = dialog.querySelector("[data-cancel]");
    dialog.querySelector("h2").textContent = profile.id ? "Edit firewall profile" : "Create firewall profile";
    form.elements.name.value = profile.name;
    for (const rule of profile.rules) ruleEditor(rule, rows);
    dialog.querySelector("[data-add-rule]").append(button("Add rule", () => ruleEditor({}, rows).querySelector('[name="port"]').focus()));
    cancel.onclick = () => dialog.close();
    dialog.addEventListener("cancel", event => {
      if (cancel.disabled) event.preventDefault();
    });
    dialog.addEventListener("close", () => dialog.remove(), {once: true});
    form.onsubmit = async event => {
      event.preventDefault();
      const submit = form.querySelector('[type="submit"]');
      if (submit.disabled) return;
      submit.disabled = cancel.disabled = true;
      errorBox.hidden = true;
      const rules = Array.from(rows.children, row => {
        const value = name => row.querySelector('[name="' + name + '"]').value;
        const direction = value("direction");
        return {
          direction, action: value("action"), protocol: value("protocol"), port: Number(value("port")),
          [direction === "outbound" ? "destination" : "source"]: value("address"),
          label: value("label"), remarks: value("remarks")
        };
      });
      try {
        await cp.api(endpoint, {method: "POST", body: {action: "save", id: profile.id, profile: {version: 1, name: form.elements.name.value, rules}}});
        dialog.close();
        cp.showToast("Firewall profile saved");
        await load();
      } catch (error) {
        errorBox.textContent = error.message;
        errorBox.hidden = false;
      } finally {
        submit.disabled = cancel.disabled = false;
      }
    };
    document.body.append(dialog);
    dialog.showModal();
  }

  const navigate = window.LiteCPFeatures.navigate;
  window.LiteCPFeatures.navigate = route => {
    navigate?.(route);
    if (route === "firewall" && cp.state()) load();
  };
  if (page.classList.contains("active") && cp.state()) load();
})();
