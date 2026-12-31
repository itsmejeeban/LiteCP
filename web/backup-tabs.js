(() => {
  "use strict";
  const cp = window.LiteCP, page = document.querySelector('[data-page-view="backups"]');

  function panelFor(key, selector) {
    const panel = document.createElement('section'), node = document.querySelector(selector);
    panel.className = 'backup-tab-panel hidden';
    panel.dataset.backupPanel = key;
    panel.append(node.matches('form') ? node : node.closest('.panel'));
    page.append(panel);
    return panel;
  }

  function sidebarGroup(id, title, icon, entries) {
    const group = document.createElement('div'), toggle = document.createElement('button'), submenu = document.createElement('nav');
    group.className = 'sidebar-feature-group';
    toggle.type = 'button';
    toggle.className = 'nav-item sidebar-group-toggle';
    toggle.setAttribute('aria-controls', id);
    toggle.innerHTML = `<img src="assets/sidebar/${icon}.svg" alt="" width="22" height="22"><span>${title}</span><svg class="sidebar-group-chevron" viewBox="0 0 24 24" aria-hidden="true"><path d="m7 10 5 5 5-5"/></svg>`;
    submenu.id = id;
    submenu.className = 'settings-submenu hidden';
    submenu.setAttribute('aria-label', title);
    group.append(toggle, submenu);
    function expand(open) {
      submenu.classList.toggle('hidden', !open);
      toggle.setAttribute('aria-expanded', String(open));
    }
    toggle.onclick = () => expand(toggle.getAttribute('aria-expanded') !== 'true');
    expand(false);

    for (const entry of entries) {
      const link = document.createElement('a');
      link.className = 'nav-item';
      link.href = '#' + entry.route;
      link.innerHTML = `<img src="assets/sidebar/${entry.icon}.svg" alt="" width="20" height="20"><span>${entry.title}</span>`;
      link.onclick = event => { event.preventDefault(); cp.navigate(entry.route); };
      submenu.append(link);
      entry.link = link;
    }
    function select(selected, changed) {
      const active = entries.includes(selected);
      toggle.classList.toggle('active', active);
      if (active && changed) expand(true);
      for (const entry of entries) {
        entry.link.classList.toggle('active', entry === selected);
        if (entry === selected) entry.link.setAttribute('aria-current', 'page');
        else entry.link.removeAttribute('aria-current');
      }
    }
    return {group, select};
  }

  const backups = [
    ['create', 'Create Backup', '#backupRunForm', 'backups'],
    ['restore', 'Restore', '#backupRestoreInventory', 'backups'],
    ['add-destination', 'Add Remote Destination', '#backupDestinationForm', 'add-mail-domain'],
    ['settings', 'Backup Schedule', '#backupSettingsForm', 'settings'],
    ['destinations', 'Remote Destinations', '#backupDestinationsTable', 'services-control'],
    ['history', 'Backup History', '#backupsTable', 'activities']
  ].map(([key, title, selector, icon]) => ({route: 'backups/' + key, title, icon, panel: panelFor(key, selector)}));
  const snapshots = [
    {route: 'system-snapshot/create', title: 'Create system snapshot', icon: 'migration-upload'},
    {route: 'system-snapshot/restore', title: 'Restore system snapshot', icon: 'backup-vault'},
    {route: 'system-snapshot/add-destination', title: 'Add Remote Destination', icon: 'add-mail-domain'},
    {route: 'system-snapshot/destinations', title: 'Remote Destinations', icon: 'services-control'},
    {route: 'system-snapshot/schedule', title: 'Snapshot Schedule', icon: 'settings'},
    {route: 'system-snapshot/history', title: 'Snapshot History', icon: 'activities'}
  ];
  const snapshotPanel = panelFor('system-snapshot', '#systemSnapshotPanel');
  const backupNav = sidebarGroup('backupsSubmenu', 'Backups', 'backup-vault', backups);
  const snapshotNav = sidebarGroup('systemSnapshotSubmenu', 'System Snapshot', 'backups', snapshots);
  document.querySelector('.nav-item[data-page="backups"]').replaceWith(backupNav.group, snapshotNav.group);
  page.querySelector('.backup-management-grid').classList.add('hidden');

  let lastRoute = '';
  function sync() {
    const route = location.hash.slice(1);
    // Old bookmarks and alerts still link to the original snapshot page.
    const snapshot = route === 'backups/system-snapshot' ? snapshots[0] : snapshots.find(entry => entry.route === route);
    const backup = route === 'backups' ? backups[0] : backups.find(entry => entry.route === route);
    backupNav.select(backup, route !== lastRoute);
    snapshotNav.select(snapshot, route !== lastRoute);
    for (const entry of backups) entry.panel.classList.toggle('hidden', entry !== backup);
    snapshotPanel.classList.toggle('hidden', !snapshot);
    page.querySelector('.backup-note').classList.toggle('hidden', backup !== backups[0]);
    page.querySelector('.page-heading p')?.classList.toggle('hidden', !!snapshot);
    if (backup || snapshot) page.querySelector('h1').textContent = snapshot ? 'System Snapshot' : backup.title;
    lastRoute = route;
  }
  const navigate = window.LiteCPFeatures.navigate;
  window.LiteCPFeatures.navigate = id => { navigate?.(id); sync(); };
  window.addEventListener('hashchange', sync);
  sync();
})();
