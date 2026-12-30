#!/usr/bin/env python3
"""Keep an explicitly configured Cockpit PHP vault readable under SELinux."""
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys


UNIT = Path('/etc/systemd/system/cockpit-vault.service')
RUNTIME = Path('/run/cockpit-vault')
HOME = Path('/home/litecp')
KEY = '/run/cockpit-vault/service'
LABEL = 'httpd_sys_content_t'
HOOK = '[Service]\nExecStartPost=/usr/sbin/restorecon ' + KEY + '\n'


def run(*args):
    return subprocess.run(args, check=True, stdout=subprocess.PIPE, text=True,
                          env=dict(os.environ, LC_ALL='C'), timeout=120).stdout


def metadata(path):
    try:
        return path.lstat()
    except FileNotFoundError:
        return None


def trusted(path, directory=False):
    info = metadata(path)
    valid = stat.S_ISDIR if directory else stat.S_ISREG
    if not info or not valid(info.st_mode) or info.st_uid != 0 or info.st_mode & 0o022:
        raise RuntimeError('Unsafe Cockpit configuration ownership or permissions: ' + str(path))
    return info


def ini_files():
    for pattern in ('opt/remi/php*/php.d', 'php.d', 'php/*/fpm/conf.d'):
        yield from Path('/etc').glob(pattern + '/zz-cockpit-vault-path.ini')


def approved_site():
    # Only the host administrator's per-document-root PHP policy opts in.
    # No website content, environment variables or runtime key data are read.
    domains = set()
    for ini in ini_files():
        if trusted(ini).st_size > 65536:
            raise RuntimeError('Unexpected Cockpit PHP configuration size')
        settings = {}
        domain = None
        for line in ini.read_text(encoding='utf-8').splitlines():
            line = line.strip()
            if line.startswith('['):
                section = re.fullmatch(r'\[PATH=/home/litecp/([a-zA-Z0-9][a-zA-Z0-9.-]*)/public_html\]', line)
                domain = section[1] if section else None
            elif domain:
                name, _, value = line.partition('=')
                if name.strip().lower() == 'open_basedir':
                    # Accept only literal paths in the final directive. Never
                    # treat commented, interpolated or malformed paths as consent.
                    value = value.partition(';')[0].strip()
                    if len(value) >= 2 and value[0] == value[-1] and value[0] in ('"', "'"):
                        value = value[1:-1]
                    settings[domain] = bool(re.fullmatch(r'[A-Za-z0-9_./:-]+', value)
                                            and '/run/cockpit-vault' in value.split(':'))
        domains.update(name for name, allowed in settings.items() if allowed)
    if len(domains) > 1:
        raise RuntimeError('Multiple document roots claim the private Cockpit vault')
    return next(iter(domains), None)


def repair():
    if metadata(UNIT) is None:
        return
    domain = approved_site()
    if not domain:
        return
    trusted(UNIT)
    if not re.search(r'^RuntimeDirectory=cockpit-vault$', UNIT.read_text(encoding='utf-8'), re.M):
        raise RuntimeError('Unrecognized Cockpit vault runtime directory')
    trusted(HOME / domain, directory=True)
    site = metadata(HOME / domain / 'tmp')
    directory = trusted(RUNTIME, directory=True)
    key = trusted(RUNTIME / 'service')
    if (not site or not stat.S_ISDIR(site.st_mode) or site.st_uid < 100000
            or site.st_uid != site.st_gid or site.st_gid != directory.st_gid or key.st_gid != site.st_gid
            or stat.S_IMODE(directory.st_mode) != 0o750 or stat.S_IMODE(key.st_mode) != 0o440
            or key.st_nlink != 1):
        raise RuntimeError('Cockpit vault does not match the private website identity or file modes')

    folder = UNIT.parent / (UNIT.name + '.d')
    hook = folder / '20-vault-file-label.conf'
    if metadata(folder) is not None:
        trusted(folder, directory=True)
    existing = metadata(hook) is not None
    if existing:
        trusted(hook)
        if hook.read_text(encoding='utf-8').strip() != HOOK.strip():
            raise RuntimeError('Existing Cockpit vault startup policy differs. Review it manually.')

    current = run('matchpathcon', '-n', KEY).strip().split(':')
    if len(current) < 3 or current[2] not in ('var_run_t', LABEL):
        raise RuntimeError('Preserving a different SELinux policy for the Cockpit vault')
    if current[2] != LABEL:
        # EL9 can alias /run to /var/run. The rule must match only one regular
        # file, never the runtime directory, boot credentials or other services.
        rules = run('semanage', 'fcontext', '-l').splitlines()
        spec = '/var' + KEY if any(row.split() == ['/run', '=', '/var/run'] for row in rules) else KEY
        if any(row.split()[:1] == [spec] for row in rules):
            raise RuntimeError('Conflicting Cockpit file context. Review it manually.')
        run('semanage', 'fcontext', '-a', '-f', 'f', '-t', LABEL, spec)
        if ':' + LABEL + ':' not in run('matchpathcon', '-n', KEY):
            raise RuntimeError('Cockpit vault SELinux policy did not take effect')
    run('restorecon', KEY)
    run('matchpathcon', '-V', KEY)

    # /run is volatile. Keep the existing root-installed service and the
    # key intact, and restore its label whenever the service recreates it.
    if not existing:
        folder.mkdir(mode=0o755, exist_ok=True)
        stream = hook.open('x', encoding='utf-8', newline='\n')
        try:
            with stream:
                stream.write(HOOK)
            run('restorecon', str(folder), str(hook))
            run('systemctl', 'daemon-reload')
        except (OSError, subprocess.SubprocessError):
            # Only remove our own newly created file so the next run retries.
            hook.unlink()
            raise
    print('Verified the private Cockpit vault SELinux label and startup hook.')


if __name__ == '__main__':
    if os.geteuid() != 0:
        sys.exit('Run as root.')
    if shutil.which('selinuxenabled') and subprocess.run(['selinuxenabled']).returncode == 0:
        try:
            repair()
        except (OSError, RuntimeError, ValueError, subprocess.SubprocessError) as error:
            sys.exit('Cockpit vault label check failed: ' + str(error))
