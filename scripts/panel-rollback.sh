#!/usr/bin/env bash
# Restore a retained panel binary from the root console or a trusted panel worker.
set -Eeuo pipefail
[[ $EUID == 0 ]] || { echo 'Run from a root SSH/provider console.' >&2; exit 1; }
exec python3 -I - "$@" <<'PY'
import fcntl
import hashlib
import http.client
import ipaddress
import json
import os
from pathlib import Path
import re
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import time

BASE = Path('/usr/local/lib/litecp-updates')
BINARY = Path('/usr/local/bin/litecp')
LOCK = Path('/run/lock/litecp-panel-update.lock')
FRONTEND_ENV = Path('/etc/litecp/frontend.env')
VERSION = re.compile(r'[0-9]+\.[0-9]+\.[0-9]+')
SERVICES = ('litecp', 'litecp-broker.service', 'litecp-broker.socket')
SIGNALS = (signal.SIGHUP, signal.SIGINT, signal.SIGTERM)


def check_owner(info, kind):
    if not kind(info.st_mode) or info.st_uid != 0 or info.st_mode & 0o022:
        raise ValueError('Unsafe recovery file ownership, permissions, or type.')


def open_regular(path, flags=os.O_RDONLY):
    fd = os.open(path, flags | os.O_NOFOLLOW | os.O_NONBLOCK, 0o600)
    try:
        check_owner(os.fstat(fd), stat.S_ISREG)
        return os.fdopen(fd, 'r+b' if flags & os.O_RDWR else 'rb')
    except BaseException:
        os.close(fd)
        raise


def read_small(path):
    with open_regular(path) as stream:
        body = stream.read(4097)
    if len(body) > 4096:
        raise ValueError('Recovery metadata is too large.')
    return body.decode('utf-8')


def candidate(name):
    if not re.fullmatch(r'update-[A-Za-z0-9]+', name):
        raise ValueError('Invalid recovery ID.')
    check_owner(BASE.lstat(), stat.S_ISDIR)
    root = BASE / name
    check_owner(root.lstat(), stat.S_ISDIR)
    metadata = json.loads(read_small(root / 'recovery-manifest.json'))
    if not isinstance(metadata, dict) or not VERSION.fullmatch(str(metadata.get('version', ''))):
        raise ValueError('Invalid recorded version.')
    if not re.fullmatch(r'[0-9a-f]{64}', str(metadata.get('sha256', ''))):
        raise ValueError('Invalid recorded binary checksum.')
    return root, metadata


def verify_binary(binary, checksum):
    digest = hashlib.sha256()
    for chunk in iter(lambda: binary.read(1024 * 1024), b''):
        digest.update(chunk)
    if digest.hexdigest() != checksum:
        raise ValueError('Previous binary checksum mismatch.')
    binary.seek(0)


def health_address(metadata):
    bind = metadata.get('healthBind', '127.0.0.1:9090')
    try:
        values = re.findall(r'^\s*LITECP_BIND\s*=([^\r\n]*)', read_small(FRONTEND_ENV), re.MULTILINE)
    except FileNotFoundError:
        values = []
    if values:
        bind = values[-1].strip().strip("\"'")
    address, port = str(bind).rsplit(':', 1)
    host = ipaddress.ip_address(address.strip('[]'))
    if not host.is_loopback or not re.fullmatch(r'[0-9]+', port) or not 1 <= int(port) <= 65535:
        raise ValueError('Invalid recovery health-check endpoint.')
    return str(host), int(port)


def reported_version(address, timeout=2):
    # Talk directly to the loopback listener without proxies or redirects.
    client = http.client.HTTPConnection(*address, timeout=timeout)
    try:
        client.request('GET', '/api/version')
        response = client.getresponse()
        if response.status != 200:
            return None
        value = json.loads(response.read(4096))
        version = value.get('version') if isinstance(value, dict) else None
        return version if isinstance(version, str) and VERSION.fullmatch(version) else None
    except (OSError, ValueError, http.client.HTTPException):
        return None
    finally:
        client.close()


def verify_running(address, expected):
    deadline = time.monotonic() + 45
    while (remaining := deadline - time.monotonic()) > 0:
        actual = reported_version(address, timeout=min(2, remaining))
        if actual and (expected is None or actual == expected):
            return
        time.sleep(min(1, max(0, deadline - time.monotonic())))
    raise RuntimeError('The panel did not report the expected running version.')


def run(*command, timeout=40):
    subprocess.run(command, check=True, timeout=timeout)


def replace_binary(source):
    target = tempfile.NamedTemporaryFile(dir=BINARY.parent, prefix='.litecp-rollback-', delete=False)
    temporary = Path(target.name)
    try:
        with target:
            shutil.copyfileobj(source, target)
            os.fchmod(target.fileno(), 0o755)
            target.flush()
            os.fsync(target.fileno())
        os.replace(temporary, BINARY)
    finally:
        temporary.unlink(missing_ok=True)
    if shutil.which('restorecon'):
        run('restorecon', str(BINARY), timeout=10)


def copy_retained(source, target):
    with open_regular(source) as old, target.open('xb') as saved:
        os.fchmod(saved.fileno(), 0o600)
        shutil.copyfileobj(old, saved)
        saved.flush()
        os.fsync(saved.fileno())


