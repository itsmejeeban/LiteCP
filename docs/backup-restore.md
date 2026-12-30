# Backups > Restore

The Websites table shows the total size of files in a managed website's home.
Backup History shows the compressed archive size. New scheduled archives also
show the separate sizes of the included files and SQL dumps before compression.

## What website backups include

The table applies to new backups of a managed home such as
`/home/litecp/example.com/`. Each backup contains data for the selected website.

| Data | Administrator website ZIP | Hosting account website ZIP | Run Backup | Scheduled backup |
| --- | --- | --- | --- | --- |
| `public_html/` and linked managed databases | Included | Included | Included | Included |
| Private website files, including `.env`, Laravel folders, and `public_ftp/` | Included | Included within the assigned website | Included | Included |
| Top-level `logs/`, `tmp/`, and File Manager `.trash/` | Included | Includes website logs, temporary files, and the hosting account's Trash | Included | Included |
| Saved LiteCP DNS zone and website cron definitions | Included | Included within existing website access rules | Included | Included |
| LiteCP-managed mailboxes on the exact website domain | Included | Included when the administrator enables mail export for that domain | Included | Included |

Mail export is off by default for hosting accounts. As a panel administrator,
open **Website backups**, select **Include mailboxes in hosting-user backups**,
and save the setting. Enabling it for `example.com` covers LiteCP-managed
addresses on `@example.com`. A subdomain such as `blog.example.com` is a separate
mail domain. Once export access is removed, hosting accounts lose access to
panel-managed ZIPs containing that domain's mail. Website mailbox archives
contain messages and mailbox
information. Password hashes, DKIM private keys, and shared mail configuration
stay on the server.

Existing backups, backup staging, and other websites' data are excluded. A
hosting ZIP also excludes administrator Trash and protected server-managed
paths. Run Backup and scheduled backups include application logs such as
`app/storage/logs/scheduler.log` up to the size recorded when each file opens.
New lines appended to a `.log` file directly inside a `logs/` directory stay
in the live log for the next backup. Truncated logs and changes to ordinary
application files still stop the backup to prevent an incomplete archive.
A temporary file that disappears or keeps changing can be skipped. Check the
backup report for skipped entries. The broader
[System Snapshot](system-snapshot.md) covers server-level recovery.

Older ZIPs and native archives remain readable. Their contents depend on what
LiteCP captured at the time. Create a new backup to capture the expanded set.

Use Backup History or Backups > Restore for an in-place restore of the saved
private files and linked databases. Restore via Folder can inspect the same
archive, but its manual import form restores the selected public root and
optionally one selected database. Restoring to a new target may require manual
database mapping.

Restore lists complete local website ZIP backups and recorded backup-history
archives. It verifies local regular files and checks exact recorded objects on
attached remote destinations. A failed remote check is shown as a warning;
unavailable objects are not presented as available. Files placed manually in
remote storage without a LiteCP history record are not discovered yet.

## Find a backup by storage location

In LiteCP 9.0.5 or later, open **Backups → Restore** and combine
**Search website** with **Storage location**.
Choose the local server, all remote storage, a remote storage type, or one
saved destination. A backup with two copies appears under both locations.
Choose **Local + remote** to see just those backups. Use **Clear filters** to
show the full list again.

The panel owner can expand **View path** or **View paths** in the Storage
column to see the archive locations. Remote ZIP entries marked **recorded**
come from the saved manifest. A remote history copy marked **unavailable**
failed verification and does not count as an available remote copy.
Filtering changes only the list. Deleting a backup still targets all recorded
copies shown in the confirmation dialog.

On **Failed backups**, the filter matches the intended storage destination.
The storage verification warnings below the table cover all destinations.

## Restore a website

Restore asks for replacement confirmation once, starts a server-side job and
shows stage progress. The general create/upload backup dialog is not opened.
The job continues after the browser disconnects, provided LiteCP stays running.
The existing recovery-backup and staged website restore engine is reused.
Previous public files and replaced home directories are retained for recovery.
Mail, DNS, and cron changes require separate service restores. Use
**Inspect components** to review and restore them to the exact domain recorded
in the backup. Only a signed-in panel administrator can apply these changes.
Imported custom cron commands stay disabled until reviewed. Existing mailboxes
remain intact if a restore would conflict. Newly restored mailboxes need an
administrator to set their passwords before sign-in.

Use the Trash restore action to recover the selected website's entries without
replacing items already in Trash. A hosting account can restore its own files,
linked databases, and Trash. Extract logs or temporary files from
`operations.zip` for inspection or manual recovery. Routine website restore
keeps active logs and sessions in place. For manual ZIPs, see
[Restore manual website ZIP backups](manual-backup-restore.md).

LiteCP can map WordPress, WHMCS and recognized Laravel database settings,
including a Laravel `.env` in the private website home. Unmatched database
connections require review before restore.
Component restore requires an existing target website. An operator must review
the job if the panel restarts during a restore.

Verify application pages and database connectivity after restoration. A local
HTTP health check is included, but it cannot prove every application feature.


Website removal retains backup history and remote objects. Before deleting a managed website home, LiteCP preserves its backups in `/var/backups/litecp/retained-websites/<site-id>/backups` and saves site metadata beside it. If that folder already exists, LiteCP copies the missing files and checks that matching files contain identical data. A path with different contents stops removal and both files are kept. Across filesystems, LiteCP verifies files before saving them to the retained folder. Orphaned website backup history is excluded from age-based pruning.

Restore accepts a retained or recorded backup even when its original website is absent. After confirmation, the normal restore worker provisions a missing domain and restores supported files and application data. Existing domains continue to require the replacement confirmation and recovery backup. Unknown custom database layouts still require an explicit adapter or manual mapping; the panel does not guess credentials. Remote copies are removed only by a separate explicit backup-removal action.

When recreating a removed website, LiteCP uses the retained PHP version.
If the version is missing, create the website with the required PHP version
first and retry the restore. Restoring a backup over an existing website
keeps that website's PHP version. If a domain has been recreated, the panel
owner can use **Inspect components** to review the retained ZIP against the
current website on that exact domain.

Administrators can choose local, remote-only, or local-plus-remote creation.
Remote choices require a configured website backup destination. Remote objects
use domain and job ID filenames. LiteCP assembles the archive locally and
checks the remote byte count before removing a remote-only archive.
An unavailable or mismatched size leaves the local copy in place. Local
retention preserves the records for existing remote copies. Hosting accounts
create local ZIPs. Snapshot remote configuration remains separate.

Allow space for both the completed archive and temporary capture or restore files.
Mailboxes, logs, and Trash can increase that requirement. Local backups use space
on their backing filesystem and may count toward the website's project quota.
See [website quota storage](website-quota-installation.md).

The Restore list also offers Delete beside each backup. Its confirmation names the selected archive, website and storage location. It deletes the selected backup's local copy and recorded remote copy, if any; live website files, databases and other backups are unchanged. Remote deletion uses the saved destination and host-key validation. A remote failure keeps the local backup and its record so the destination can be corrected and deletion retried. Manual ZIP backups retained after website removal can also be deleted here.
