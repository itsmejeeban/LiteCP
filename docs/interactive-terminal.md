# Interactive terminal

Connect requires an authenticated administrator browser session over HTTPS
and prompts for the server root password. The host verifies it against the
root account using libcrypt, rejecting locked or expired accounts. Authentication
attempts are limited to five per minute. The password is sent through stdin
to a short-lived host task and is never passed as a command argument.

Management → Terminal → Connect opens a persistent bash session in a Linux
pseudo-terminal. The shell runs as root in a transient systemd unit and exchanges
terminal input and output with the broker over a private Unix socket.
Directory changes, shell variables, interactive prompts and command history
remain in the session. xterm.js renders ANSI colors, cursor movement and
full-screen applications. Tab, arrow keys, Ctrl+C and Ctrl+D go to the shell.
Use the browser's normal copy/paste shortcuts for terminal selections and input.

Switching panel pages retains the shell. Disconnect ends the shell. Reloading
the page closes the old session when possible; disconnected browsers expire
after five minutes without requests. Eight sessions are allowed per panel
process. Sessions have a maximum lifetime of 30 minutes. Panel restart ends sessions. Output history is bounded at 2 MiB on the
server and 10,000 lines in the browser. Credentials and terminal output are not
saved to disk by the terminal implementation; shell/application history policies
still apply normally.

Requires Linux, systemd, libcrypt, Python 3 and bash. Browser assets are vendored locally under
web/vendor/xterm with their licenses; no runtime CDN connection is needed.
Session access uses administrator authentication, same-origin mutation checks,
an unpredictable session identifier and browser-cookie ownership.

## Verification after running update.bat

- Connect; run pwd, cd /tmp, pwd and confirm the working directory persists.
- Type a partial command and use Tab completion and arrow-key history.
- Run sleep 60, press Ctrl+C, and confirm the prompt returns promptly.
- Run top or nano and verify live updates, keyboard handling and resize.
- Paste multiline text into cat; use Ctrl+D to finish input.
- Switch panel tabs and return; confirm the output/session remains.
- Disconnect and confirm the shell ends. A different signed-in browser must
  not be able to use the first browser's terminal ID.

Existing Makefile and update.bat remain the build/update entry points.

## Hosting account terminal

Hosting accounts open **Terminal** in their own sidebar and connect with their current HTTPS session. The shell starts in `/home/litecp/<domain>/public_html`, which is also available at `/site`. Use `cd ..` or `cd ~` to reach the assigned website's private application files and folders. The shell runs under the website's UID and GID and keeps the site's existing file permissions.

LiteCP mounts eligible site-owned files and directories individually inside a read-only home directory. Backups, logs, SSL, managed configuration, trash, and migration staging directories stay outside the terminal. Linked or special files and filesystem trees that fail the safety checks are excluded. Its container has a read-only root filesystem, temporary scratch space in `/tmp`, and networking disabled. PHP runtimes and tools installed on the host are outside the container.

Starting with LiteCP 8.0.31, new installs and panel updates automatically provision the hosting terminal image. They install Podman from the system package repositories when it is missing and reuse an existing image tagged `localhost/litecp-hosting-terminal:1`. A setup failure leaves the terminal unavailable and the panel installation or update continues. Check the installer console or `journalctl -u litecp-panel-update` for the setup error.

The terminal requires Podman 4.9 or newer. Ubuntu 22.04's stock Podman package is older than this minimum. With a compatible Podman installed, an administrator can also provision or refresh the image manually as root:

```sh
env HOME=/root CONTAINERS_CONF=/dev/null /usr/bin/podman --remote=false pull docker.io/library/alpine:3.23
env HOME=/root CONTAINERS_CONF=/dev/null /usr/bin/podman --remote=false tag \
  docker.io/library/alpine:3.23 localhost/litecp-hosting-terminal:1
```

The website needs a working hosting account runtime, a dedicated site UID and GID, and a document root that passes LiteCP's file isolation checks. On systems with SELinux, the active policy must allow the container's normal label to access the managed document root and eligible private paths under their existing labels. If the isolation checks or container startup fail, LiteCP returns an error. Review the LiteCP broker journal and the `litecp-tenant-terminal-*.service` journal entries.

An account can open one terminal at a time. Sessions close on disconnect, sign-out, account disablement, password reset, or removal. Each session has a 30-minute maximum lifetime. Keep the local image current with security updates.
