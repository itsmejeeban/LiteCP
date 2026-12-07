(() => {
  const selected = new Set();
  let page = 0;
  let busy = false;
  const picker = document.querySelector("#backupSite");
  const host = document.createElement("div");
  const searchLabel = document.createElement("label");
  searchLabel.className = "field";
  searchLabel.innerHTML = '<span>Search domain</span><input type="search" placeholder="Search by domain" aria-label="Search domain for backup">';
  const search = searchLabel.querySelector("input");
  picker.closest("label").after(searchLabel);
  searchLabel.after(host);
  search.addEventListener("input", () => { page = 0; render(); });
  picker.required = false;
  picker.closest("label").style.display = "none";

  function render() {
    const allSites = window.LiteCP?.state()?.sites || [];
    const query = search.value.trim().toLowerCase();
    const sites = allSites.filter(site => site.domain.toLowerCase().includes(query));
    const valid = new Set(allSites.map(site => site.id));
    for (const id of selected) if (!valid.has(id)) selected.delete(id);
    page = Math.min(page, Math.max(0, Math.ceil(sites.length / 10) - 1));
    const escape = window.LiteCP.escapeHTML;
    host.innerHTML = '<label><input type="checkbox" data-all> Select all matching websites</label>' +
      '<p>' + selected.size + ' selected</p>' +
      (sites.length ? '' : '<p>No matching websites.</p>') +
      sites.slice(page * 10, page * 10 + 10).map(site =>
        '<label style="display:block;padding:0.5rem 0"><input type="checkbox" data-site="' + escape(site.id) + '"' +
        (selected.has(site.id) ? ' checked' : '') + '> ' + escape(site.domain) + '</label>').join('') +
      '<div class="button-row"><button type="button" class="button button-secondary" data-prev>Previous</button><span>Page ' +
      (page + 1) + ' of ' + Math.max(1, Math.ceil(sites.length / 10)) +
      '</span><button type="button" class="button button-secondary" data-next>Next</button></div>';
    const all = host.querySelector('[data-all]');
    all.checked = sites.length > 0 && sites.every(site => selected.has(site.id));
    all.indeterminate = sites.some(site => selected.has(site.id)) && !all.checked;
    all.disabled = busy || !sites.length;
    host.querySelector('[data-prev]').disabled = page === 0;
    host.querySelector('[data-next]').disabled = (page + 1) * 10 >= sites.length;
    host.querySelectorAll('[data-site]').forEach(input => input.disabled = busy);
  }
  host.addEventListener('change', event => {
    if (event.target.matches('[data-all]')) {
      const query = search.value.trim().toLowerCase();
      for (const site of window.LiteCP.state().sites || []) {
        if (!site.domain.toLowerCase().includes(query)) continue;
        if (event.target.checked) selected.add(site.id);
        else selected.delete(site.id);
      }
    } else if (event.target.dataset.site) {
      if (event.target.checked) selected.add(event.target.dataset.site);
      else selected.delete(event.target.dataset.site);
    }
    render();
  });
  host.addEventListener('click', event => {
    if (event.target.matches('[data-prev]')) { page--; render(); }
    if (event.target.matches('[data-next]')) { page++; render(); }
  });
  new MutationObserver(render).observe(picker, {childList:true});
  document.querySelector('#backupRunForm').addEventListener('submit', async event => {
    event.preventDefault();
    event.stopImmediatePropagation();
    const cp = window.LiteCP;
    if (busy) return;
    if (!selected.size) { cp.showToast('Select websites', 'Select at least one website to back up.', 'error'); return; }
    const destinationId = document.querySelector('#backupDestination').value;
    const button = document.querySelector('#backupButton');
    const ids = [...selected];
    const runStartedAt = new Date().toISOString();
    busy = true;
    button.disabled = true;
    let queued = 0;
    const failures = [];
    render();
    for (const siteId of ids) {
      button.textContent = 'Queuing ' + (queued + failures.length + 1) + ' of ' + ids.length;
      try {
        const job = await cp.api('/api/backups', {method:'POST', body:{siteId, destinationId, runStartedAt}});
        cp.state().backups = [job, ...(cp.state().backups || []).filter(item => item.id !== job.id)];
        queued++;
        selected.delete(siteId);
      } catch (error) { failures.push(error.message); }
    }
    busy = false;
    button.disabled = false;
    button.textContent = 'Create backup';
    render();
    cp.showToast('Backup requests', queued + ' queued. ' + failures.length + ' failed.' + (failures.length ? ' ' + failures[0] : ''), failures.length ? 'error' : 'info');
    if (!failures.length) cp.navigate('backups/history');
  }, true);
  render();
})();
