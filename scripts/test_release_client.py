"""Offline end-to-end client installers. Real release packaging, disposable RSA key, no GitHub."""
import json
import os
from pathlib import Path
import shutil
import stat
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

from test_release import INFO, keys, release

ROOT = release.ROOT
FIXTURES = ROOT / "test/client-install"
FEEDS = ROOT / "test/release-feed"
LINUX = "client-linux-x64"
WINDOWS = "client-windows-x64"

# The shim can only serve exact inventory paths written by the test.
TRANSPORT = r"""
from pathlib import Path
import json, os, sys
args = sys.argv
if Path(args[0]).name == "gh":
    assert args[1:4] == ["api", "--hostname", "github.com"]
    endpoint = args[4]
else:
    assert args[1:5] == ["-q", "-fsSL", "--proto", "=https"]
    assert args[-1].startswith("https://api.github.com/")
    endpoint = args[-1].split(".com/")[1]
assert endpoint.startswith("repos/nathanw-io/agent-orchestrator/releases")
path = endpoint.split("/releases")[1]
with open("requests", "a") as log:
    print(Path(args[0]).name, path, file=log)
data = json.loads(Path("routes").read_text())[path]
if isinstance(data, str):
    sys.stdout.buffer.write(Path(data).read_bytes())
    if data.endswith(os.getenv("FAIL_DOWNLOAD", "never")):
        print("simulated private diagnostic", file=sys.stderr)
        sys.exit(1)
else:
    print(json.dumps(data))
"""


@unittest.skipUnless(sys.platform == "win32", "Windows release runner")
class WindowsLauncherTests(unittest.TestCase):
    def test_generated_launcher_selects_current_package(self):
        # Run just the installer's launcher writer, without touching the user profile or Start Menu.
        script = (ROOT / "install-client.ps1").read_text()
        start = script.index("@'\n@echo off")
        end = script.index("\n", script.index("'@ | Set-Content", start))
        with tempfile.TemporaryDirectory(prefix="managed client ") as directory:
            root = Path(directory)
            subprocess.run(["pwsh", "-NoProfile", "-NonInteractive", "-Command",
                            "$destination = $PWD.Path\n" + script[start:end]], cwd=root, check=True)
            versions = root / "versions"
            shutil.copyfile(FIXTURES / "versions", versions)
            current, previous = versions.read_text().splitlines()
            for tag in (current, previous):
                package = root / "releases" / tag
                package.mkdir(parents=True)
                (package / "run-thin-client.cmd").write_text(f"@echo {tag} %~1\n")
            for tag in (current, previous):
                output = subprocess.check_output(["cmd.exe", "/d", "/c", "launch.cmd", "test"], cwd=root, text=True)
                self.assertEqual(output.strip(), f"{tag} test")
                versions.write_bytes(f"{previous}\n".encode("ascii"))