def report(data_dir, state, message, version, stage):
    if data_dir is None:
        return
    stream = tempfile.NamedTemporaryFile(mode='w', dir=data_dir, prefix='.panel-update-', delete=False)
    temporary = Path(stream.name)
    try:
        with stream:
            json.dump(dict(operation='restore', state=state, version=version, message=message, completedStages=str(stage)), stream)
        os.replace(temporary, data_dir / 'panel-update.json')
    finally:
        temporary.unlink(missing_ok=True)


def interrupted(signum, _frame):
    raise InterruptedError(f'Restore interrupted by signal {signum}.')


def restore(binary, address, previous_version, data_dir, status):
    current_version = reported_version(address)
    if data_dir is not None and current_version is None:
        raise RuntimeError('The running panel version could not be verified before the restore.')
    recovery = Path(tempfile.mkdtemp(prefix='rollback-', dir=BASE))
    copy_retained(BINARY, recovery / 'current-litecp')
    status('running', 'Preparing to restart the panel.', 2)
    if data_dir is not None:
        run('systemd-notify', '--ready', timeout=8)
        time.sleep(1)
    handlers = {number: signal.signal(number, interrupted) for number in SIGNALS}
    switched = False
    try:
        run('systemctl', 'stop', *SERVICES)
        try:
            copy_retained((data_dir or Path('/var/lib/litecp')) / 'config.json', recovery / 'current-config.json')
        except FileNotFoundError:
            pass
        # Keep the backup available even if replacement or relabeling fails partway.
        switched = True
        replace_binary(binary)
        status('running', 'Restarting LiteCP and verifying the restored version.', 3)
        run('systemctl', 'start', 'litecp')
        verify_running(address, previous_version)
    # Every failed step after stop must attempt recovery, including validation
    # errors if the configuration changed since preflight.
    except Exception as error:
        for number in SIGNALS:
            signal.signal(number, signal.SIG_IGN)
        try:
            start_action = 'start'
            try:
                if switched:
                    try:
                        run('systemctl', 'stop', *SERVICES)
                    except (OSError, subprocess.SubprocessError):
                        start_action = 'restart'
                    with open_regular(recovery / 'current-litecp') as current:
                        replace_binary(current)
            finally:
                run('systemctl', start_action, 'litecp')
            verify_running(address, current_version)
        except Exception as recovery_error:
            raise RuntimeError(f'{error} The previous running panel could not be recovered ({recovery_error}). Recovery files are in {recovery}.') from None
        raise RuntimeError(f'{error} The previous running panel was restarted.') from None
    finally:
        for number, handler in handlers.items():
            signal.signal(number, handler)
    print('Panel binary rollback completed. Current binary retained in', recovery)
    if data_dir is None:
        print('Review service compatibility and application health before returning to production.')
    status('success', f'LiteCP {previous_version} was restored successfully.', 4)


def main(args):
    if not args or args == ['--list']:
        for root in sorted(BASE.glob('update-*')):
            try:
                _, metadata = candidate(root.name)
                with open_regular(root / 'previous-litecp') as binary:
                    verify_binary(binary, metadata['sha256'])
                print(root.name, 'previous version:', metadata['version'], 'saved:', metadata.get('savedAt', 'unknown'))
            except (OSError, ValueError):
                continue
        return
    data_dir = None
    if len(args) == 3 and args[0] == '--confirmed-restore-point' and re.fullmatch(r'update-[A-Za-z0-9]{8}', args[1]):
        name, data_dir = args[1], Path(args[2])
        if not data_dir.is_absolute():
            raise ValueError('An absolute panel data directory is required.')
        check_owner(data_dir.lstat(), stat.S_ISDIR)
    elif len(args) == 1:
        name = args[0]
        root, metadata = candidate(name)
        print('Restore previous panel binary', metadata['version'], 'from', root.name)
        print('The current binary is retained. Website and database data will not be restored. Panel downtime is expected.')
        with open('/dev/tty', 'r+') as tty:
            tty.write('Type ROLLBACK to proceed: ')
            tty.flush()
            if tty.readline().strip() != 'ROLLBACK':
                raise ValueError('Cancelled without changes.')
    else:
        raise ValueError('Choose a valid restore point.')

    with open_regular(LOCK, os.O_CREAT | os.O_RDWR) as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise RuntimeError('A panel update or rollback is already running.') from None
        if data_dir is None and subprocess.run(['systemctl', 'is-active', '--quiet', 'litecp-panel-update.service'], timeout=5).returncode == 0:
            raise RuntimeError('Wait for the panel update to finish.')
        version = ''
        completed_stages = 0

        def status(state, message, stage=None):
            nonlocal completed_stages
            if stage is not None:
                completed_stages = stage
            report(data_dir, state, message, version, completed_stages)

        try:
            # A point can be deleted or pruned while the console confirmation is open.
            root, metadata = candidate(name)
            version = metadata['version']
            address = health_address(metadata)
            with open_regular(root / 'previous-litecp') as binary:
                verify_binary(binary, metadata['sha256'])
                # Reject unsafe metadata before downtime. Reopen and validate
                # the latest file again once the panel is quiescent.
                try:
                    with open_regular((data_dir or Path('/var/lib/litecp')) / 'config.json'):
                        pass
                except FileNotFoundError:
                    pass
                status('running', 'The restore point passed verification.', 1)
                restore(binary, address, version, data_dir, status)
        except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as error:
            status('failed', str(error))
            raise


if __name__ == '__main__':
    try:
        main(sys.argv[1:])
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as error:
        print(error, file=sys.stderr)
        sys.exit(1)
PY
