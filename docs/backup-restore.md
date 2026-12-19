# Backups > Restore

The Websites table shows the total size of files in a managed website's home.
Backup History shows the compressed archive size. New scheduled archives also
show the separate sizes of the included files and SQL dumps before compression.

Scheduled and Backup History archives include the public files, private website
files and all linked managed databases. They skip the home's backup repository,
logs, temporary files, Trash and retained restore working directories. Older
archives contain public files and the primary database, if configured. Create a
new backup for the expanded coverage.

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

Restore asks for replacement confirmation once, starts a server-side job and
shows stage progress. The general create/upload backup dialog is not opened.
The job continues after the browser disconnects, provided LiteCP stays running.
The existing recovery-backup and staged website restore engine is reused.
Previous public files and replaced home directories are retained for recovery.
No DNS changes are made.

WordPress and WHMCS database configuration can be mapped automatically. Custom
applications with database dumps stop for review rather than guessing credentials.
A website must exist before its backup can be restored. Panel restarts during a
restore require operator review; this is not a restart-resumable job system.

Verify application pages and database connectivity after restoration. A local
HTTP health check is included, but it cannot prove every application feature.


Website removal retains backup history and remote objects. Before deleting a managed website home, LiteCP preserves its backups in `/var/backups/litecp/retained-websites/<site-id>/backups` and saves site metadata beside it. If that folder already exists, LiteCP copies the missing files and checks that matching files contain identical data. A path with different contents stops removal and both files are kept. Across filesystems, LiteCP verifies files before saving them to the retained folder. Orphaned website backup history is excluded from age-based pruning.

Restore accepts a retained or recorded backup even when its original website is absent. After confirmation, the normal restore worker provisions a missing domain and restores supported files and application data. Existing domains continue to require the replacement confirmation and recovery backup. Unknown custom database layouts still require an explicit adapter or manual mapping; the panel does not guess credentials. Remote copies are removed only by a separate explicit backup-removal action.

Website Backups offers local, remote-only, and local-plus-remote creation. Remote choices appear only with a configured website backup destination. Remote objects use domain and job ID filenames. Remote-only upload is verified before the new local ZIPs and SQL/README intermediates are removed; metadata is kept for later download or restore. Failed transfers keep the local backup. Snapshot remote configuration remains separate.

The Restore list also offers Delete beside each backup. Its confirmation names the selected archive, website and storage location. It deletes the selected backup's local copy and recorded remote copy, if any; live website files, databases and other backups are unchanged. Remote deletion uses the saved destination and host-key validation. A remote failure keeps the local backup and its record so the destination can be corrected and deletion retried. Manual ZIP backups retained after website removal can also be deleted here.
