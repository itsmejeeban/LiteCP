"""Exercise the installer checkpoints with temporary files and stub services."""
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


@unittest.skipUnless(shutil.which("bash"), "requires Bash")
class FirstInstall(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        text = Path(__file__).with_name("install.sh").read_text(encoding="utf-8")
        admin = text[text.index('ADMIN_USERNAME="'):text.index("unset LITECP_ADMIN_PASSWORD")]
        ssh = text[text.index("# Retry an unfinished"):text.index('info "Enabling SSH brute-force')]
        finish = text[text.index('if (( generated_admin )); then', text.index("Database engine:")):]
        self.steps = [
            part.replace("/var/lib/litecp/", "./").replace("/usr/sbin/sshd -T", "mock_sshd")
            .replace("/usr/local/bin/litecp init", "mock_init")
            .replace('bash "${SCRIPT_DIR}/configure-ssh-port.sh" 369', 'echo 369 > ./ssh-port')
            for part in [admin, ssh, finish]
        ]
        self.pending = self.root / ".first-install-pending"
        self.config = self.root / "config.json"
        self.port = self.root / "ssh-port"

    def simulate(self, count, port=22):
        preamble = f"""
set -eu
info() {{ :; }}
warn() {{ echo "$*"; }}
mock_init() {{ echo preserved > ./config.json; }}
mock_sshd() {{ echo port {port}; }}
openssl() {{ printf '%048d' 1; }}
"""
        return subprocess.run(["bash", "-c", preamble + "\n".join(self.steps[:count])],
                              cwd=self.root, capture_output=True, text=True, check=True).stdout

    def test_first_install_prints_once_and_clears_marker(self):
        self.assertIn("Administrator password:", self.simulate(3))
        self.assertFalse(self.pending.exists())
        self.assertNotIn("Administrator password:", self.simulate(3))

    def test_interrupted_before_ssh_resumes_without_resetting_password(self):
        self.simulate(1)
        self.assertEqual(self.pending.read_bytes(), b"")
        self.config.write_text("keep this administrator")
        output = self.simulate(3)
        self.assertIn("reset-admin-password", output)
        self.assertNotIn("Administrator password:", output)
        self.assertEqual(self.port.read_text().strip(), "369")
        self.assertEqual(self.config.read_text(), "keep this administrator")
        self.assertFalse(self.pending.exists())

    def test_does_not_replace_existing_or_custom_ssh_settings(self):
        self.simulate(1)
        self.simulate(3, port=2222)
        self.assertFalse(self.port.exists())
        self.pending.touch()
        self.port.write_text("custom")
        self.simulate(3)
        self.assertEqual(self.port.read_text(), "custom")
        self.port.unlink()
        self.simulate(3)
        self.assertFalse(self.port.exists())


if __name__ == "__main__":
    unittest.main()
