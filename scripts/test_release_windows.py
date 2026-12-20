"""Offline Windows daemon installer tests. Never touch the user's login settings."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

from test_asb_daemon import module
from test_release import INFO, artifact, release


class WindowsBootstrapTests(unittest.TestCase):
    def test_public_feed_checks_windows_archive_before_running_installer(self):
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp)
            bundle = artifact(folder, "daemon-windows-x64")
            feed, = release.feeds([json.loads(next(folder.glob("*.manifest.json")).read_bytes())])
            self.assertEqual(feed["component"], "daemon-windows")
            release.write_json(folder / "ao-daemon-windows.json", feed)
            assets = []
            routes = {"?per_page=100&page=1": [dict(tag_name=INFO["tag"], draft=False, prerelease=False, id=1)],
                      "/1/assets?per_page=100&page=1": assets}
            for index, path in enumerate(folder.iterdir(), 10):
                assets.append(dict(id=index, name=path.name, state="uploaded"))
                routes[f"/assets/{index}"] = path
            launches = []

            def run(cmd, **kwargs):
                if cmd[0] == sys.executable:
                    launches.append(cmd[4].name)
                    return
                self.assertEqual(cmd[0], "curl")
                data = routes[cmd[-1].split("/releases")[1]]
                if isinstance(data, Path):
                    kwargs["stdout"].write(data.read_bytes())
                    return subprocess.CompletedProcess(cmd, 0)
                return subprocess.CompletedProcess(cmd, 0, json.dumps(data).encode())

            script = (release.ROOT / "install-daemon.sh").read_text().split("<<'PYTHON'\n")[1].rsplit("\nPYTHON", 1)[0]
            with (patch("platform.system", return_value="Windows"), patch("platform.machine", return_value="AMD64"),
                  patch("shutil.which", return_value="fixture"), patch("subprocess.run", side_effect=run),
                  patch.object(sys, "argv", ["install-daemon.sh", "--public"])):
                exec(script, {})
                bundle.write_bytes(b"damaged")
                with self.assertRaisesRegex(SystemExit, "SHA-256 mismatch"):
                    exec(script, {})
            self.assertEqual(launches, [bundle.name])


@unittest.skipUnless(sys.platform == "win32", "Windows installer")
class WindowsInstallerTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix="Windows home ")
        self.addCleanup(temp.cleanup)
        self.home = Path(temp.name)
        self.root = self.home / ".ao/local-host"
        self.installer = module("installer", release.ROOT / "scripts/releases/install-windows.py")
        self.enterContext(patch.object(Path, "home", return_value=self.home))
        self.registry = self.enterContext(patch.object(self.installer, "winreg"))
        self.registry.QueryValueEx.side_effect = FileNotFoundError
        self.start = self.enterContext(patch.object(self.installer, "start"))
        self.enterContext(patch("subprocess.check_output", return_value=INFO["sourceCommit"]))
        self.enterContext(patch("subprocess.run"))
        self.bundle = artifact(self.home, "daemon-windows-x64")

    def test_login_install_checks_existing_entry_and_starts(self):
        self.registry.QueryValueEx.side_effect = None
        self.registry.QueryValueEx.return_value = ("other", self.registry.REG_SZ)
        with self.assertRaisesRegex(ValueError, "login entry"):
            self.installer.install(self.bundle, False, False, None)
        self.assertFalse(self.root.exists())
        self.registry.QueryValueEx.side_effect = FileNotFoundError
        self.installer.install(self.bundle, False, False, None)
        self.registry.SetValueEx.assert_called_once_with(
            self.registry.CreateKeyEx.return_value.__enter__.return_value, self.installer.VALUE,
            0, self.registry.REG_SZ, self.installer.login_command())
        self.start.assert_called_once_with(self.root)
        with self.assertRaisesRegex(ValueError, "Refusing to replace"):
            self.installer.install(self.bundle, False, False, None)

    def test_foreground_update_preserves_data_and_respects_daemon_lock(self):
        import msvcrt
        self.installer.install(self.bundle, False, True, None)
        sentinel = self.root / "data/fixture"
        sentinel.write_text("kept")
        newer = artifact(self.home, "daemon-windows-x64", {"tag": "v1.3.0", "version": "1.3.0"})
        with (self.root / "data/daemon.lock").open("r+b") as lock:
            lock.seek(1 << 30)
            msvcrt.locking(lock.fileno(), msvcrt.LK_NBLCK, 1)
            with self.assertRaisesRegex(ValueError, "Stop the daemon"):
                self.installer.install(newer, True, False, INFO["tag"])
        with self.assertRaisesRegex(ValueError, "changed"):
            self.installer.install(newer, True, False, "v1.0.0")
        self.installer.install(newer, True, False, INFO["tag"])
        self.assertEqual(json.loads((self.root / "current/resources/BUILD_INFO.json").read_bytes())["tag"], "v1.3.0")
        self.assertEqual(sentinel.read_text(), "kept")
        self.registry.CreateKeyEx.assert_not_called()
        self.start.assert_not_called()

    def test_unsafe_archive_paths_rejected_before_activation(self):
        for name in ("resources/../escape", "resources/C:/bad", "resources/file:stream",
                     "resources/CON", "resources/..\\bad"):
            with self.subTest(name=name):
                invalid = artifact(self.home, "daemon-windows-x64", modify=lambda e: e.update({name: "bad"}))
                with self.assertRaisesRegex(ValueError, "archive member"):
                    self.installer.install(invalid, False, True, None)
                self.assertFalse(self.root.exists())
