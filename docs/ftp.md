# Website FTP accounts

Use the FTP accounts button beside a website to create a login, edit its password, or remove it after confirmation. Administrator-created logins are confined to the assigned website's home. Logins made through a hosting account are confined to its public document root. Each login uses the site's runtime UID and GID. Usernames are globally unique and cannot be renamed.

The hosting account's **FTP** page shows usernames and connection details for its assigned website. Administrator-managed logins are read-only in this view, and hosting users can manage logins confined to their public document root. LiteCP shows the password once when the login is created.

Run `bash scripts/install-ftp.sh` as root on an existing LiteCP installation. It installs Pure-FTPd and a dedicated `litecp-ftps` service with virtual-user authentication only. It requires explicit FTPS on port 21, encrypted data channels, and passive ports 50000–50049. Allow those TCP ports in the provider firewall as well as the server firewall. Plain FTP and anonymous login are disabled.

The installer initially inherits the panel bootstrap certificate. Once trusted hostname SSL is installed in Settings → Server hostname, LiteCP synchronizes the hostname certificate and its full chain to the managed FTPS listener. Renewal also refreshes the FTPS bundle. Connect using that DNS hostname on port 21. For a separate FTP hostname, configure its own trusted private key and full chain in the root-only `/var/lib/litecp/ftp/tls.pem` file and restart `litecp-ftps`. LiteCP preserves custom bundles.

The **Install All Services SSL** action checks panel HTTPS, explicit FTPS, SMTP, and encrypted mail listeners locally without logging in. It installs the matching panel certificate for supported LiteCP-managed services that need it. A separately configured public mail hostname needs a certificate that covers that name.

Account metadata and password hashes are stored under `/var/lib/litecp/ftp` with root-only permissions. Plaintext passwords are not stored. Root-only transaction snapshots are retained for recovery; their removal is administrator-managed. Removing an account removes authentication and metadata, preserving all website files. Already authenticated connections may remain active until they disconnect.

The API validates account membership against the selected website and serializes mutations through the panel's existing mutation lock. Per-account connections are limited to three. Websites must have an isolated runtime UID/GID of at least 1000. FTP access permits changing website files, including executable PHP, within that site's permissions.

Validation: isolated virtual-account create/password-change/remove tests, chroot path checks, plaintext password checks, cross-site account rejection, and panel authentication tests. These do not substitute for an external FTP-client connectivity test or cloud firewall verification.
