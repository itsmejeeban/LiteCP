# System Snapshot

Backups -> System Snapshot creates a single ZIP containing LiteCP settings and administrator credentials, website home directories (including private files and website backups), managed MySQL databases and user grants, mail messages/accounts/aliases/DKIM, FTP state, cron definitions, TLS certificates, webmail settings and managed service configuration. Application container images are included when configured.

This is an application-data snapshot, not a disk image. Install the same OS major version/architecture and a compatible LiteCP/MySQL version first. Install the source PHP runtimes and optional mail, FTPS, WAF and container services before restoring. The archive does not install operating-system packages, copy SSH access, or replace the destination MySQL root account. Network addressing and firewall access are retained; point domain DNS at the destination after verification.

Click **Create system snapshot** to capture a live backup. Nginx, PHP, application containers, mail, FTP, and cron keep running. Managed MySQL databases use a consistent InnoDB transaction, and Roundcube uses SQLite's online backup. Schedule MySQL schema changes separately from the snapshot.

Files and database contents are captured while applications continue to write, so they can represent different moments. LiteCP retries files that change while they are read and fails the capture if they keep changing. Managed web logs can include the prefix present when the file was opened. The final ZIP appears only after capture succeeds. Download it and keep it private because it includes credentials and private keys.

Restore: upload the ZIP or place it in `/var/backups/litecp/system-snapshots/`, click **Refresh files**, then **Inspect & restore**. Validation checks the archive layout, checksums, links, platform and available space. Type `RESTORE ENTIRE LITECP` to authorize replacement. The source administrator password and two-factor configuration replace the destination's settings, so keep source login credentials available.

A recovery ZIP and previous data are retained in the snapshot directory before overwrite. On failure, the restore attempts to put destination files and database data back; failed restored files are preserved separately. Read operation status in the panel and `journalctl -u litecp-system-snapshot`. Never expose the snapshot directory through a website. Existing browser trust and webmail sessions are not restored.

Dedicated website-storage mounts stay mounted during restoration: their contents are retained and replaced individually. The live backing image is excluded from snapshots. SELinux contexts are reapplied from the destination policy before runtime reconciliation. Resumed application container monitors survive completion of the snapshot job.

Managed database schemas, rows, local database users and grants are restored together. Mailbox password hashes, quotas and Maildir messages are restored with mail domains and aliases. Optional OpenDKIM and Rspamd services are resumed only when installed; they are not prerequisites for restoring an otherwise supported Postfix/Dovecot mailbox.

Portable backups reject external symlinks and special files. They include registered databases and data under LiteCP's managed roots. Data on third-party services needs its own backup.

New snapshots omit the optional installer's timestamped `/var/backups/litecp/feature-install-*` recovery folders. LiteCP keeps these folders on the server for installer rollback. During restore, it preserves an existing recovery folder if an older ZIP contains a folder with the same name. The source copy remains available in that ZIP.


## Remote storage and automatic snapshots

Choose **Remote storage + local copy** or **Remote storage only** in **Save snapshot to**. On first use, choose a saved backup destination and click **Use for snapshots**, or save a separate destination under **Snapshot remote storage**. LiteCP copies saved settings into the snapshot configuration and adds a `litecp-system-snapshots` subfolder under the saved remote path. Website backup destinations stay intact. SFTP uses the saved host-key fingerprint. FTP does not encrypt transport.

Choose hourly, daily, weekly, monthly, or a custom five-field cron schedule. Schedules use the panel time zone, run while LiteCP is running, and do not replay missed times after downtime. The last scheduled minute is persisted before starting to prevent duplicate starts. Creation uses the existing detached systemd snapshot job; pending remote uploads are persisted and processed in the background across browser navigation and panel restarts. Upload failures keep the local ZIP and display an error. Local snapshots are retained; no automatic pruning was added.

Refresh files lists local ZIPs and scans the separately configured remote folder. Scan remote storage can repeat discovery, including ZIPs created on another LiteCP server. Retrieve & restore downloads a remote ZIP to a unique local filename and validates it; use its local Inspect & restore action and the explicit whole-server replacement confirmation. Matching operating system and services are still required. Remote ZIP filenames alone do not establish that an archive is valid or trustworthy. Existing local snapshots are never overwritten by a remote retrieval.

Snapshots retain the destination configuration but clear pending upload state and disable automatic snapshot scheduling in the captured configuration. After restoring on another server, review the destination and explicitly re-enable its schedule to avoid two servers writing to the same destination unintentionally.
