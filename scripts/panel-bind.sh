#!/usr/bin/env bash
# Read, select, or save LiteCP's private listener. Never source an environment file.
set -Eeuo pipefail
exec python3 - "$@" <<'PY'
import errno
import ipaddress
import os
from pathlib import Path
import re
import shutil
import socket
import subprocess
import sys
import tempfile

DEFAULT_BIND = '127.0.0.1:9090'
FRONTEND_ENV = Path('/etc/litecp/frontend.env')
BROKER_ENV = Path('/etc/litecp/litecp.env')


def normalize(value):
    host, port = value.rsplit(':', 1)
    address = ipaddress.ip_address(host.strip('[]'))
    if not address.is_loopback or not port.isascii() or not port.isdecimal() or not 1024 <= int(port) <= 65535:
        raise ValueError('The LiteCP internal listener must be an IP loopback address with a port from 1024 to 65535.')
    return '[{}]:{}'.format(address, int(port)) if address.version == 6 else '{}:{}'.format(address, int(port))


def get_bind():
    for file in (FRONTEND_ENV, BROKER_ENV):
        if not file.exists():
            continue
        values = re.findall(r'^\s*LITECP_BIND\s*=([^\r\n]*)', file.read_text(), re.MULTILINE)
        if values:
            return normalize(values[-1].strip().strip('"\x27'))
    return DEFAULT_BIND


def available(bind):
    host, port = bind.rsplit(':', 1)
    ipv6 = host.startswith('[')
    with socket.socket(socket.AF_INET6 if ipv6 else socket.AF_INET, socket.SOCK_STREAM) as probe:
        try:
            probe.bind((host.strip('[]'), int(port)))
        except OSError as error:
            # EADDRINUSE also covers an existing IPv4/IPv6 wildcard listener.
            if error.errno not in (errno.EADDRINUSE, getattr(errno, 'WSAEADDRINUSE', -1)):
                raise
            return False
    return True


def owned_by_litecp(bind):
    pid = subprocess.run(['systemctl', 'show', 'litecp.service', '-p', 'MainPID', '--value'],
                         stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True, check=False).stdout.strip()
    if not pid.isdecimal() or pid == '0':
        return False
    result = subprocess.run(['ss', '-H', '-ltnp', 'sport', '=', ':' + bind.rsplit(':', 1)[1]],
                            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True, check=True)
    for line in result.stdout.splitlines():
        fields = line.split(maxsplit=5)
        if len(fields) == 6 and fields[3] == bind and re.search(r'\bpid=' + pid + r'(?:,|\))', fields[5]):
            return True
    return False


def select_bind(configured):
    if available(configured) or owned_by_litecp(configured):
        return configured
    host = configured.rsplit(':', 1)[0]
    for port in range(19090, 19120):
        candidate = '{}:{}'.format(host, port)
        if available(candidate):
            print('LiteCP internal port {} is occupied. Using {} instead.'.format(configured, candidate), file=sys.stderr)
            return candidate
    raise ValueError('LiteCP internal port {} is occupied and no fallback port in 19090–19119 is available.'.format(configured))


def stage_file(file, content, mode):
    if file.is_symlink() or (file.exists() and not file.is_file()):
        raise ValueError('Refusing to replace a non-regular configuration file: {}'.format(file))
    handle = tempfile.NamedTemporaryFile(mode='w', encoding='utf-8', prefix='.litecp-bind-', dir=file.parent, delete=False)
    temporary = Path(handle.name)
    try:
        with handle:
            handle.write(content)
        if file.exists():
            metadata = file.stat()
            os.chown(temporary, metadata.st_uid, metadata.st_gid)
            shutil.copystat(file, temporary)
        if mode is not None:
            temporary.chmod(mode)
        return temporary
    except BaseException:
        temporary.unlink()
        raise


def save_bind(previous, bind, panel):
    changes = {}
    if previous != bind and panel.exists():
        original = panel.read_text()
        proxy = re.compile(r'(?m)^(\s*proxy_pass\s+http://)' + re.escape(previous) + r'(?=[;/\s])')
        updated, count = proxy.subn(lambda match: match[1] + bind, original)
        if count:
            changes[panel] = (updated, None)
        elif not re.search(r'(?m)^\s*proxy_pass\s+http://' + re.escape(bind) + r'(?=[;/\s])', original):
            raise ValueError('Cannot find the private LiteCP upstream in {}. Review its proxy_pass settings before reinstalling.'.format(panel))
    for file in (BROKER_ENV, FRONTEND_ENV):
        original = file.read_text() if file.exists() else ''
        lines = [line for line in original.splitlines() if not re.match(r'^\s*LITECP_BIND\s*=', line)]
        if file == BROKER_ENV and not any(re.match(r'^\s*LITECP_DATA_DIR\s*=', line) for line in lines):
            lines.append('LITECP_DATA_DIR=/var/lib/litecp')
        lines.append('LITECP_BIND=' + bind)
        content = '\n'.join(lines) + '\n'
        if original != content:
            changes[file] = (content, 0o600)

    # Validate and stage all files before replacing any. Keep the old values
    # available for rollback if one rename fails.
    staged, backups, applied = {}, {}, []
    try:
        for file, (content, mode) in changes.items():
            staged[file] = stage_file(file, content, mode)
            if file.exists():
                backups[file] = stage_file(file, file.read_text(), None)
        for file, temporary in staged.items():
            os.replace(temporary, file)
            applied.append(file)
    except OSError:
        for file in reversed(applied):
            if file in backups:
                os.replace(backups[file], file)
            else:
                file.unlink()
        raise
    finally:
        for temporary in (*staged.values(), *backups.values()):
            if temporary.exists():
                temporary.unlink()


def main(arguments):
    configured = get_bind()
    if not arguments:
        print(configured)
    elif arguments == ['--select']:
        print(select_bind(configured))
    elif len(arguments) == 3 and arguments[0] == '--configure':
        save_bind(configured, normalize(arguments[1]), Path(arguments[2]))
    else:
        raise ValueError('Usage: panel-bind.sh [--select | --configure BIND PANEL_NGINX_CONFIG]')


if __name__ == '__main__':
    try:
        main(sys.argv[1:])
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        sys.exit('LiteCP internal listener: {}'.format(error))
PY
