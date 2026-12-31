# System Snapshot

Administrators open **System Snapshot** from the sidebar and choose **Create system snapshot**, **Restore system snapshot**, **Add Remote Destination**, **Remote Destinations**, **Snapshot Schedule** or **Snapshot History**. Website backups remain under **Backups**.

Each system snapshot creates a single ZIP containing LiteCP settings and administrator credentials, website home directories (including private files and website backups), managed MySQL databases and user grants, mail messages/accounts/aliases/DKIM, FTP state, cron definitions, TLS certificates, webmail settings and managed service configuration. Application container images are included when configured.

This is an application-data snapshot, not a disk image. Install the same OS major version/architecture and a compatible LiteCP/MySQL version first. Install the source PHP runtimes and optional mail, FTPS, WAF and container services before restoring. The archive does not install operating-system packages, copy SSH access, or replace the destination MySQL root account. Network addressing and firewall access are retained; point domain DNS at the destination after verification.

Click **Create system snapshot** to capture a live backup. Nginx, PHP, application containers, mail, FTP, and cron keep running. Managed MySQL databases use a consistent InnoDB transaction, and Roundcube uses SQLite's online backup. Schedule MySQL schema changes separately from the snapshot.

New local and remote ZIP names identify the source server, for example `litecp-system-20261231-171643-host-panel.example.com-ip-192.0.2.10.zip`. The timestamp is in UTC. Scheduled snapshots add `-auto-` and a unique ID before `.zip`. LiteCP uses the server hostname and primary interface IP, which may be private behind NAT. IPv6 colons appear as underscores. An unavailable hostname or IP appears as `unknown-host` or `unknown`. Older ZIP names still work without renaming.

Files and database contents are captured while applications continue to write, so they can represent different moments. LiteCP retries files that change while they are read and fails the capture if they keep changing. Managed web logs can include the prefix present when the file was opened. The final ZIP appears only after capture succeeds. Download it and keep it private because it includes credentials and private keys.

Under **Restore system snapshot**, upload the ZIP or place it in `/var/backups/litecp/system-snapshots/`, click **Refresh files**, then **Inspect & restore**. Validation checks the archive layout, checksums, links, platform and available space. Type `RESTORE ENTIRE LITECP` to authorize replacement. The source administrator password and two-factor configuration replace the destination's settings, so keep source login credentials available.

A recovery ZIP and previous data are retained in the snapshot directory before overwrite. On failure, the restore attempts to put destination files and database data back; failed restored files are preserved separately. Read operation status in the panel and `journalctl -u litecp-system-snapshot`. Never expose the snapshot directory through a website. Existing browser trust and webmail sessions are not restored.

Dedicated website-storage mounts stay mounted during restoration: their contents are retained and replaced individually. The live backing image is excluded from snapshots. SELinux contexts are reapplied from the destination policy before runtime reconciliation. Resumed application container monitors survive completion of the snapshot job.

Managed database schemas, rows, local database users and grants are restored together. Mailbox password hashes, quotas and Maildir messages are restored with mail domains and aliases. Optional OpenDKIM and Rspamd services are resumed only when installed; they are not prerequisites for restoring an otherwise supported Postfix/Dovecot mailbox.

Portable backups reject external symlinks and special files. They include registered databases and data under LiteCP's managed roots. Data on third-party services needs its own backup.

New snapshots omit the optional installer's timestamped `/var/backups/litecp/feature-install-*` recovery folders. LiteCP keeps these folders on the server for installer rollback. During restore, it preserves an existing recovery folder if an older ZIP contains a folder with the same name. The source copy remains available in that ZIP.


## Snapshot History

Open **System Snapshot → Snapshot History** to see the active creation job and the latest 200 finished attempts, newest first. Filter by manual or scheduled runs and by status. The table shows the start time, ZIP name and size when available, requested storage, and result. A warning can mean that the ZIP was saved but cleanup or retention needs attention. After a failed transfer, check for the local ZIP before retrying.

Tracking starts with this update. History records what happened at the time of creation. Deleting or rotating a ZIP does not delete its history row. To see the files available now, including older ZIPs, go to **Restore system snapshot**. Background job status can take up to 30 seconds to update after capture.

## Remote storage and automatic snapshots

Open **System Snapshot → Create system snapshot**. Use **Save snapshot to** for one manual run. For a recurring job, open **System Snapshot → Snapshot Schedule**, choose a frequency, select **Save automatic snapshots to**, and click **Save snapshot settings**. Changing the manual destination leaves the schedule unchanged.

| Storage choice | After a successful run |
| --- | --- |
| Local server only | Keeps the ZIP locally and skips upload even when remote storage is configured. |
| Remote storage only | Uploads the completed ZIP, verifies the remote path and byte count, then removes that specific local ZIP if it is unchanged. |
| Remote storage + local copy | Uploads and verifies the ZIP and keeps the local copy. |

Remote-only creation still needs temporary disk space for the complete ZIP and working files. If upload or verification fails, LiteCP keeps the local ZIP and skips retention for that run. If cleanup fails, review the status message and check both copies before manually deleting anything. Upgrading preserves your existing schedule and storage choice.

### Snapshot remote destinations

