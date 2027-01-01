(() => {
  "use strict";

  const cp = window.LiteCP, esc = cp.escapeHTML;
  const grid = document.querySelector("#servicesGrid");
  const page = document.querySelector('[data-page-view="coturn"]');
  const endpoint = "/api/coturn";
  const owner = () => !!cp.state() && !cp.state().accessRole;
  const card = document.createElement("article");
  card.className = "service-card service-card-coturn";
  let state, route, pending = false, revision = 0, hideTimer;

  const button = (action, label, disabled = false, style = "secondary") =>
    `<button type="button" class="button button-${style}" data-coturn="${action}"${disabled ? " disabled" : ""}>${label}</button>`;
  const managed = () => state?.installed && state.managed && state.supported;
  function statusLabel() {
    if (!state) return pending ? "Checking…" : "Unavailable";
    if (!state.supported) return "Unsupported";
    if (!state.installed) return "Not installed";
    if (!state.managed) return "Unmanaged";
    if (!state.enabled && !state.running) return "Disabled";
    return state.running ? "Running" : "Stopped";
  }
  const badge = () => managed() && state.running
    ? '<span class="state-pill"><span class="pulse-dot"></span>Running</span>'
    : `<span class="badge">${statusLabel()}</span>`;
  function controls() {
    if (!managed()) return "";
    return button("start", "Start", !state.enabled || state.running) +
      button("stop", "Stop", !state.running, "danger") +
      button("restart", "Restart", !state.enabled);
  }

  function serviceActions() {
    const toggle = state.enabled ? button("disable", "Disable") : button("enable", "Enable", false, "primary");
    return controls() + toggle + button("update","Update") + button("uninstall","Uninstall", false, "danger");
  }

  function mountService() {
    if (!owner() || route !== "services") return;
    card.innerHTML = `<span class="service-card-icon"><img src="assets/sidebar/coturn.svg" width="34" height="34" alt=""></span>
      <div class="service-card-copy"><h3>Coturn</h3><p>Provides TURN and STUN for WebRTC applications.</p>
      <span class="service-unit">coturn.service</span></div>
      <div class="service-card-actions">${badge()}<div class="service-controls">
      ${button("open", state?.supported && !state.installed ? "Set up" : "Manage")}${controls()}</div></div>`;
    card.inert = pending;
    if (!card.isConnected) grid.append(card);
  }

  function textField(name, label) {
    return `<label class="field"><span>${label}</span><input required autocomplete="off" spellcheck="false" name="${name}" value="${esc(state.config[name])}"></label>`;
  }
  function portField(name, label) {
    return `<label class="field"><span>${label}</span><input required type="number" min="1024" max="65535" name="${name}" value="${esc(state.config[name])}"></label>`;
  }

  const saveEffect = () => state.enabled ? "Saving restarts Coturn and can interrupt active calls." : "Saving settings keeps Coturn disabled.";
  function configuration() {
    return `<form class="panel" data-coturn-config>
      <div class="panel-head"><div><h2>${state.installed ? "Relay settings" : "Install Coturn"}</h2>
      <p>${state.installed ? saveEffect() : "Coturn is optional and not installed by default. Installation generates a secret and enables startup on boot."}</p></div></div>
      <div class="settings-body">
        <p class="coturn-note">Use full domain names for the hostname and realm, such as turn.example.com. Install a certificate in <a href="#settings/hostname">Hostname SSL</a> or <a href="#websites">Websites</a> for the selected hostname.</p>
        <div class="two-column-fields">
          ${textField("hostname", "Hostname")}${textField("realm", "Authentication realm")}
          ${textField("publicIP", "Public IPv4 address")}${textField("listenIP", "Local listening IPv4 address")}
        </div>
        <p class="coturn-note">${state.installed ? "" : "For a private local address, LiteCP checks api.ipify.org to suggest the public IPv4 address. "}Check both addresses. Behind NAT, forward the listener and relay ports to the local address without changing the port numbers.</p>
        <div class="two-column-fields">
          ${portField("port", "UDP and TCP port")}${portField("tlsPort", "TLS port (TCP)")}
          ${portField("relayMin", "First UDP relay port")}${portField("relayMax", "Last UDP relay port")}
        </div>
        <small>Choose 16 to 16,384 consecutive ports for relays. Keep both listener ports outside the range.</small>
        <label class="coturn-approval"><input type="checkbox" name="approveFirewall" autocomplete="off">
          <span>Allow LiteCP to open these ports in the server firewall.
          <small>${state.firewall ? "LiteCP manages the current rules. Approve changes when editing ports." : "Leave unchecked to manage the firewall yourself."} Check your provider firewall separately.</small></span>
        </label>
        <div class="settings-actions"><button type="submit" class="button button-primary">${state.installed ? "Save settings" : "Install and enable Coturn"}</button></div>
      </div></form>`;
  }

  function stats() {
    const value = (name, format) => Number.isFinite(state.stats?.[name]) ? format(state.stats[name]) : "Unavailable";
    return `<dl class="coturn-stats settings-body">
      <div><dt>Active relays (estimate)</dt><dd>${value("connections", String)}</dd></div>
      <div><dt>Received since start</dt><dd>${value("received", cp.formatBytes)}</dd></div>
      <div><dt>Sent since start</dt><dd>${value("sent", cp.formatBytes)}</dd></div>
      <div><dt>Start on boot</dt><dd>${state.enabled ? "Enabled" : "Disabled"}</dd></div>
      <div><dt>Firewall</dt><dd>${state.firewall ? "Managed by LiteCP" : "Manual"}</dd></div>
    </dl>`;
  }

  function integration() {
    return `<div><article class="panel">
      <div class="panel-head"><div><h2>Connection checks</h2><p>Test the saved settings from this server. Verify external access separately with a relay-only call between Wi-Fi and mobile data.</p></div>
      ${button("test", "Test Connection")}</div>
      <div class="coturn-diagnostics" role="status" aria-atomic="true"></div>
      </article>
      <article class="panel"><div class="panel-head"><h2>Application integration</h2></div>
      <div class="settings-body">
        <p class="coturn-note">ICE server URLs for your WebRTC application</p>
        <pre class="coturn-output">${esc((state.urls || []).join("\n"))}</pre>
        <small>Generate one-hour credentials for a client or use the shared secret on a trusted application server. Never include the shared secret in client code.</small>
        <div class="button-row">${button("credentials", "Generate credentials")}${button("secret", "Reveal secret")}</div>
        <div class="coturn-private" hidden>
          <small></small><pre class="coturn-output" tabindex="0"></pre>
          <div class="button-row">${button("copy", "Copy")}${button("hide", "Hide")}</div>
        </div>
      </div></article>
      <article class="panel"><div class="panel-head"><h2>Recent logs</h2></div>
      <div class="settings-body"><pre class="coturn-output" tabindex="0">${esc((state.logs || []).join("\n") || "No recent log entries.")}</pre></div></article>
    </div>`;
  }

  function showChecks(result) {
    const checks = result.checks;
    const labels = {passed: "Passed", failed: "Failed", skipped: "Skipped"};
    if (!Array.isArray(checks) || !checks.length ||
        checks.some(check => !check?.label || !Object.hasOwn(labels, check.status))) {
      throw new Error("No valid check results received. Refresh Coturn and try again.");
    }
    const passed = checks.filter(check => check.status === "passed").length;
    const success = passed === checks.length;
    const summary = `${passed} of ${checks.length} checks passed`;
    const rows = checks.map(({label, status, message}) => `<li>
      <span class="coturn-outcome ${status}">${labels[status]}</span>
      <div><strong>${esc(label)}</strong>${message ? `<small>${esc(message)}</small>` : ""}</div>
    </li>`).join("");
    page.querySelector(".coturn-diagnostics").innerHTML = `<strong>${summary}</strong>
      ${result.message ? `<small>${esc(result.message)}</small>` : ""}
      <ul>${rows}</ul>`;
    cp.showToast("Coturn", summary, success ? "success" : "error");
  }

  function renderPanel() {
    if (route !== "coturn" || !owner()) return;
    const canManage = managed();
    const setup = state?.supported && (!state.installed || state.managed);
    const details = !state || !state.supported ? ""
      : !setup ? "This installation is managed outside LiteCP." : state.version || "TURN and STUN server";
    page.innerHTML = `<div class="page-heading"><div><h1>Coturn (TURN/STUN Server)</h1></div>${button("refresh","Refresh")}</div>
      <p class="coturn-result" role="status"></p>
      ${state ? `<article class="panel"><div class="panel-head"><div><div class="button-row"><h2>Service</h2>${badge()}</div>
      <p>${esc(details)}</p></div>
      <div class="button-row">${canManage ? serviceActions() : ""}</div></div>
      ${canManage ? stats() : ""}</article>` : ""}
      ${canManage ? `<p class="coturn-note">${state.enabled ? "Stop pauses the service until it is started again or the server reboots. Disable stops it and turns off automatic startup." : "Enable Coturn to start it now and after reboots. Updating the package or editing settings keeps it disabled."}</p>` : ""}
      ${state?.message ? `<p class="coturn-note">${esc(state.message)}</p>` : ""}
      ${setup ? `<div class="${canManage ? "coturn-body" : ""}">${configuration()}${canManage ? integration() : ""}</div>` : ""}`;
    page.querySelector("form")?.addEventListener("submit", submit);
  }

  function notify(message, error = false) {
    if (route === "services") {
      cp.showToast("Coturn", message, error ? "error" : "success");
      return;
    }
    if (error) cp.showToast("Coturn", message, "error");
    const result = page.querySelector(".coturn-result");
    result.classList.toggle("error", error);
    result.textContent = message;
  }

  function hidePrivate() {
    clearTimeout(hideTimer);
    const box = page.querySelector(".coturn-private");
    if (box) {
      box.hidden = true;
      box.querySelector("pre").textContent = "";
      box.querySelector("small").textContent = "";
    }
  }

  function reveal(action, result) {
    if (document.hidden) return;
    const box = page.querySelector(".coturn-private");
    const secret = action === "secret";
    const description = secret ? "Server-side shared secret." : "Temporary credentials expire " + cp.formatDateTime(result.expiresAt) + ".";
    box.querySelector("small").textContent = description + " Hidden automatically after 60 seconds.";
    box.querySelector("pre").textContent = secret ? result.secret : JSON.stringify({
      urls: state.urls, username: result.username, credential: result.password
    }, null, 2);
    box.hidden = false;
    hideTimer = setTimeout(hidePrivate, 60000);
  }

  function submit(event) {
    event.preventDefault();
    const form = event.currentTarget;
    if (!form.reportValidity()) return;
    const config = {};
    for (const key of ["hostname", "realm", "publicIP", "listenIP", "port", "tlsPort", "relayMin", "relayMax"]) {
      const input = form.elements[key];
      config[key] = input.type === "number" ? Number(input.value) : input.value.trim();
    }
    const {port, tlsPort, relayMin, relayMax} = config;
    const ports = relayMax - relayMin + 1;
    if (ports < 16 || ports > 16384 || port === tlsPort ||
        [port, tlsPort].some(value => value >= relayMin && value <= relayMax)) {
      notify("Choose distinct listener ports and a separate range of 16 to 16,384 UDP relay ports.", true);
      return;
    }
    const approveFirewall = form.elements.approveFirewall.checked;
    if (state.firewall && !approveFirewall && ["listenIP", "port", "tlsPort", "relayMin", "relayMax"].some(key => config[key] !== state.config[key])) {
      notify("Approve the firewall changes for the new listening address or ports before saving.", true);
      return;
    }
    const install = !state.installed;
    const change = install
      ? "LiteCP will install Coturn and its dependencies, start the service and enable startup on boot. This can enable Universe on Ubuntu or EPEL and CRB or PowerTools on AlmaLinux."
      : saveEffect();
    const firewall = approveFirewall
      ? `Allow LiteCP to manage firewall access to ${config.listenIP} for ${port}/UDP, ${port}/TCP, ${tlsPort}/TCP and ${relayMin}–${relayMax}/UDP.`
      : "Server firewall rules will remain unchanged.";
    return run({action: install ? "install" : "configure", config, approveFirewall},
      [install ? "Install and enable Coturn" : "Save settings", change + " " + firewall]);
  }

  const confirmations = {
    enable: ["Enable Coturn", "Start Coturn now and enable automatic startup after reboot?"],
    disable: ["Disable Coturn", "This stops active relays and turns off startup after reboot. LiteCP keeps your settings, shared secret and firewall rules."],
    stop: ["Stop Coturn", "Stopping Coturn disconnects active relays. Automatic startup after reboot is unchanged."],
    restart: ["Restart Coturn", "Restarting Coturn can interrupt active calls."],
    update: ["Update Coturn", "Update the Coturn package and its dependencies? Active calls may be interrupted."],
    uninstall: ["Uninstall Coturn", "This removes Coturn, its managed configuration, the shared secret and firewall rules added by LiteCP. Applications using the current credentials will lose relay access."],
    secret: ["Reveal secret", "Anyone with this secret can generate relay credentials. Only share it with a trusted backend."]
  };

  async function run(body, confirmation = confirmations[body?.action]) {
    if (pending || !owner() || !route || cp.demo) return;
    const action = body?.action;
    const request = revision;
    pending = true;
    hidePrivate();
    try {
      if (confirmation && !await window.LiteCPDialogs.confirm(confirmation[1], {
        title: confirmation[0], confirmText: confirmation[0], danger: ["uninstall", "stop", "disable"].includes(action),
        dismissOnNavigation: true
      })) return;
      if (request !== revision || !owner()) return;
      if (action === "test") {
        // Leave the live region and keyboard focus available during the test.
        notify("");
        page.querySelector(".coturn-diagnostics").textContent = "Running connection checks…";
        page.querySelector('[data-coturn="test"]').setAttribute("aria-disabled", "true");
      } else {
        card.inert = page.inert = true;
        if (route === "coturn") notify(action === "install" ? "Installing Coturn and dependencies. This may take several minutes." : action ? "Working on your request…" : "Checking Coturn…");
      }
      let message = "";
      if (action) {
        const result = await cp.api(endpoint, {method:"POST", body});
        if (request !== revision || !owner()) return;
        if (action === "secret" || action === "credentials") {
          notify("");
          reveal(action, result);
          return;
        }
        if (action === "test") return showChecks(result);
        message = result.message || "Coturn request completed.";
      }
      const next = await cp.api(route === "services" ? endpoint + "?summary=1" : endpoint);
      if (request !== revision || !owner()) return;
      state = next;
      renderPanel();
      if (message) notify(message);
    } catch (error) {
      if (request !== revision || !owner()) return;
      if (error.status === 401) cp.handleError(error);
      else if (action === "test") {
        const message = error.message || "Unable to contact Coturn. Check the service and retry.";
        page.querySelector(".coturn-diagnostics").innerHTML = `<strong class="coturn-check-error">Connection test failed</strong><small>${esc(message)}</small>`;
        cp.showToast("Coturn", message, "error");
      } else notify(error.message || "Unable to contact the Coturn service.", true);
    } finally {
      if (request === revision) {
        pending = false;
        card.inert = page.inert = false;
        if (action === "test") page.querySelector('[data-coturn="test"]')?.removeAttribute("aria-disabled");
        mountService();
      }
    }
  }

  async function click(event) {
    const item = event.target.closest("[data-coturn]");
    if (!item || item.disabled || !owner() || pending) return;
    const action = item.dataset.coturn;
    if (action === "open") return cp.navigate("coturn");
    if (action === "hide") return hidePrivate();
    if (action === "copy") {
      const text = page.querySelector(".coturn-private pre").textContent;
      if (text) {
        try {
          await navigator.clipboard.writeText(text);
          cp.showToast("Copied", "Keep the clipboard contents private.");
        } catch {
          cp.showToast("Copy unavailable", "Select and copy the displayed value manually.", "error");
        }
      }
      return;
    }
    if (action === "refresh") return run();
    if (!managed()) return;
    if (!state.enabled && ["start","restart"].includes(action)) return;
    if (["start","stop","restart","enable","disable","update","uninstall","test","credentials","secret"].includes(action)) return run({action});
  }

  function reset() {
    revision++;
    hidePrivate();
    state = route = null;
    pending = card.inert = page.inert = false;
    page.replaceChildren();
    card.remove();
  }
  function navigate(target) {
    if (route && route === target && owner()) return;
    if (route) reset();
    if (!owner() || !["services", "coturn"].includes(target)) return;
    route = target;
    if (cp.demo) state = {supported:false, message:"Coturn requires a live server. Management is unavailable in demo mode."};
    renderPanel();
    if (!cp.demo) run();
    mountService();
  }

  document.addEventListener("visibilitychange", () => { if (document.hidden) hidePrivate(); });
  window.addEventListener("pagehide", hidePrivate);
  page.addEventListener("click", click);
  card.addEventListener("click", click);
  window.LiteCPCoturn = {mountService, navigate, reset};
})();
