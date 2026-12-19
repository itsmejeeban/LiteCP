# Administrator guide

## First website

1. Point the domain’s A record and any applicable AAAA record to the server.
2. Open **Websites → Add website**. Choose the site type and a PHP version supported by your application.
3. If you create a database, save its password when LiteCP displays it.
4. Deploy the application into the site’s document root. The default is `/home/litecp/<domain>/public_html`. For WHMCS, upload your licensed distribution and follow its installer. For WordPress, use the panel’s install option or your own WordPress package.
5. Issue the site’s TLS certificate after DNS resolves to the server.
6. If the application uses a managed cron, open **Cron jobs** to review the schedule. Run the job when you are ready for the application to process scheduled work.

Check runtime compatibility before upgrading WHMCS or WordPress. LiteCP uses Nginx, so review the application’s web-server support as well. [WHMCS requirements](https://docs.whmcs.com/8-13/installation-guide/system-requirements/) · [WordPress requirements](https://wordpress.org/about/requirements/)

## Hosting accounts

Open **Websites → Hosting accounts** to create a separate login for a managed domain. The customer signs in at the same panel URL and uses **My hosting** for the assigned site. Save the generated password and share it privately. LiteCP can revoke the customer’s sessions when you reset the password, disable the login, or remove the account.

Hosting accounts require a managed website with an isolated runtime and a panel hostname separate from the site. After changing the assigned domain, disable and re-enable the account to recheck the site before the customer signs in. [Website resource limits](website-resource-limits.md) · [Application hosting prerequisites](application-hosting.md)

## Email hosting

Add a mail domain, create mailboxes and aliases, and use the full mailbox address as the username. Clients use SMTP submission on TCP 465 or 587 and IMAPS on TCP 993.

Set a public mail hostname with a matching trusted certificate. Publish its address records, the hosted domain’s MX records, and the SPF, DKIM, and DMARC records shown in LiteCP. Confirm outbound TCP 25 and reverse DNS with your provider. [Webmail setup](webmail.md)

## Update LiteCP

Open **Settings → Update**, choose **Check for updates**, then select **Update LiteCP**. Give the panel time to restart. When it returns, confirm the installed version. The **Restore Points** list shows panel recovery copies and your retention setting. Use **Restore** on the desired point and review the confirmation before proceeding. Use a [system snapshot](system-snapshot.md) for whole-server LiteCP data recovery.

If an update fails, connect over SSH and inspect the update service log.

```bash
sudo journalctl -u litecp-panel-update.service -n 80 --no-pager
```

**System Update** handles operating system packages. Those packages can restart services during their own upgrades. For a private repository, configure [GitHub read access for panel updates](private-updates.md).

## Recover panel access

Open **Settings → Repair Panel** and run **Check only** to diagnose the panel and its required services. If the panel is unreachable, run the following over SSH or from the provider console.

```bash
sudo /usr/local/bin/litecp doctor --check
```

To start inactive required or enabled services, use `sudo /usr/local/bin/litecp doctor --repair`. For a forgotten administrator password, run `sudo /usr/local/bin/litecp reset-admin-password` and enter the new password at the prompt. The reset briefly restarts the panel and revokes panel sessions. If two-factor authentication is enabled, sign in with the authenticator or an unused recovery code after resetting the password. [Administrator two-factor recovery](administrator-2fa-recovery.md)

To change the panel port, open **Security → Panel Port**, allow the new port in your provider firewall, then open the new URL and confirm the change before the deadline shown in LiteCP. Keep your current session open until the new URL works.

## Data locations

| Content | Default location |
| --- | --- |
| Panel state and encryption key | `/var/lib/litecp/config.json` and `/var/lib/litecp/secret.key` |
| Website homes | `/home/litecp/<domain>` |
| Nginx site configuration | `/etc/nginx/sites-available/` on Ubuntu or `/etc/nginx/conf.d/` on AlmaLinux |
| Managed cron | `/etc/cron.d/litecp-*` |
| System snapshots | `/var/backups/litecp/system-snapshots/` |
| Mail configuration and Maildirs | `/etc/litecp/mail` and `/var/vmail` |

The network-facing panel service runs as `litecp-web`. A local privileged broker runs as root and performs approved host operations. [Privilege separation](privilege-separation.md)