1. Open **System Snapshot → Add Remote Destination**. Enter a name, protocol, host, port, username, password and absolute remote folder. Prefer SFTP with a verified host-key fingerprint. Leaving it blank trusts the first detected key. FTP sends credentials and data unencrypted.
2. In **Remote Destinations**, use **Test connection** to create missing folders, including parent directories, and verify access. The account needs permission to create directories under the nearest existing parent. Existing folders and files stay intact. The test does not upload a ZIP or verify permission to write files. Website backup connection tests remain read-only. **Edit** updates a location. Supply a new password when changing the connection or pinned key. **Delete** forgets the connection and leaves remote ZIPs intact. Switch or disable an active remote schedule before removing its destination.
3. Choose a storage mode and destination under **Create system snapshot** for a manual run and under **Snapshot Schedule** for automatic runs. Save the schedule to apply automatic changes. A manual selection never changes the schedule. Remote retention applies to the scheduled destination only.
4. In **Restore system snapshot**, choose the remote destination to scan. Switching locations clears any file selection.

Your previously configured snapshot location stays selected on upgrade. Website backup destinations are managed separately under **Backups**. To use the same server for both, register it separately and specify distinct folders. The old website destination import is retired. Existing snapshot copies of imported settings continue to work.

Choose hourly, daily, weekly, monthly, or a custom five-field cron schedule. Schedules use the panel time zone, run while LiteCP is running, and do not replay missed times after downtime. LiteCP records the scheduled minute before starting to prevent duplicate starts. The systemd job and pending upload run in the background. You can close the panel while they finish.

### Automatic snapshot retention

Under **Automatic snapshots**, set **Local snapshots to keep** and **Remote snapshots to keep**, then click **Save snapshot settings**. Each field accepts a whole number from 0 to 10,000. **0 keeps all** and is the default for each location. A positive count includes the newest successful snapshot. For example, select **Remote storage + local copy** and enter **2** locally and **7** remotely to keep two recent ZIPs on the server and seven at the destination.

Saving the settings deletes nothing. After the next successful scheduled run, LiteCP permanently removes older automatic ZIPs beyond the limit in each selected location. Local-only runs leave remote storage alone. Remote-only runs remove their temporary local ZIP after verification and leave previous local snapshots alone. Allow space for the next full ZIP before cleanup.

LiteCP tracks successful scheduled copies on this server, separately for each remote destination and folder. Manual snapshots, uploads, retrieved files, failed-upload recovery copies and ZIPs created before retention tracking began are excluded. The tracking files stay on the original server and are excluded from snapshot exports. A restored server starts its own history. If cleanup cannot finish, check the status on the Create tab. LiteCP retries outstanding cleanup on the next successful run for that location.

## Restore and delete snapshots

**System Snapshot → Restore system snapshot** shows local files and scans the saved remote folder. **Scan remote storage** repeats discovery, including ZIPs created on another LiteCP server. Use **Download** to save a ZIP to your browser with the original filename. For SFTP, FTP and FTPS destinations, LiteCP relays the file directly to the browser in bounded chunks. The server does not save a temporary ZIP for a download. Your computer needs space for the file, and the panel server carries the network traffic in both directions.

The remote server must report the ZIP size. LiteCP checks that size against the history record when available. One remote download can run at a time, up to 1 TiB and 24 hours. If a download is interrupted, start it again. LiteCP requests unbuffered forwarding from Nginx. If you use an additional reverse proxy, check its buffering and timeout settings for large downloads. Snapshot creation and restore still need local disk space.

**Snapshot History** also offers **Download** and **Restore** for completed snapshots and snapshots saved with warnings. When both copies were requested, LiteCP prefers a local ZIP with the recorded name and size. If it is missing, LiteCP uses the recorded destination. Remote files may have expired since creation. If you see **Check storage**, scan the appropriate location in **Restore system snapshot**.

**Restore** retrieves a remote ZIP under a unique local name, validates it and asks for confirmation. Cancelling keeps the retrieved file under **Local snapshots**. Only typing `RESTORE ENTIRE LITECP` and confirming starts replacement. Matching operating system and services are still required. Remote ZIP filenames alone do not establish that an archive is valid or trustworthy.

In **Snapshot History**, use **Delete** on one run or tick several runs and choose **Delete selected**. **Select all** includes eligible runs across every page matching the current filters. Changing a filter clears the selection. Failed and running jobs are excluded. When the selection includes both storage types, choose **Local only**, **Remote only** or **Local and remote**, then review the locations and counts before confirming.

LiteCP checks the recorded name and size before deleting from history. Remote deletion also checks the destination and its current file listing. A remote ZIP may have expired or changed since creation. If a check fails, review the result and scan the destination under **Restore system snapshot**. Deleting a ZIP preserves the run record and any copies outside the chosen locations.

Under **Restore system snapshot**, select individual checkboxes or use **Select all** across all pages of one list. Click **Delete selected** and confirm the location and count. Deletion permanently removes only the selected copies in that list. A same-named ZIP in the other location stays intact. LiteCP allows remote deletion only for timestamped LiteCP snapshot names in the scanned destination. Unrelated ZIPs remain available for retrieval. Review the result if some deletions fail and refresh the list before retrying.

Snapshots retain the destination and schedule storage choice but clear the pending upload state and disable automatic scheduling in the captured configuration. After restoring on another server, review the destination and explicitly re-enable its schedule to avoid two servers writing to the same destination unintentionally.
