"""Relay a PTY for an isolated website container over a broker-private socket."""
import base64
import fcntl
import json
import os
import pty
import select
import signal
import socket
import struct
import sys
import termios
import time


def container_command(path, name, root, uid, gid, image, encoded_private_entries):
    home = os.path.dirname(root)
    private_entries = json.loads(base64.b64decode(encoded_private_entries, validate=True)) or []
    mounts = [(root, "/site"), (root, root)]
    for name_in_home in private_entries:
        entry = os.path.join(home, name_in_home)
        mounts.append((entry, entry))
    # Construct shell expansions here so systemd does not expand them in Python's argv.
    dollar = chr(36)
    preflight = (
        f'test "{dollar}(id -u)" = "{dollar}1" && test "{dollar}(id -g)" = "{dollar}2" && '
        f'test "{dollar}(pwd -P)" = "{dollar}3" && test -r . && test -w . && test -x . && '
        f'test -r "{dollar}HOME" && test -x "{dollar}HOME" && test ! -w "{dollar}HOME" || exit 1; shift 3; '
        f"""awk -v home="{dollar}HOME" '
          BEGIN {{for (i = 1; i < ARGC; i++) {{needed[ARGV[i]] = 1; delete ARGV[i]}}}}
          {dollar}5 in needed {{delete needed[{dollar}5]; next}}
          {dollar}5 == home || index({dollar}5, home "/") == 1 || index({dollar}5, "/site/") == 1 {{unexpected = 1}}
          END {{for (path in needed) exit 1; exit unexpected}}' "{dollar}@" < /proc/self/mountinfo"""
        " || exit 1; echo LITECP_HOSTING_SHELL_READY; exec /bin/sh -i"
    )
    return [
        "/usr/bin/podman", "--remote=false", "--default-mounts-file=/dev/null",
        "--hooks-dir=" + os.path.dirname(path), "run",
        "--name=" + name, "--pull=never", "--rm", "--timeout=1800", "-it",
        "--network=none", "--pid=private", "--ipc=private", "--uts=private",
        "--cgroupns=private",
        "--hostname=hosting-terminal", "--userns=host", "--user=" + uid + ":" + gid,
        "--cap-drop=all", "--security-opt=no-new-privileges",
        "--security-opt=mask=/etc/resolv.conf",
        "--read-only", "--read-only-tmpfs=false",
        "--tmpfs=/tmp:rw,nodev,nosuid,noexec,mode=1777,size=16m",
        "--image-volume=ignore", "--no-hosts", "--http-proxy=false",
        "--no-healthcheck", "--systemd=false", "--log-driver=none",
        "--pids-limit=64", "--memory=128m", "--cpus=0.5",
        *[
            f"--mount=type=bind,source={source},target={target},bind-nonrecursive,bind-propagation=private"
            for source, target in mounts
        ],
        "--workdir=" + root, "--env=HOME=" + home, "--env=TERM=xterm-256color", "--entrypoint=/bin/sh",
        image, "-c", preflight, "litecp-hosting-terminal", uid, gid, root,
        # Linux escapes spaces in mountinfo's pathname fields.
        *[target.replace(" ", "\\040") for _, target in mounts],
    ]


def wait_for_shell(master):
    marker = b"LITECP_HOSTING_SHELL_READY"
    deadline = time.monotonic() + 10
    startup = b""
    while len(startup) < 8192:
        remaining = deadline - time.monotonic()
        if remaining <= 0 or not select.select([master], [], [], remaining)[0]:
            break
        try:
            data = os.read(master, 4096)
        except OSError:
            break
        if not data:
            break
        startup += data
        for line in startup.splitlines(keepends=True):
            if line.endswith(b"\n") and line.rstrip(b"\r\n") == marker:
                return startup.split(line, 1)[1]
    print("Hosting sandbox startup: " + startup.decode(errors="replace"), file=sys.stderr)
    raise RuntimeError("The isolated website shell did not start")


def run(path, name, root, uid, gid, image, encoded_private_entries):
    command = container_command(path, name, root, uid, gid, image, encoded_private_entries)
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as bridge:
        bridge.connect(path)
        pid, master = pty.fork()
        if pid == 0:
            bridge.close()
            try:
                os.execve(command[0], command, {
                    "PATH": "/usr/sbin:/usr/bin:/sbin:/bin", "HOME": "/root",
                    "CONTAINERS_CONF": "/dev/null", "TERM": "xterm-256color",
                })
            finally:
                os._exit(127)
        try:
            bridge.sendall(b"\x01" + wait_for_shell(master))
            pending = b""
            while True:
                readable, _, _ = select.select([master, bridge], [], [])
                if master in readable:
                    try:
                        data = os.read(master, 16384)
                    except OSError:
                        return
                    if not data:
                        return
                    bridge.sendall(data)
                if bridge in readable:
                    data = bridge.recv(65536)
                    if not data:
                        return
                    pending += data
                    while b"\n" in pending:
                        line, pending = pending.split(b"\n", 1)
                        message = json.loads(line)
                        data = base64.b64decode(message["data"], validate=True)
                        while data:
                            data = data[os.write(master, data):]
                        if message["cols"] and message["rows"]:
                            cols = max(20, min(500, message["cols"]))
                            rows = max(5, min(200, message["rows"]))
                            fcntl.ioctl(master, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
        except (BrokenPipeError, ConnectionResetError):
            pass
        finally:
            os.close(master)
            try:
                os.kill(pid, signal.SIGTERM)
            except ProcessLookupError:
                pass


if __name__ == "__main__":
    run(*sys.argv[1:])
