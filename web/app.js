(() => {
  "use strict";
  let backupHistoryTimer;
  let backupHistoryRefreshing = false;

  const $ = (selector, root = document) => root.querySelector(selector);
  const $$ = (selector, root = document) => [...root.querySelectorAll(selector)];
  const params = new URLSearchParams(location.search);
  const demoMode = location.protocol === "file:" || (["localhost", "127.0.0.1"].includes(location.hostname) && params.has("demo"));
  let currentState = null;
  let credentialText = "";
  let logTimer = null;
  let siteBandwidthTimer = null;
  let logRequest = 0;
  let displayedLogs = null;
  let currentFilePath = "";
  let fileListingRequest = 0;
  let lastFileListing = null;
  let editorFilePath = "";
  let editorSiteID = "";
  let editorRequest = 0;
  let editorSaving = false;
  let editorOriginal = "";
  let editorEncoding = "UTF-8";

  const icons = {
    copy: '<svg viewBox="0 0 24 24"><rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V4H4v12h4"/></svg>',
    globe: '<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c3 3.5 3 14 0 18M12 3c-3 3.5-3 14 0 18"/></svg>',
    shield: '<svg viewBox="0 0 24 24"><path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10Z"/><path d="m9 12 2 2 4-5"/></svg>',
    clock: '<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/></svg>',
    refresh: '<svg viewBox="0 0 24 24"><path d="M20 7v5a8 8 0 1 1-2.3-5.7L20 8"/><path d="M20 3v5h-5"/></svg>',
    trash: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h16M9 7V4h6v3M6 7l1 13a1 1 0 0 0 1 1h8a1 1 0 0 0 1-1l1-13M10 11v6M14 11v6" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg>',
    folder: '<svg viewBox="0 0 24 24"><path d="M3 6h7l2 2h9v11H3z"/><path d="M3 9h18"/></svg>',
    edit: '<svg viewBox="0 0 24 24"><path d="m4 20 4.2-1 10.4-10.4a2 2 0 0 0-2.8-2.8L5.4 16.2 4 20Z"/><path d="m14.5 7.1 2.8 2.8"/></svg>',
    file: '<svg viewBox="0 0 24 24"><path d="M6 3h9l4 4v14H6z"/><path d="M14 3v5h5"/></svg>',
    empty: '<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="9"/><path d="M8 12h8M12 8v8"/></svg>'
  };

  const serviceMeta = {
    nginx: { symbol: "NX", description: "Handles secure web traffic and static assets." },
    php: { symbol: "PHP", description: "Runs per-site PHP versions through isolated FastCGI pools." },
    database: { symbol: "DB", description: "Stores clients, invoices and application data." },
    cron: { symbol: "CR", description: "Executes scheduled WHMCS and WordPress automation tasks." },
    mail: { symbol: "MX", description: "Provides authenticated SMTP submission and IMAP mailboxes." },
    fail2ban: { symbol: "BF", description: "Blocks repeated failed authentication attempts." },
    ftps: { symbol: "FTP", description: "Provides encrypted file transfers for website accounts." },
    "clamav-updates": { symbol: "AV", description: "Keeps the antivirus detection signatures up to date." }
  };

  const serviceIcons = new Map([
    ["nginx", "websites"],
    ["php", "developer"],
    ["database", "databases"],
    ["cron", "activities"],
    ["mail", "email"],
    ["ftps", "migrations"],
    ["fail2ban", "brute-force"],
    ["clamav-updates", "malware-scan"],
    ["redis", "redis"],
    ["redis-server", "redis"],
    ["opendkim", "smtp-port-check"],
    ["rspamd", "waf"]
  ]);

  const demoState = {
    version: "2.0.0",
    username: "admin",
    settings: { email: "admin@hostingtom.com", timezone: "Asia/Kolkata", backupRetention: 14, emailHostingEnabled: true, resolvers: ["8.8.8.8", "8.8.4.4"] },
    sites: [
      { id: "site_demo_1", domain: "billing.hostingtom.com", root: "/var/www/litecp/billing.hostingtom.com/public", appType: "whmcs", appVersion: "9.0", phpVersion: "8.3", ssl: true, cron: true, wafMode: "block", database: "cp_billing", dbUser: "cp_whmcs", createdAt: new Date(Date.now() - 32 * 86400000).toISOString() },
      { id: "site_demo_2", domain: "blog.northstar.test", root: "/var/www/litecp/blog.northstar.test/public", appType: "wordpress", phpVersion: "8.4", ssl: false, cron: true, wafMode: "detect", database: "cp_blog", dbUser: "cp_blog", createdAt: new Date(Date.now() - 3 * 86400000).toISOString() }
    ],
    backups: [
      { id: "backup_1", siteId: "site_demo_1", domain: "billing.hostingtom.com", path: "/var/backups/litecp/billing.hostingtom.com-20260831-020000.tar.gz", size: 193715264, status: "complete", createdAt: new Date(Date.now() - 7 * 3600000).toISOString() },
      { id: "backup_2", siteId: "site_demo_2", domain: "clients.northstar.test", path: "/var/backups/litecp/clients.northstar.test-20260830-020000.tar.gz", size: 128427910, status: "complete", createdAt: new Date(Date.now() - 31 * 3600000).toISOString() }
    ],
    backupDestinations: [{ id: "remote_demo", name: "Off-site SFTP", protocol: "sftp", host: "backup.hostingtom.test", port: 22, username: "litecp", remotePath: "/backups", hasPassword: true, createdAt: new Date().toISOString() }],
    databases: [
      { id: "db_demo_1", name: "cp_billing", username: "cp_whmcs", siteId: "site_demo_1", domain: "billing.hostingtom.com", createdAt: new Date(Date.now() - 32 * 86400000).toISOString() },
      { id: "db_demo_2", name: "cp_blog", username: "cp_blog", siteId: "site_demo_2", domain: "blog.northstar.test", createdAt: new Date(Date.now() - 3 * 86400000).toISOString() }
    ],
    firewallRules: [{ id: "fw_demo", port: 10050, protocol: "tcp", source: "203.0.113.0/24", label: "Monitoring", createdAt: new Date().toISOString() }],
    firewallProfiles: [],
    mailDomains: [{ id: "md_demo", domain: "hostingtom.com", createdAt: new Date().toISOString() }],
    mailboxes: [{ id: "mb_demo", domain: "hostingtom.com", address: "billing@hostingtom.com", quotaMb: 2048, createdAt: new Date().toISOString() }],
    mailAliases: [{ id: "ma_demo", source: "sales@hostingtom.com", destination: "billing@hostingtom.com", createdAt: new Date().toISOString() }],
    activities: [
      { id: "a1", title: "Backup completed", detail: "billing.hostingtom.com files and database saved", kind: "success", createdAt: new Date(Date.now() - 7 * 3600000).toISOString() },
      { id: "a2", title: "SSL enabled", detail: "billing.hostingtom.com now redirects to HTTPS", kind: "success", createdAt: new Date(Date.now() - 2 * 86400000).toISOString() },
      { id: "a3", title: "Website added", detail: "blog.northstar.test is ready for WordPress", kind: "success", createdAt: new Date(Date.now() - 3 * 86400000).toISOString() }
    ],
    system: {
      os: "Ubuntu 24.04 LTS", osId: "ubuntu", hostname: "app-prod-01", ipAddress: "203.0.113.42", uptimeSeconds: 1240920, cpuPercent: 12.4, loadAverage: 0.18, demo: true,
      memory: { used: 887095296, total: 2147483648, percent: 41.3 },
      disk: { used: 19327352832, total: 85899345920, percent: 22.5 },
      services: [
        { key: "nginx", label: "Nginx", unit: "nginx", state: "running" },
        { key: "php", label: "Multi-PHP FPM", unit: "php7.3-fpm … php8.4-fpm", state: "running" },
        { key: "database", label: "MySQL", unit: "mysqld", state: "running" },
        { key: "cron", label: "App Scheduler", unit: "cron", state: "running" },
        { key: "mail", label: "Email Hosting", unit: "postfix, dovecot", state: "running" }
      ],
      phpVersions: ["7.3", "7.4", "8.1", "8.2", "8.3", "8.4", "8.5"], databaseEngine: "MySQL", firewallBackend: "ufw"
    }
  };

  async function api(path, options = {}) {
    if (demoMode) return mockAPI(path, options);
    const config = { credentials: "same-origin", ...options };
    if (config.body && typeof config.body !== "string" && !(config.body instanceof FormData)) {
      config.headers = { "Content-Type": "application/json", ...(config.headers || {}) };
      config.body = JSON.stringify(config.body);
    }
    const response = await fetch(path, config);
    let payload = {};
    try { payload = await response.json(); } catch { /* use status fallback */ }
    if (!response.ok) {
      const error = new Error(payload.error || `Request failed (${response.status})`);
      error.status = response.status;
      error.twoFactorRequired = payload.twoFactorRequired === true;
      throw error;
    }
    return payload;
  }

  async function mockAPI(path, options) {
    await new Promise(resolve => setTimeout(resolve, options.method && options.method !== "GET" ? 420 : 100));
    if (path === "/api/state") return structuredClone(demoState);
    if (path === "/api/overview/metrics") return {system: structuredClone(demoState.system)};
    if (path === "/api/overview/metrics?backups=1") return {backups: structuredClone(demoState.backups)};
    if (path.startsWith("/api/sites/traffic?")) {
      const query = new URLSearchParams(path.split("?")[1]);
      const usage = {
        site_demo_1: { sent: 2361393152, received: 157286400 },
        site_demo_2: { sent: 702545920, received: 50331648 }
      };
      if (query.get("view") === "bandwidth") return { usage };
      const updated = new Date().toISOString();
      if (query.get("view") === "live") return { entries: [], limit: 200, updated };
      const today = updated.slice(0, 10);
      const includesToday = query.get("range") !== "custom" || (query.get("from") <= today && today <= query.get("to"));
      const totals = includesToday ? usage[query.get("siteId")] : null;
      const summary = { requests: totals ? 12500 : 0, pageviews: totals ? 2840 : 0, bytes: totals?.sent || 0, requestBytes: totals?.received || 0, errors: 0, bots: 0, duration: 0, maxDuration: 0 };
      return { summary, points: totals ? [{ time: today, ...summary }] : [], rows: [], total: 0, page: 1, pages: 1, size: 10, updated, started: updated, malformed: 0, warning: "Showing sample traffic in demo mode." };
    }
    if (path === "/api/environment-inventory") return {
      software: [
        {name:"Nginx",version:"Available (demo)",installed:true},
        {name:"MySQL",version:"Available (demo)",installed:true},
        {name:"Node.js (host)",version:"Not detected",installed:false},
        {name:"Python (host)",version:"Available (demo)",installed:true},
        {name:"Ruby (host)",version:"Not detected",installed:false},
        {name:"Podman",version:"Available (demo)",installed:true}
      ], images:{node:[],python:[],ruby:[]},imageStatus:"Checked",enabled:{node:false,python:false,ruby:false}
    };
    if (path === "/api/login") return { ok: true };
    if (path.startsWith("/api/activities")) {
      const query = new URL(path, location.href).searchParams;
      const page = Math.max(1, Number(query.get("page")) || 1);
      const perPage = Math.max(1, Number(query.get("perPage")) || 5);
      const start = (page - 1) * perPage;
      return { items: structuredClone(demoState.activities.slice(start, start + perPage)), total: demoState.activities.length, page, perPage };
    }
    if (path === "/api/logs?target=installation") return { target: "installation", lines: [
      "[INFO] 2026/09/01 10:17:48 Preview installation started",
      "[ERROR] 2026/09/01 10:18:02 Preview PHP-FPM readiness check failed"
    ] };
    if (path.startsWith("/api/logs")) return { target: "demo", lines: [
      "2026/09/01 10:18:02 [notice] LiteCP preview log stream connected",
      "2026/09/01 10:17:55 [info] PHP-FPM pool www is healthy (2 idle workers)",
      "2026/09/01 10:17:48 [info] GET /clientarea.php 200 42ms",
      "2026/09/01 10:15:01 [info] WHMCS automation cron completed successfully"
    ] };
    if (path === "/api/sites" && options.method === "POST") {
      const input = options.body;
      const databaseName = `cp_${String(input.domain).toLowerCase().replace(/[^a-z0-9]/g, "_").slice(0, 8)}_${Date.now().toString(36).slice(-5)}`;
      const site = { id: `demo_${Date.now()}`, domain: input.domain, root: `/var/www/litecp/${input.domain}/public`, appType: input.appType, appVersion: input.appVersion || "", phpVersion: input.phpVersion, ssl: false, cron: input.appType !== "regular" && !!input.enableCron, wafMode: "off", database: input.createDatabase ? databaseName : "", dbUser: input.createDatabase ? databaseName : "", createdAt: new Date().toISOString() };
      demoState.sites.push(site);
      if (input.createDatabase) demoState.databases.push({ id: `db_${Date.now()}`, name: databaseName, username: databaseName, siteId: site.id, domain: site.domain, createdAt: site.createdAt });
      return { site, database: input.createDatabase ? { name: databaseName, username: databaseName, password: "uG7J6Jb8z2YdZPBJqx9YdX9n", host: "localhost" } : null };
    }
    if (path === "/api/sites/domain" && options.method === "PUT") {
      const site = demoState.sites.find(item => item.id === options.body.id);
      if (site) {
        site.domain = options.body.domain;
        site.ssl = false;
        demoState.databases.filter(item => item.siteId === site.id).forEach(item => { item.domain = site.domain; });
      }
      return { ok: true };
    }
    if (path === "/api/backups" && options.method === "POST") {
      const site = demoState.sites.find(item => item.id === options.body.siteId);
      const remote = demoState.backupDestinations.find(item => item.id === options.body.destinationId);
      const backup = { id: `backup_${Date.now()}`, siteId: site.id, domain: site.domain, path: `/var/backups/litecp/${site.domain}-preview.tar.gz`, size: 184812032, status: "complete", destinationName: remote?.name || "", remotePath: remote ? `${remote.protocol}://${remote.host}${remote.remotePath}/${site.domain}-preview.tar.gz` : "", createdAt: new Date().toISOString() };
      demoState.backups.unshift(backup);
      return backup;
    }
    if (path.startsWith("/api/files") && (!options.method || options.method === "GET")) {
      if (path.startsWith("/api/files/content")) return { path: "configuration.php", content: "<?php\n// WHMCS configuration preview\n", mode: "0640" };
      return { siteId: "site_demo_1", domain: "billing.hostingtom.com", path: currentFilePath, entries: [
        { name: "assets", path: currentFilePath ? `${currentFilePath}/assets` : "assets", type: "directory", size: 0, mode: "0750", modified: new Date().toISOString() },
        { name: "index.php", path: currentFilePath ? `${currentFilePath}/index.php` : "index.php", type: "file", size: 2840, mode: "0640", modified: new Date().toISOString() },
        { name: "whmcs.zip", path: currentFilePath ? `${currentFilePath}/whmcs.zip` : "whmcs.zip", type: "file", size: 48512000, mode: "0640", modified: new Date().toISOString() }
      ] };
    }
    if (path === "/api/files/create" && options.method === "POST") return { path: [options.body.path, options.body.name].filter(Boolean).join("/") };
    if (path === "/api/databases" && options.method === "POST") {
      const item = { id: `db_${Date.now()}`, name: options.body.name, username: options.body.username, createdAt: new Date().toISOString() };
      demoState.databases.push(item); return { database: item, password: options.body.password || "demo-generated-password", host: "localhost" };
    }
    if (path === "/api/databases/website" && options.method === "PUT") {
      const database = demoState.databases.find(item => item.id === options.body.id);
      const website = demoState.sites.find(item => item.id === options.body.siteId);
      if (!database || options.body.siteId && !website) throw new Error("Database or website not found.");
      database.siteId = website?.id || "";
      database.domain = website?.domain || "";
      return { database };
    }
    if (path.startsWith("/api/databases/") && options.method === "DELETE") { demoState.databases = demoState.databases.filter(item => item.id !== path.split("/").pop()); return { ok: true }; }
    if (path === "/api/backup-destinations" && options.method === "POST") { const item = { id: `remote_${Date.now()}`, ...options.body, hasPassword: true, createdAt: new Date().toISOString() }; delete item.password; demoState.backupDestinations.push(item); return item; }
    if (path.startsWith("/api/backup-destinations/") && options.method === "DELETE") { demoState.backupDestinations = demoState.backupDestinations.filter(item => item.id !== path.split("/").pop()); return { ok: true }; }
    if (path === "/api/firewall/profiles") {
      const profiles = demoState.firewallProfiles;
      if (!options.method || options.method === "GET") {
        const current = demoState.firewallRules.filter(rule => !rule.profileKey).map(({id, createdAt, profileKey, ...rule}) => rule);
        return structuredClone({profiles, current});
      }
      const {action, id, profile} = options.body;
      const index = profiles.findIndex(item => item.id === id);
      if ((id || action !== "save") && index < 0) throw new Error("Firewall profile not found.");
      if (action === "save") {
        const name = profile.name.trim();
        if (!name) throw new Error("Enter a firewall profile name.");
        if (profiles.some((item, i) => i !== index && item.name.toLowerCase() === name.toLowerCase())) throw new Error("A firewall profile with this name already exists.");
        const saved = {...profile, name, id: id || `profile_${Date.now()}`};
        if (index < 0) profiles.push(saved); else profiles[index] = saved;
        return structuredClone(saved);
      }
      if (action === "delete") profiles.splice(index, 1);
      if (action === "apply") {
        demoState.firewallRules = demoState.firewallRules.filter(rule => rule.profileKey);
        profiles[index].rules.forEach((rule, i) => demoState.firewallRules.push({...rule, id: `fw_${Date.now()}_${i}`, createdAt: new Date().toISOString()}));
      }
      return {ok: true};
    }
    if (path === "/api/firewall" && options.method === "POST") { const item = { id: `fw_${Date.now()}`, ...options.body, createdAt: new Date().toISOString() }; demoState.firewallRules.push(item); return item; }
    if (path.startsWith("/api/firewall/") && options.method === "PUT") { const id = path.split("/").pop(); const index = demoState.firewallRules.findIndex(item => item.id === id); if (index >= 0) demoState.firewallRules[index] = { ...demoState.firewallRules[index], ...options.body, id }; return demoState.firewallRules[index]; }
    if (path.startsWith("/api/firewall/") && options.method === "DELETE") { demoState.firewallRules = demoState.firewallRules.filter(item => item.id !== path.split("/").pop()); return { ok: true }; }
    if (path === "/api/mail/domains" && options.method === "POST") { const item = { id: `md_${Date.now()}`, domain: options.body.domain, createdAt: new Date().toISOString() }; demoState.mailDomains.push(item); return item; }
    if (path === "/api/mail/mailboxes" && options.method === "POST") { const item = { id: `mb_${Date.now()}`, address: `${options.body.localPart}@${options.body.domain}`, domain: options.body.domain, quotaMb: options.body.quotaMb, createdAt: new Date().toISOString() }; demoState.mailboxes.push(item); return item; }
    if (path === "/api/mail/aliases" && options.method === "POST") { const item = { id: `ma_${Date.now()}`, source: options.body.source, destination: options.body.destination, keepCopy: !!options.body.keepCopy, createdAt: new Date().toISOString() }; demoState.mailAliases.push(item); return item; }
    if (path.startsWith("/api/mail/aliases/") && options.method === "PUT") {
      const item = demoState.mailAliases.find(alias => alias.id === path.split("/").pop());
      if (!item) throw new Error("Alias not found.");
      item.source = options.body.source;
      item.destination = options.body.destination;
      item.keepCopy = !!options.body.keepCopy;
      return item;
    }
    if (path.startsWith("/api/mail/domains/") && options.method === "DELETE") { demoState.mailDomains = demoState.mailDomains.filter(item => item.id !== path.split("/").pop()); return { ok: true }; }
    if (path.startsWith("/api/mail/mailboxes/") && options.method === "DELETE") { demoState.mailboxes = demoState.mailboxes.filter(item => item.id !== path.split("/").pop()); return { ok: true }; }
    if (path.startsWith("/api/mail/aliases/") && options.method === "DELETE") { demoState.mailAliases = demoState.mailAliases.filter(item => item.id !== path.split("/").pop()); return { ok: true }; }
    if (path === "/api/mail/hosting" && options.method === "PUT") { demoState.settings.emailHostingEnabled = !!options.body.enabled; return { enabled: demoState.settings.emailHostingEnabled }; }
    if (path === "/api/mail/mailboxes/password" && options.method === "PUT") return { ok: true };
    if (path === "/api/sites/waf" && options.method === "PUT") { const site = demoState.sites.find(item => item.id === options.body.id); if (site) site.wafMode = options.body.mode; return { ok: true }; }
    if (path === "/api/system/hostname" && options.method === "PUT") { demoState.system.hostname = options.body.hostname; return { ok: true }; }
    if (path === "/api/system/resolvers" && options.method === "PUT") { demoState.settings.resolvers = [...options.body.resolvers]; return { resolvers: demoState.settings.resolvers }; }
    if (path === "/api/system/reboot" && options.method === "POST") return { scheduled: true };
    if (path === "/api/sites/ssl") {
      const site = demoState.sites.find(item => item.id === options.body.id);
      if (site) site.ssl = true;
      return { ok: true };
    }
    if (path === "/api/sites/cron") {
      const site = demoState.sites.find(item => item.id === options.body.id);
      if (site) site.cron = options.body.enabled;
      return { ok: true };
    }
    if (path === "/api/sites/php") {
      const site = demoState.sites.find(item => item.id === options.body.id);
      if (site) site.phpVersion = options.body.version;
      if (site && ["7.3", "7.4"].includes(site.phpVersion)) {
        demoState.databases.filter(item => item.siteId === site.id).forEach(item => { item.legacyAuth = true; });
      }
      return { ok: true };
    }
    if (path.startsWith("/api/sites/") && options.method === "DELETE") {
      const id = path.split("/").pop();
      demoState.sites = demoState.sites.filter(item => item.id !== id);
      return { ok: true };
    }
    if (path === "/api/settings") {
      demoState.settings = { ...options.body };
      return demoState.settings;
    }
    return { ok: true };
  }

  async function initialize() {
    bindEvents();
    new MutationObserver(clearSiteActionBackgrounds).observe($("#sitesTable"), { childList: true, subtree: true });
    setGreeting();
    if (demoMode) {
      currentState = await api("/api/state");
      showApp();
      return;
    }
    try {
      currentState = await api("/api/state");
      showApp();
    } catch (error) {
      if (error.status !== 401) showToast("Connection problem", error.message, "error");
      showLogin();
    }
  }

  function bindEvents() {
    $("#loginForm").addEventListener("submit", login);
    const factor = $("#loginSecondFactor");
    $("form", factor).addEventListener("submit", login);
    $("#loginFactorCode").addEventListener("input", renderLoginFactorDigits);
    $("#loginFactorCancel").onclick = () => factor.close();
    $("#loginFactorRecovery").onclick = () => setLoginFactorMode($("#loginFactorCode").inputMode === "numeric");
    factor.addEventListener("close", () => setLoginFactorMode(false));
    $("#logoutButton").addEventListener("click", logout);
    $("#refreshButton")?.addEventListener("click", refreshState);
    $("#profileButton").addEventListener("click", event => { event.stopPropagation(); $("#profileMenu").classList.toggle("hidden"); });
    document.addEventListener("click", () => $("#profileMenu").classList.add("hidden"));
    $$("[data-password-toggle]").forEach(button => button.addEventListener("click", () => togglePassword(button)));
    $$("[data-page]").forEach(link => link.addEventListener("click", () => navigate(link.dataset.page)));
    $$("[data-page-target]").forEach(button => button.addEventListener("click", () => navigate(button.dataset.pageTarget)));
    $$("[data-open-site-modal]").forEach(button => button.addEventListener("click", openSiteModal));
    $$(".modal-close").forEach(button => button.addEventListener("click", closeSiteModal));
    $("#siteModal").addEventListener("click", event => { if (event.target.id === "siteModal") closeSiteModal(); });
    $("#siteForm").addEventListener("submit", createSite);
    $("#siteNextStep").addEventListener("click", () => setSiteCreationStep(2));
    $("#sitePreviousStep").addEventListener("click", () => setSiteCreationStep(1));
    $("#siteAppType").addEventListener("change", configureSiteForm);
    $("#siteAppVersion").addEventListener("change", configureSiteForm);
    $("#closeCredentials").addEventListener("click", closeCredentials);
    $("#copyCredentials").addEventListener("click", copyCredentials);
    $("#sitesTable").addEventListener("click", handleSiteAction);
    $("#sitesTable").addEventListener("change", handlePHPChange);
    $("#hostingPHPRuntime").addEventListener("change", handlePHPChange);
    $("#siteSearch").addEventListener("input", () => { sitesPage = 1; renderSites(); });
    document.addEventListener("visibilitychange", () => {
      if (location.hash === "#websites") loadWebsiteBandwidth();
    });
    $("#servicesGrid").addEventListener("click", handleServiceAction);
    for (const action of ["start", "stop", "restart"]) $("#" + action + "All").addEventListener("click", () => controlAllServices(action));
    $$('[data-quick-backup]').forEach(button => button.addEventListener("click", runBackup));
    $("#backupRunForm").addEventListener("submit", runBackup);
    $("#backupDestinationForm").addEventListener("submit", createBackupDestination);
    const destinationForm=$("#backupDestinationForm"),cancelDestination=document.createElement("button");cancelDestination.type="button";cancelDestination.className="button button-secondary hidden";cancelDestination.id="cancelDestinationEdit";cancelDestination.textContent="Cancel edit";destinationForm.querySelector("[data-destination-actions]").append(cancelDestination);
    cancelDestination.onclick=()=>{destinationForm.reset();delete destinationForm.dataset.editID;destinationForm.elements.password.required=true;destinationForm.elements.password.placeholder="";destinationForm.querySelector("h2").textContent="Add remote destination";cancelDestination.classList.add("hidden");configureBackupProtocol();};
    for(const name of ["host","port"])destinationForm.elements[name].addEventListener("input",()=>{destinationForm.elements.hostKeySha256.value="";});

    $("#backupProtocol").addEventListener("change", () => {
      destinationForm.elements.hostKeySha256.value = "";
      configureBackupProtocol();
    });
    $("#backupDestinationsTable").addEventListener("click", handleBackupDestinationAction);
    $("#fileSiteSelect").addEventListener("change", () => { currentFilePath = ""; loadFiles(); });
    $("#refreshFilesButton").addEventListener("click", loadFiles);
    $("#fileUpButton").addEventListener("click", fileUp);
    $("#newFolderButton").addEventListener("click", createFolder);
    $("#uploadButton").addEventListener("click", () => $("#fileUploadInput").click());
    $("#fileUploadInput").addEventListener("change", uploadFiles);
    $("#archiveButton").addEventListener("click", archiveSelectedFiles);
    $("#fileTable").addEventListener("click", handleFileAction);
    $("#fileBreadcrumb").addEventListener("click", event => { const button = event.target.closest("[data-file-path]"); if (button) { currentFilePath = button.dataset.filePath; loadFiles(); } });
    $("#editorForm").addEventListener("submit", saveEditor);
    $("#closeEditor").addEventListener("click", closeEditor);
    $("#cancelEditor").addEventListener("click", closeEditor);
    $("#databaseForm").addEventListener("submit", createDatabase);
    $("#databaseSearch").addEventListener("input", renderDatabases);
    $("#databasesTable").addEventListener("click", handleDatabaseAction);
    $("#firewallForm").addEventListener("submit", createFirewallRule);
    $("#firewallTable").addEventListener("click", handleFirewallAction);
    $("#mailDomainForm").addEventListener("submit", createMailDomain);
    $("#mailboxForm").addEventListener("submit", createMailbox);
    $("#mailAliasForm").addEventListener("submit", createMailAlias);
    $("#mailDomainsTable").addEventListener("click", handleMailAction);
    $("#mailboxesTable").addEventListener("click", handleMailAction);
    $("#mailAliasesTable").addEventListener("click", handleMailAction);
    $$("form[data-settings-part]").forEach(form => {
      form.addEventListener("submit", saveSettings);
      form.addEventListener("input", () => { form.dataset.dirty = "true"; });
      form.addEventListener("change", () => { form.dataset.dirty = "true"; });
    });
    $("#testAdminEmail").addEventListener("click", testAdminEmail);
    $("#settingsEmail").addEventListener("input", () => { $("#adminEmailTestStatus").textContent = ""; });
    $("#passwordForm").addEventListener("submit", changePassword);
    $("#reloadLogs").addEventListener("click", loadLogs);
    $("#copyLogs").addEventListener("click", copyLogs);
    $("#downloadLogs").addEventListener("click", downloadLogs);
    $("#logTarget").addEventListener("change", loadLogs);
    $("#mobileMenu").addEventListener("click", toggleSidebar);
    $("#sidebarScrim").addEventListener("click", closeSidebar);
    window.addEventListener("hashchange", () => navigate(location.hash.slice(1) || "dashboard", false));
    document.addEventListener("keydown", event => {
      if (event.key === "Escape") { closeSiteModal(); closeEditor(); $("#profileMenu").classList.add("hidden"); closeSidebar(); }
    });
  }

  function showLogin() {
    window.LiteCPCoturn?.reset();
    window.LiteCPTerminals?.reset();
    const factor = $("#loginSecondFactor");
    if (factor.open) factor.close();
    setLoginFactorMode(false);
    $("#appView").classList.add("hidden");
    $("#loginView").classList.remove("hidden");
    setTimeout(() => {
      const username = $('#loginForm input[name="username"]');
      (username.value ? $("#loginPassword") : username).focus();
    }, 50);
  }

  function showApp() {
    $("#appView").classList.toggle("hosting-session", currentState.accessRole === "hosting");
    $("#loginView").classList.add("hidden");
    $("#appView").classList.remove("hidden");
    renderAll();
    navigate(location.hash.slice(1) || "dashboard", false);
  }

  function renderLoginFactorDigits() {
    const code = $("#loginFactorCode");
    if (code.inputMode !== "numeric") return;
    code.value = code.value.replace(/[^0-9]/g, "");
    $$(".login-factor-digits > span").forEach((box, index) => {
      box.textContent = code.value[index] || "";
      box.classList.toggle("current", index === Math.min(code.value.length, 5));
    });
  }

  function setLoginFactorMode(recovery) {
    const code = $("#loginFactorCode");
    code.value = "";
    code.inputMode = recovery ? "text" : "numeric";
    code.maxLength = recovery ? 32 : 6;
    code.pattern = recovery ? ".+" : "[0-9]{6}";
    renderLoginFactorDigits();
    $("#loginFactorLabel").textContent = recovery ? "Recovery code" : "Six-digit authenticator code";
    $("#loginFactorRecovery").textContent = recovery ? "Use authenticator code" : "Use a recovery code";
    $("#loginFactorError").classList.add("hidden");
    if ($("#loginSecondFactor").open) code.focus();
  }

  async function login(event) {
    event.preventDefault();
    const form = event.currentTarget;
    const submit = $("button[type=submit]", form);
    const factor = $("#loginSecondFactor");
    const verifying = form.id === "loginFactorForm";
    const errorNode = $(verifying ? "#loginFactorError" : "#loginError");
    if (submit.disabled) return;
    submit.disabled = true;
    errorNode.classList.add("hidden");
    try {
      const credentials = $("#loginForm");
      const data = new FormData(credentials);
      await api("/api/login", { method: "POST", body: { username: data.get("username"), password: data.get("password"), code: verifying ? $("#loginFactorCode").value.trim() : "" } });
      currentState = await api("/api/state");
      if (factor.open) factor.close();
      credentials.reset();
      showApp();
    } catch (error) {
      if (error.twoFactorRequired && !verifying) {
        setLoginFactorMode(false);
        factor.showModal();
        $("#loginFactorCode").focus();
        return;
      }
      errorNode.textContent = error.message;
      errorNode.classList.remove("hidden");
    } finally { submit.disabled = false; }
  }

  async function logout() {
    let signedOut = false;
    try { await api("/api/logout", { method: "POST" }); signedOut = true; } catch { /* clear local view anyway */ }
    currentState = null;
    clearInterval(siteBandwidthTimer);
    siteBandwidth = null;
    window.LiteCPHostingAccounts?.reset();
    closeCredentials();
    showLogin();
    if (signedOut && !demoMode) location.reload();
  }

  async function refreshState() {
    const button = $("#refreshButton");
    button?.classList.add("spinning");
    try {
      currentState = await api("/api/state");
      renderAll();
      showToast("Server refreshed", "Metrics and service health are up to date.");
    } catch (error) { handleError(error); }
    finally { setTimeout(() => button?.classList.remove("spinning"), 350); }
  }

  function renderAll() {
    if (!currentState) return;
    const role = currentState.accessRole;
    const hosting = role === "hosting";
    $("#appView").classList.toggle("hosting-session", hosting);
    $("#panelHomeLink").href = hosting ? "#hosting" : "#dashboard";
    $("#hostingNavigation").classList.toggle("hidden", !hosting);
    $$("[data-owner-action]").forEach(button => button.classList.toggle("hidden", !!role));
    const { username, version } = currentState;
    const displayName = titleCase(username);
    $("#profileName").textContent = displayName;
    $("#profileRole").textContent = hosting ? "Hosting account" : "Administrator";
    $("#avatar").textContent = username.slice(0, 1).toUpperCase();
    $("#sideVersion").textContent = `v${version}`;
    if (hosting) {
      const site = currentState.sites[0];
      $("#topOS").textContent = "WEBSITE";
      $("#topHostname").textContent = site?.domain || "";
      $("#hostingTitle").textContent = site?.domain || "My hosting";
      $("#hostingDetails").textContent = site ? (site.suspended ? "Website suspended" : "") : "Your assigned website is unavailable.";
      $("#hostingDetails").classList.toggle("hidden", !!site && !site.suspended);
      $$("#hostingNavigation [data-page-target]").forEach(button => {
        button.classList.toggle("hidden", !site && button.dataset.pageTarget !== "hosting");
      });
      renderHostingPHP(site);
      if (document.querySelector('[data-page-view="hosting"].active')) window.LiteCP.hostingTools.hosting?.(currentState);
      $("#databaseEngine").textContent = "MySQL";
      renderFileSiteOptions();
      renderDatabases();
      return;
    }
    const navigation = document.querySelector(".nav");
    if (navigation) {
      navigation.querySelectorAll('a[href^="#"]').forEach(link => {
        link.classList.toggle("operator-hidden", Boolean(role) && !operatorPageAllowed(role, link.hash.slice(1)));
      });
      navigation.querySelectorAll(".sidebar-feature-group").forEach(group => {
        group.classList.toggle("operator-hidden", Boolean(role) && !group.querySelector('a[href^="#"]:not(.operator-hidden)'));
      });
    }
    const { system, settings } = currentState;
    $("#topOS").textContent = system.os;
    $("#topHostname").textContent = system.hostname;
    $("#greetingName").textContent = displayName;
    $("#settingsVersion").textContent = `v${version}`;
    $("#settingsOS").textContent = system.os;
    $("#settingsPHP").textContent = (system.phpVersions || []).map(item => `PHP ${item}`).join(", ") || "No runtime detected";
    $("#settingsDatabase").textContent = system.databaseEngine || "Database";
    $("#settingsFirewall").textContent = system.firewallBackend || "Firewall";
    $("#databaseEngine").textContent = system.databaseEngine || "Database";
    $("#firewallBackend").textContent = system.firewallBackend || "Firewall";
    $("#siteDatabaseLabel").textContent = `Create a ${system.databaseEngine || "database"} database`;
    $("#detailOS").textContent = system.os;
    const profile = system.memoryProfile;
    $("#detailMemoryProfile").textContent = profile ? `${profile.name} · ${(profile.physicalKiB / 1024).toFixed(0)} MiB physical RAM · ${profile.phpTuning || "Existing tuning preserved"}` : "Not reported";
    $("#detailMemoryWarning").textContent = profile?.warning || "Swap is excluded from profile selection. Existing service tuning is retained.";

    $("#detailIP").textContent = system.ipAddress;
    $("#modalServerIP").textContent = system.ipAddress;
    $("#siteNavCount").textContent = currentState.sites.length;
    $("#totalWebsitesValue").textContent = currentState.sites.length;
    const suspendedSites = currentState.sites.filter(site => site.suspended).length;
    $("#websiteStatusCounts").textContent = `Active ${currentState.sites.length - suspendedSites} · Suspended ${suspendedSites}`;
    $("#totalEmailAccountsValue").textContent = (currentState.mailboxes || []).length;
    $("#totalFTPAccountsValue").textContent = Number.isInteger(currentState.ftpAccountCount) ? currentState.ftpAccountCount : "Unavailable";
    renderMetrics();
    renderServices();
    renderActivity();
    renderSites();
    renderBackups();
    renderFileSiteOptions();
    renderDatabases();
    renderFirewall();
    renderMail();
    window.LiteCPFeatures?.render(currentState);
    clearSiteActionBackgrounds();
    fillSettings(settings);
  }

  function renderServiceNotice(system) {
    const healthy = system.services.every(service => ["running", "disabled"].includes(service.state));
    $("#noticeBanner").querySelector("strong").textContent = healthy ? "Your hosting stack is healthy" : "One or more services need attention";
    $("#noticeBanner").querySelector("small").textContent = healthy ? "Required services are active and their lightweight health probes passed." : "Open Services to review and restart the affected component.";
  }

  function renderMetrics() {
    const system = currentState.system;
    setMetric("cpu", system.cpuPercent);
    setMetric("memory", system.memory.percent);
    setMetric("disk", system.disk.percent);
    $("#loadValue").textContent = `Load average ${Number(system.loadAverage).toFixed(2)}`;
    $("#memoryDetail").textContent = `${formatBytes(system.memory.used)} of ${formatBytes(system.memory.total)} used`;
    $("#diskDetail").textContent = `${formatBytes(system.disk.used)} of ${formatBytes(system.disk.total)} used`;
    const remaining = Math.max(0, 100 - system.memory.percent);
    $("#memoryTrend").textContent = `${remaining.toFixed(0)}% free`;
    $("#uptimeValue").textContent = formatUptime(system.uptimeSeconds);
  }

  function setMetric(name, value) {
    const safe = Math.max(0, Math.min(100, Number(value) || 0));
    $(`#${name}Value`).textContent = safe.toFixed(safe < 10 ? 1 : 0);
    $(`#${name}Bar`).style.width = `${safe}%`;
    $(`#${name}Bar`).style.background = safe > 70 ? "#ef4444" : safe > 50 ? "#eab308" : "#22c55e";
  }

  function renderServices(dashboardOnly = false) {
    const services = currentState.system.services || [];
    $("#dashboardServices").innerHTML = services.map(service => {
      const meta = serviceMeta[service.key] || { symbol: "SV", description: "Essential server process." };
      const stopped = service.state !== "running";
      return `<div class="service-row"><span class="service-symbol">${meta.symbol}</span><span class="service-copy"><strong>${escapeHTML(service.label)}</strong><small>${escapeHTML(service.unit)}</small></span><span class="state-pill ${stopped ? "stopped" : ""}"><span class="pulse-dot"></span>${escapeHTML(service.stateLabel || service.state)}</span></div>`;
    }).join("");
    renderServiceNotice(currentState.system);
    if (dashboardOnly) return;
    $("#servicesGrid").innerHTML = services.map(service => {
      const meta = serviceMeta[service.key] || { symbol: "SV", description: "Essential server process." };
      const icon = serviceIcons.get(service.key) || "services";
      const stopped = service.state !== "running";
      const unitLabel = service.key === "php" || service.key === "mail" ? service.unit : (service.unit.endsWith(".timer") ? service.unit : `${service.unit}.service`);
      const controls = ["start", "stop", "restart"].map(action => {
        const disabled = (action === "start" && service.state === "running") || (action === "stop" && service.state === "stopped") || service.state === "not installed";
        return `<button class="button ${action === "stop" ? "button-danger" : "button-secondary"}" data-service="${escapeHTML(service.key)}" data-action="${action}" ${disabled ? "disabled" : ""}>${titleCase(action)}</button>`;
      }).join("");
      const edit = service.key === "php" && !currentState.accessRole
        ? '<button type="button" class="button button-secondary" data-edit-php-runtimes aria-label="Edit PHP versions" aria-haspopup="dialog" aria-controls="phpRuntimesDialog">Edit</button>'
        : "";
      return `<article class="service-card${edit ? " service-card-php" : ""}"><span class="service-card-icon"><img src="assets/sidebar/${icon}.svg" width="34" height="34" alt=""></span><div class="service-card-copy"><h3>${escapeHTML(service.label)}</h3><p>${escapeHTML(meta.description)}</p><span class="service-unit">${escapeHTML(unitLabel)}</span></div><div class="service-card-actions"><span class="state-pill ${stopped ? "stopped" : ""}"><span class="pulse-dot"></span>${escapeHTML(service.stateLabel || service.state)}</span><div class="service-controls">${edit}${controls}</div></div></article>`;
    }).join("");
    window.LiteCPCoturn?.mountService();
  }

  function renderActivity() {
    if (window.LiteCPFeatures) { window.LiteCPFeatures.activity(); return; }
    const activities = (currentState.activities || []).slice(0, 5);
    if (!activities.length) {
      $("#activityList").innerHTML = '<div class="empty-state"><p>No panel activity yet.</p></div>';
      return;
    }
    $("#activityList").innerHTML = activities.map(item => `<div class="activity-row"><span class="activity-dot ${item.kind === "warning" ? "warning" : ""}"></span><div><strong>${escapeHTML(item.title)}</strong><small>${escapeHTML(item.detail)}</small></div><span class="activity-time">${activityTimestamp(item.createdAt)}</span></div>`).join("");
  }

  let sitesPage = 1;
  let sitesPerPage = 10;
  let siteSizes = {};
  let siteDatabaseSizes = {};
  let siteSizesLoading = false;
  let siteSizesRefreshPending = false;
  let siteBandwidth = null;
  let siteBandwidthLoading = false;

  function websiteBandwidthDetails(siteID) {
    if (!siteBandwidth) return "Loading…";
    const usage = siteBandwidth[siteID];
    if (!usage) return "Unavailable";
    return `<span>Sent ${formatBytes(usage.sent)}</span><span>Received ${formatBytes(usage.received)}</span>`;
  }

  async function loadWebsiteBandwidth() {
    if (!currentState?.sites.length || document.hidden || siteBandwidthLoading) return;
    siteBandwidthLoading = true;
    try {
      const result = await api("/api/sites/traffic?view=bandwidth");
      if (currentState) siteBandwidth = result.usage || {};
    } catch {
      if (currentState) siteBandwidth = {};
    } finally {
      siteBandwidthLoading = false;
    }
    for (const button of $$('#sitesTable [data-site-action="bandwidth"]')) {
      const details = websiteBandwidthDetails(button.dataset.id);
      if (button.innerHTML !== details) button.innerHTML = details;
    }
  }

  async function loadSiteSizes(force = false) {
    if (siteSizesLoading) {
      if (force) siteSizesRefreshPending = true;
      return;
    }
    if (!force && Object.keys(siteSizes).length) return;
    siteSizesLoading = true;
    try {
      const result = await api("/api/sites/sizes");
      siteSizes = result.sizes || {};
      siteDatabaseSizes = result.databaseSizes || {};
      renderSites();
    } catch (error) {
      if (error.status !== 401) showToast("Website sizes unavailable", error.message, "error");
    } finally {
      siteSizesLoading = false;
      if (siteSizesRefreshPending) {
        siteSizesRefreshPending = false;
        loadSiteSizes(true);
      }
    }
  }

  function renderSitePagination(count) {
    const pages = Math.max(1, Math.ceil(count / sitesPerPage));
    sitesPage = Math.min(Math.max(1, sitesPage), pages);
    const first = count ? (sitesPage - 1) * sitesPerPage + 1 : 0;
    const last = Math.min(sitesPage * sitesPerPage, count);
    const footer = $("#sitesPagination");
    footer.innerHTML = `<label>Per page <select data-sites-per-page aria-label="Websites per page">${[5,10,25,50,100].map(size => `<option value="${size}" ${size === sitesPerPage ? "selected" : ""}>${size}</option>`).join("")}</select></label><span role="status" aria-live="polite">${first}–${last} of ${count} websites · Page ${sitesPage} of ${pages}</span><span class="website-page-buttons"><button class="button button-secondary" type="button" data-sites-page="${sitesPage - 1}" ${sitesPage === 1 ? "disabled" : ""}>Previous</button><button class="button button-secondary" type="button" data-sites-page="${sitesPage + 1}" ${sitesPage === pages ? "disabled" : ""}>Next</button></span>`;
    $('[data-sites-per-page]', footer).addEventListener('change', event => {sitesPerPage = Number(event.target.value); sitesPage = 1; renderSites();});
    $$('[data-sites-page]', footer).forEach(button => button.addEventListener('click', () => {sitesPage = Number(button.dataset.sitesPage); renderSites();}));
  }

  function renderSites() {
    const query = $("#siteSearch").value.trim().toLowerCase();
    const sites = currentState.sites
      .filter(site => site.domain.toLowerCase().includes(query))
      .sort((a, b) => a.domain.localeCompare(b.domain));
    renderSitePagination(sites.length);
    if (!sites.length) {
      const copy = currentState.sites.length ? "No domains match your search." : "Provision WHMCS, WordPress or a regular PHP/HTML website with an isolated runtime in one short step.";
      $("#sitesTable").innerHTML = `<div class="empty-state"><span class="empty-icon">${icons.globe}</span><h3>${currentState.sites.length ? "Nothing found" : "No websites yet"}</h3><p>${copy}</p>${currentState.sites.length ? "" : '<button class="button button-primary" data-empty-add>Add your first website</button>'}</div>`;
      window.LiteCPWebsiteBulk?.render();
      const emptyButton = $("[data-empty-add]", $("#sitesTable"));
      if (emptyButton) emptyButton.addEventListener("click", openSiteModal);
      return;
    }
    const totalPages = Math.max(1, Math.ceil(sites.length / sitesPerPage));
    sitesPage = Math.min(Math.max(1, sitesPage), totalPages);
    const visibleSites = sites.slice((sitesPage - 1) * sitesPerPage, sitesPage * sitesPerPage);
    const databaseCounts = new Map();
    for (const database of currentState.databases || []) {
      if (database.siteId) databaseCounts.set(database.siteId, (databaseCounts.get(database.siteId) || 0) + 1);
    }
    $("#sitesTable").innerHTML = `<table role="table" class="data-table websites-table"><colgroup><col class="website-col-domain"><col class="website-col-application"><col class="website-col-runtime"><col class="website-col-size"><col class="website-col-database-size"><col class="website-col-bandwidth"><col class="website-col-actions"></colgroup><thead role="rowgroup"><tr role="row"><th role="columnheader"><label class="website-select-all"><input type="checkbox" data-sites-select-page aria-label="Select websites on this page"> <span class="website-desktop-select-label">Domain</span><span class="website-mobile-select-label">Select all websites</span></label></th><th role="columnheader">APPLICATION</th><th role="columnheader">RUNTIME</th><th role="columnheader">SIZE</th><th role="columnheader">DATABASE SIZE</th><th role="columnheader" title="Nginx response body bytes sent and request bytes received. Includes recorded origin traffic for the last 30 UTC calendar days.">BANDWIDTH<span class="website-bandwidth-period">Last 30 days · UTC</span></th><th role="columnheader">ACTIONS</th></tr></thead><tbody role="rowgroup">${visibleSites.map(site => `<tr role="row"${site.suspended ? ' class="website-suspended"' : ""}><td role="cell"><span class="domain-cell"><input type="checkbox" data-site-select="${escapeHTML(site.id)}" aria-label="Select ${escapeHTML(site.domain)}">${renderSSLStatusIcon(site)}<span class="domain-copy"><strong><a class="website-link" href="${site.ssl ? "https" : "http"}://${escapeHTML(site.domain)}/" target="_blank" rel="noopener noreferrer" aria-label="Open ${escapeHTML(site.domain)} in a new tab">${escapeHTML(site.domain)}</a></strong></span></span></td><td role="cell" data-label="Application">${renderApplicationLogo(site)}</td><td role="cell" data-label="Runtime">${renderPHPSelect(site)}</td><td role="cell" data-label="Size" class="website-size">${Object.prototype.hasOwnProperty.call(siteSizes, site.id) ? formatBytes(siteSizes[site.id]) : siteSizesLoading ? "Calculating…" : "—"}</td><td role="cell" data-label="Database size" class="website-size" title="Combined database data and indexes">${!databaseCounts.has(site.id) ? "0 B" : Object.prototype.hasOwnProperty.call(siteDatabaseSizes, site.id) ? formatBytes(siteDatabaseSizes[site.id]) : "Unavailable"} / ${databaseCounts.get(site.id) || 0} DB</td><td role="cell" data-label="Bandwidth · last 30 days"><button type="button" class="website-bandwidth-link" data-site-action="bandwidth" data-id="${escapeHTML(site.id)}" title="Open 30-day traffic analytics for ${escapeHTML(site.domain)}">${websiteBandwidthDetails(site.id)}</button></td><td role="cell"><span class="row-actions"><button type="button" data-site-action="files" data-id="${escapeHTML(site.id)}" title="Open file manager" aria-label="Open file manager for ${escapeHTML(site.domain)}">${icons.folder}<span class="site-action-label">Files</span></button><button type="button" data-site-action="databases" data-id="${escapeHTML(site.id)}" title="Manage website databases" aria-label="Databases for ${escapeHTML(site.domain)}"><span class="site-action-label">Databases</span></button><button type="button" data-site-dns="${escapeHTML(site.id)}" title="Manage website DNS" aria-label="DNS for ${escapeHTML(site.domain)}"><img src="assets/sidebar/dns.svg" alt="" width="28" height="28"><span class="site-action-label">DNS</span></button>${site.appType==='wordpress'?`<button type="button" data-site-action="wordpress-setup" data-id="${escapeHTML(site.id)}" title="Finish WordPress setup">${icons.edit}<span class="site-action-label">WP setup</span></button>`:''}${renderWebsiteRuntimeActions(site)}<button type="button" data-site-cron-jobs="${escapeHTML(site.id)}" title="Manage cron jobs" aria-label="Manage cron jobs for ${escapeHTML(site.domain)}"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M20.5 10a8.5 8.5 0 1 1-5-6M12 7v5l3 2M19 2v6m-3-3h6"/></svg><span class="site-action-label">Cron jobs</span></button><button type="button" data-site-php-settings="${escapeHTML(site.id)}" title="PHP.ini Settings" aria-label="PHP settings for ${escapeHTML(site.domain)}"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 6h16M4 12h16M4 18h16M8 3v6M16 9v6M10 15v6"/></svg><span class="site-action-label">PHP.ini</span></button><button type="button" data-site-ftp="${escapeHTML(site.id)}" title="Manage FTP accounts" aria-label="Manage FTP accounts for ${escapeHTML(site.domain)}"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M8 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h3M16 3h3a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-3M7 8h10m-3-3 3 3-3 3M17 16H7m3-3-3 3 3 3"/></svg><span class="site-action-label">FTP</span></button><button type="button" data-site-backup="${escapeHTML(site.id)}" title="Manage website backups" aria-label="Manage backups for ${escapeHTML(site.domain)}"><svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="3" width="18" height="5" rx="1.5"/><path d="M5 8v11a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8M12 17v-6m-3 3 3-3 3 3"/></svg><span class="site-action-label">Backup</span></button><button aria-label="${site.ssl ? 'Renew SSL' : 'Install SSL'} for ${escapeHTML(site.domain)}" title="${site.ssl ? 'Renew SSL' : 'Install SSL'}" data-site-action="ssl" data-ssl-renew="${!!site.ssl}" data-id="${escapeHTML(site.id)}">${site.ssl ? '<svg class="ssl-renew-icon" viewBox="0 0 24 24" aria-hidden="true"><path class="ssl-renew-shield" d="M12 2.5 4.5 5.5v6c0 4.7 3.2 8 7.5 10 4.3-2 7.5-5.3 7.5-10v-6Z"/><path class="ssl-renew-arrow" d="M15.8 9.4a4.2 4.2 0 1 0 .3 4.5M16 6.9v3.2h-3.2"/></svg>' : icons.shield}<span class="site-action-label">${site.ssl ? 'Renew SSL' : 'SSL'}</span></button><button class="site-domain-edit" aria-label="Edit domain ${escapeHTML(site.domain)}" title="Edit domain" data-site-action="domain" data-id="${escapeHTML(site.id)}">${icons.edit}<span class="site-action-label">Domain</span></button><button type="button" class="site-suspension-action" data-site-suspend="${escapeHTML(site.id)}" title="${site.suspended ? "Restore website access" : "Suspend website access"}" aria-label="${site.suspended ? "Unsuspend" : "Suspend"} ${escapeHTML(site.domain)}"><svg viewBox="0 0 24 24" aria-hidden="true">${site.suspended ? '<path d="m8 5 11 7-11 7Z"/>' : '<path d="M8 5v14M16 5v14"/>'}</svg><span class="site-action-label">${site.suspended ? "Unsuspend" : "Suspend"}</span></button><button class="danger" aria-label="Remove ${escapeHTML(site.domain)}" title="Permanently remove website" data-site-action="delete" data-id="${escapeHTML(site.id)}">${icons.trash}<span class="site-action-label">Remove</span></button></span></td></tr>`).join("")}</tbody></table>`;
    window.LiteCPWebsiteBulk?.render();
  }

  function renderPHPSelect(site) {
    if(site.application?.enabled)return `<span class="badge">${escapeHTML(site.application.language)} ${escapeHTML(site.application.version)}</span>`;
    const installed = currentState.system?.phpVersions || [];
    const compatible = [...installed];
    if (!compatible.includes(site.phpVersion)) compatible.unshift(site.phpVersion);
    const options = [...new Set(compatible)].map(version => `<option value="${escapeHTML(version)}" ${version === site.phpVersion ? "selected" : ""}>PHP ${escapeHTML(version)}</option>`).join("");
    return `<select class="inline-php-select" data-php-version data-id="${escapeHTML(site.id)}" aria-label="PHP version for ${escapeHTML(site.domain)}">${options}</select>`;
  }

  function renderHostingPHP(site = currentState?.sites?.[0]) {
    $("#hostingPHPDomain").textContent = site?.domain || "";
    $("#hostingPHPRuntime").innerHTML = !site ? "<p>Your assigned website is unavailable.</p>"
      : site.application?.enabled ? "<p>This website uses an application runtime.</p>"
      : `<label class="field"><span>PHP version</span>${renderPHPSelect(site)}</label>`;
  }

  function renderBackups() {
    $("#retentionChip").textContent = `${currentState.settings.backupRetention}-day retention`;
    const siteValue = $("#backupSite").value;
    $("#backupSite").innerHTML = (currentState.sites || []).map(site => `<option value="${escapeHTML(site.id)}">${escapeHTML(site.domain)}</option>`).join("");
    if ((currentState.sites || []).some(site => site.id === siteValue)) $("#backupSite").value = siteValue;
    const destinationValue = $("#backupDestination").value;
    const destinations = currentState.backupDestinations || [];
    $("#backupDestination").innerHTML = '<option value="">Local storage only</option>' + destinations.map(destination => `<option value="${escapeHTML(destination.id)}">${escapeHTML(destination.name)} · ${escapeHTML(backupProtocolLabel(destination.protocol))}</option>`).join("");
    if (destinations.some(item => item.id === destinationValue)) $("#backupDestination").value = destinationValue;
    $("#backupDestinationsTable").innerHTML = destinations.length ? `<table class="data-table"><thead><tr><th>NAME</th><th>PROTOCOL</th><th>SERVER</th><th>REMOTE PATH</th><th>STORAGE</th><th></th></tr></thead><tbody>${destinations.map(destination => `<tr><td><strong>${escapeHTML(destination.name)}</strong></td><td><span class="badge">${escapeHTML(backupProtocolLabel(destination.protocol))}${destination.protocol === "ftp" ? " · Unencrypted" : ""}</span></td><td>${escapeHTML(destination.username)}@${escapeHTML(destination.host)}:${destination.port}</td><td><code>${escapeHTML((destination.bucket || "") + destination.remotePath)}</code></td><td data-remote-storage="${escapeHTML(destination.id)}">Checking storage…</td><td><span class="row-actions"><button type="button" class="button button-secondary" data-backup-destination-action="test" data-id="${escapeHTML(destination.id)}">Test connection</button><button type="button" data-backup-destination-action="edit" data-id="${escapeHTML(destination.id)}" title="Edit destination" aria-label="Edit remote destination ${escapeHTML(destination.name)}">${icons.edit}</button><button type="button" class="button button-secondary" data-backup-destination-action="copy" data-id="${escapeHTML(destination.id)}" aria-label="Copy remote destination ${escapeHTML(destination.name)}">Copy</button><button class="danger" data-backup-destination-action="delete" data-id="${escapeHTML(destination.id)}" title="Remove destination" aria-label="Remove backup destination ${escapeHTML(destination.name)}">${icons.trash}</button></span></td></tr>`).join("")}</tbody></table>` : '<div class="empty-state"><p>No remote backup destinations configured.</p></div>';
    window.LiteCPRemoteStorage?.refresh();
    const backups = currentState.backups || [];
    scheduleBackupHistoryRefresh(backups);
    renderBackupHistory(backups);
  }

  function renderBackupSize(backup) {
    if (!Number.isFinite(backup.size) || backup.size <= 0) return "\u2014";
    const scope = backup.scope === "website-home" ? "Website home" : "Public files";
    const sourceSizes = [];
    if (Number.isFinite(backup.fileBytes) && backup.fileBytes >= 0) {
      sourceSizes.push(`${formatBytes(backup.fileBytes)} files`);
    }
    if (Number.isFinite(backup.databaseDumpBytes) && backup.databaseDumpBytes > 0) {
      sourceSizes.push(`${formatBytes(backup.databaseDumpBytes)} SQL`);
    }
    const detail = sourceSizes.length
      ? `${scope}: ${sourceSizes.join(" + ")} before compression`
      : backup.scope ? scope : "Older format: public files and primary DB only";
    return `<span style="white-space:nowrap">${formatBytes(backup.size)} compressed</span><br><small>${detail}</small>`;
  }

  function renderBackupHistory(backups) {
    let filters = document.querySelector("#backupHistoryFilters");
    if (!filters) {
      filters = document.createElement("div");
      filters.id = "backupHistoryFilters";
      filters.className = "settings-body two-column-fields";
      filters.innerHTML = '<label class="field"><span>Search website</span><input type="search" id="backupHistorySearch" placeholder="Search by domain"></label><label class="field"><span>Status</span><select id="backupHistoryStatus"><option value="">All statuses</option></select></label>';
      $("#backupsTable").before(filters);
      filters.addEventListener("input", () => renderBackupHistory(currentState.backups || []));
      filters.addEventListener("change", () => renderBackupHistory(currentState.backups || []));
    }
    const statusPicker = $("#backupHistoryStatus");
    const status = statusPicker.value;
    const statuses = [...new Set(backups.map(item => item.status))].sort();
    if (status && !statuses.includes(status)) statuses.push(status);
    statusPicker.innerHTML = '<option value="">All statuses</option>' + statuses.map(value => '<option value="' + escapeHTML(value) + '">' + escapeHTML(value) + '</option>').join("");
    statusPicker.value = status;
    const search = $("#backupHistorySearch").value.trim().toLowerCase();
    backups = backups.filter(item => (!status || item.status === status) && (item.domain || "").toLowerCase().includes(search));
    if (!backups.length) {
      $("#backupsTable").innerHTML = `<div class="empty-state"><span class="empty-icon">${icons.refresh}</span><h3>No backups yet</h3><p>Create a recovery point after your first website is provisioned.</p></div>`;
      return;
    }
    $("#backupsTable").innerHTML = `<table class="data-table"><thead><tr><th>WEBSITE</th><th>CREATED</th><th>ARCHIVE SIZE</th><th>STATUS</th><th>LOCAL PATH</th><th>REMOTE</th><th>ACTIONS</th></tr></thead><tbody>${backups.map(backup => `<tr><td><strong>${escapeHTML(backup.domain)}</strong></td><td>${formatDateTime(backup.createdAt)}</td><td>${renderBackupSize(backup)}</td><td><span class="badge ${/fail|error|interrupt/i.test(backup.status) ? "backup-status-failed" : backupRequestActive(backup.status) ? "backup-status-running" : "success"}"><span class="pulse-dot"></span>${escapeHTML(backup.status)}</span>${backup.failureReason ? `<br><small>${escapeHTML(backup.failureReason)}</small>` : /fail|error|interrupt/i.test(backup.status) ? "<br><small>Reason unavailable for this older backup. Check Recent Activities for details.</small>" : ""}</td><td><code>${escapeHTML(backup.path)}</code></td><td>${backup.destinationName ? `<strong>${escapeHTML(backup.destinationName)}</strong><br><small>${escapeHTML(backup.remotePath)}</small>` : "Local only"}</td><td><span class="row-actions">${backupRequestActive(backup.status) ? '<span>In progress&#8230;</span>' : backup.status === 'failed' || backup.status === 'interrupted' ? '<span>Review required</span>' : `<a class="button button-secondary" href="/api/backups/item?id=${encodeURIComponent(backup.id)}">Download</a><button type="button" class="button button-secondary" data-restore-history="${escapeHTML(backup.id)}">Restore</button><button type="button" class="button danger" data-remove-backup="${escapeHTML(backup.id)}">Remove</button>`}</span></td></tr>`).join("")}</tbody></table>`;
  }

  async function refreshBackupHistory() {
    try {
      const result = await api("/api/overview/metrics?backups=1");
      if (!currentState) return;
      currentState.backups = result.backups || [];
      if (location.hash === "#backups/history") renderBackupHistory(currentState.backups);
      scheduleBackupHistoryRefresh(currentState.backups);
    } catch (error) { handleError(error); }
  }
  function backupRequestActive(status) { return ["queued", "creating", "uploading"].includes(status); }
  function scheduleBackupHistoryRefresh(backups) {
    clearTimeout(backupHistoryTimer);
    if (document.hidden || !backups.some(item => backupRequestActive(item.status))) return;
    backupHistoryTimer = setTimeout(async () => {
      if (backupHistoryRefreshing || document.hidden || !currentState) return;
      backupHistoryRefreshing = true;
      try {
        const stateBefore = currentState;
        const result = await api("/api/overview/metrics?backups=1");
        if (!currentState) return;
        if (currentState !== stateBefore) {
          scheduleBackupHistoryRefresh(currentState.backups || []);
          return;
        }
        currentState.backups = result.backups || [];
        if (location.hash === "#backups/history") renderBackupHistory(currentState.backups);
        scheduleBackupHistoryRefresh(currentState.backups);
      }
      catch (error) {
        handleError(error);
        if (currentState) scheduleBackupHistoryRefresh(currentState.backups || []);
      }
      finally { backupHistoryRefreshing = false; }
    }, 4000);
  }
  document.addEventListener("visibilitychange", () => scheduleBackupHistoryRefresh(currentState?.backups || []));

  function renderFileSiteOptions() {
    const select = $("#fileSiteSelect");
    const selected = select.value;
    select.innerHTML = (currentState.sites || []).map(site => `<option value="${escapeHTML(site.id)}">${escapeHTML(site.domain)}</option>`).join("");
	if (location.hash === '#server-files' && currentState.accessRole !== "hosting") { select.add(new Option('Server File Explorer', 'server-explorer')); select.value='server-explorer'; }
    if ((currentState.sites || []).some(site => site.id === selected)) select.value = selected;
  }

  let databaseSiteID = "";
  let databaseSizes = {}, databaseSizesLoading = false, databaseSizesRefreshPending = false;
  async function loadDatabaseSizes(refreshAfterCurrent = false) {
    if (databaseSizesLoading) { databaseSizesRefreshPending ||= refreshAfterCurrent; return; }
    databaseSizesLoading = true;
    databaseSizes = {};
    renderDatabases();
    try {
      const result = await api("/api/databases/sizes");
      databaseSizes = result.sizes || {};
    } catch (error) {
      if (error.status !== 401) showToast("Database sizes unavailable", error.message, "error");
    } finally {
      databaseSizesLoading = false;
      renderDatabases();
      if (databaseSizesRefreshPending) { databaseSizesRefreshPending = false; loadDatabaseSizes(); }
    }
  }
  function renderDatabaseWebsite(database) {
    const label = escapeHTML(database.domain || "Standalone");
    if (currentState.accessRole || (!currentState.sites?.length && !database.siteId)) return label;
    return `<span class="database-value">${label}<button type="button" class="database-copy" data-database-action="assign" data-id="${escapeHTML(database.id)}" aria-label="Assign website for ${escapeHTML(database.name)}" title="Assign website">${icons.edit}</button></span>`;
  }

  function renderDatabases() {
    if (!currentState) return;
    const site = (currentState.sites || []).find(item => item.id === databaseSiteID);
    const heading = document.querySelector('[data-page-view="databases"] .page-heading h1');
    if (heading) heading.textContent = site ? `Databases — ${site.domain}` : "Databases";
    const query = $("#databaseSearch").value.trim().toLowerCase();
    const databases = (currentState.databases || []).filter(item =>
      (!databaseSiteID || item.siteId === databaseSiteID) &&
      (item.name.toLowerCase().includes(query) || (item.domain || "Standalone").toLowerCase().includes(query))
    );
    $("#databasesTable").innerHTML = databases.length ? `<table role="table" class="data-table"><thead role="rowgroup"><tr role="row"><th role="columnheader">DATABASE</th><th role="columnheader">USERNAME</th><th role="columnheader">WEBSITE</th><th role="columnheader">DATABASE SIZE</th><th role="columnheader">AUTH</th><th role="columnheader">CREATED</th><th role="columnheader"></th></tr></thead><tbody role="rowgroup">${databases.map(database => `<tr role="row"><td role="cell"><span class="database-value"><button type="button" class="database-link" data-database-action="open" data-id="${escapeHTML(database.id)}" aria-label="Open ${escapeHTML(database.name)} in phpMyAdmin" title="Open ${escapeHTML(database.name)} in phpMyAdmin">${escapeHTML(database.name)}</button><button class="database-copy" data-database-action="copy-name" data-id="${escapeHTML(database.id)}" aria-label="Copy database name ${escapeHTML(database.name)}" title="Copy database name">${icons.copy}</button></span></td><td role="cell" data-label="Username"><span class="database-value"><code>${escapeHTML(database.username)}</code><button class="database-copy" data-database-action="copy-user" data-id="${escapeHTML(database.id)}" aria-label="Copy username ${escapeHTML(database.username)}" title="Copy username">${icons.copy}</button></span></td><td role="cell" data-label="Website">${renderDatabaseWebsite(database)}</td><td role="cell" data-label="Database size" title="Database data and indexes">${Object.prototype.hasOwnProperty.call(databaseSizes, database.id) ? formatBytes(databaseSizes[database.id]) : databaseSizesLoading ? "Calculating…" : "Unavailable"}</td><td role="cell" data-label="Authentication">${database.legacyAuth ? '<span class="badge">Legacy PHP</span>' : '<span class="badge success">Modern</span>'}</td><td role="cell" data-label="Created">${formatDate(database.createdAt)}</td><td role="cell"><span class="row-actions"><button class="text-action" data-database-action="password" data-id="${escapeHTML(database.id)}" title="Reset password">Password</button><button class="danger" data-database-action="delete" data-id="${escapeHTML(database.id)}" title="Delete database" aria-label="Delete database ${escapeHTML(database.name)}">${icons.trash}</button></span></td></tr>`).join("")}</tbody></table>` : `<div class="empty-state"><p>${query ? "No databases match your search." : "No managed databases yet."}</p></div>`;
  }

  function renderFirewall() {
    const protectedRules = [
      { port: "22", protocol: "tcp", label: "SSH" }, { port: "80", protocol: "tcp", label: "HTTP" },
      { port: "443", protocol: "tcp", label: "HTTPS" }, { port: window.location.port || "4321", protocol: "tcp", label: "LiteCP" },
      { port: "25, 465, 587, 993", protocol: "tcp", label: "Email hosting" }
    ];
    const managed = currentState.firewallRules || [];
    const rows = protectedRules.map(rule => `<tr><td><strong>${rule.port}</strong></td><td>${rule.protocol.toUpperCase()}</td><td>any</td><td>${rule.label}</td><td><span class="badge success">Protected</span></td></tr>`).join("") + managed.map(rule => `<tr><td><strong>${rule.port}</strong></td><td>${escapeHTML(rule.protocol.toUpperCase())}</td><td><code>${escapeHTML(rule.source)}</code></td><td>${escapeHTML(rule.label || "Custom rule")}</td><td><span class="row-actions"><button class="danger" data-firewall-action="delete" data-id="${escapeHTML(rule.id)}" aria-label="Remove firewall rule ${rule.port}/${escapeHTML(rule.protocol)}">${icons.trash}</button></span></td></tr>`).join("");
    $("#firewallTable").innerHTML = `<table class="data-table"><thead><tr><th>PORT</th><th>PROTOCOL</th><th>SOURCE</th><th>LABEL</th><th></th></tr></thead><tbody>${rows}</tbody></table>`;
  }

  function renderMail() {
    const domains = currentState.mailDomains || [];
    const mailboxes = currentState.mailboxes || [];
    const aliases = currentState.mailAliases || [];
    const selected = $("#mailboxDomain").value;
    const websiteDomains = [...new Set((currentState.sites || []).map(site => site.domain))];
    const availableDomains = [...new Set([...domains.map(item => item.domain), ...websiteDomains])].sort();
    $("#mailboxDomain").innerHTML = availableDomains.length ? availableDomains.map(domain => `<option value="${escapeHTML(domain)}">${escapeHTML(domain)}${domains.some(item => item.domain === domain) ? "" : " — website"}</option>`).join("") : '<option value="">Add a website or mail domain first</option>';
    if (availableDomains.includes(selected)) $("#mailboxDomain").value = selected;
    $("#mailDomainsTable").innerHTML = domains.length ? `<table class="data-table"><thead><tr><th>DOMAIN</th><th>MAILBOXES</th><th>ALIASES</th><th>CREATED</th><th></th></tr></thead><tbody>${domains.map(domain => `<tr><td><strong>${escapeHTML(domain.domain)}</strong></td><td>${mailboxes.filter(item => item.domain === domain.domain).length}</td><td>${aliases.filter(item => item.source.endsWith("@" + domain.domain)).length}</td><td>${formatDate(domain.createdAt)}</td><td><span class="row-actions"><button class="danger" data-mail-action="domain-delete" data-id="${escapeHTML(domain.id)}" aria-label="Remove mail domain ${escapeHTML(domain.domain)}">${icons.trash}</button></span></td></tr>`).join("")}</tbody></table>` : '<div class="empty-state"><p>No mail domains configured.</p></div>';
    $("#mailboxesTable").innerHTML = mailboxes.length ? `<table class="data-table"><thead><tr><th>ADDRESS</th><th>QUOTA</th><th>CREATED</th><th></th></tr></thead><tbody>${mailboxes.map(mailbox => `<tr><td><strong>${escapeHTML(mailbox.address)}</strong></td><td>${formatBytes(mailbox.quotaMb * 1024 * 1024)}</td><td>${formatDate(mailbox.createdAt)}</td><td><span class="row-actions"><button class="text-action" data-mail-action="mailbox-password" data-id="${escapeHTML(mailbox.id)}">Password</button><button class="danger" data-mail-action="mailbox-delete" data-id="${escapeHTML(mailbox.id)}" aria-label="Disable mailbox ${escapeHTML(mailbox.address)}">${icons.trash}</button></span></td></tr>`).join("")}</tbody></table>` : '<div class="empty-state"><p>No mailboxes created.</p></div>';
    $("#mailAliasesTable").innerHTML = aliases.length ? `<table class="data-table"><thead><tr><th>SOURCE</th><th>DESTINATION</th><th>CREATED</th><th></th></tr></thead><tbody>${aliases.map(alias => `<tr><td><strong>${escapeHTML(alias.source)}</strong>${alias.keepCopy ? " <small>(Inbox + forward)</small>" : alias.source.startsWith("*@") ? " <small>(Catch-all)</small>" : ""}</td><td>${escapeHTML(alias.destination)}</td><td>${formatDate(alias.createdAt)}</td><td><span class="row-actions"><button class="danger" data-mail-action="alias-delete" data-id="${escapeHTML(alias.id)}" aria-label="Remove alias ${escapeHTML(alias.source)}">${icons.trash}</button></span></td></tr>`).join("")}</tbody></table>` : '<div class="empty-state"><p>No forwarding aliases configured.</p></div>';
  }

  function fillSettings(settings) {
    for (const [selector,value] of [["#settingsEmail",settings.email || ""],["#settingsTimezone",settings.timezone || "UTC"],["#settingsRetention",settings.backupRetention ?? 14]]) {
      const input=$(selector);
      if(input.closest("form")?.dataset.dirty!=="true")input.value=value;
    }
  }

  function operatorPageAllowed(role, page) {
    if (role === "hosting") {
      return ["hosting", "files", "databases", "website-traffic"].includes(page) ||
        (!!currentState?.sites?.[0] && ["applications", "website-dns", "website-redis", "website-cron", "hosting-php",
          "php-settings", "website-ftp", "website-backups", "website-ssl", "hosting-terminal"].includes(page)) ||
        (String(page).startsWith("databases/") && page.slice(10) === currentState?.sites?.[0]?.id);
    }
    if (!role) return !["hosting", "hosting-php", "hosting-terminal"].includes(page);
    if (["dashboard", "documentation"].includes(page)) return true;
    const pages = {
      viewer: ["analytics"],
      websites: ["websites", "website-cron", "website-ssl", "website-dns", "website-redis", "website-traffic", "php-settings"],
      email: ["email", "email/domains", "email/add-domain", "email/mailboxes", "email/create-mailbox", "email/aliases", "email/create-alias", "email/forward", "email/delivery"],
      backups: ["backups", "backups/create", "backups/history"]
    };
    return (pages[role] || []).includes(page);
  }

  function navigate(page, updateHash = true) {
    const hosting = currentState?.accessRole === "hosting";
    if (!operatorPageAllowed(currentState?.accessRole, page)) {
      page = hosting ? "hosting" : "dashboard";
      if (hosting && !updateHash && location.hash !== "#hosting") {
        history.replaceState(null, "", "#hosting");
      }
    }
    const databaseRoute = String(page).startsWith("databases/") ? String(page) : "";
    if (databaseRoute) page = "databases";
    if (page === "databases") {
      databaseSiteID = hosting ? currentState.sites[0]?.id || "" : databaseRoute ? databaseRoute.slice(10) : "";
      renderDatabases();
    }
	const serverExplorer = page === 'server-files';
    document.querySelector('[data-page-view="files"] h1').textContent=serverExplorer?'Server File Explorer':'File manager';
	if(serverExplorer){page='files';const select=$('#fileSiteSelect');if(!select.querySelector('option[value="server-explorer"]'))select.add(new Option('Server File Explorer','server-explorer'));select.value='server-explorer';currentFilePath='';}
	else if(page==='files' && $('#fileSiteSelect').value==='server-explorer'){$('#fileSiteSelect option[value="server-explorer"]')?.remove();currentFilePath='';}
	document.querySelector('[data-page-view="files"]').classList.toggle('server-file-explorer',serverExplorer);
    if(page==="settings/backups")page="backups/settings";
    const settingsPart=String(page).startsWith("settings/")?String(page).slice(9):"";
    const settingsRoute=["password","email","alerts","timezone","backups","hostname","dns","reboot","update","repair","developer","appearance"].includes(settingsPart)?`settings/${settingsPart}`:"";
    const emailPart=String(page).startsWith("email/")?String(page).slice(6):"";
    const emailRoute=["forward","add-domain","create-mailbox","create-alias","webmail","domains","mailboxes","aliases","delivery","smtp-port-check","configure-webmail"].includes(emailPart)?`email/${emailPart}`:"";
    const backupPart=String(page).startsWith("backups/")?String(page).slice(8):"";
    const backupRoute=["create","restore","add-destination","settings","destinations","history","system-snapshot"].includes(backupPart)?`backups/${backupPart}`:"";
    const snapshotRoute = ["system-snapshot/create", "system-snapshot/restore", "system-snapshot/add-destination", "system-snapshot/destinations", "system-snapshot/schedule", "system-snapshot/history"].includes(page) ? page : "";
    if(backupRoute || snapshotRoute)page="backups";
    const migrationPart=String(page).startsWith("migrations/")?String(page).slice(11):"";
    const migrationRoute=["cpanel","plesk","litecp","upload","folder","jobs","pending","completed"].includes(migrationPart)?`migrations/${migrationPart}`:"";
    if(migrationRoute)page="migrations";
    if(emailRoute)page="email";
    if(settingsRoute)page="settings";
    const allowed = ["dashboard", "websites", "file-manager", "files", "databases", "email", "services", "coturn", "backups", "firewall", "logs", "terminal", "settings", "migrations", "extensions", "security", "waf", "server-waf", "website-waf", "website-backups", "website-cron", "website-ftp", "website-ssl", "website-resource-limits", "website-traffic", "website-dns", "website-redis", "php-settings", "website-node", "website-python", "website-ruby", "security-dashboard", "self-hosted-captcha", "file-integrity", "brute-force", "two-factor", "analytics", "disk-usage", "live-process", "activities", "api-access", "documentation", "applications", "system-updates"];
    if (!allowed.includes(page) && !["hosting", "hosting-php", "hosting-terminal", "hosting-accounts", "ssh-port", "panel-port", "operations"].includes(page)) page = hosting ? "hosting" : "dashboard";
    $$("[data-page-view]").forEach(view => view.classList.toggle("active", view.dataset.pageView === page));
    $$("[data-page]").forEach(link => {
      const active = serverExplorer ? link.dataset.page === 'server-files' : link.dataset.page === page;
      link.classList.toggle("active", active);
      if (active) link.setAttribute("aria-current", "page"); else link.removeAttribute("aria-current");
    });
    $$("#hostingNavigation [data-page-target]").forEach(button => {
      const active = hosting && button.dataset.pageTarget === page;
      button.classList.toggle("active", active);
      if (active) button.setAttribute("aria-current", "page"); else button.removeAttribute("aria-current");
    });
    const route=databaseRoute|| (serverExplorer?'server-files':settingsRoute||emailRoute||backupRoute||snapshotRoute||migrationRoute||page);
    if (updateHash && location.hash !== `#${route}`) history.pushState(null, "", `#${route}`);
    closeSidebar();
    window.scrollTo({ top: 0, behavior: "smooth" });
    clearInterval(logTimer);
    logRequest++;
    if (page === "logs") {
      loadLogs();
      logTimer = setInterval(loadLogs, 30000);
    }
    if (page === "files") loadFiles();
    clearInterval(siteBandwidthTimer);
    if (page === "websites") {
      refreshWebsiteList();
      loadWebsiteBandwidth();
      siteBandwidthTimer = setInterval(loadWebsiteBandwidth, 30000);
    }
    if (page === "databases") loadDatabaseSizes();
    if (route === "settings" || route === "settings/password") loadPasswordSecondFactor();
    window.LiteCPCoturn?.navigate(page);
    window.LiteCPTerminals?.navigate(page);
    if (hosting) {
      window.LiteCP.syncWebsiteTraffic?.();
      window.LiteCP.hostingTools?.[page]?.(currentState);
      return;
    }
    if (page === "hosting-accounts" && currentState && !currentState.accessRole) window.LiteCPHostingAccounts?.load();
    if (page === "services" && currentState) renderServices();
    if (backupRoute === "backups/history" && currentState) { renderBackupHistory(currentState.backups || []); refreshBackupHistory(); }
    window.LiteCPFeatures?.navigate(page);
  }

  async function refreshWebsiteList() {
    try {
      // Migration runs in the background; the navigation cache may predate restore.
      await window.LiteCP.refresh();
      await loadSiteSizes(true);
    } catch (error) { handleError(error); }
  }

  function syncWordPressSetup() {
    const wordpress=$("#siteAppType").value==="wordpress",install=wordpress&&$("#wordpressMode").value==="install";
    $("#wordpressModeField").classList.toggle("hidden",!wordpress);$("#wordpressMode").disabled=!wordpress;$("#wordpressMode").required=wordpress;
    $("#wordpressInstallFields").classList.toggle("hidden",!install);
    $$("#wordpressInstallFields input").forEach(input=>{input.disabled=!install;input.required=install;});
    const database=$('#siteForm input[name="createDatabase"]');database.disabled=install;if(install)database.checked=true;
    const email=$('#siteForm input[name="wordpressEmail"]');if(install&&!email.value)email.value=currentState?.settings?.email||"";
  }
  $("#wordpressMode").addEventListener("change",syncWordPressSetup);
  let siteCreationStep = 1;
  function setSiteCreationStep(step) {
    if (step === 2) {
      const controls = $$("#siteDetailsStep input, #siteDetailsStep select");
      for (const control of controls) if (!control.disabled && !control.reportValidity()) return;
    }
    siteCreationStep = step;
    $("#siteDetailsStep").classList.toggle("hidden", step !== 1);
    $("#siteOptionsStep").classList.toggle("hidden", step !== 2);
    $("#siteNextStep").classList.toggle("hidden", step !== 1);
    $("#sitePreviousStep").classList.toggle("hidden", step !== 2);
    $('#siteForm button[type="submit"]').classList.toggle("hidden", step !== 2);
    $("#siteStepLabel").textContent = step === 1 ? "Step 1 of 2 · Website details" : "Step 2 of 2 · Database and automation";
    if (step === 2) {
      $("#siteReview").textContent = `${$('#siteForm input[name="domain"]').value.trim()} · ${applicationLabel($("#siteAppType").value)} · PHP ${$("#sitePHPVersion").value}`;
      $("#sitePreviousStep").focus();
    }
  }

  function openSiteModal() {
	configureSiteForm();
    setSiteCreationStep(1);
    $("#siteModal").classList.remove("hidden");
    setTimeout(() => $('#siteForm input[name="domain"]').focus(), 50);
  }

  function closeSiteModal() { $("#siteModal").classList.add("hidden"); }

  function configureSiteForm() {
    const appType = $("#siteAppType").value || "whmcs";
    const appVersion = appType === "whmcs" ? $("#siteAppVersion").value : "";
    const installed = currentState?.system?.phpVersions || [];
    const compatible = compatiblePHPVersions(appType, appVersion);
    const preferred = appType === "wordpress" || appType === "regular" ? "8.4" : "8.3";
    $("#sitePHPVersion").innerHTML = ["7.3", "7.4", "8.1", "8.2", "8.3", "8.4", "8.5"].map(version => {
      const available = installed.includes(version);
      const allowed = compatible.includes(version);
      const note = !available ? " — unavailable on this server" : !allowed ? ` — not supported by ${applicationLabel(appType)}` : "";
      return `<option value="${version}" ${version === preferred ? "selected" : ""} ${available && allowed ? "" : "disabled"}>PHP ${version}${note}</option>`;
    }).join("");
    if (!installed.includes(preferred)) {
      const fallback = compatible.find(version => installed.includes(version));
      if (fallback) $("#sitePHPVersion").value = fallback;
    }
    $("#whmcsVersionField").classList.toggle("hidden", appType !== "whmcs");
    const cronInput = $('#cronOptionCard input[name="enableCron"]');
    const cronWasDisabled = cronInput.disabled;
    $("#cronOptionCard").classList.toggle("hidden", appType === "regular");
    cronInput.disabled = appType === "regular";
    if (appType === "regular") cronInput.checked = false;
    else if (cronWasDisabled) cronInput.checked = true;
    syncWordPressSetup();
    if (appType === "wordpress") {
      $("#phpCompatibilityNote").textContent = "WordPress recommends PHP 8.3 or newer and requires PHP 7.4 or newer.";
      $("#cronOptionTitle").textContent = "Enable WordPress system cron";
      $("#cronOptionHelp").innerHTML = "Runs <code>wp-cron.php</code> every five minutes with the selected PHP version.";
    } else if (appType === "whmcs") {
      $("#phpCompatibilityNote").textContent = appVersion === "9.0" ? "WHMCS 9.0 requires PHP 8.2 or 8.3." : "WHMCS 8.13 LTS supports PHP 7.3 through 8.3; legacy PHP versions are end-of-life.";
      $("#cronOptionTitle").textContent = "Enable WHMCS automation cron";
      $("#cronOptionHelp").innerHTML = "Runs <code>crons/cron.php</code> every five minutes with the selected PHP version.";
    } else {
      $("#phpCompatibilityNote").textContent = "Regular PHP/HTML websites can use any installed runtime; PHP 8.3 or newer is recommended.";
    }
  }

  async function createSite(event) {
    event.preventDefault();
    if (siteCreationStep === 1) { setSiteCreationStep(2); return; }
    const form = event.currentTarget;
    const submit = $('button[type="submit"]', form);
    const data = new FormData(form);
    const body = { domain: String(data.get("domain")).trim().toLowerCase(), appType: String(data.get("appType")), appVersion: String(data.get("appVersion") || ""), phpVersion: String(data.get("phpVersion")), createDatabase: data.get("createDatabase") === "on", enableCron: data.get("enableCron") === "on" };
    if(body.appType==="wordpress"){
      body.wordpressMode=String(data.get("wordpressMode")||"");
      if(body.wordpressMode==="install") {body.createDatabase=true;body.wordpressUsername=String(data.get("wordpressUsername")||"");body.wordpressPassword=String(data.get("wordpressPassword")||"");body.wordpressEmail=String(data.get("wordpressEmail")||"");}
    }
    submit.disabled = true;
    submit.textContent = "Provisioning…";
    try {
      const result = await api("/api/sites", { method: "POST", body });
      closeSiteModal();
      form.reset();
      currentState = await api("/api/state");
      renderAll();
      if(result.wordpressInstalled){
        $("#credentialsTitle").textContent="WordPress installed";
        const modal=$("#credentialsModal");modal.querySelector(".modal-head p").textContent="Use your chosen WordPress administrator username and password.";
        $("#credentialList").innerHTML=`<div><dt>WordPress admin</dt><dd><a class="button button-primary" href="${escapeHTML(result.wordpressAdminURL)}" target="_blank" rel="noopener noreferrer">Open WordPress admin</a></dd></div><div><dt>Username</dt><dd>${escapeHTML(body.wordpressUsername)}</dd></div>`;
        modal.querySelector(".warning-callout").classList.add("hidden");$("#copyCredentials").classList.add("hidden");$("#closeCredentials").textContent="Done";modal.classList.remove("hidden");
      } else if (result.database) showCredentials(result.database, result.site, body.appType === "wordpress" && body.wordpressMode === "install");
      else showToast("Website provisioned", `${result.site.domain} is ready for ${applicationLabel(result.site.appType)} files.`);
      if(result.warning)handleError(new Error(result.warning));
      if(body.wordpressMode==="migrate")showToast("Ready for migration","Open Migration to transfer your existing WordPress site.");
    } catch (error) { handleError(error); }
    finally { submit.disabled = false; submit.innerHTML = 'Provision website <svg viewBox="0 0 24 24"><path d="m9 18 6-6-6-6"/></svg>'; }
  }

  function showCredentials(credentials, site, wordpressIncomplete = false) {
    const rows = [["Website", site.domain], ["Database host", credentials.host], ["Database name", credentials.name], ["Database user", credentials.username], ["Database password", credentials.password]];
    showOneTimeCredentials(wordpressIncomplete ? "WordPress setup incomplete" : "Website provisioned", wordpressIncomplete ? "Files and database were retained. Save these credentials, then use WP setup to finish installation." : "Save these database credentials now. The password is not stored by LiteCP.", rows);
  }

  function showOneTimeCredentials(title, description, rows, hosting = false) {
    $("#credentialsModal").classList.toggle("hosting-credentials", hosting);
    $("#credentialsModal .warning-callout span").textContent = hosting
      ? "Save the username and password before closing."
      : "Copy these values into the application installer before closing.";
    $("#credentialsModal [data-manual-credential-copy]")?.remove();
    $("#credentialsModal .warning-callout").classList.remove("hidden");$("#copyCredentials").classList.remove("hidden");$("#closeCredentials").textContent="I’ve saved them";
    credentialText = rows.map(([label, value]) => `${label}: ${value}`).join("\n");
    $("#credentialsTitle").textContent = title;
    $("#credentialsModal .modal-head p").textContent = description;
    $("#credentialList").innerHTML = rows.map(([label, value]) => `<div><dt>${escapeHTML(label)}</dt><dd>${escapeHTML(value)}</dd></div>`).join("");
    $$("#credentialList > div").forEach((row, index) => {
      if (/password|secret/i.test(rows[index][0])) {
        const input=document.createElement("input");input.type="password";input.value=String(rows[index][1]);input.readOnly=true;input.autocomplete="off";input.setAttribute("aria-label",rows[index][0]);
        row.querySelector("dd").replaceChildren(input);window.LiteCPPasswordCopy.enhance(input);
      } else if (/^(username|identifier)$/i.test(rows[index][0])) {
        const value=String(rows[index][1]),cell=row.querySelector("dd"),text=document.createElement("span");text.textContent=value;
        const copy=window.LiteCPPasswordCopy.button(()=>value,()=>{const selection=window.getSelection(),range=document.createRange();range.selectNodeContents(text);selection.removeAllRanges();selection.addRange(range);},rows[index][0].toLowerCase());
        cell.classList.add("credential-copy-value");cell.replaceChildren(text,copy);
      }
    });
    $("#credentialsModal").classList.remove("hidden");
  }

  function closeCredentials() {
    credentialText = "";
    $("#credentialsModal [data-manual-credential-copy]")?.remove();
    $("#credentialList").replaceChildren();
    $("#credentialsModal").classList.add("hidden");
  }

  async function copyCredentials() {
    const text = credentialText;
    if (!text) return;
    const list = $("#credentialList");
    const previousField = $("#credentialsModal [data-manual-credential-copy]");
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      if (credentialText !== text) return;
      const field = previousField || document.createElement("textarea");
      field.value = text;
      field.readOnly = true;
      field.rows = 4;
      field.spellcheck = false;
      field.setAttribute("data-manual-credential-copy", "");
      field.setAttribute("aria-label", "Credentials to copy");
      field.style.cssText = "position:fixed;inset:0 auto auto 0;opacity:0";
      if (!previousField) list.after(field);
      field.focus({ preventScroll: true });
      field.select();
      try {
        if (!document.execCommand("copy")) throw new Error("Copy unavailable");
      } catch {
        field.style.cssText = "width:100%;margin-top:0.75rem";
        field.focus();
        field.select();
        showToast("Copy manually", "The credentials are selected. Press Ctrl+C or Command+C to copy them.", "info");
        return;
      }
      field.remove();
      $("#copyCredentials").focus();
    }
    if (credentialText !== text) return;
    previousField?.remove();
    showToast("Copied", "Credentials copied to your clipboard.");
  }

  async function handleSiteAction(event) {
    const button = event.target.closest("[data-site-action]");
    if (!button) return;
    const site = currentState.sites.find(item => item.id === button.dataset.id);
    if (!site) return;
    if (button.dataset.siteAction === "files") { $("#fileSiteSelect").value = site.id; currentFilePath = ""; navigate("files"); return; }
    if (button.dataset.siteAction === "databases") { navigate(`databases/${site.id}`); return; }
    if (button.dataset.siteAction === "bandwidth") { window.LiteCP.openWebsiteTraffic?.(site.id); return; }
    button.disabled = true;
    try {
      if (button.dataset.siteAction === "convert-whmcs") {
        if (!canConvertWebsiteToWHMCS(site)) return;
        const accepted = await window.LiteCPDialogs.confirm(
          `Register the existing WHMCS installation on ${site.domain} and enable its default cron every five minutes?\n\nLiteCP will keep PHP ${site.phpVersion}, the website files and the database. Matching custom WHMCS jobs will be disabled to prevent duplicate runs.`,
          { title: "Convert website to WHMCS", confirmText: "Convert and enable cron" }
        );
        if (!accepted) return;
        await api("/api/sites/convert-whmcs", { method: "POST", body: { id: site.id, enableCron: true } });
        showToast("WHMCS enabled", `The default cron for ${site.domain} runs every five minutes.`);
      } else if (button.dataset.siteAction === "domain") {
        const domain = await window.LiteCPDialogs.prompt(`Enter the new domain for ${site.domain}. Website files, databases and cron jobs will be preserved. SSL must be enabled again for the new domain.`, site.domain, { title: "Edit website domain", label: "Domain name", required: true, confirmText: "Update domain", placeholder: "example.com" });
        if (!domain) return;
        const normalized = String(domain).trim().toLowerCase();
        if (normalized === site.domain) return;
        const accepted = await window.LiteCPDialogs.confirm(`Change ${site.domain} to ${normalized}?\n\nThe website data will be preserved. DNS must point the new domain to this server, and SSL will need to be enabled again.`, { title: "Confirm domain change", confirmText: "Update domain" });
        if (!accepted) return;
        await api("/api/sites/domain", { method: "PUT", body: { id: site.id, domain: normalized } });
        showToast("Domain updated", `${normalized} is now configured. Point its DNS to this server, then enable SSL.`);
      } else if (button.dataset.siteAction === "wordpress-setup") {
        const username=await window.LiteCPDialogs.prompt("Choose the WordPress administrator username.","admin",{title:"Finish WordPress setup",label:"Admin username",required:true});if(!username)return;
        const email=await window.LiteCPDialogs.prompt("Administrator email address.",currentState.settings.email||"",{title:"Finish WordPress setup",label:"Admin email",type:"email",required:true});if(!email)return;
        const password=await window.LiteCPDialogs.prompt("Choose a password with at least 12 characters. Existing WordPress accounts will not be reset.","",{title:"Finish WordPress setup",label:"Admin password",type:"password",required:true,confirmText:"Install WordPress"});if(!password)return;
        const result=await api("/api/sites/wordpress/setup",{method:"POST",body:{id:site.id,username,email,password}});
        showOneTimeCredentials("WordPress installed","Open WordPress admin using the username and password you chose.",[["Admin URL",result.adminURL],["Username",username]]);
        const link=document.createElement("a");link.className="button button-primary";link.href=result.adminURL;link.target="_blank";link.rel="noopener noreferrer";link.textContent="Open WordPress admin";$("#credentialList").append(link);
      } else if (button.dataset.siteAction === "ssl") {
        const renewing=!!site.ssl;
        const email = await window.LiteCPDialogs.prompt(` ${renewing ? "Renew the SSL certificate" : "Enable HTTPS"} for ${site.domain}. Enter an email address for Let's Encrypt certificate renewal notices. The domain must point to this server.`, currentState.settings.email || "", { title: renewing ? "Renew SSL certificate" : "Install SSL certificate", label: "Renewal email address", type: "email", required: true, confirmText: renewing ? "Renew SSL" : "Install SSL", placeholder: "you@example.com" });
        if (!email) return;
        const progress = showToast(renewing ? "Renewing SSL" : "Installing SSL", site.domain, "progress");
        try {
          await api("/api/sites/ssl", { method: "POST", body: { id: site.id, email, renew: renewing } });
        } finally {
          progress.remove();
        }
        showToast(renewing ? "SSL renewed" : "SSL installed", `${site.domain} uses HTTPS.`);
      } else if (button.dataset.siteAction === "delete") {
        const confirmation = await window.LiteCPDialogs.prompt(`Permanently remove ${site.domain}? This deletes its website files, Trash, linked managed databases and FTP accounts. Local and remote backups are kept. This cannot be undone. Mailboxes and external backups are kept. Type ${site.domain} to confirm.`, "", {title:"Permanently remove website",label:"Type the exact domain",required:true,confirmText:"Remove permanently",danger:true});
        if (confirmation !== site.domain) { if(confirmation) showToast("Removal cancelled","The domain did not match."); return; }
        await api(`/api/sites/${encodeURIComponent(site.id)}?deleteData=true`, { method: "DELETE", body:{domain:confirmation} });
        showToast("Website removed", `${site.domain}: website files and linked managed databases removed.`);
      }
      currentState = await api("/api/state");
      renderAll();
    } catch (error) { handleError(error); }
    finally { button.disabled = false; }
  }

  async function handlePHPChange(event) {
    const select = event.target.closest("[data-php-version]");
    if (!select) return;
    const site = currentState.sites.find(item => item.id === select.dataset.id);
    if (!site || site.phpVersion === select.value) return;
    const version = select.value;
    const restoreSelection = currentState.accessRole === "hosting" ? renderHostingPHP : renderSites;
    select.disabled = true;
    try {
      const body = { id: site.id, version };
      if (["7.3", "7.4"].includes(version)) {
        const passwords = Object.create(null);
        for (const db of currentState.databases.filter(item => item.siteId === site.id && !item.legacyAuth)) {
          const password = await window.LiteCPFeatures.askPassword(`Current password for ${db.username} (database ${db.name})`, false);
          if (!password) {
            restoreSelection();
            return;
          }
          passwords[db.id] = password;
        }
        body.databasePasswords = passwords;
      }
      await api("/api/sites/php", { method: "POST", body });
      showToast("PHP version changed", `${site.domain} now uses PHP ${version}.`);
      currentState = await api("/api/state");
      renderAll();
    } catch (error) {
      restoreSelection();
      handleError(error);
    }
  }

  async function handleServiceAction(event) {
    const button = event.target.closest("[data-service]");
    if (!button) return;
    if (button.dataset.action === "stop" && !await window.LiteCPDialogs.confirm("Stop this service? Websites, email or scheduled tasks that depend on it will be unavailable until it is started again.")) return;
    button.disabled = true;
    const label = button.textContent;
    button.textContent = "Working…";
    try {
      await api("/api/services/action", { method: "POST", body: { service: button.dataset.service, action: button.dataset.action } });
      showToast("Service updated", `${titleCase(button.dataset.service)} ${button.dataset.action} completed.`);
      currentState = await api("/api/state");
      renderAll();
    } catch (error) { handleError(error); button.textContent = label; button.disabled = false; }
  }

  let allServicesBusy = false;
  async function controlAllServices(action) {
    if (allServicesBusy) return;
    const services = (currentState.system.services || []).filter(service => service.state !== "not installed");
    if (!services.length) { showToast("No services available", "No installed hosting services were found.", "info"); return; }
    if (!await window.LiteCPDialogs.confirm(`${titleCase(action)} all installed hosting services: ${services.map(service => service.label).join(", ")}? ${action === "stop" ? "Websites, email, scheduled jobs and protection services will be unavailable until started again. " : "Services may be briefly unavailable. "}The LiteCP panel and SSH are not included.`)) return;
    allServicesBusy = true;
    const button = $("#" + action + "All");
    const buttons = [$("#startAll"), $("#stopAll"), $("#restartAll")];
    buttons.forEach(item => item.disabled = true);
    $("#servicesGrid").inert = true;
    const original = button.innerHTML;
    const failures = [];
    let succeeded = 0;
    // Keep the web frontend available until every other operation is sent.
    services.sort((a, b) => Number(a.key === "nginx") - Number(b.key === "nginx"));
    try {
      for (const [index, service] of services.entries()) {
        button.textContent = `${titleCase(action)} ${index + 1}/${services.length}: ${service.label}`;
        try { await api("/api/services/action", { method: "POST", body: { service: service.key, action } }); succeeded++; }
        catch (error) { failures.push(`${service.label}: ${error.message}`); }
      }
      showToast(failures.length ? "Some services need attention" : "Services updated", `${succeeded}/${services.length} service groups completed. ${failures.join("; ")}`, failures.length ? "error" : "success");
      currentState = await api("/api/state");
      renderAll();
    } catch (error) { handleError(error); }
    finally { allServicesBusy = false; buttons.forEach(item => item.disabled = false); button.innerHTML = original; $("#servicesGrid").inert = false; }
  }

  async function runBackup(event) {
    if (event?.preventDefault) event.preventDefault();
    if (!currentState.sites.length) { showToast("No website available", "Add a website before creating a backup.", "error"); return; }
    const quick = !event || event.currentTarget?.hasAttribute?.("data-quick-backup");
    const siteId = quick ? currentState.sites[0].id : $("#backupSite").value;
    const destinationId = quick ? "" : $("#backupDestination").value;
    const site = currentState.sites.find(item => item.id === siteId);
    if (!site) return;
    const button = quick ? null : $("#backupButton");
    if (button) { button.disabled = true; button.textContent = "Creating backup…"; }
    showToast("Backup started", `Archiving ${site.domain}. This may take a moment.`, "info");
    try {
      const job = await api("/api/backups", { method: "POST", body: { siteId: site.id, destinationId } });
      currentState.backups = [job, ...(currentState.backups || []).filter(item => item.id !== job.id)];
      renderAll();
      navigate("backups/history");
      showToast("Backup requested", `${site.domain}: follow progress in Backup History.`, "info");
      currentState = await api("/api/state");
      renderAll();
    } catch (error) { handleError(error); }
    finally { if (button) { button.disabled = false; button.textContent = "Create backup"; } }
  }

  function backupProtocolLabel(protocol) {
    return protocol === "b2" ? "Backblaze B2" : protocol.toUpperCase();
  }

  function configureBackupProtocol(resetPort = true) {
    const protocol = $("#backupProtocol").value;
    const form = $("#backupDestinationForm");
    const b2 = protocol === "b2";
    if (resetPort || b2) form.elements.port.value = b2 ? 443 : protocol === "sftp" ? 22 : protocol === "ftps" ? 990 : 21;
    $("#backupPortField").classList.toggle("hidden", b2);
    $("#backupBucketField").classList.toggle("hidden", !b2);
    form.elements.port.disabled = b2;
    form.elements.bucket.disabled = !b2;
    form.elements.bucket.required = b2;
    form.elements.remotePath.required = !b2;
    form.elements.host.placeholder = b2 ? "s3.us-west-004.backblazeb2.com" : "backup.example.com";
    $("[data-backup-host-label]", form).textContent = b2 ? "S3 endpoint" : "Host";
    $("[data-backup-user-label]", form).textContent = b2 ? "Application key ID" : "Username";
    $("[data-backup-password-label]", form).textContent = b2 ? "Application key" : "Password";
    $("[data-backup-path-label]", form).textContent = b2 ? "Object prefix (optional)" : "Remote path";
    $("#hostKeyField").classList.toggle("hidden", protocol !== "sftp");
  }

  async function createBackupDestination(event) {
    event.preventDefault();
    const form = event.currentTarget;
    const data = new FormData(form);
    const submit = $('button[type="submit"]', form);
    submit.disabled = true;
    try {
      if (data.get("protocol") === "sftp" && !String(data.get("hostKeySha256") || "").trim()) {
        const host = String(data.get("host")).trim(), port = Number(data.get("port"));
        const detected = await api("/api/backup-destinations/host-key", {method:"POST", body:{host,port}});
        if (!await window.LiteCPDialogs.confirm(`Trust the detected SSH host key for ${host}:${port}?\n\n${detected.fingerprint}\n\nVerify this fingerprint with your provider. First-time detection cannot independently prove server identity.`, {title:"Trust SFTP server",confirmText:"Trust and save"})) return;
        data.set("hostKeySha256", detected.fingerprint);
        form.elements.hostKeySha256.value = detected.fingerprint;
      }
      await api("/api/backup-destinations", { method: form.dataset.editID ? "PUT" : "POST", body: {
        id:form.dataset.editID || "",
        name: String(data.get("name")).trim(), protocol: data.get("protocol"), host: String(data.get("host")).trim(),
        port: data.get("protocol") === "b2" ? 443 : Number(data.get("port")), username: String(data.get("username")).trim(), password: data.get("password"),
        bucket: String(data.get("bucket") || "").trim(),
        remotePath: String(data.get("remotePath")).trim(), hostKeySha256: String(data.get("hostKeySha256") || "").trim()
      } });
      form.reset(); $("#cancelDestinationEdit").classList.add("hidden"); delete form.dataset.editID;form.elements.password.required=true;form.elements.password.placeholder="";form.querySelector("h2").textContent="Add remote destination"; configureBackupProtocol();
      currentState = await api("/api/state"); renderAll();
      navigate("backups/destinations");
      showToast("Destination saved", "The remote credential was encrypted and stored.");
    } catch (error) { handleError(error); }
    finally { submit.disabled = false; }
  }

  async function handleBackupDestinationAction(event) {
    const button = event.target.closest("[data-backup-destination-action]");
    if(!button)return;
    if(button.dataset.backupDestinationAction==="test"){
      if(button.disabled)return;
      button.disabled=true;button.textContent="Testing…";
      try { const result=await api("/api/backup-destinations/test",{method:"POST",body:{id:button.dataset.id}});showToast("Connection successful",result.message);window.LiteCPRemoteStorage?.invalidate(button.dataset.id); }
      catch(error){handleError(error);}
      finally {button.disabled=false;button.textContent="Test connection";}
      return;
    }
    const copying = button.dataset.backupDestinationAction === "copy";
    if(copying || button.dataset.backupDestinationAction === "edit"){
      const destination=currentState.backupDestinations.find(item=>item.id===button.dataset.id);if(!destination)return;
      const form=$("#backupDestinationForm"), cancel=$("#cancelDestinationEdit");
      if(copying) delete form.dataset.editID; else form.dataset.editID=destination.id;
      cancel.textContent=copying?"Cancel copy":"Cancel edit";
      cancel.classList.remove("hidden");
      for(const name of ["name","protocol","host","port","username","remotePath","hostKeySha256","bucket"])form.elements[name].value=destination[name]??"";
      if(copying) form.elements.name.value=destination.name.slice(0,57)+" (copy)";
      form.elements.password.value="";
      form.elements.password.required=copying;
      const credentialLabel = destination.protocol === "b2" ? "application key" : "password";
      form.elements.password.placeholder = copying ? `Enter the ${credentialLabel}` : `Leave blank to keep saved ${credentialLabel}`;
      form.querySelector("h2").textContent=copying?"Copy remote destination":"Edit remote destination";
      configureBackupProtocol(false);navigate("backups/add-destination");return;
    }
    if(button.dataset.backupDestinationAction!=="delete")return;
    if(!await window.LiteCPDialogs.confirm("Remove this remote destination? Existing backups will not be deleted."))return;
    try {
      await api(`/api/backup-destinations/${encodeURIComponent(button.dataset.id)}`, { method: "DELETE" });
      currentState = await api("/api/state"); renderAll();
      showToast("Destination removed", "Stored remote credentials were removed from LiteCP.");
    } catch (error) { handleError(error); }
  }

  $("#backupsTable").addEventListener("click", async event => {
    const restore = event.target.closest("[data-restore-history]");
    if (restore) { const backup=(currentState.backups||[]).find(item=>item.id===restore.dataset.restoreHistory); if(backup) window.LiteCPBackupRestore({...backup,kind:"history"}); return; }
    const button = event.target.closest("[data-remove-backup]");
    if (!button) return;
    const backup = (currentState.backups || []).find(item => item.id === button.dataset.removeBackup);
    if (!backup || !await window.LiteCPDialogs.confirm(`Permanently remove the local backup for ${backup.domain}?\n\n${backup.path}\n\nThe local archive and history entry will be removed. You can choose whether to remove the remote copy next.`, {title:"Remove backup",confirmText:"Remove backup",danger:true})) return;
    const removeRemote = backup.remotePath ? await window.LiteCPDialogs.confirm("Remove the remote copy too? Choose Cancel to keep the remote copy.", {title:"Remote backup",confirmText:"Remove remote copy",danger:true}) : false;
    button.disabled = true;
    try {
      await api(`/api/backups/item?id=${encodeURIComponent(backup.id)}&remote=${removeRemote}`, {method:"DELETE"});
      currentState = await api("/api/state"); renderAll();
      showToast("Backup removed", "Backup removed as selected.");
    } catch (error) { handleError(error); } finally { button.disabled = false; }
  });

  function fileManagerURL(path, params) {
    const query = new URLSearchParams(params);
    if (currentState?.accessRole === "hosting") query.set("scope", "home");
    const search = query.toString();
    return search ? `${path}?${search}` : path;
  }

  async function loadFiles() {
    const request = ++fileListingRequest;
    const siteId = $("#fileSiteSelect").value;
    if (!siteId) { $("#fileTable").innerHTML = '<div class="empty-state"><p>Add a website before using the file manager.</p></div>'; return; }
    window.LiteCPFileManager?.loading();
    $("#fileTable").innerHTML = '<div class="loading-lines"><i></i><i></i><i></i></div>';
    try {
      let listing;
      if(siteId!=="server-explorer" && /^\.trash(?:\/|$)/.test(currentFilePath)) {
        const base=lastFileListing?.siteId===siteId ? lastFileListing : await api(fileManagerURL("/api/files", {siteId,path:""}));
        const trash=await api(fileManagerURL("/api/files/trash", {siteId}));
        listing={...base,path:'.trash',trash:true,entries:trash.entries.map(item=>({name:item.name,path:'.trash/'+item.id,type:item.type,size:item.size,mode:'—',modified:item.deletedAt,trashId:item.id,originalPath:item.originalPath}))};
      } else listing = await api(fileManagerURL("/api/files", {siteId,path:currentFilePath}));
      if (request !== fileListingRequest || siteId !== $("#fileSiteSelect").value) return;
      currentFilePath = listing.path || "";
      lastFileListing = listing;
      window.LiteCPFeatures?.rememberListing(listing);
      renderFileListing(listing);
    } catch (error) {
      if (request !== fileListingRequest) return;
      if (window.LiteCPFileManager && lastFileListing?.siteId === siteId) {
        currentFilePath = lastFileListing.path || "";
        renderFileListing(lastFileListing); handleError(error);
      } else $("#fileTable").innerHTML = `<div class="empty-state"><p>${escapeHTML(error.message)}</p></div>`;
    }
  }

  function renderFileListing(listing) {
    if (window.LiteCPFileManager) { window.LiteCPFileManager.render(listing); return; }
    const parts = currentFilePath ? currentFilePath.split("/") : [];
    $("#fileBreadcrumb").innerHTML = '<button data-file-path="">public</button>' + parts.map((part, index) => `<button data-file-path="${escapeHTML(parts.slice(0, index + 1).join("/"))}">${escapeHTML(part)}</button>`).join("");
    $("#fileUpButton").disabled = !currentFilePath;
    const entries = window.LiteCPFeatures ? window.LiteCPFeatures.filterFiles(listing.entries || []) : listing.entries || [];
    if (!entries.length) { $("#fileTable").innerHTML = '<div class="empty-state"><p>This directory is empty.</p></div>'; return; }
    $("#fileTable").innerHTML = `<table class="data-table"><thead><tr><th><input class="file-check" type="checkbox" data-file-select-all></th><th>NAME</th><th>SIZE</th><th>PERMISSIONS</th><th>MODIFIED</th><th></th></tr></thead><tbody>${entries.map(entry => {
      const isDirectory = entry.type === "directory";
      const canEdit = entry.type === "file";
      const isZip = canEdit && entry.name.toLowerCase().endsWith(".zip");
      return `<tr><td><input class="file-check" type="checkbox" data-file-select value="${escapeHTML(entry.path)}" aria-label="Select ${escapeHTML(entry.name)}"></td><td><span class="file-entry"><span class="file-type-icon">${isDirectory ? "DIR" : isZip ? "ZIP" : "FILE"}</span><button class="file-name-button ${isDirectory ? "directory" : ""}" data-file-action="${isDirectory ? "open" : "edit"}" data-path="${escapeHTML(entry.path)}">${escapeHTML(entry.name)}</button></span></td><td>${isDirectory ? "—" : formatBytes(entry.size)}</td><td><code>${escapeHTML(entry.mode)}</code></td><td>${formatDateTime(entry.modified)}</td><td><span class="row-actions">${isZip ? `<button class="text-action" data-file-action="extract" data-path="${escapeHTML(entry.path)}">Extract</button>` : ""}${canEdit ? `<button class="text-action" data-file-action="download" data-path="${escapeHTML(entry.path)}">Download</button>` : ""}<button class="text-action" data-file-action="rename" data-path="${escapeHTML(entry.path)}">Rename</button><button class="text-action" data-file-action="chmod" data-path="${escapeHTML(entry.path)}" data-mode="${escapeHTML(entry.mode)}">Mode</button><button class="danger" data-file-action="delete" data-path="${escapeHTML(entry.path)}" aria-label="Delete ${escapeHTML(entry.name)}">${icons.trash}</button></span></td></tr>`;
    }).join("")}</tbody></table>`;
    const selectAll = $("[data-file-select-all]", $("#fileTable"));
    selectAll.addEventListener("change", () => $$('[data-file-select]', $("#fileTable")).forEach(item => { item.checked = selectAll.checked; }));
  }

  function fileUp() {
    const parts = currentFilePath.split("/").filter(Boolean); parts.pop(); currentFilePath = parts.join("/"); loadFiles();
  }

  async function createFolder() {
    const name = await window.LiteCPDialogs.prompt("New folder name:", "new-folder");
    if (!name) return;
    try { await api(fileManagerURL("/api/files/directory"), { method: "POST", body: { siteId: $("#fileSiteSelect").value, path: currentFilePath, name } }); await loadFiles(); showToast("Folder created", name); }
    catch (error) { handleError(error); }
  }

  async function uploadFiles(event) {
    const files = [...event.target.files];
    if (!files.length) return;
    const body = new FormData();
    body.append("siteId", $("#fileSiteSelect").value); body.append("path", currentFilePath);
    files.forEach(file => body.append("files", file, file.name));
    showToast("Upload started", `${files.length} file(s) are being transferred.`, "info");
    try { await api(fileManagerURL("/api/files/upload"), { method: "POST", body }); await loadFiles(); showToast("Upload completed", `${files.length} file(s) uploaded.`); }
    catch (error) { handleError(error); }
    finally { event.target.value = ""; }
  }

  async function archiveSelectedFiles() {
    const paths = $$('[data-file-select]:checked', $("#fileTable")).map(input => input.value);
    if (!paths.length) { showToast("Nothing selected", "Select files or folders to add to a ZIP archive.", "error"); return; }
    const name = await window.LiteCPDialogs.prompt("Archive name:", "archive.zip");
    if (!name) return;
    const destination = currentFilePath ? `${currentFilePath}/${name}` : name;
    try { await api(fileManagerURL("/api/files/archive"), { method: "POST", body: { siteId: $("#fileSiteSelect").value, paths, destination } }); await loadFiles(); showToast("ZIP created", destination); }
    catch (error) { handleError(error); }
  }

  async function handleFileAction(event) {
    const button = event.target.closest("[data-file-action]");
    if (!button) return;
    const action = button.dataset.fileAction;
    const path = button.dataset.path;
    if (action === "open") { currentFilePath = path; loadFiles(); return; }
    if (action === "download") { if (demoMode) showToast("Preview", "Downloads are disabled in demo mode.", "info"); else location.href = fileManagerURL("/api/files/download", {siteId:$("#fileSiteSelect").value,path}); return; }
    if (action === "edit") { openEditor(path); return; }
    try {
      if (action === "extract") {
        if (!await window.LiteCPDialogs.confirm(`Extract ${path} into the current directory? Existing files with matching names will be overwritten.`)) return;
        await api(fileManagerURL("/api/files/extract"), { method: "POST", body: { siteId: $("#fileSiteSelect").value, path, destination: currentFilePath } });
      } else if (action === "rename") {
        const oldName = path.split("/").pop(); const next = await window.LiteCPDialogs.prompt("New name:", oldName); if (!next || next === oldName) return;
        const parent = path.includes("/") ? path.slice(0, path.lastIndexOf("/")) : "";
        await api(fileManagerURL("/api/files/rename"), { method: "POST", body: { siteId: $("#fileSiteSelect").value, path, destination: parent ? `${parent}/${next}` : next } });
      } else if (action === "chmod") {
        const mode = await window.LiteCPDialogs.prompt("Octal permissions (world-writable and special modes are blocked):", button.dataset.mode); if (!mode) return;
        await api(fileManagerURL("/api/files/permissions"), { method: "PUT", body: { siteId: $("#fileSiteSelect").value, path, mode } });
      } else if (action === "delete") {
        if (!await window.LiteCPDialogs.confirm(`Move ${path} to Trash? You can restore it from the Trash view.`)) return;
        await api(fileManagerURL("/api/files"), { method: "DELETE", body: { siteId: $("#fileSiteSelect").value, path } });
      }
      await loadFiles(); showToast("File operation completed", path);
    } catch (error) { handleError(error); }
  }

  async function openEditor(path, options = {}) {
    if (editorSaving) return;
    const request = ++editorRequest, siteId = $("#fileSiteSelect").value;
    try {
      const result = await api(fileManagerURL("/api/files/content", {siteId,path,encoding:options.encoding || "UTF-8"}));
      if (request !== editorRequest || siteId !== $("#fileSiteSelect").value) return;
      editorSiteID = siteId;
      editorEncoding = result.encoding || options.encoding || "UTF-8";
      editorFilePath = path; editorOriginal = result.content; $("#editorTitle").textContent = `Edit ${path.split("/").pop()}`; $("#editorPath").textContent = path; $("#editorContent").value = result.content; $("#editorModal").classList.remove("hidden");
      await window.LiteCPFeatures?.openEditor(path, result.content);
      if (request === editorRequest && siteId === $("#fileSiteSelect").value) await window.LiteCPVisualEditor?.opened(path,result.content,{...options,encoding:editorEncoding});
    } catch (error) { if (request === editorRequest) handleError(error); }
  }

  async function closeEditor() {
    if (editorSaving) return;
    const content = window.LiteCPVisualEditor?.value() ?? window.LiteCPFeatures?.editorValue() ?? $("#editorContent").value;
    if (editorFilePath && content !== editorOriginal && !await window.LiteCPDialogs.confirm("Discard unsaved editor changes?")) return;
    editorRequest++; editorFilePath = ""; editorSiteID = ""; $("#editorModal").classList.add("hidden");
  }

  async function saveEditor(event) {
    event.preventDefault(); if (!editorFilePath || !editorSiteID || editorSaving) return;
    editorSaving = true;
    const saveButtons = $$("#editorModal [data-editor-save]"); saveButtons.forEach(button => { button.disabled = true; button.setAttribute("aria-busy", "true"); if (!button.classList.contains("editor-save")) button.textContent = "Saving..."; });
    try { const content = window.LiteCPVisualEditor?.value() ?? window.LiteCPFeatures?.editorValue() ?? $("#editorContent").value; await api(fileManagerURL("/api/files/content"), { method: "PUT", body: { siteId: editorSiteID, path: editorFilePath, content, encoding:editorEncoding } }); editorOriginal = content; await loadFiles(); showToast("File saved", editorFilePath); }
    catch (error) { handleError(error); }
    finally { editorSaving = false; saveButtons.forEach(button => { button.disabled = false; button.removeAttribute("aria-busy"); if (!button.classList.contains("editor-save")) button.textContent = "Save file"; }); }
  }

  async function createDatabase(event) {
    event.preventDefault();
    const form = event.currentTarget;
    const submit = $('button[type="submit"]', form);
    if (submit.disabled) return;

    const copyButton = form.querySelector("[data-database-create-and-copy]");
    const copyStatus = form.querySelector("[data-database-copy-status]");
    const inlineError = form.querySelector("[data-database-form-error]");
    const data = new FormData(form);
    const copyDetails = copyButton && event.submitter === copyButton;
    submit.disabled = true;
    if (copyButton) copyButton.disabled = true;
    if (copyStatus) copyStatus.textContent = "Creating database…";
    if (inlineError) inlineError.textContent = "";

    let rows, clipboard;
    try {
      const rowsReady = api("/api/databases", {
        method: "POST",
        body: {
          siteId: databaseSiteID,
          name: String(data.get("name")).trim(),
          username: String(data.get("username")).trim(),
          password: data.get("password")
        }
      }).then(result => [
        ["Host", result.host],
        ["Database", result.database.name],
        ["Username", result.database.username],
        ["Password", result.password]
      ]);
      if (copyDetails) clipboard = window.LiteCPPasswordCopy.copyRowsWhenReady(rowsReady);
      rows = await rowsReady;
    } catch (error) {
      if (inlineError) inlineError.textContent = error.message;
      handleError(error);
      return;
    } finally {
      submit.disabled = false;
      if (copyButton) copyButton.disabled = false;
      if (copyStatus) copyStatus.textContent = "";
    }

    form.reset();
    form.dispatchEvent(new Event("database-created"));
    showOneTimeCredentials("Database created", "Save this password now. LiteCP does not store database passwords.", rows);
    clipboard?.then(copied => {
      if (copied) showToast("Database details copied", "The new database details are on your clipboard.");
      else showToast("Database created", "Automatic copy was unavailable. Use Copy credentials in the dialog.", "info");
    });

    try {
      currentState = await api("/api/state");
      renderAll();
      loadDatabaseSizes(true);
    } catch (error) {
      showToast("Database list refresh failed", error.message, "error");
    }
  }

  async function handleDatabaseAction(event) {
    const button = event.target.closest("[data-database-action]"); if (!button) return;
    const database = (currentState.databases || []).find(item => item.id === button.dataset.id); if (!database) return;
    try {
      if (button.dataset.databaseAction === "assign") {
        await assignDatabaseWebsite(database, button);
        return;
      }
      if (button.dataset.databaseAction === "copy-name" || button.dataset.databaseAction === "copy-user") {
        await navigator.clipboard.writeText(button.dataset.databaseAction === "copy-name" ? database.name : database.username);
        showToast("Copied", button.dataset.databaseAction === "copy-name" ? "Database name copied." : "Database username copied.");
        return;
      }
      if (button.dataset.databaseAction === "open") {
        if (demoMode) { showToast("Server required", "phpMyAdmin is available on the installed server.", "info"); return; }
        const target = "litecp_pma_" + Date.now();
        const tab = window.open("about:blank", target);
        if (!tab) { showToast("Tab blocked", "Allow new tabs for LiteCP, then click the database again.", "error"); return; }
        try {
          const form = document.createElement("form");
          form.method = "POST";
          form.action = "/api/phpmyadmin/sign-on.php";
          form.target = target;

          const field = document.createElement("input");
          field.type = "hidden";
          if (currentState.accessRole === "hosting") {
            field.name = "id";
            field.value = database.id;
          } else {
            const result = await api("/api/databases/phpmyadmin", { method: "POST", body: { id: database.id } });
            field.name = "ticket";
            field.value = result.ticket;
          }
          form.append(field);
          document.body.append(form);
          try {
            form.submit();
          } finally {
            form.remove();
          }
          tab.opener = null;
          tab.focus();
        } catch (error) { tab.close(); throw error; }
        return;
      }
      if (button.dataset.databaseAction === "delete") {
        if (!await window.LiteCPDialogs.confirm(`Permanently delete database ${database.name} and user ${database.username}? This cannot be undone.`)) return;
        const result = await api(`/api/databases/${encodeURIComponent(database.id)}`, { method: "DELETE" });
        if (result.warning) showToast("Database removed", result.warning, "warning");
      } else {
        const password = await window.LiteCPFeatures.askPassword(`New password for ${database.username}`, true); if (password === null) return;
        const result = await api("/api/databases/password", { method: "PUT", body: { id: database.id, password } });
        showOneTimeCredentials("Database password reset", "Save the new password and update the application configuration.", [["Database", database.name], ["Username", database.username], ["Password", result.password]]);
      }
      currentState = await api("/api/state"); renderAll();
    } catch (error) { handleError(error); }
  }

  async function assignDatabaseWebsite(database, button) {
    if (currentState.accessRole || button.disabled) return;
    const currentWebsite = database.siteId || "";
    const choices = [{ value: "", label: "Standalone" }];
    const websites = [...(currentState.sites || [])].sort((a, b) => a.domain.localeCompare(b.domain));
    for (const website of websites) choices.push({ value: website.id, label: website.domain });
    const selected = choices.some(choice => choice.value === currentWebsite) ? currentWebsite : "";
    const siteId = await window.LiteCPDialogs.select(
      `Choose which website manages and backs up ${database.name}.`,
      choices, selected, { title: "Assign database", label: "Website", confirmText: "Save assignment" }
    );
    if (siteId === null || siteId === currentWebsite) return;

    button.disabled = true;
    try {
      const result = await api("/api/databases/website", { method: "PUT", body: { id: database.id, siteId } });
      currentState.databases = currentState.databases.map(item => item.id === database.id ? result.database : item);
      try {
        currentState = await api("/api/state");
      } catch (error) {
        showToast("Database list refresh failed", error.message, "error");
      }
      siteDatabaseSizes = {};
      renderAll();
      loadSiteSizes(true);
      showToast("Database assignment saved", result.database.domain ? `Assigned to ${result.database.domain}.` : "The database is now standalone.");
    } finally {
      button.disabled = false;
    }
  }

  async function createFirewallRule(event) {
    if (window.LiteCPFeatures) { await window.LiteCPFeatures.saveFirewall(event); return; }
    event.preventDefault(); const form = event.currentTarget; const data = new FormData(form); const submit = $('button[type="submit"]', form); submit.disabled = true;
    try { await api("/api/firewall", { method: "POST", body: { port: Number(data.get("port")), protocol: data.get("protocol"), source: String(data.get("source")).trim(), label: String(data.get("label")).trim() } }); form.reset(); currentState = await api("/api/state"); renderAll(); showToast("Firewall rule added", "The permanent firewall configuration was reloaded."); }
    catch (error) { handleError(error); }
    finally { submit.disabled = false; }
  }

  async function handleFirewallAction(event) {
    if (window.LiteCPFeatures) { await window.LiteCPFeatures.firewallAction(event); return; }
    const button = event.target.closest("[data-firewall-action]"); if (!button || !await window.LiteCPDialogs.confirm("Remove this custom firewall rule?")) return;
    try { await api(`/api/firewall/${encodeURIComponent(button.dataset.id)}`, { method: "DELETE" }); currentState = await api("/api/state"); renderAll(); showToast("Firewall rule removed", "The permanent firewall configuration was reloaded."); }
    catch (error) { handleError(error); }
  }

  async function createMailDomain(event) {
    event.preventDefault(); const form = event.currentTarget; const data = new FormData(form);
    try { await api("/api/mail/domains", { method: "POST", body: { domain: String(data.get("domain")).trim().toLowerCase() } }); form.reset(); currentState = await api("/api/state"); renderAll(); navigate("email/domains"); showToast("Mail domain added", "Add mailboxes after the required DNS records are configured."); }
    catch (error) { handleError(error); }
  }

  async function createMailbox(event) {
    event.preventDefault(); const form = event.currentTarget; const data = new FormData(form);
    try {
      const domain = String(data.get("domain")).trim().toLowerCase();
      const mailbox = await api("/api/mail/mailboxes", { method: "POST", body: { domain, localPart: String(data.get("localPart")).trim().toLowerCase(), password: data.get("password"), quotaMb: Number(data.get("quotaMb")) } }); form.reset(); form.dispatchEvent(new CustomEvent("mailbox-created", {bubbles:true,detail:mailbox})); currentState = await api("/api/state"); renderAll(); showToast("Mailbox created", "The address is ready for authenticated SMTP and IMAP."); }
    catch (error) { handleError(error); }
  }

  async function createMailAlias(event) {
    event.preventDefault(); const form = event.currentTarget; const data = new FormData(form);
    const source = String(data.get("source")).trim().toLowerCase();
    try {
      await api("/api/mail/aliases", { method: "POST", body: { source, destination: String(data.get("destination")).trim() } });
      form.reset(); currentState = await api("/api/state"); renderAll();
      showToast("Alias created", source.startsWith("*@") ? "Only mail for unmatched addresses will be forwarded." : "Incoming messages will be forwarded to the destination.");
    }
    catch (error) { handleError(error); }
  }

  async function handleMailAction(event) {
    const button = event.target.closest("[data-mail-action]"); if (!button) return;
    const action = button.dataset.mailAction;
    try {
      if (action === "mailbox-password") {
        const password = await window.LiteCPFeatures.askPassword("New mailbox password", true); if (!password) return;
        await api("/api/mail/mailboxes/password", { method: "PUT", body: { id: button.dataset.id, password } }); showToast("Mailbox password reset", "Update the email client with the new password.");
      } else {
        const warning = action === "domain-delete" ? "Removing a mail domain disables all of its mailboxes and aliases. Stored Maildir messages are kept. Continue?" : action === "mailbox-delete" ? "Disable this mailbox login? Stored Maildir messages are kept." : "Remove this forwarding alias?";
        if (!await window.LiteCPDialogs.confirm(warning)) return;
        const endpoint = action === "domain-delete" ? "domains" : action === "mailbox-delete" ? "mailboxes" : "aliases";
        await api(`/api/mail/${endpoint}/${encodeURIComponent(button.dataset.id)}`, { method: "DELETE" });
      }
      currentState = await api("/api/state"); renderAll();
    } catch (error) { handleError(error); }
  }

  async function testAdminEmail() {
    const button = $("#testAdminEmail");
    const field = $("#settingsEmail");
    const status = $("#adminEmailTestStatus");
    if (button.disabled) return;
    const emailTo = field.value.trim();
    if (!emailTo || !field.reportValidity()) {
      status.textContent = "Enter a valid administrator email address to test.";
      field.focus();
      return;
    }
    if (demoMode) {
      status.textContent = "Live mail delivery is unavailable in demo mode.";
      return;
    }
    button.disabled = true;
    status.textContent = "Sending test email...";
    try {
      await api("/api/operations", { method: "POST", body: { action: "test-admin-email", settings: { emailTo } } });
      status.textContent = "Mail service accepted the test email for " + emailTo + ". Check your inbox and spam folder.";
    } catch (error) {
      status.textContent = "Test email failed. " + error.message;
    } finally {
      button.disabled = false;
    }
  }

  async function saveSettings(event) {
    event.preventDefault();
    const form=event.currentTarget;
    const submit = $('button[type="submit"]', form);
    submit.disabled = true;
    try {
      const saved=currentState.settings, part=event.currentTarget.dataset.settingsPart;
      const body = {email:saved.email||"",timezone:saved.timezone||"UTC",backupRetention:saved.backupRetention||14};
      if(part==="email")body.email=$("#settingsEmail").value.trim();
      else if(part==="timezone")body.timezone=$("#settingsTimezone").value;
      else if(part==="backups")body.backupRetention=Number($("#settingsRetention").value);
      else throw new Error("Choose a settings section before saving.");
      await api("/api/settings", { method: "PUT", body });
      delete form.dataset.dirty;
      currentState.settings = { ...currentState.settings, ...body };
      renderAll();
      showToast("Preferences saved", "Your LiteCP defaults were updated.");
    } catch (error) { handleError(error); }
    finally { submit.disabled = false; }
  }

  async function loadPasswordSecondFactor() {
    const field = $("#passwordSecondFactor");
    const input = $("input", field);
    field.classList.add("hidden");
    input.disabled = true;
    input.required = false;
    input.value = "";
    try {
      const { enabled } = await api("/api/security/two-factor");
      if (enabled === true) {
        field.classList.remove("hidden");
        input.disabled = false;
        input.required = true;
      }
    } catch (error) { handleError(error); }
  }

  async function changePassword(event) {
    event.preventDefault();
    const form = event.currentTarget;
    const data = new FormData(form);
    if (data.get("next") !== data.get("confirm")) { showToast("Passwords do not match", "Re-enter the new password in both fields.", "error"); return; }
    const submit = $('button[type="submit"]', form);
    submit.disabled = true;
    try {
      await api("/api/password", { method: "PUT", body: { current: data.get("current"), next: data.get("next"), code: data.get("code") || "" } });
      form.reset();
      currentState = null;
      showLogin();
      showToast("Password updated", "All administrator sessions were signed out. Sign in with the new password.");
    } catch (error) { handleError(error); }
    finally { submit.disabled = false; }
  }

  async function loadLogs() {
    const request = ++logRequest;
    const target = $("#logTarget").value;
    const viewer = $("#logViewer code");
    const status = $("#logStatus");
    displayedLogs = null;
    $("#copyLogs").disabled = $("#downloadLogs").disabled = true;
    status.textContent = "Loading…";
    viewer.textContent = "Loading log entries…";
    try {
      const result = await api(`/api/logs?target=${encodeURIComponent(target)}`);
      if (request !== logRequest) return;
      displayedLogs = {target, text: result.lines.join("\n")};
      $("#copyLogs").disabled = $("#downloadLogs").disabled = !result.lines.length;
      if (target === "installation" && result.lines.length) {
        viewer.textContent = "";
        result.lines.forEach((line, index) => {
          if (index > 0) viewer.append("\n");
          if (line.startsWith("[ERROR] ")) {
            const entry = document.createElement("span");
            entry.className = "installation-log-error";
            entry.textContent = line;
            viewer.append(entry);
          } else {
            viewer.append(line);
          }
        });
      } else {
        const emptyMessage = target === "installation" ? "No installation log has been recorded on this server." : "No recent entries for this source.";
        viewer.textContent = displayedLogs.text || emptyMessage;
      }
      status.textContent = `Up to 100 entries · Updated ${new Date().toLocaleTimeString()} · Refreshes every 30 seconds`;
    } catch (error) {
      if (request !== logRequest) return;
      viewer.textContent = `Could not load logs: ${error.message}`;
      status.textContent = "Refresh failed · Retry with Refresh";
    }
  }

  async function copyLogs() {
    if (!displayedLogs?.text) return;
    try {
      await navigator.clipboard.writeText(displayedLogs.text);
      showToast("Copied", "Displayed log entries copied to your clipboard.");
    } catch (error) {
      showToast("Copy failed", "Clipboard access is unavailable. Use Download instead.", "error");
    }
  }

  function downloadLogs() {
    if (!displayedLogs?.text) return;
    const url = URL.createObjectURL(new Blob([displayedLogs.text + "\n"], {type: "text/plain;charset=utf-8"}));
    const link = document.createElement("a");
    link.href = url;
    link.download = `litecp-${displayedLogs.target}-${new Date().toISOString().replace(/[:.]/g, "-")}.log`;
    document.body.append(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  function toggleSidebar() { $("#sidebar").classList.toggle("open"); $("#sidebarScrim").classList.toggle("visible"); }
  function closeSidebar() { $("#sidebar").classList.remove("open"); $("#sidebarScrim").classList.remove("visible"); }
  function togglePassword(button) { const input = $(`#${button.dataset.passwordToggle}`); input.type = input.type === "password" ? "text" : "password"; }
  function setGreeting() { const hour = new Date().getHours(); $("#greetingTime").textContent = hour < 12 ? "morning" : hour < 18 ? "afternoon" : "evening"; }

  function showToast(title, message, type = "success") {
    if (type === "success" && /^(cannot\b|.*\bfailed\b|error\b)/i.test(title)) type = "error";
    const toast = document.createElement("div");
    toast.className = `toast ${type === "progress" ? "info" : type}`;
    const strong = document.createElement("strong");
    const span = document.createElement("span");
    strong.textContent = title;
    span.textContent = message;
    toast.append(strong, span);
    $("#toastRegion").append(toast);
    if (type === "progress") {
      const bar = document.createElement("progress");
      bar.setAttribute("aria-label", title);
      bar.style.width = "100%";
      bar.style.accentColor = "#60a5fa";
      toast.append(bar);
    } else if (type === "error") {
      toast.setAttribute("role", "alert");
      const close = document.createElement("button");
      close.type = "button";
      close.className = "toast-close";
      close.setAttribute("aria-label", "Close failed notification");
      close.textContent = "\u00d7";
      close.addEventListener("click", () => toast.remove());
      toast.append(close);
    } else {
      setTimeout(() => toast.remove(), 4200);
    }
    return toast;
  }

  function handleError(error) {
    if (error.status === 401) { showLogin(); return; }
    showToast("Action failed", error.message || "The server could not complete that action.", "error");
  }

  function compatiblePHPVersions(appType, appVersion = "") {
    if (appType === "wordpress") return ["7.4", "8.1", "8.2", "8.3", "8.4", "8.5"];
    if (appType === "regular") return ["7.3", "7.4", "8.1", "8.2", "8.3", "8.4", "8.5"];
    return appVersion === "9.0" ? ["8.2", "8.3"] : ["7.3", "7.4", "8.1", "8.2", "8.3"];
  }

  function applicationLabel(appType) { return appType === "wordpress" ? "WordPress" : appType === "regular" ? "Regular Website" : "WHMCS"; }

  function clearSiteActionBackgrounds() {
    $$("#sitesTable .row-actions button").forEach(button => {
      button.style.setProperty("background-color", "transparent", "important");
      button.style.setProperty("background-image", "none", "important");
      button.style.setProperty("border-color", "transparent", "important");
      button.style.setProperty("box-shadow", "none", "important");
    });
  }

  function renderWebsiteRuntimeActions(site) {
    if(site.appType!=="regular")return "";
    const labels={node:"Node.js",python:"Python",ruby:"Ruby"},enabled=currentState?.settings?.applicationHosting||{};
    return Object.keys(labels).filter(key=>enabled[key]).map(key=>`<button type="button" data-site-runtime="${key}" data-runtime-site="${escapeHTML(site.id)}" title="Select ${labels[key]} version" aria-label="${labels[key]} version for ${escapeHTML(site.domain)}"><img src="assets/sidebar/runtime-${key}.svg?v=3.7.2" width="28" height="28" alt=""><span class="site-action-label">${labels[key]}</span></button>`).join("");
  }
  function canConvertWebsiteToWHMCS(site) {
    return currentState && !currentState.accessRole && site.appType === "regular" && !site.application;
  }

  function renderApplicationLogo(site) {
    const runtimeNames = {node: "Node.js", python: "Python", ruby: "Ruby"};
    const runtime = site.application;
    if (runtime?.enabled && Object.prototype.hasOwnProperty.call(runtimeNames, runtime.language)) {
      const name = runtimeNames[runtime.language];
      const detail = runtime.version ? `${name} ${runtime.version}` : name;
      return `<span class="application-logo application-logo-${runtime.language}" title="${escapeHTML(detail)}"><img src="assets/sidebar/runtime-${runtime.language}.svg?v=3.7.2" alt="${name} logo"></span>`;
    }
    const type = site.appType === "wordpress" ? "wordpress" : site.appType === "whmcs" ? "whmcs" : "php";
    const name = type === "wordpress" ? "WordPress" : type === "whmcs" ? "WHMCS" : "PHP";
    const detail = site.appVersion ? `${name} ${site.appVersion}` : name;
    const logoSource = type === "wordpress" ? "logo-wordpress.png?v=provided-1" : `logo-${type}.svg${type === "whmcs" ? "?v=dark-panel-1" : ""}`;
    if (canConvertWebsiteToWHMCS(site)) {
      const label = escapeHTML(`Convert ${site.domain} to WHMCS`);
      return `<button type="button" class="website-application-convert" data-site-action="convert-whmcs"
        data-id="${escapeHTML(site.id)}" title="${label}" aria-label="${label}" aria-haspopup="dialog">
        <span class="application-logo application-logo-php"><img src="${logoSource}" alt=""></span>
      </button>`;
    }
    return `<span class="application-logo application-logo-${type}" title="${escapeHTML(detail)}"><img src="${logoSource}" alt="${escapeHTML(name)} logo"></span>`;
  }

  function renderSSLStatusIcon(site) {
    const state = site.ssl ? "active" : "inactive";
    const label = site.ssl ? "SSL active" : "SSL not active";
    const source = site.ssl ? "assets/ssl-active.png?v=1" : "assets/ssl-inactive.png?v=1";
    return `<span class="domain-favicon ssl-status-icon ${state}" role="img" aria-label="${label}" title="${label}"><img src="${source}" alt="" aria-hidden="true"></span>`;
  }

  function escapeHTML(value) { return String(value ?? "").replace(/[&<>'"]/g, character => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", "'": "&#39;", '"': "&quot;" })[character]); }
  function titleCase(value) { return String(value || "admin").replace(/(^|[-_\s])\w/g, match => match.toUpperCase()).replace(/[-_]/g, " "); }
  function formatBytes(bytes) { const value = Number(bytes) || 0; if (!value) return "0 B"; const units = ["B", "KB", "MB", "GB", "TB"]; const index = Math.min(Math.floor(Math.log(value) / Math.log(1024)), units.length - 1); return `${(value / 1024 ** index).toFixed(index > 2 ? 1 : 0)} ${units[index]}`; }
  function formatUptime(seconds) { const days = Math.floor(seconds / 86400); const hours = Math.floor((seconds % 86400) / 3600); return days ? `${days}d ${hours}h` : `${hours}h ${Math.floor((seconds % 3600) / 60)}m`; }
  function displayTimezone() { return currentState?.settings?.timezone || "UTC"; }
  function formatDate(value) { return new Intl.DateTimeFormat(undefined, { timeZone: displayTimezone(), month: "short", day: "numeric", year: "numeric" }).format(new Date(value)); }
  function formatDateTime(value, { year } = {}) { return new Intl.DateTimeFormat(undefined, { timeZone: displayTimezone(), year, month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", timeZoneName: "short" }).format(new Date(value)); }
  function relativeTime(value) {
    const timestamp=new Date(value).getTime();if(!Number.isFinite(timestamp))return "Time unavailable";
    const seconds=Math.max(0,Math.floor((Date.now()-timestamp)/1000));
    if(seconds<60)return "Just now";
    const unit=seconds<3600?"minute":seconds<86400?"hour":"day";
    const count=Math.floor(seconds/(unit==="minute"?60:unit==="hour"?3600:86400));
    return `${count} ${unit}${count===1?"":"s"} ago`;
  }
  function activityTimestamp(value) {
    const timestamp=new Date(value).getTime();if(!Number.isFinite(timestamp))return "Time unavailable";
    return `<time datetime="${escapeHTML(new Date(timestamp).toISOString())}">${escapeHTML(formatDateTime(value))}</time><small data-activity-relative="${timestamp}">${escapeHTML(relativeTime(value))}</small>`;
  }
  setInterval(()=>{for(const node of document.querySelectorAll('[data-activity-relative]'))node.textContent=relativeTime(Number(node.dataset.activityRelative));},30000);

  window.LiteCP = { api, escapeHTML, showToast, handleError, navigate, renderAll, loadFiles, renderFileListing, openEditor, fileManagerURL,
    hostingTools: Object.create(null),
    goToFilePath: path => { currentFilePath = path; return loadFiles(); },
    state: () => currentState, path: () => currentFilePath, demo: demoMode,
    refresh: async () => { currentState = await api("/api/state"); renderAll(); },
    refreshMetrics: async () => {
      if (!currentState || currentState.accessRole === "hosting") return null;
      const stateBefore = currentState;
      const result = await api("/api/overview/metrics");
      if (currentState !== stateBefore) return null;
      if (!result.system || !Array.isArray(result.system.services)) throw new Error("Metrics are unavailable.");
      Object.assign(currentState.system, result.system);
      renderMetrics();
      renderServices(true);
      return result;
    },
    showOneTimeCredentials, formatBytes, formatDateTime, activityTimestamp };
  initialize();
})();
