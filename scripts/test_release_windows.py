"""Offline Windows daemon installer tests. Never touch the user's login settings."""
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

from test_asb_daemon import module
from test_release import INFO, artifact, release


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
