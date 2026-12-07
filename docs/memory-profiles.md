# Automatic memory profiles

Source version: 6.0.77.

LiteCP selects its operational profile from **MemTotal in /proc/meminfo**. Linux labels this value kB, but the units are KiB (1,024 bytes). Low Memory means **MemTotal <= 2,097,152 KiB = 2 GiB**; Normal means strictly greater. A marketed 2 GB server reporting 1.6–1.9 GiB therefore selects Low Memory. Swap never moves a server into Normal. The shared threshold lives in `deploy/memory-profile-threshold-kib`, embedded in the panel and installed beside the shell helper.

This is a tuning policy, not a smaller-server support guarantee. Existing distribution, architecture, dependency and installer guards are retained. The existing recommendation of at least 4 GB for the full feature set (8 GB for production with mail, antivirus and application hosting) remains. No new numerical minimum-RAM exemption is introduced.

## Fresh installations

| Setting | Low Memory | Normal |
| --- | --- | --- |
| Source compiler jobs | 1, including optional WAF and PHP 7.3 extension compilation | Existing 2-job source defaults |
| Go compilation | GOMAXPROCS=1 and -p=1 | Existing defaults (updater already uses -p=1) |
| Heavy operations | One shared cross-process slot for backup, restore, scan, application Start/setup, installation and update | Existing independent job limits |
| Native shared PHP pool | ondemand, max_children=1, idle timeout 10s | Existing ondemand, max_children=10 |
| Native PHP master | process.max=1 across all pools of each runtime | Existing defaults |
| New isolated website PHP pool | max_children=1, default memory_limit=128M | Existing max_children=5 and memory defaults |
| Native PHP INI | memory_limit=128M, OPcache=32M, interned strings=4M, CLI OPcache off | Existing 256M / 128M / 16M / CLI OPcache on |
| PHP 7.3 compatibility container | 1 total FPM child, including health pool; default website limit 128M | Existing defaults |
| New MySQL configuration | InnoDB buffer pool 128M; log buffer 8M; max_connections 30; table_open_cache 400; thread_cache_size 4; tmp_table_size and max_heap_table_size 16M | Existing database defaults |

The PHP master cap is **per runtime**, not per website. This prevents adding websites from multiplying the worker count within one runtime. Across seven installed runtime families the theoretical worker ceiling is seven; At the default 128 MiB per-request limit this allows up to 896 MiB across seven simultaneous PHP requests before runtime/database/service overhead. PHP memory_limit is a per-request limit, not a reserved or aggregate budget. Multiple busy runtimes can still exhaust a 2 GB server. Native OPcache allowances total up to 192 MiB across six native runtimes on AlmaLinux, plus the PHP 7.3 image's existing 96 MiB; Ubuntu's seven native runtimes allow up to 224 MiB. These are ceilings, not measured resident memory. Administrator settings and website-specific PHP settings can raise usage; monitor workloads and provision more RAM when needed.

The PHP 7.3 image, application-container memory limits and already running applications are retained. No feature is silently disabled. Mail, antivirus, WAF and application hosting remain opt-in as before. Heavy-feature installation prints capacity guidance. A new heavy operation on a busy Low Memory server receives an actionable retry message through its existing result/status mechanism; existing manual-backup queue ordering remains. It does not interrupt the job holding the slot. A restore's recovery backup reuses its slot rather than deadlocking. System snapshots retain their existing explicit confirmation and service recovery behavior.

## Swap and diagnostics

Installation reports physical KiB/MiB, detected swap and the selected profile. Low Memory prints capacity guidance; no active swap produces an additional warning. MemAvailable below 512 MiB produces a headroom warning on either profile. MemAvailable and swap do not determine the profile. Missing, duplicated, malformed or unsupported-unit MemTotal/SwapTotal data stops installation before tuning; the running panel reports Unknown and uses conservative heavy-job admission without changing service settings.

**No swap or /etc/fstab changes occur by default.** Existing swap is retained. The previously available explicit administrator opt-ins remain: `LITECP_SWAP_MODE=ask` asks with a default of No; `LITECP_SWAP_MODE=auto` explicitly authorizes the guarded 2 GiB swap setup. It checks filesystem/disk capacity and preserves fstab before appending. Update and repair use report-only mode and never create swap, even if such an environment variable was set previously.

## Existing servers and RAM changes

