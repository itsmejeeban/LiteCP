# PHP-FPM worker variables and private executable checks

Open **Websites → PHP.ini → PHP-FPM worker environment and subprocesses** for
the website. Hosting accounts can use their own **PHP.ini** page.

## Custom worker variables

The panel owner can set variables for any managed website. A hosting account
can edit its own variables for its assigned website. Values set by the panel
owner take precedence. System runtime variables and the existing predefined
fields have their own controls. PHP-FPM clears the service environment before
applying the website's variables. Existing predefined values and subprocess
settings are preserved.

Choose **Add variable**, enter a unique name and a literal value, and select
**Save PHP settings**. Names use letters, numbers and underscores and start with
a letter or underscore. Use up to 12 custom variables in each account scope.
Values can contain spaces and common punctuation. Control characters,
backslashes, double quotes and dollar signs are rejected to keep FPM directives
literal. Use the existing protected application configuration for values that
require those characters.

Mark a value **Sensitive** to encrypt it in the stored website configuration.
A saved sensitive value reopens as a blank password field. Leave it blank to
keep it, type a replacement, or remove the variable. Treat root-only pool files
and system snapshots as sensitive because FPM reads the applied values from
its pool file. Re-enter protected variables after a cross-server website
migration. Worker variables affect FPM requests. CLI PHP and scheduled commands
have their own environments.

LiteCP checks the candidate pool before reloading and restores the previous
file if the check or reload fails. The existing Resource Limits guard applies
when changing PHP settings.

## Private executable checks

Open **PHP-FPM worker environment and subprocesses** and go to **Private executable
checks**. Checks require an isolated managed website with native PHP-FPM 7.4
or newer.

### Prepare the executable

As root, create the website's `.litecp-health/bin/` directory under its home,
beside `public_html`. Set both directories to root ownership and grant traversal
to the website runtime group. Install reviewed executables there as root-owned
regular files readable and executable by that group. Keep every ancestor free
of symlinks and group or world write access. The panel refuses symlink paths
and executable files with set-user-ID or set-group-ID permissions.

### Register and approve as the panel owner

1. Open **Websites → PHP.ini** for a website with the executable installed,
   expand **PHP-FPM worker environment and subprocesses**, and choose
   **Register a check**.
2. Enter a name, the absolute path to the executable, any fixed arguments and
   test input, an expected exit code, and a timeout of 1 to 10 seconds.
   **Match exact response** also checks stdout byte for byte. Exit codes
   124–127 and 137 are reserved for the launcher.
3. Select **Approve for reuse** beside the registered check and give the
   approval a name. Install the identical executable under the same relative
   path inside `.litecp-health/bin/` on each website that should use it. LiteCP
   checks the executable's fingerprint during registration and at run time.

The panel owner can register site-specific checks, publish reusable approvals,
and revoke approvals. Revocation prevents new registrations and subsequent runs
using that approval. An approval stays available until revoked, even if the source check is removed.

### Register and run as a hosting user

In the hosting sidebar open **PHP.ini**, expand **PHP-FPM worker environment and
subprocesses**, and go to **Private executable checks**. Select an approved check
and choose **Register approved check** for the assigned website. Use **Run check**
beside the registered entry. The approval fixes the executable, arguments, test
input, timeout and expected result. The run request carries only the registered
check ID.

LiteCP stores invocation details encrypted and reports the check name and a
sanitized outcome. Activity and audit records omit raw output, expected
responses, arguments and test input.

The check begins through the site's Unix FastCGI socket and observes the site's
PHP subprocess policy. The host must provide GNU `timeout` and an unprivileged
`bwrap` that the website's FPM service may use. The host kernel and its
SELinux, AppArmor and systemd policies must allow the required user and mount
namespaces. LiteCP does not change those policies. A check fails closed if policy
disables process launch or sandbox startup. The executable receives the worker
environment and runs with a read-only mount of that site's home in a private
filesystem and network namespace. Other website homes are outside that mount.
Checks require the PHP POSIX extension to verify the actual worker UID and GID. They use a combined 16 KiB output limit. LiteCP allows one active check per website, two per PHP runtime, and four across the panel, with starts at least three seconds apart per website and half a second apart per runtime. The shared low-memory profile is ineligible. Re-register checks from older releases to approve the executable fingerprint.

For the Linux integration tests, install PHP 8.3 FPM, PHP CLI, `cgi-fcgi`, GNU
`timeout` and `bwrap`. Build the test executable with `go test -c`. Run
`sudo env LITECP_TEST_PHP_FPM=1 LITECP_TEST_PHP_HEALTH=1 ./litecp.test -test.run 'Test(InstalledPHPFPMWorkerSettings|PHPHealth)'` on a disposable host whose policy allows the sandbox.

[PHP-FPM pool configuration](https://www.php.net/manual/en/install.fpm.configuration.php) · [Bubblewrap usage](https://manpages.debian.org/trixie/bubblewrap/bwrap.1.en.html)
