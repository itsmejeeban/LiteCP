import contextlib
import hashlib
import io
import json
import os
from pathlib import Path
import sys
import tempfile
import types
import unittest
from unittest.mock import Mock, call, patch


script = Path(__file__).with_name('panel-rollback.sh')
body = script.read_text().split("<<'PY'\n", 1)[1].rsplit('\nPY\n', 1)[0]
rollback = types.ModuleType('panel_rollback')
platform_modules = {}
if sys.platform == 'win32':
    platform_modules = {
        'fcntl': Mock(LOCK_EX=2, LOCK_NB=4),
        'signal': Mock(SIGHUP=1, SIGINT=2, SIGTERM=15),
    }
with patch.dict(sys.modules, platform_modules):
    exec(compile(body, str(script), 'exec'), rollback.__dict__)


class RollbackTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.point = self.root / 'update-ABCDEFGH'
        self.point.mkdir()
        self.old = b'previous panel binary'
        self.current = b'current panel binary'
        (self.point / 'previous-litecp').write_bytes(self.old)
        (self.point / 'recovery-manifest.json').write_text(json.dumps({
            'version': '8.0.10',
            'sha256': hashlib.sha256(self.old).hexdigest(),
            'healthBind': '127.0.0.1:9090',
        }))
        (self.root / 'config.json').write_text('current settings')
        self.binary = self.root / 'litecp'
        self.binary.write_bytes(self.current)
        self.calls = Mock()
        self.health = Mock()

        def open_fixture(path, flags=os.O_RDONLY):
            if flags & os.O_CREAT:
                path.touch(exist_ok=True)
            return path.open('r+b' if flags & os.O_RDWR else 'rb')

        overrides = patch.multiple(
            rollback,
            BASE=self.root,
            BINARY=self.binary,
            LOCK=self.root / 'lock',
            FRONTEND_ENV=self.root / 'frontend.env',
            check_owner=Mock(),
            open_regular=open_fixture,
            run=self.calls,
            reported_version=Mock(return_value='8.0.13'),
            verify_running=self.health,
        )
        overrides.start()
        self.addCleanup(overrides.stop)
        for replacement in (
            patch.object(rollback.time, 'sleep'),
            patch.object(rollback.shutil, 'which', return_value=None),
            patch.object(rollback.os, 'fchmod', create=True),
            patch.object(rollback.fcntl, 'flock'),
        ):
            replacement.start()
            self.addCleanup(replacement.stop)

    def run_restore(self):
        with contextlib.redirect_stdout(io.StringIO()):
            rollback.main(['--confirmed-restore-point', self.point.name, str(self.root)])

    def read_status(self):
        return json.loads((self.root / 'panel-update.json').read_text())

    def test_legacy_workspace_can_restore_a_checksum_verified_binary(self):
        self.run_restore()
        self.assertEqual(self.binary.read_bytes(), self.old)
        recovery, = self.root.glob('rollback-*')
        self.assertEqual((recovery / 'current-litecp').read_bytes(), self.current)
        self.assertEqual((recovery / 'current-config.json').read_text(), 'current settings')
        self.assertEqual((self.root / 'config.json').read_text(), 'current settings')
        self.assertEqual(self.calls.call_args_list, [
            call('systemd-notify', '--ready', timeout=8),
            call('systemctl', 'stop', *rollback.SERVICES),
            call('systemctl', 'start', 'litecp'),
        ])
        self.health.assert_called_once_with(('127.0.0.1', 9090), '8.0.10')
        self.assertEqual(self.read_status(), {
            'operation': 'restore', 'state': 'success', 'version': '8.0.10',
            'message': 'LiteCP 8.0.10 was restored successfully.', 'completedStages': '4',
        })

    def test_failed_health_check_restores_the_current_binary(self):
        self.health.side_effect = [RuntimeError('Older binary was unhealthy.'), None]
        with self.assertRaisesRegex(RuntimeError, 'previous running panel was restarted'):
            self.run_restore()
        self.assertEqual(self.binary.read_bytes(), self.current)
        self.assertEqual(self.health.call_args_list, [
            call(('127.0.0.1', 9090), '8.0.10'), call(('127.0.0.1', 9090), '8.0.13'),
        ])
        self.assertEqual(self.read_status()['state'], 'failed')
        self.assertEqual(self.read_status()['completedStages'], '3')

    def test_bad_checksum_fails_before_panel_restart_or_launcher_readiness(self):
        (self.point / 'previous-litecp').write_bytes(b'invalid')
        with self.assertRaisesRegex(ValueError, 'checksum mismatch'):
            self.run_restore()
        self.calls.assert_not_called()
        self.assertEqual(self.binary.read_bytes(), self.current)
        self.assertEqual(self.read_status()['state'], 'failed')

    def test_invalid_config_aborts_before_stop(self):
        opener = rollback.open_regular
        def reject_config(path, *args):
            if path.name == 'config.json':
                raise ValueError('Invalid config metadata')
            return opener(path, *args)
        with patch.object(rollback, 'open_regular', side_effect=reject_config):
            with self.assertRaisesRegex(ValueError, 'Invalid config metadata'):
                self.run_restore()
        self.calls.assert_not_called()
        self.assertEqual(self.binary.read_bytes(), self.current)

    def test_config_change_after_preflight_restarts_panel(self):
        with patch.object(rollback, 'copy_retained', side_effect=[None, ValueError('Config changed')]):
            with self.assertRaisesRegex(RuntimeError, 'previous running panel was restarted'):
                self.run_restore()
        self.assertEqual(self.calls.call_args_list[-2:], [
            call('systemctl', 'stop', *rollback.SERVICES),
            call('systemctl', 'start', 'litecp'),
        ])
        self.health.assert_called_once_with(('127.0.0.1', 9090), '8.0.13')
        self.assertEqual(self.binary.read_bytes(), self.current)
        self.assertEqual(self.read_status()['state'], 'failed')

    def test_shared_lock_failure_leaves_other_update_status_untouched(self):
        rollback.fcntl.flock.side_effect = BlockingIOError()
        status = self.root / 'panel-update.json'
        status.write_text('current update status')
        with self.assertRaisesRegex(RuntimeError, 'already running'):
            self.run_restore()
        self.calls.assert_not_called()
        self.assertEqual(status.read_text(), 'current update status')


if __name__ == '__main__':
    unittest.main()
