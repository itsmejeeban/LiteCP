# LiteCP by Hostingtom

LiteCP is a self-hosted control panel for WHMCS, WordPress, and PHP/HTML websites. Manage websites, databases, mail, and backups from one panel on Ubuntu or AlmaLinux. [Stable releases and release notes](https://github.com/itsmejeeban/LiteCP/releases/latest)

- Run multiple PHP-FPM versions and choose the runtime and PHP settings for each site.
- Manage files, DNS, TLS certificates, cron jobs, databases, email, and FTPS accounts.
- Schedule website backups and system snapshots, use remote storage, and migrate sites from LiteCP, cPanel, or Plesk.
- Manage services, firewall rules, logs, and security settings with administrator two-factor authentication.

## Supported systems

Use a fresh VPS running Ubuntu 22.04 or 24.04, or AlmaLinux 8, 9, or 10. Fresh installations require at least 900 MiB of usable RAM and 8 GiB of free disk space. Allow extra capacity for your websites, databases, and backups. [Installation requirements and options](docs/installation.md#requirements)

## Install

Run as root over SSH on the fresh server.

```bash
cd /root
curl -fL https://raw.githubusercontent.com/itsmejeeban/LiteCP/main/scripts/bootstrap-install.sh -o litecp-latest.sh && bash litecp-latest.sh
```

Open `https://SERVER_IP:4321` with the administrator credentials printed at the end of installation. Verify the initial certificate before signing in. [First sign-in and troubleshooting](docs/installation.md#first-sign-in)

## Update

On an existing server, open **Settings → Update**, select **Check for updates**, and then select **Update LiteCP**. The panel restarts during the update. [Update status, restore points, and recovery](docs/administration.md#update-litecp)

## Documentation

| Task | Guide |
| --- | --- |
| Set up a website, hosting account, or email | [Administrator guide](docs/administration.md) |
| Configure or run a website backup | [Website backups and restore](docs/backup-restore.md) |
| Back up or recover an entire LiteCP installation | [System snapshots](docs/system-snapshot.md) |
| Move a website from another server | [Live website migration](docs/live-migration.md) |
| Troubleshoot the panel or recover administrator access | [Panel recovery](docs/administration.md#recover-panel-access) |
| Browse all guides | [Documentation index](docs/README.md) |
| Develop and prepare releases | [Maintainer guide](docs/release-checklist.md) |
| Find past QA reports and screenshots | [Documentation archive](docs/archive/README.md) |