Updates and repair detect/report the current physical-RAM profile but do not rewrite database, PHP INI or pool tuning. Existing shared configuration files are preserved byte for byte on installer reruns. New database tuning is applied only to a new configuration on a fresh installation whose MySQL data directory was not already initialized when installation began. New pool generation preserves existing pm/process directives and an implicitly inherited memory limit; intentional PHP-setting edits still use the existing editor. Before changing an existing generated pool, its original is retained in a private `.litecp-pool-before-change-*` file. The PHP 7.3 aggregate configuration is backed up under the panel data directory's `configuration-recovery` directory before a change. MySQL's include-file change also receives a recovery copy. No recovery files are automatically deleted.

Fresh installation records its PHP default policy in `/etc/litecp/memory-profile`; reruns preserve that marker. A server installed before this feature has no marker and keeps its existing PHP behavior. The Overview's Server details show the detected operational profile, physical RAM, installation PHP policy and warnings. This distinguishes current RAM from the retained tuning policy; it is not a claim that administrator overrides still equal the original defaults.

After a RAM resize, operational admission follows the newly detected RAM on the next operation. PHP/database configuration and the saved PHP policy **do not change automatically**. Review and back up configuration, choose suitable limits and schedule any required reload yourself. Reducing RAM may require lowering previous administrator limits; increasing RAM does not silently expand worker pools or caches.

## Local verification (2026-12-08)

- Focused Go and Bash-fixture tests pass: exact threshold and adjacent KiB boundaries, 1.6/1.9 GiB examples, swap exclusion, headroom warnings, missing/malformed information, fresh Low/Normal rendering, upgrade preservation, repeat execution, nested restore admission and pool-setting preservation.
- Relevant existing application, PHP runtime, backup request/schedule and scan/repair tests pass on Windows. Four application fixtures skip because they require POSIX commands, Nginx or explicit live container authorization.
- All six modified shell entry points pass Bash syntax checks; panel JavaScript and snapshot Python pass syntax checks. `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go vet ./...` passes, including Linux admission code.
- The full Windows Go suite has eight failing existing tests (disk-path navigation, API catalog, native-backup free-space probe, two live-source path fixtures, Nginx PHP path and two website-home boundaries). All eight reproduce against the unchanged base revision `878939b`; they are not reported as passing or silently corrected in this task.
- Three new Python snapshot-admission tests pass using isolated fixtures and mocked flock. The snapshot-deployment Node check passes. The existing PHP-editor fixture and broker-route policy Node checks fail identically on the unchanged base revision; these additional pre-existing failures are retained and reported.
- Linux flock exclusion/reacquisition coverage is included but cannot execute on the Windows test host. The bundled MSYS test shell lacks chmod; Windows fixture tests stub that command only, so Linux file modes are not claimed verified.

During implementation, no installation, service reload, deployment, publication, release package or container-image build was performed. GitHub source publication was subsequently authorized separately; live verification remains pending. Separately authorized build-workflow changes are limited to the PHP 7.3 Containerfile's configurable compilation job count and memory reporting/admission in the secondary published updater; its build commands are unchanged. No live 2 GB acceptance or measured peak-memory/OOM result is available. Before claiming 2 GB support, run a fresh authorized Linux installation, validate all PHP-FPM/MySQL configurations, exercise representative websites, database queries, queued backups/restores/scans and application builds, and record MemAvailable/peak RSS, swap pressure and kernel OOM events. Confirm worker totals across multiple websites and runtimes and the unchanged Normal behavior on a larger server.

## Changed files

- Detection, policy and admission: `memory_profile.go`, `memory_job_linux.go`, `memory_job_other.go`, `deploy/memory-profile-threshold-kib`.
- Fresh installation, optional features, update and repair: `scripts/prepare-low-memory.sh`, `scripts/install.sh`, `scripts/install-features.sh`, `scripts/update-panel.sh`, `scripts/deploy-published-update.sh`, `scripts/litecp-doctor.sh`, `deploy/php73/Containerfile`.
- PHP generation, system visibility and heavy worker integration: `system.go`, `application_hosting.go`, `website_backups.go`, `backup_direct_restore.go`, `migration_auto.go`, `migration_folder.go`, `security_features.go`, `server_scan.go`, `integrity.go`, `system_snapshots.go`, `scripts/system-snapshot.py`, `web/app.js`, `web/application-hosting.js`, `web/index.html`.
- Regression coverage: `memory_profile_test.go`, `memory_job_linux_test.go`, `scripts/system-snapshot-test.py`.
- Documentation: `README.md`, this document.
