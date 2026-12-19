(() => {
  "use strict";

  const cp = window.LiteCP;
  const grid = document.querySelector("#servicesGrid");
  const dialog = document.querySelector("#phpRuntimesDialog");
  const list = dialog.querySelector("[data-php-runtimes-list]");
  const status = dialog.querySelector("[data-php-runtimes-status]");
  const close = dialog.querySelector("[data-php-runtimes-close]");
  const refresh = dialog.querySelector("[data-php-runtimes-refresh]");
  const apiPath = "/api/php-runtimes";
  const editSelector = "[data-edit-php-runtimes]";

  let job;
  let loading = false;
  let pending = false;
  let timer;
  let renderedRows;

  function running() {
    return job?.state === "queued" || job?.state === "running";
  }

  function setStatus(message, failed = false) {
    if (status.textContent !== message) status.textContent = message;
    status.classList.toggle("ui-dialog-error", failed);
  }

  function syncControls() {
    refresh.disabled = loading || pending;
    for (const button of list.querySelectorAll("[data-php-runtime-action]")) {
      button.disabled = loading || pending || running() || button.hasAttribute("data-unavailable");
    }
  }

  function runtimeButton(version, label, action, disabled) {
    const color = action === "uninstall" ? "danger" : "secondary";
    return `<button type="button" class="button button-${color}" data-php-runtime-action="${action}"
      data-version="${version}" aria-label="${label} PHP ${version}"${disabled ? " data-unavailable disabled" : ""}>${label}</button>`;
  }

  function render(items) {
    const rows = items.map(item => {
      const version = cp.escapeHTML(item.version);
      const available = item.available && !item.installReason;
      const repair = item.repairable === true;
      const badge = repair ? "Needs repair" : item.installed ? "Installed" : available ? "Not installed" : "Unavailable";
      const reasons = [(!item.installed || repair) && item.installReason, item.installed && item.removeReason].filter(Boolean);
      const install = (!item.installed || repair)
        ? runtimeButton(version, repair ? "Retry install" : "Install", "install", !available)
        : "";
      const uninstall = item.installed ? runtimeButton(version, "Uninstall", "uninstall", !!item.removeReason) : "";
      return `<li><div class="php-runtime-version"><strong>PHP ${version}</strong><span class="badge ${badge === "Installed" ? "success" : ""}">${badge}</span></div>
        <div class="php-runtime-controls">${install}${uninstall}</div>${reasons.length ? `<small>${reasons.map(cp.escapeHTML).join(" ")}</small>` : ""}</li>`;
    }).join("");
    if (rows !== renderedRows) {
      list.innerHTML = rows;
      renderedRows = rows;
    }
    list.hidden = !rows;
  }

  function jobMessage() {
    if (!job) return "";
    const action = job.action === "uninstall" ? "uninstallation" : "installation";
    if (job.message) return job.message;
    if (job.state === "failed" || job.state === "complete") return `PHP ${job.version} ${action} ${job.state}.`;
    return `PHP ${job.version} ${action} ${running() ? "in progress" : job.state}…`;
  }

  function handleFailure(error) {
    if (error.status !== 401) {
      setStatus(error.message, true);
      return;
    }
    job = undefined;
    if (dialog.open) dialog.close();
    cp.handleError(error);
  }

  async function load({ refreshPanel = false } = {}) {
    if (loading || pending || (!dialog.open && !running() && !refreshPanel)) return;
    clearTimeout(timer);
    loading = true;
    syncControls();
    try {
      const result = await cp.api(apiPath);
      if (!Array.isArray(result.items)) throw new Error("PHP version information is unavailable.");
      const wasRunning = running();
      job = result.job;
      render(result.items);
      syncControls();
      const message = jobMessage();
      setStatus(message || (result.items.length ? "" : "No PHP versions are available."), job?.state === "failed");
      if ((wasRunning || refreshPanel) && !running()) {
        if (!dialog.open && message) cp.showToast("PHP versions", message, job?.state === "failed" ? "error" : "success");
        await cp.refresh().catch(handleFailure);
      }
    } catch (error) {
      handleFailure(error);
    } finally {
      loading = false;
      syncControls();
      if (running()) timer = setTimeout(load, 3500);
    }
  }

  async function changeRuntime(button) {
    if (loading || pending || running() || button.disabled) return;
    const { phpRuntimeAction: action, version } = button.dataset;
    const uninstall = action === "uninstall";
    const name = button.textContent.trim();
    let refreshPanel = false;
    pending = true;
    try {
      const confirmed = await window.LiteCPDialogs.confirm(
        uninstall ? `Uninstall PHP ${version} and its extensions? Cron commands that use this version directly may be affected.` : `Install PHP ${version} and its extensions on this server?`,
        { title: `${name} PHP ${version}`, confirmText: name, danger: uninstall, dismissOnNavigation: true }
      );
      if (!confirmed || !dialog.open) return;
      close.focus();
      syncControls();
      setStatus(`Requesting PHP ${version} ${uninstall ? "uninstallation" : "installation"}…`);
      const result = await cp.api(apiPath, { method: "POST", body: { action, version, confirm: true } });
      job = result.job;
      refreshPanel = job?.state === "complete" || job?.state === "failed";
      setStatus(jobMessage(), job?.state === "failed");
    } catch (error) {
      handleFailure(error);
    } finally {
      pending = false;
      syncControls();
      if (running() || refreshPanel) load({ refreshPanel });
    }
  }

  grid.addEventListener("click", event => {
    if (!event.target.closest(editSelector) || dialog.open) return;
    dialog.showModal();
    if (cp.demo) {
      setStatus("PHP version management is available on installed LiteCP servers.");
      refresh.hidden = true;
      return;
    }
    if (renderedRows === undefined) setStatus("Loading PHP versions…");
    load();
  });
  list.addEventListener("click", event => {
    const button = event.target.closest("[data-php-runtime-action]");
    if (button) changeRuntime(button);
  });
  refresh.addEventListener("click", () => load());
  close.addEventListener("click", () => dialog.close());
  dialog.addEventListener("keydown", event => event.stopPropagation());
  dialog.addEventListener("close", () => {
    if (!running()) clearTimeout(timer);
    if (location.hash === "#services") grid.querySelector(editSelector)?.focus({ preventScroll: true });
  });
  window.addEventListener("hashchange", () => {
    if (location.hash !== "#services" && dialog.open) dialog.close();
  });
})();
