"""Offline Windows daemon installer tests. Never touch the user's login settings."""
import json
import os
import re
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
            routes = {"?per_page=100&page=1": [dict(tag_name=INFO["tag"], draft=False, immutable=True, prerelease=False, id=1)],
                      "/1/assets?per_page=100&page=1": assets}
            for index, path in enumerate(folder.iterdir(), 10):
                assets.append(dict(id=index, name=path.name, state="uploaded", digest="sha256:" + release.digest(path)))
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


@unittest.skipUnless(sys.platform == "win32", "PowerShell daemon installer")
class PowerShellDaemonTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix="PowerShell home ")
        self.addCleanup(temp.cleanup)
        self.home = Path(temp.name)

    def assert_rejected(self, script, message):
        env = dict(os.environ, HOME=str(self.home), USERPROFILE=str(self.home),
                   BOOTSTRAP=str(release.ROOT / "install-daemon.ps1"))
        result = subprocess.run(
            ["pwsh.exe", "-NoProfile", "-NonInteractive", "-Command",
             "if ($HOME -ne $env:USERPROFILE) { throw 'Unexpected profile' }; " + script],
            env=env, cwd=self.home, capture_output=True, text=True, timeout=30)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(message, result.stderr)
        self.assertFalse(list((self.home / ".ao").glob("*")))

    def test_bundle_refuses_traversal_before_extraction(self):
        artifact(self.home, "daemon-windows-x64", modify=lambda e: e.update({"resources/../escape": "bad"}))
        self.assert_rejected("& $env:BOOTSTRAP -Bundle (Get-Item *.tar.gz).FullName -Foreground",
                             "Unsafe Windows archive path")

    def test_worker_backup_and_schema_guard(self):
        # Load only the installed functions. Simulate process readiness without
        # running a daemon or executing the bootstrap's login registration.
        script = r"""
            $ErrorActionPreference = 'Stop'
            Set-StrictMode -Version 3
            $ast = (Get-Command $env:BOOTSTRAP).ScriptBlock.Ast
            foreach ($fn in $ast.FindAll({param($n) $n -is [Management.Automation.Language.FunctionDefinitionAst]}, $true)) {
                . ([scriptblock]::Create($fn.Extent.Text))
            }
            function Stop-OwnedDaemon($ProcessId) {
                if ($ProcessId -ne 42) { throw 'Unexpected stop' }
            }
            function Start-Daemon {
                $running.process = @{HasExited = $true}
                if ($record.phase -eq 'starting' -and $env:RESULT -ne 'ready') { throw 'Fixture startup failure' }
                Assert-Pairing
            }
            $root = $env:FIXTURE
            $scratch = "$root\scratch"
            $stage = "$scratch\stage"
            $current = "$root\current"
            $worker = $Update = $true
            $Transaction = [guid]::NewGuid()
            $DaemonPID = 42
            $target = 'daemon-windows-x64'
            $tagPattern = '^v[0-9]+\.[0-9]+\.[0-9]+$'
            $FromTag = 'v1.2.3'
            $ExpectedTag = 'v1.3.0'
            $installed = @{compatibility='ao-sqlite-' + ('b' * 40);sourceCommit='a' * 40}
            $ExpectedSchema = if ($env:RESULT -eq 'recovery-required') { 'ao-sqlite-' + ('c' * 40) } else { $installed.compatibility }
            $record = @{previous="$root\previous-$Transaction";backup="$root\data\private-update-backups\$Transaction"}
            try { Invoke-Switch } catch { if ($_.Exception.Message -notmatch 'Fixture startup|matching database') { throw } }
            if ($record.phase -ne $env:RESULT) { throw "Unexpected phase $($record.phase)" }
            exit 0
        """
        for result in ("ready", "rolled-back", "recovery-required"):
            with self.subTest(result=result):
                root = self.home / result
                build = root / "current/resources/BUILD_INFO.json"
                build.parent.mkdir(parents=True)
                release.write_json(build, dict(INFO, target="daemon-windows-x64"))
                candidate = root / "scratch/stage/candidate"
                candidate.parent.mkdir(parents=True)
                candidate.touch()
                (root / "data/mobile").mkdir(parents=True)
                (root / "data/ao.db").write_bytes(b"original")
                release.write_json(root / "data/mobile/identity.json", {"hostId": "fixture"})
                env = dict(os.environ, FIXTURE=str(root), RESULT=result, BOOTSTRAP=str(release.ROOT / "install-daemon.ps1"))
                run = subprocess.run(["pwsh.exe", "-NoProfile", "-NonInteractive", "-Command", script],
                                     cwd=root, env=env, capture_output=True, text=True, timeout=30)
                self.assertEqual(run.returncode, 0, run.stderr)
                status = json.loads((root / "update-status.json").read_bytes())
                self.assertEqual(status["phase"], result)
                self.assertEqual((Path(status["backup"]) / "ao.db").read_bytes(), b"original")
                self.assertEqual(build.exists(), result == "rolled-back")
                self.assertEqual((root / "current/candidate").exists(), result != "rolled-back")

    def test_readme_command_checks_public_download_before_installing(self):
        bundle = artifact(self.home, "daemon-windows-x64")
        feed, = release.feeds([json.loads(next(self.home.glob("*.manifest.json")).read_bytes())])
        release.write_json(self.home / "ao-daemon-windows.json", feed)
        assets = [dict(id=i, name=p.name, state="uploaded", digest="sha256:" + release.digest(p)) for i, p in enumerate(self.home.iterdir(), 10)]
        release.write_json(self.home / "assets.json", assets)
        release.write_json(self.home / "releases.json",
                           [dict(tag_name=INFO["tag"], draft=False, immutable=True, prerelease=False, id=1)])
        bundle.write_bytes(b"damaged")
        guide = (release.ROOT / "README.md").read_text(encoding="utf-8")
        command = next(block for block in re.findall(r"```powershell\n(.*?)\n```", guide, re.S)
                       if "install-daemon.ps1" in block)
        command = command.replace("))) public", "))) public -Foreground")
        self.assert_rejected("""
            function Invoke-RestMethod($Uri) {
                $hash = (Get-FileHash $env:BOOTSTRAP).Hash
                return @{immutable=$true; assets=@(@{id=2;name='install-daemon.ps1';state='uploaded';digest="sha256:$hash"})}
            }
            function Invoke-WebRequest($Uri, $Headers, $OutFile) {
                if ($Uri -like '*/assets/2') {
                    Copy-Item -LiteralPath $env:BOOTSTRAP -Destination $OutFile
                    return
                }
                $base = 'https://api.github.com/repos/nathjw/agent-orchestrator/releases'
                if ($Uri -eq "$($base)?per_page=100&page=1") { $file = 'releases.json' }
                elseif ($Uri -eq "$base/1/assets?per_page=100&page=1") { $file = 'assets.json' }
                else {
                    $files = Get-Content -Raw assets.json | ConvertFrom-Json
                    $file = ($files | Where-Object { $Uri -eq "$base/assets/$($_.id)" }).name
                }
                Copy-Item -LiteralPath $file -Destination $OutFile
            }
        """ + command, "SHA-256 mismatch")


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
