# Restore manual website ZIP backups

Hosting users can open **Website backups** and select **Restore** beside a
completed ZIP. Administrators can open **Backups → Restore** and select
**Inspect components** for a recorded backup with an existing target website,
or use **Upload and inspect** in **Website backups** to review a downloaded
ZIP. Older ZIPs containing `public_html.zip` and `databases.zip` remain readable.

| Archive component | Contents |
| --- | --- |
| `public_html.zip` | Website files under `public_html/` |
| `databases.zip` | SQL dumps for linked website databases, or a README if the website has none |
| `home_directories.zip` | Private website files outside `public_html/`, when captured |
| `operations.zip` | Captured logs, temporary files, and File Manager Trash |
| `services.zip` | Captured LiteCP mailbox data, saved DNS zone, and website cron definitions |
| `website-backup.json` | Website, included components, and any capture warnings in the new ZIP format |

Administrator ZIPs and the archives from **Run Backup** and **Backup Schedule**
capture the website's managed service data when available. Hosting account ZIPs
include the assigned website's private files, logs, temporary files, and its own
Trash. A hosting ZIP includes mailbox messages only when an administrator has
enabled export for the exact assigned website domain. Hosting ZIPs can contain
the site's DNS zone and cron definitions within the account's existing access
rules. See [website backup coverage](backup-restore.md) for the four modes.

## Restore files, databases, and services

Choose the restore action for the data you need after inspection.

- **Website files.** Restore public files into an empty website. Restore other
  home directories separately without replacing existing files. Disable a
  running Node.js, Python, or Ruby application before restoring its files.
- **Databases.** Map each SQL dump to an empty managed database linked to the
  target website. Enter the current password of that target database. A failed
  import resets only the previously empty target. Update application credentials
  if the database name, username, or password changes.
- **Trash.** Restore entries into the corresponding File Manager Trash view.
  Existing items are preserved. Hosting accounts can restore their own Trash.
- **Mail, DNS, and cron.** A signed-in panel administrator can select each
  component for the exact domain in the archive. Existing mailboxes and
  messages are preserved on conflict. Set passwords for newly restored
  mailboxes before sign-in. Review imported custom cron jobs before enabling
  them.
- **Logs and temporary files.** Open `operations.zip` to inspect these files or
  recover them manually. Routine restore preserves active logs and sessions.

Hosting users can restore files, databases, and Trash from eligible backups of
their assigned website. Service restore requires a panel administrator even
when the ZIP was created by a hosting user.

## Space and safety checks

Manual ZIP uploads through the panel are limited to 2 GiB uploaded and 8 GiB
extracted. Restoring server-saved website ZIPs uses available staging space
and supports up to 1,000,000 file and directory entries. Manual backup
creation checks for at least 1 GiB of free space before starting. Larger sites
can need more space to assemble archives and hold inspected copies. Backups can
count toward the [website's storage quota](website-quota-installation.md).

Inspection rejects unsafe paths, links, special files, unexpected archive
components, and duplicate destinations. Uploaded and server-saved archives are
retained independently of administrator inspection stages. The administrator
can review or delete retained stages under Migration. Deleting an original
backup does not delete its existing inspection stage.

Verify the restored application, database connectivity, and any restored
service before production use.

## Restore via Folder database selection

In Migration > Restore via Folder, inspect an archive and choose the target website. For database restoration, select the source SQL dump, then select a **Target database** linked to that website. Every linked database is available, including secondary databases. Changing the website or SQL dump clears the previous database choice. LiteCP uses a temporary database account for the import.

After confirmation, the restore replaces the target website files and retains the previous document root for recovery. The selected database must be empty. Files only does not import or modify a database. Create and link a managed database first if the target has none. After import, update the restored application's database name, username and password as needed.

API clients can send `databaseID` in `POST /api/migrations/import`. The server rejects unknown or foreign database IDs before staging files. For older clients that omit the ID, a single linked database remains supported; a website with multiple linked databases requires an explicit ID. Existing empty-target and restricted SQL-user safeguards still apply.
