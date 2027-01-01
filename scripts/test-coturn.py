"""Exercise the embedded worker with local fixtures. Never run host package tools."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


WORKER = Path(__file__).with_name("manage-coturn.sh").read_text(encoding="utf-8")
STUBS = r'''
flock() { :; }
id() { echo 77; }
getent() { :; }
restorecon() { :; }
install() {
  if [[ $1 == -d ]]; then mkdir -p "$4"; else cp "$3" "$4"; fi
}
systemctl() {
  echo "$*" >> calls
  case "$1" in
    restart|start) [[ -f $root/enabled ]] && touch active;;
    stop) rm -f active;;
    disable) rm -f autostart; if [[ $2 == --now ]]; then rm -f active; fi;;
    enable) touch autostart;;
    is-active) [[ -f active ]];;
    daemon-reload) :;;
    *) exit 87;;
  esac
}
python3() { cat >/dev/null; [[ ! -f fail_verify ]]; }
dpkg-query() { [[ -f package ]] && echo 'install ok installed'; }
dpkg() { [[ "$*" == '--remove coturn' ]] || exit 88; rm -f package; }
rpm() {
  case "$*" in
    '-q epel-release') return 1;;
    '-q coturn') [[ -f package ]];;
    '-e coturn') rm -f package;;
    *) exit 89;;
  esac
}
apt-cache() { return 1; }
add-apt-repository() { echo "$*" >> calls; }
apt-get() { echo "$*" >> calls; if [[ $1 == install ]]; then touch package; fi; }
dnf() { echo "$*" >> calls; if [[ $* == *' coturn' ]]; then touch package; fi; }
'''

class CoturnWorker(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.job = self.root / ".coturn-fixture"
        self.job.mkdir()
        (self.job / "settings.json").write_text("{}")
        (self.job / "turnserver.conf").write_text("initial")
        self.managed = self.root / "etc/litecp/coturn"
        for name in ("run", "etc/systemd/system", "etc/letsencrypt/renewal-hooks/deploy", "etc/letsencrypt/live/turn.example.test"):
            (self.root / name).mkdir(parents=True)
        for name in ("privkey.pem", "fullchain.pem"):
            (self.root / "etc/letsencrypt/live/turn.example.test" / name).write_text("fixture")

    def action(self, action, fail=False):
        worker = WORKER.replace("export PATH=/usr/sbin:/usr/bin:/sbin:/bin", STUBS)
        worker = worker.replace("$EUID == 0", "1 == 1").replace("-x /usr/bin/turnserver", "-f package")
        worker = worker.replace("/etc/", "$PWD/etc/").replace("/run/", "$PWD/run/")
        worker = worker.replace("source $PWD/etc/os-release", 'ID="$TEST_OS"; VERSION_ID="$TEST_VERSION"')
        worker = worker.replace('main "$@" </dev/null', 'main "$1" "$PWD/.coturn-fixture" "$PWD/etc/letsencrypt/live/turn.example.test" turn.example.test 10.0.0.1 </dev/null')
        self.assertIn("dpkg-query() {", worker)
        self.assertIn('main "$1"', worker)
        for block in WORKER.split("<<'PY'\n")[1:]:
            compile(block.split("\nPY\n")[0], "verify", "exec")
        result = subprocess.run([os.getenv("LITECP_TEST_BASH","bash"),"-s","--",action],
            cwd=self.root,input=worker,text=True,capture_output=True,timeout=15,
            env=dict(os.environ, TEST_OS=self.system, TEST_VERSION=self.version))
        self.assertEqual(result.returncode == 0, not fail, (action,result.stderr))

    def lifecycle(self,system,version,repo,user):
        self.system,self.version = system,version
        self.action("install")
        self.assertIn(repo,(self.root/"calls").read_text())
        unit = (self.root/"etc/systemd/system/coturn.service").read_text()
        self.assertIn("User="+user+"\n",unit)
        self.assertIn("--use-auth-secret",unit)
        self.assertIn("ConditionPathExists=",unit)
        self.assertTrue((self.root/"active").exists())
        self.assertTrue((self.root/"autostart").exists())
        self.action("stop")
        self.assertFalse((self.root/"active").exists())
        self.assertTrue((self.root/"autostart").exists())
        self.action("start")
        self.action("restart")
        (self.job/"turnserver.conf").write_text("changed")
        (self.root/"fail_verify").touch()
        self.action("configure",fail=True)
        self.assertEqual((self.managed/"turnserver.conf").read_text(),"initial")
        self.assertTrue((self.root/"active").exists())
        (self.root/"fail_verify").unlink()
        self.action("disable")
        self.action("configure")
        self.action("update")
        self.assertFalse((self.root/"active").exists())
        self.assertFalse((self.root/"autostart").exists())
        self.assertEqual((self.managed/"turnserver.conf").read_text(),"changed")
        self.action("enable")
        self.assertTrue((self.root/"active").exists())
        self.action("uninstall")
        self.assertFalse((self.root/"package").exists())
        self.assertFalse(self.managed.exists())
        self.assertFalse((self.root/"active").exists())

    def test_ubuntu(self):
        self.lifecycle("ubuntu","24.04","universe","turnserver")

    def test_ubuntu22(self):
        self.lifecycle("ubuntu","22.04","universe","turnserver")

    def test_alma9(self):
        self.lifecycle("almalinux","9.5","--enablerepo=crb","coturn")

    def test_alma10(self):
        self.lifecycle("almalinux","10.0","--enablerepo=crb","coturn")

    def test_alma8(self):
        self.lifecycle("almalinux","8.9","--enablerepo=powertools","coturn")

    def test_refuse_existing_install(self):
        self.system,self.version = "ubuntu","22.04"
        (self.root/"package").touch()
        self.action("install",fail=True)
        self.assertTrue((self.root/"package").exists())
        self.assertFalse(self.managed.exists())

    def test_new_install_rollback(self):
        self.system,self.version = "almalinux","9.5"
        (self.root/"fail_verify").touch()
        self.action("install",fail=True)
        self.assertFalse((self.root/"package").exists())
        self.assertFalse(self.managed.exists())

if __name__ == "__main__":
    unittest.main()
