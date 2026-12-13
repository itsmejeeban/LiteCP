"""Verify installer loopback selection and synchronized settings edits."""

from pathlib import Path
import shutil
import socket
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch


script = Path(__file__).with_name('panel-bind.sh')
code = script.read_text(encoding='utf-8').split("<<'PY'\n", 1)[1].rsplit('\nPY', 1)[0]
helper = {'__name__': 'panel_bind'}
exec(compile(code, str(script), 'exec'), helper)


class PanelBindTests(unittest.TestCase):
    def test_socket_probe_detects_an_occupied_port(self):
        with socket.socket() as listener:
            listener.bind(('127.0.0.1', 0))
            listener.listen()
            bind = '127.0.0.1:{}'.format(listener.getsockname()[1])
            self.assertFalse(helper['available'](bind))
        self.assertTrue(helper['available'](bind))

    def test_collision_uses_a_free_fallback(self):
        with patch.dict(helper, available=lambda bind: bind.endswith(':19091'), owned_by_litecp=lambda bind: False):
            self.assertEqual(helper['select_bind']('127.0.0.1:9090'), '127.0.0.1:19091')

    def test_preserves_a_running_litecp_listener(self):
        with patch.dict(helper, available=lambda bind: False, owned_by_litecp=lambda bind: True):
            self.assertEqual(helper['select_bind']('127.0.0.1:19090'), '127.0.0.1:19090')

    def test_cockpit_listener_is_not_mistaken_for_litecp(self):
        output = (
            'LISTEN 0 4096 127.0.0.1:9090 0.0.0.0:* users:(("cockpit",pid=41,fd=3))\n'
            'LISTEN 0 4096 127.0.0.2:9090 0.0.0.0:* users:(("litecp",pid=42,fd=3))\n'
        )
        with patch('subprocess.run', side_effect=[SimpleNamespace(stdout='42\n'), SimpleNamespace(stdout=output)]):
            self.assertFalse(helper['owned_by_litecp']('127.0.0.1:9090'))
        with patch('subprocess.run', side_effect=[SimpleNamespace(stdout='42\n'), SimpleNamespace(stdout=output)]):
            self.assertTrue(helper['owned_by_litecp']('127.0.0.2:9090'))

    def test_conflict_range_exhaustion_reports_an_error(self):
        with patch.dict(helper, available=lambda bind: False, owned_by_litecp=lambda bind: False):
            with self.assertRaisesRegex(ValueError, 'no fallback port'):
                helper['select_bind']('[::1]:9090')

    def test_updates_panel_upstream_and_both_environment_files(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory)
            frontend, broker, panel = (base / name for name in ('frontend.env', 'litecp.env', 'litecp-panel.conf'))
            frontend.write_text('LITECP_BIND=127.0.0.1:9090\n')
            broker.write_text('LITECP_DATA_DIR=/var/lib/litecp\nLITECP_BIND=127.0.0.1:9090\nCUSTOM_SETTING=preserved\n')
            panel.write_text(
                'listen 4321 ssl;\nproxy_pass http://127.0.0.1:9090;\n'
                'proxy_pass http://127.0.0.1:9090/upload/;\nproxy_pass http://127.0.0.1:9091;\n'
            )
            with patch.dict(helper, FRONTEND_ENV=frontend, BROKER_ENV=broker), patch('os.chown', create=True):
                helper['save_bind'](helper['get_bind'](), '127.0.0.1:19090', panel)
                self.assertEqual(helper['get_bind'](), '127.0.0.1:19090')
                self.assertIn('CUSTOM_SETTING=preserved', broker.read_text())
                self.assertIn('LITECP_BIND=127.0.0.1:19090', broker.read_text())
                self.assertIn('listen 4321 ssl;', panel.read_text())
                self.assertIn('proxy_pass http://127.0.0.1:9091;', panel.read_text())
                self.assertEqual(panel.read_text().count('http://127.0.0.1:19090'), 2)
                self.assertEqual(len(list(base.iterdir())), 3)


if __name__ == '__main__':
    unittest.main()