@unittest.skipUnless(sys.platform == "linux", "Linux launcher and POSIX offline transport")
class ClientTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory(prefix="client install ")
        self.addCleanup(tmp.cleanup)
        self.work = Path(tmp.name)
        self.home = self.work / "home with spaces"
        self.root = self.home / ".ao/client"
        self.desktop = self.home / ".local/share/applications/ao-managed-client.desktop"
        self.home.mkdir()
        self.env = dict(HOME=str(self.home), PATH=str(self.work) + ":" + os.environ["PATH"],
                        AO_RELEASE_PUBLIC_KEY_FILE=str(self.work / "release.pub"),
                        POWERSHELL_TELEMETRY_OPTOUT="1")
        if "LD_LIBRARY_PATH" in os.environ:
            self.env["LD_LIBRARY_PATH"] = os.environ["LD_LIBRARY_PATH"]
        for name in ("gh", "curl"):
            path = self.work / name
            path.write_text("#!" + sys.executable + "\n" + TRANSPORT)
            path.chmod(0o755)
        self.key = self.work / "release.pub"
        self.key.write_text(keys()["publicKey"])
        self.releases = []
        self.routes = {"?per_page=100&page=1": self.releases}

    def serve(self, tag, directory):
        number = len(self.releases) + 1
        self.releases.append(dict(id=number, tag_name=tag, draft=False, prerelease="-" in tag))
        assets = []
        for index, path in enumerate(sorted(directory.iterdir())):
            asset = number * 1000 + index
            assets.append(dict(id=asset, name=path.name, state="uploaded"))
            self.routes[f"/assets/{asset}"] = str(path)
        self.routes[f"/{number}/assets?per_page=100&page=1"] = assets

    def package(self, tag="v1.2.3", target=LINUX, bad_build=False, real_app=None):
        directory = self.work / tag
        directory.mkdir()
        info = {**INFO, "tag": tag, "version": tag[1:]}
        source = self.work / "build"
        app = source / "frontend/out" / release.client_package(target)[1]
        if real_app:
            app.parent.mkdir(parents=True, exist_ok=True)
            app.symlink_to(real_app)
        else:
            (app / "resources").mkdir(parents=True, exist_ok=True)
            (app / "resources/app.asar").write_bytes(b"asar")
            (app / "resources/icon.png").write_bytes(b"icon")
            exe = app / ("ao-remote.exe" if target == WINDOWS else "ao-remote")
            exe.write_text('#!/bin/sh\nprintf "%s\\n" "$AO_DATA_DIR" "${ELECTRON_RUN_AS_NODE-unset}" '
                           '"${CHROME_DEVEL_SANDBOX-unset}" "$AO_MANAGED_CLIENT_ROOT" "$@"\n')
            exe.chmod(0o755)
        for name in ("scripts/releases/run-thin-client.cmd", "scripts/prepare-thin-sandbox.sh",
                     "run-thin-client.sh", "run-thin-client.ps1", "LICENSE", "docs/release-install.md"):
            (source / name).parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(ROOT / name, source / name)
        with patch.object(release, "native_target", return_value=target), patch.object(release, "run"):
            release.client(source, directory, info, target)
        manifest = directory / (release.basename(info, target) + ".manifest.json")
        entry = json.loads(manifest.read_bytes())
        if bad_build:
            entry["sourceCommit"] = "c" * 40
            release.write_json(manifest, entry)
        feed = directory / "ao-client.json"
        release.write_json(feed, next(release.feeds([entry])))
        signature = release.signature(feed.read_bytes(), keys()["publicKey"], private_key=keys()["privateKey"])
        (directory / "ao-client.json.sig").write_text(signature + "\n")
        self.serve(tag, directory)
        return directory

    def install(self, *, public=False, windows=False, error=None, cpu=None):
        (self.work / "routes").write_text(json.dumps(self.routes))
        if windows:
            # Exercise the real pwsh 7.4 byte pipeline, RSA, ZIP and activation on Linux.
            # Substitute only Windows OS detection and the Start Menu COM writer.
            script = (ROOT / "install-client.ps1").read_text().replace("-not $IsWindows", "$false")
            script = script.replace("[Environment]::GetFolderPath('Programs')", "$HOME")
            start = script.index("            $link =")
            end = script.index("            [IO.File]::Move", start)
            script = script[:start] + '            Set-Content "$scratch/Orchestrator.lnk" "shortcut"\n' + script[end:]
            run = "$ErrorActionPreference='Stop'; "
            if public:
                run += """
                    function Invoke-WebRequest($Uri, $Headers, $OutFile) {
                        curl -q -fsSL --proto '=https' -H $Headers.Accept $Uri > $OutFile
                        if ($LASTEXITCODE) { throw 'Missing fixture' }
                    }
                    & ([scriptblock]::Create([Console]::In.ReadToEnd())) public
                """
            else:
                run += "[Console]::In.ReadToEnd() | Invoke-Expression"
            command = ["pwsh", "-NoProfile", "-NonInteractive", "-Command", run]
        else:
            script = (ROOT / "install-client.sh").read_text()
            if cpu:
                script = script.replace("platform.machine()", repr(cpu))
            command = ["bash", "-s", "--"] + (["public"] if public else [])
        result = subprocess.run(command, input=script, text=True, env=self.env, cwd=self.work, capture_output=True)
        output = result.stdout + result.stderr
        self.assertNotIn("simulated private diagnostic", output)
        self.assertFalse(list((self.home / ".ao").glob(".install-client-*")))
        if error:
            self.assertNotEqual(result.returncode, 0, output)
            self.assertIn(error, output)
        else:
            self.assertEqual(result.returncode, 0, output)
        return output

    def test_documented_bootstrap_propagates_download_failure(self):
        guide = (ROOT / "docs/release-install.md").read_text(encoding="utf-8")
        commands = [line for line in guide.splitlines() if "install-client.sh" in line and "| bash" in line]
        self.assertEqual(len(commands), 2)
        for program, status in (("gh", 17), ("curl", 22)):
            (self.work / program).write_text(f"#!/bin/sh\nexit {status}\n")
        for command in commands:
            with self.subTest(command=command):
                result = subprocess.run(["bash", "-c", command], cwd=self.work, env=self.env,
                                        text=True, capture_output=True)
                self.assertEqual(result.returncode, 17 if "gh api" in command else 22, result.stderr)

    def test_reinstall_rejects_invalid_version_line_endings(self):
        self.package()
        self.install()
        versions = self.root / "versions"
        for data in (b"v1.2.3", b"v1.2.3\r\n", b"v1.2.3\nv1.2.2", b"v1.2.3\nv1.2.2\r\n"):
            with self.subTest(data=data):
                versions.write_bytes(data)
                self.install(error="Invalid managed versions")
                self.assertEqual(versions.read_bytes(), data)

    def test_install_launch_reinstall_and_update(self):
        self.package()
        self.package("v2.0.0-rc.1")
        self.package("v1.9.0", WINDOWS)
        self.releases.append(dict(id=999, tag_name="v3.0.0", draft=True))
        state = self.home / ".ao/thin-client"
        state.mkdir(parents=True)
        hosts = state / "paired-hosts.json"
        hosts.write_text("keep")
        self.install()
        self.assertIn("already installed", self.install())
        self.assertEqual((self.root / "versions").read_bytes(), b"v1.2.3\n")
        self.assertIn(f'Exec="{self.root}/launch"', self.desktop.read_text())
        self.assertIn('StartupWMClass=orchestrator', self.desktop.read_text())
        self.assertFalse(self.desktop.with_name("ao-remote.desktop").exists())
        for override in ("", str(self.work / "custom data")):
            env = dict(self.env, PATH="/usr/bin:/bin", AO_DATA_DIR="wrong", ELECTRON_RUN_AS_NODE="1",
                       CHROME_DEVEL_SANDBOX="", AO_THIN_DATA_DIR=override)
            result = subprocess.run([self.root / "launch", "an argument"], env=env, cwd=self.work,
                                    check=True, capture_output=True, text=True)
            helper = result.stdout.splitlines()[2]
            if helper != "unset":
                self.assertIn(helper, ("/opt/google/chrome/chrome-sandbox", "/usr/lib/chromium/chrome-sandbox",
                                       "/usr/lib/chromium-browser/chrome-sandbox"))
                details = Path(helper).stat()
                self.assertEqual((details.st_uid, stat.S_IMODE(details.st_mode)), (0, 0o4755))
            self.assertEqual(result.stdout.splitlines(),
                             [override or str(state), "unset", helper, str(self.root), "an argument"])
        self.assertFalse(self.desktop.with_name("ao-remote.desktop").exists())
        self.package("v1.10.0")
        self.install()
        self.assertEqual((self.root / "versions").read_bytes(), (FIXTURES / "versions").read_bytes())
        self.assertEqual(json.loads((self.root / "install.json").read_bytes()), json.loads((FIXTURES / "install.json").read_bytes()))
        self.assertEqual(json.loads((self.root / "releases/v1.10.0/BUILD_INFO.json").read_bytes()),
                         json.loads((FIXTURES / "BUILD_INFO.json").read_bytes()))
        self.assertTrue((self.root / "releases/v1.2.3/ao-client.json.sig").exists())
        self.releases.pop()
        self.install(error="downgrade")
        self.assertEqual(hosts.read_text(), "keep")

    def test_public_pagination_and_omitted_component(self):
        self.package()
        self.releases.insert(0, dict(id=999, tag_name="v3.0.0", draft=False, prerelease=False))
        self.routes["/999/assets?per_page=100&page=1"] = []
        self.routes["?per_page=100&page=1"] = [dict(tag_name="ignored", draft=False)] * 100
        self.routes["?per_page=100&page=2"] = self.releases
        self.routes["/1/assets?per_page=100&page=2"] = self.routes["/1/assets?per_page=100&page=1"]
        self.routes["/1/assets?per_page=100&page=1"] = [dict(name="other")] * 100
        self.install(public=True)
        calls = (self.work / "requests").read_text()
        self.assertIn("curl /1/assets?per_page=100&page=2", calls)
        self.assertNotIn("gh ", calls)

    def test_invalid_downloads_leave_previous_install_active(self):
        self.package()
        self.install()
        directory = self.package("v1.2.4", bad_build=True)
        archive = next(directory.glob("*.tar.gz"))
        self.install(error="Embedded build identity")
        self.env["FAIL_DOWNLOAD"] = ".tar.gz"
        self.install(error="download failed")
        del self.env["FAIL_DOWNLOAD"]
        data = archive.read_bytes()
        archive.write_bytes(bytes(len(data)))
        self.install(error="digest")
        archive.write_bytes(data[:10])
        self.install(error="size")
        next(directory.glob("*.sha256")).write_text("corrupt")
        self.install(error="checksum")
        (directory / "ao-client.json").write_text("not even json")
        self.install(error="signature")
        self.assertEqual((self.root / "versions").read_bytes(), b"v1.2.3\n")
        self.assertFalse((self.root / "releases/v1.2.4").exists())

    def test_unsupported_cpu_prerequisites_and_unrelated_paths(self):
        self.install(cpu="aarch64", error="Unsupported platform")
        self.key.unlink()
        self.install(error="trusted RSA")
        self.key.write_text(keys()["publicKey"])
        self.desktop.parent.mkdir(parents=True)
        self.desktop.write_text("keep")
        self.install(error="existing shortcut")
        self.assertEqual(self.desktop.read_text(), "keep")
        self.root.mkdir(parents=True)
        (self.root / ".git").write_text("source")
        self.install(error="unrelated")
        self.assertEqual((self.root / ".git").read_text(), "source")
        self.assertFalse((self.work / "requests").exists())

    @unittest.skipIf(getattr(os, "geteuid", lambda: 0)() == 0, "requires unprivileged user")
    def test_permission_failure(self):
        parent = self.root.parent
        parent.mkdir(mode=0o500)
        try:
            self.install(error="Permission denied")
        finally:
            parent.chmod(0o700)
        self.assertFalse(self.root.exists())

    def test_activation_conflicts(self):
        self.package()
        self.install()
        self.package("v1.2.4")
        lock = self.root / ".activate"
        lock.mkdir()
        self.install(error="activation is in progress")
        lock.rmdir()
        other = self.root / "releases/v1.2.4"
        other.mkdir()
        (other / "sentinel").write_text("keep")
        self.install(error="existing release")
        self.assertEqual((other / "sentinel").read_text(), "keep")
        self.assertEqual((self.root / "versions").read_bytes(), b"v1.2.3\n")
        (self.root / "versions").write_text("../../other\n")
        self.install(error="Invalid managed versions")

    def test_macos_targets_and_application_launcher(self):
        script = (ROOT / "install-client.sh").read_text().split("<<'PYTHON'\n")[1].rsplit("\nPYTHON", 1)[0]
        module = {"__name__": "client_installer"}
        exec(script, module)
        module.update(HOME=self.home, ROOT=self.root)
        for cpu, arm, expected in (("arm64", b"1", "arm64"), ("x86_64", b"0", "x64"), ("x86_64", b"1", "arm64")):
            with patch("platform.system", return_value="Darwin"), patch("platform.machine", return_value=cpu), \
                    patch("subprocess.run") as sysctl:
                sysctl.return_value.stdout = arm
                self.assertEqual(module["native_target"](), "client-macos-" + expected)
        target = "client-macos-arm64"
        shortcut = module["shortcut_path"](target)
        module["create_shortcut"](shortcut, target)
        self.assertEqual(shortcut, self.home / "Applications/Orchestrator.app")
        self.root.mkdir(parents=True)
        launcher = self.root / "launch"
        launcher.write_text("#!/bin/bash\necho launched")
        launcher.chmod(0o755)
        self.assertEqual(subprocess.check_output([shortcut / "Contents/MacOS/launch"]), b"launched\n")

    def test_shared_feed_vectors(self):
        self.key.write_bytes((FEEDS / "public.pem").read_bytes())
        directory = self.work / "vectors"
        directory.mkdir()
        catalog = json.loads((FEEDS / "catalog.json").read_bytes())
        for stem, error in (("publisher", "identity"), ("target", "target"), ("desktop", "size")):
            with self.subTest(stem=stem):
                self.releases.clear()
                for name in catalog[stem]["assets"]:
                    (directory / name).write_text("fake")
                for suffix in (".json", ".json.sig"):
                    shutil.copyfile(FEEDS / (stem + suffix), directory / ("ao-client" + suffix))
                feed = json.loads((directory / "ao-client.json").read_bytes())
                entry = feed["targets"][0]
                release.write_json(directory / "ao-client-v1.2.3-linux-x64.manifest.json", {**INFO, **entry})
                (directory / "ao-client-v1.2.3-linux-x64.tar.gz.sha256").write_text(entry["sha256"] + "  " + entry["archive"])
                self.serve("v1.2.3", directory)
                self.install(error=error)

    @unittest.skipUnless(shutil.which("pwsh"), "PowerShell 7.4+ required")
    def test_public_powershell_pipeline(self):
        self.package(target=WINDOWS)
        self.install(windows=True, public=True)
        self.assertNotIn("gh ", (self.work / "requests").read_text())
        self.assertEqual(json.loads((self.root / "install.json").read_bytes())["access"], "public")

    @unittest.skipUnless(shutil.which("pwsh"), "PowerShell 7.4+ required")
    def test_powershell_pipeline(self):
        self.package(target=WINDOWS)
        self.package("v1.9.0")
        self.install(windows=True)
        self.assertIn("already installed", self.install(windows=True))
        directory = self.package("v1.10.0", WINDOWS)
        self.install(windows=True)
        self.assertEqual((self.root / "versions").read_bytes(), (FIXTURES / "versions").read_bytes())
        (directory / "ao-client.json").write_bytes(b"bad")
        self.install(windows=True, error="signature")


if __name__ == "__main__":
    unittest.main()
