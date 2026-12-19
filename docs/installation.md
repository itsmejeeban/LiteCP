# Install LiteCP

## Requirements

- Fresh Ubuntu 22.04 or 24.04, or AlmaLinux 8, 9, or 10 on x86_64 or aarch64.
- At least 900 MiB usable RAM and 8 GiB free on the filesystem that backs `/var/lib/litecp`. With `LITECP_WEBSITE_STORAGE_GIB`, allow the configured size plus 6 GiB. Plan separate capacity for hosted data and backups.
- Root SSH access and access to your provider’s firewall or console. Allow TCP 80 and 443 for hosted websites and 4321 for the panel from your administration network. Fresh installs configure SSH on port 369. Check [changing and verifying the SSH port](ssh-port.md) before closing your current session.

LiteCP selects the Low Memory profile for servers with up to 2 GiB of physical RAM. Allow at least 4 GB RAM for the full hosting feature set and more headroom for mail, antivirus, and application containers. [Memory profiles](memory-profiles.md)

The installer uses Ubuntu’s MySQL packages on Ubuntu and Oracle’s MySQL 8.4 repository on AlmaLinux. PHP availability varies by OS and packages. The website runtime selector lists installed versions. See [PHP extensions](php-extensions.md) for runtime-specific details and verify your application’s PHP requirements before switching versions.

## Run the installer

Run the public [installer command](../README.md#install) in a root SSH session. If `curl` is missing, install it with `dnf install -y curl` on AlmaLinux or `apt-get update && apt-get install -y curl` on Ubuntu.

The launcher downloads LiteCP from GitHub, extracts it under a new `/opt/litecp-install.*` directory, and starts the installer. You can set `LITECP_KEEP_SYSTEM_RESOLVERS=1` when running the launcher to keep working DNS settings. [Resolver configuration](resolver-enforcement.md)

From a complete source checkout, you can set install options when invoking the installer directly.

```bash
sudo LITECP_ADMIN_USERNAME=admin \
  LITECP_MAIL_HOSTNAME=mail.example.com \
  bash scripts/install.sh
```

Set `LITECP_INSTALL_ANTIVIRUS=0` for a minimal installation without ClamAV. For installation without a GitHub connection, put the matching `LiteCP-<version>-source.tar.gz` and its `.sha256` file next to the launcher. Use a complete, verified source archive. [Packaging checks](release-checklist.md#source-archives)

## First sign-in

Open `https://SERVER_IP:4321`. Verify the self-signed certificate fingerprint through SSH before accepting it. Save the generated administrator password when the installer displays it. Record it in a password manager and set up [administrator two-factor authentication](administrator-2fa-recovery.md).

For installation failures, use the last stage and exit status printed in SSH. LiteCP records installer events in `/var/log/litecp-install.log`. The panel’s **Logs** page also offers an installation log on supported versions. If the install completes but the panel is unreachable, check the provider firewall and use [panel recovery](administration.md#recover-panel-access).
