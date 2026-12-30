"""Exercise the repair against a fake host without SELinux or root access."""
import importlib.util
from pathlib import Path
import stat
import subprocess
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch


spec = importlib.util.spec_from_file_location(
    "vault_label", Path(__file__).with_name("repair-cockpit-vault.py"))
vault = importlib.util.module_from_spec(spec)
spec.loader.exec_module(vault)

KEY = "/run/cockpit-vault/service"
HOOK = "[Service]\nExecStartPost=/usr/sbin/restorecon " + KEY + "\n"
SITE = 100023


class VaultLabelTests(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        root = Path(folder.name)
        self.unit = root / "cockpit-vault.service"
        self.unit.write_text("[Service]\nRuntimeDirectory=cockpit-vault\n")
        self.hook = root / (self.unit.name + ".d") / "20-vault-file-label.conf"
        self.runtime = root / "cockpit-vault"
        self.runtime.mkdir()
        self.key = self.runtime / "service"
        self.key.touch()
        self.tmp = root / "home" / "example.test" / "tmp"
        self.tmp.mkdir(parents=True)
        self.ini = root / "zz-cockpit-vault-path.ini"
        self.ini.write_text('[PATH=/home/litecp/example.test/public_html]\n'
                            'open_basedir = "/home/litecp/example.test:/tmp:/run/cockpit-vault"\n[PHP]\n')
        self.overrides = {
            self.tmp: dict(st_uid=SITE, st_gid=SITE, st_mode=stat.S_IFDIR | 0o700),
            self.runtime: dict(st_gid=SITE, st_mode=stat.S_IFDIR | 0o750),
            self.key: dict(st_gid=SITE, st_mode=stat.S_IFREG | 0o440),
        }
        self.calls = []
        self.equivalences = ""
        self.label = "var_run_t"
        mocks = patch.multiple(vault, HOME=root / "home", UNIT=self.unit, RUNTIME=self.runtime,
                               ini_files=lambda: [self.ini], metadata=self.metadata, run=self.run_tool)
        mocks.start()
        self.addCleanup(mocks.stop)

    def metadata(self, path):
        try:
            info = path.lstat()
        except FileNotFoundError:
            return None
        mode = stat.S_IFDIR | 0o755 if stat.S_ISDIR(info.st_mode) else stat.S_IFREG | 0o644
        fields = dict(st_uid=0, st_gid=0, st_mode=mode, st_nlink=1, st_size=info.st_size)
        fields.update(self.overrides.get(path, {}))
        return SimpleNamespace(**fields)

    def run_tool(self, tool, *args):
        cmd = (Path(tool).name, *map(str, args))
        self.calls.append(cmd)
        if cmd[:2] == ("semanage", "fcontext"):
            if "-l" in cmd:
                return self.equivalences
            self.assertIn("-a", cmd)
            self.assertEqual(cmd[cmd.index("-f") + 1], "f")
            self.assertEqual(cmd[cmd.index("-t") + 1], "httpd_sys_content_t")
            self.label = "httpd_sys_content_t"
        elif cmd[:2] == ("matchpathcon", "-n"):
            return "system_u:object_r:" + self.label + ":s0\n"
        elif cmd[0] == "restorecon":
            self.assertNotIn("-R", cmd)
            self.assertNotIn("-r", cmd)
        elif cmd[:2] != ("matchpathcon", "-V") and cmd != ("systemctl", "daemon-reload"):
            self.fail(f"unexpected system command {cmd}")
        return ""

    def test_repair_only_the_regular_file_and_install_startup_hook(self):
        original = Path.open

        def guarded_open(path, *args, **kwargs):
            self.assertNotIn(path, (self.key, Path(KEY)), "repair must never open the service key")
            return original(path, *args, **kwargs)

        with patch.object(Path, "open", guarded_open):
            vault.repair()
        self.assertEqual([c[-1] for c in self.calls if "-a" in c], [KEY])
        self.assertIn(("restorecon", KEY), self.calls)
        self.assertIn(("matchpathcon", "-V", KEY), self.calls)
        self.assertEqual(self.hook.read_text(), HOOK)
        self.assertIn(("systemctl", "daemon-reload"), self.calls)

    def test_policy_alias_does_not_change_runtime_target(self):
        self.equivalences = "/run = /var/run\n"
        vault.repair()
        self.assertEqual([c[-1] for c in self.calls if "-a" in c], ["/var" + KEY])
        self.assertIn(("restorecon", KEY), self.calls)
        self.assertEqual(self.hook.read_text(), HOOK)

    def test_reapply_existing_rule_without_rewriting_admin_hook(self):
        self.label = "httpd_sys_content_t"
        self.hook.parent.mkdir()
        self.hook.write_text(HOOK)
        vault.repair()
        self.assertIn(("restorecon", KEY), self.calls)
        self.assertFalse(any("-a" in c or "-m" in c or c[0] == "systemctl" for c in self.calls))
        self.assertEqual(self.hook.read_text(), HOOK)

    def test_without_service(self):
        self.unit.unlink()
        vault.repair()
        self.assertEqual(self.calls, [])
        self.assertFalse(self.hook.exists())

    def test_unrelated_or_commented_php_path_does_not_opt_in(self):
        for setting in [";open_basedir=/run/cockpit-vault", "open_basedir=/run/cockpit-vault-other",
                        "open_basedir=/tmp ; old:/run/cockpit-vault",
                        "open_basedir=/run/cockpit-vault\nopen_basedir=/tmp",
                        'open_basedir="/tmp:/run/cockpit-vault',
                        "[PHP]\nopen_basedir=/run/cockpit-vault"]:
            with self.subTest(setting=setting):
                self.ini.write_text("[PATH=/home/litecp/example.test/public_html]\n" + setting + "\n")
                vault.repair()
                self.assertEqual(self.calls, [])
                self.assertFalse(self.hook.exists())

    def test_retry_if_daemon_reload_fails(self):
        def failed_reload(*args):
            if args[0] == "systemctl":
                raise subprocess.CalledProcessError(1, args)
            return self.run_tool(*args)

        with patch.object(vault, "run", failed_reload), self.assertRaises(subprocess.CalledProcessError):
            vault.repair()
        self.assertFalse(self.hook.exists())
        vault.repair()
        self.assertEqual(self.hook.read_text(), HOOK)

    def test_refuse_unsafe_metadata(self):
        for path, change in [
            (self.tmp, dict(st_gid=SITE + 1)),
            (self.tmp, dict(st_uid=SITE + 1)),
            (self.tmp, dict(st_mode=stat.S_IFLNK | 0o700)),
            (self.runtime, dict(st_mode=stat.S_IFLNK | 0o750)),
            (self.runtime, dict(st_mode=stat.S_IFDIR | 0o770)),
            (self.runtime, dict(st_gid=SITE + 1)),
            (self.key, dict(st_mode=stat.S_IFLNK | 0o440)),
            (self.key, dict(st_mode=stat.S_IFREG | 0o444)),
            (self.key, dict(st_nlink=2)),
            (self.key, dict(st_uid=SITE)),
            (self.key, dict(st_gid=SITE + 1)),
        ]:
            with self.subTest(path=path, change=change), patch.dict(self.overrides[path], change):
                with self.assertRaises(RuntimeError):
                    vault.repair()
                self.assertFalse(self.hook.exists())
                self.assertEqual(self.calls, [])

    def test_reject_untrusted_configuration_and_multiple_site_claims(self):
        for path in (self.unit, self.ini, self.tmp.parent):
            with self.subTest(path=path), patch.dict(self.overrides, {path: dict(st_uid=SITE)}):
                with self.assertRaises(RuntimeError):
                    vault.repair()
        with self.ini.open("a") as config:
            config.write("[PATH=/home/litecp/other.test/public_html]\nopen_basedir=/run/cockpit-vault\n")
        with self.assertRaises(RuntimeError):
            vault.repair()
        self.assertEqual(self.calls, [])

    def test_do_not_replace_conflicting_label_or_exact_rule(self):
        for label, rules in [("other_t", ""), ("var_run_t", KEY + " regular file system_u:object_r:var_run_t:s0\n")]:
            with self.subTest(label=label):
                self.label, self.equivalences = label, rules
                with self.assertRaises(RuntimeError):
                    vault.repair()
                self.assertFalse(self.hook.exists())
                self.assertFalse(any("-a" in c or "-m" in c or c[0] == "restorecon" for c in self.calls))

    def test_preserve_conflicting_administrator_hook(self):
        self.hook.parent.mkdir()
        self.hook.write_text("[Service]\n# Administrator policy\n")
        original = self.hook.read_bytes()
        with self.assertRaises(RuntimeError):
            vault.repair()
        self.assertEqual(self.hook.read_bytes(), original)
        self.assertEqual(self.label, "var_run_t")


if __name__ == "__main__":
    unittest.main()
