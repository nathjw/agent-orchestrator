"""Offline end-to-end client installers. Real release packaging, no GitHub."""
import json
import os
from pathlib import Path
import plistlib
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch

from test_release import INFO, client_license_fixtures, release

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
    if args[2].startswith("repos/"):
        assert args[1] == "api" and args[3:5] == ["--hostname", "github.com"]
        endpoint = args[2]
    else:
        assert args[1:4] == ["api", "--hostname", "github.com"]
        endpoint = args[4]
else:
    assert args[1:5] == ["-q", "-fsSL", "--proto", "=https"]
    assert args[-1].startswith("https://api.github.com/")
    endpoint = args[-1].split(".com/")[1]
assert endpoint.startswith("repos/nathjw/agent-orchestrator/releases")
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
    def test_gui_launcher_follows_versions_without_a_console(self):
        with tempfile.TemporaryDirectory(prefix="managed client ") as directory:
            root = Path(directory)
            launcher = root / "launch.exe"
            release.build_windows_launcher(ROOT, launcher)
            # IMAGE_SUBSYSTEM_WINDOWS_GUI, not a console application.
            image = launcher.read_bytes()
            pe = int.from_bytes(image[60:64], "little")
            self.assertEqual(int.from_bytes(image[pe+92:pe+94], "little"), 2)
            # The compiler embeds each ICO image as a separate RT_ICON.
            ico = (ROOT / "frontend/assets/icon.ico").read_bytes()
            frames = int.from_bytes(ico[4:6], "little")
            self.assertGreater(frames, 0)
            for i in range(frames):
                entry = ico[6 + i * 16:22 + i * 16]
                size, offset = int.from_bytes(entry[8:12], "little"), int.from_bytes(entry[12:16], "little")
                self.assertTrue(ico[offset:offset + size] in image, f"Missing embedded icon frame {i}")
            # The lookup must work before a versions file exists, without launching the app.
            programs = subprocess.check_output(["pwsh", "-NoProfile", "-NonInteractive", "-Command",
                                                "[Console]::Write([Environment]::GetFolderPath('Programs'))"])
            self.assertTrue(programs)
            self.assertEqual(subprocess.check_output([launcher, "--programs"], timeout=15), programs)
            fixture = root / "client.cs"
            fixture.write_text(r"""
using System;
using System.IO;
using System.Runtime.InteropServices;
class Client {
    [DllImport("kernel32.dll")] static extern IntPtr GetConsoleWindow();
    static void Main() {
        File.WriteAllLines("pending", new [] {
            AppDomain.CurrentDomain.BaseDirectory,
            Environment.GetEnvironmentVariable("AO_CLIENT_TAG"),
            Environment.GetEnvironmentVariable("AO_MANAGED_CLIENT_ROOT"),
            Environment.GetEnvironmentVariable("AO_DATA_DIR"),
            Environment.GetEnvironmentVariable("ELECTRON_RUN_AS_NODE") ?? "unset",
            GetConsoleWindow() == IntPtr.Zero ? "no console" : "console"
        });
        File.Move("pending", "result");
    }
}
""")
            compiler = Path(os.environ["SystemRoot"]) / "Microsoft.NET/Framework64/v4.0.30319/csc.exe"
            data = root / "custom profile"
            for tag in ("v1.0.0", "v2.0.0-rc.3"):
                app = root / "releases" / tag / "frontend/out/ao-remote-win32-x64"
                app.mkdir(parents=True)
                release.run([compiler, "/target:winexe", f"/out:{app / 'ao-remote.exe'}", fixture])
                (root / "versions").write_bytes(f"{tag}\nv0.9.0\n".encode())
                subprocess.run([launcher], cwd=app, check=True, timeout=15,
                               env=dict(os.environ, AO_THIN_DATA_DIR=str(data), ELECTRON_RUN_AS_NODE="1"))
                result = root / "result"
                for _ in range(100):
                    if result.exists():
                        break
                    time.sleep(0.05)
                folder, active, managed, profile, node, console = result.read_text(encoding="utf-8").splitlines()
                self.assertEqual((Path(folder), active, Path(managed), Path(profile), node, console),
                                 (app, tag, root, data, "unset", "no console"))
                result.unlink()

    def test_generated_launcher_selects_current_package(self):
        # Run just the installer's launcher writer, without touching the user profile or Start Menu.
        script = (ROOT / "install-client.ps1").read_text()
        start = script.index("@'\n@echo off")
        end = script.index("\n", script.index("'@ | Set-Content", start))
        with tempfile.TemporaryDirectory(prefix="managed client ") as directory:
            root = Path(directory)
            subprocess.run(["pwsh", "-NoProfile", "-NonInteractive", "-Command",
                            "$scratch = $PWD.Path\n" + script[start:end]], cwd=root, check=True)
            versions = root / "versions"
            shutil.copyfile(FIXTURES / "versions", versions)
            current, previous = versions.read_text().splitlines()
            preview = "v1.11.0-rc.3"
            for tag in (current, previous, preview):
                package = root / "releases" / tag
                package.mkdir(parents=True)
                (package / "run-thin-client.cmd").write_text(f"@echo {tag} %~1\n")
            for tag in (current, previous, preview):
                if tag != current:
                    versions.write_bytes(f"{tag}\n".encode("ascii"))
                result = subprocess.run(["cmd.exe", "/d", "/c", "launch.cmd", "test"], cwd=root,
                                        text=True, capture_output=True)
                self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
                self.assertEqual(result.stdout.strip(), f"{tag} test")
            versions.write_bytes(f"invalid\n{previous}\n".encode("ascii"))
            result = subprocess.run(["cmd.exe", "/d", "/c", "launch.cmd"], cwd=root, capture_output=True)
            self.assertEqual(result.returncode, 1)
            self.assertFalse(result.stdout)
            self.assertIn(b"Invalid active client version", result.stderr)


@unittest.skipUnless(sys.platform in ("darwin", "linux"), "POSIX application launcher")
class MacLauncherTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory(prefix="mac client ")
        self.addCleanup(tmp.cleanup)
        self.home = Path(tmp.name) / "home with spaces"
        self.home.mkdir()
        self.root = self.home / ".ao/client"
        self.contents = self.home / "Applications/Agent Orchestrator.app/Contents"
        self.plist = self.contents / "Info.plist"
        self.launch = self.contents / "MacOS/launch"
        script = (ROOT / "install-client.sh").read_text().split("<<'PYTHON'\n")[1].rsplit("\nPYTHON", 1)[0]
        module = {"__name__": "client_installer"}
        exec(script, module)
        module.update(HOME=self.home, ROOT=self.root)
        self.module = module

    def test_macos_targets(self):
        for cpu, arm, expected in (("arm64", b"1", "arm64"), ("x86_64", b"0", "x64"), ("x86_64", b"1", "arm64")):
            with patch("platform.system", return_value="Darwin"), patch("platform.machine", return_value=cpu), \
                    patch("subprocess.run") as sysctl:
                sysctl.return_value.stdout = arm
                self.assertEqual(self.module["native_target"](), "client-macos-" + expected)

    def install(self, tag="v1.2.3", arch="arm64"):
        target = "client-macos-" + arch

        def resolve(github, target, scratch, requested):
            (scratch / "ao-client.json").write_text(tag)
            return {**INFO, "tag": tag}, None, None

        def unpack(github, feed, entry, assets, scratch):
            package = scratch / "package"
            app = package / f"frontend/out/ao-remote-darwin-{arch}/ao-remote.app/Contents"
            for name in ("MacOS/ao-remote", "Resources/app.asar", "Resources/electron.icns", "Resources/Assets.car"):
                path = app / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(tag + name)
                path.chmod(0o755)
            (package / "scripts").mkdir()
            (package / "scripts/prepare-thin-sandbox.sh").write_text("helper")
            shutil.copy2(ROOT / "run-thin-client.sh", package)
            (scratch / "ao-client.json").rename(package / "ao-client.json")
            release.write_json(package / "BUILD_INFO.json", {**feed, "version": tag[1:], "target": target,
                                                            "profile": "remote-only"})
            self.module["check_package"](package, target, tag)
            return package

        self.module.update(native_target=lambda: target, resolve=resolve, unpack=unpack, GitHub=lambda access: None)
        with patch.object(sys, "argv", ["install-client.sh"]), patch("builtins.print") as output:
            self.module["install"]()
        return "\n".join(call.args[0] for call in output.call_args_list)

    def legacy_launcher(self):
        shutil.rmtree(self.contents / "Resources")
        self.plist.write_bytes(plistlib.dumps({
            "CFBundleIdentifier": "io.nathanw.orchestrator.launcher",
            "CFBundleName": "Agent Orchestrator", "CFBundlePackageType": "APPL",
            "CFBundleExecutable": "launch", "LSUIElement": True,
        }))

    def assert_launcher(self, tag):
        info = plistlib.loads(self.plist.read_bytes())
        self.assertEqual(info["CFBundlePackageType"], "APPL")
        self.assertFalse(info.get("LSUIElement"))
        self.assertEqual(info["CFBundleIconName"], "AppIcon")
        for name in (info["CFBundleIconFile"], "Assets.car"):
            self.assertEqual((self.contents / "Resources" / name).read_text(), tag + "Resources/" + name)
        self.assertTrue(os.access(self.launch, os.X_OK))

    def test_fresh_install_and_same_version_repair(self):
        self.install(arch="x64")
        self.assert_launcher("v1.2.3")
        self.legacy_launcher()
        self.assertIn("Repaired macOS launcher", self.install(arch="x64"))
        self.assert_launcher("v1.2.3")
        self.assertNotIn("Repaired", self.install(arch="x64"))
        self.assertIn(b"Usage:", subprocess.check_output([self.launch, "--help"]))
        self.assertEqual((self.root / "versions").read_text(), "v1.2.3\n")

    def test_interrupted_repair_only_reuses_matching_resources(self):
        self.install()
        self.legacy_launcher()
        # Simulate interruption after publishing Resources but before Info.plist.
        app = self.root / "releases/v1.2.3/frontend/out/ao-remote-darwin-arm64/ao-remote.app"
        resources = self.contents / "Resources"
        resources.mkdir()
        for name in ("electron.icns", "Assets.car"):
            shutil.copyfile(app / "Contents/Resources" / name, resources / name)
        icon = resources / "electron.icns"
        original = icon.read_bytes()
        icon.write_bytes(b"custom")
        self.assertNotIn("Repaired", self.install())
        self.assertEqual(icon.read_bytes(), b"custom")
        self.assertTrue(plistlib.loads(self.plist.read_bytes())["LSUIElement"])
        icon.write_bytes(original)
        self.assertIn("Repaired macOS launcher", self.install())
        self.assert_launcher("v1.2.3")

    def test_icon_bearing_upgrade_and_interrupted_pair_repair(self):
        self.install()
        self.assert_launcher("v1.2.3")
        icon = self.contents / "Resources/electron.icns"
        prior = icon.read_bytes()
        self.install("v1.2.4")
        self.assert_launcher("v1.2.4")
        icon.write_bytes(prior)
        self.install("v1.2.4")
        self.assert_launcher("v1.2.4")
        self.assertNotIn("Repaired", self.install("v1.2.4"))

    def test_upgrade_recovers_mixed_icons_after_previous_catalog_publish_failed(self):
        self.install()
        resources = self.contents / "Resources"
        replace = Path.replace

        def interrupt(path, destination):
            if destination == resources / "Assets.car":
                raise OSError("catalog busy")
            return replace(path, destination)

        with patch.object(Path, "replace", interrupt), patch("sys.stderr"):
            self.install("v1.2.4")
        self.assertEqual((resources / "electron.icns").read_text(), "v1.2.4Resources/electron.icns")
        self.assertEqual((resources / "Assets.car").read_text(), "v1.2.3Resources/Assets.car")
        self.install("v1.2.5")
        self.assert_launcher("v1.2.5")

    def test_failed_pointer_switch_keeps_previous_launcher(self):
        self.install()
        replace = Path.replace

        def interrupt(path, destination):
            if destination == self.root / "versions":
                raise OSError("activation interrupted")
            return replace(path, destination)

        with patch.object(Path, "replace", interrupt), self.assertRaisesRegex(OSError, "activation interrupted"):
            self.install("v1.2.4")
        self.assertEqual((self.root / "versions").read_text(), "v1.2.3\n")
        self.assert_launcher("v1.2.3")
        self.install("v1.2.4")
        self.assert_launcher("v1.2.4")

    def test_upgrade_preserves_custom_catalog_and_linked_icon(self):
        self.install()
        icon = self.contents / "Resources/electron.icns"
        catalog = self.contents / "Resources/Assets.car"
        original = catalog.read_bytes()
        catalog.write_bytes(b"custom")
        self.install("v1.2.4")
        self.assertEqual(icon.read_bytes(), b"v1.2.3Resources/electron.icns")
        self.assertEqual(catalog.read_bytes(), b"custom")
        catalog.write_bytes(original)
        other = self.home / "user artwork"
        icon.rename(other)
        icon.symlink_to(other)
        self.install("v1.2.5")
        self.assertTrue(icon.is_symlink())
        self.assertEqual(other.read_bytes(), b"v1.2.3Resources/electron.icns")
        self.assertEqual(catalog.read_bytes(), original)
        self.assertEqual((self.root / "versions").read_text(), "v1.2.5\nv1.2.4\n")

    def test_upgrade_repairs_legacy_launcher(self):
        self.install()
        self.legacy_launcher()
        self.install("v1.2.4")
        self.assert_launcher("v1.2.4")

    def test_reinstall_preserves_modified_and_symlinked_launchers(self):
        self.install()
        self.legacy_launcher()
        original = self.launch.read_bytes()
        self.launch.write_text("custom")
        self.install()
        self.assertEqual(self.launch.read_text(), "custom")
        self.assertFalse((self.contents / "Resources").exists())
        self.launch.write_bytes(original)
        other = self.home / "Other.app"
        self.contents.parent.rename(other)
        self.contents.parent.symlink_to(other)
        self.install()
        self.assertFalse((other / "Contents/Resources").exists())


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
                        POWERSHELL_TELEMETRY_OPTOUT="1")
        if "LD_LIBRARY_PATH" in os.environ:
            self.env["LD_LIBRARY_PATH"] = os.environ["LD_LIBRARY_PATH"]
        for name in ("gh", "curl"):
            path = self.work / name
            path.write_text("#!" + sys.executable + "\n" + TRANSPORT)
            path.chmod(0o755)
        self.releases = []
        self.routes = {"?per_page=100&page=1": self.releases}

    def serve(self, tag, directory):
        number = len(self.releases) + 1
        self.releases.append(dict(id=number, tag_name=tag, draft=False, immutable=True, prerelease="-" in tag))
        assets = []
        for index, path in enumerate(sorted(directory.iterdir())):
            asset = number * 1000 + index
            assets.append(dict(id=asset, name=path.name, state="uploaded", digest="sha256:" + release.digest(path)))
            self.routes[f"/assets/{asset}"] = str(path)
        self.routes[f"/{number}/assets?per_page=100&page=1"] = assets

    def package(self, tag="v1.2.3", target=LINUX, bad_build=False, real_app=None, legacy=False):
        directory = self.work / tag
        directory.mkdir()
        info = {**INFO, "tag": tag, "version": tag[1:]}
        source = self.work / "build"
        client_license_fixtures(source)
        app = source / "frontend/out" / release.client_package(target)[1]
        if real_app:
            app.parent.mkdir(parents=True, exist_ok=True)
            app.symlink_to(real_app)
        else:
            (app / "resources").mkdir(parents=True, exist_ok=True)
            (app / "resources/app.asar").write_bytes(b"asar")
            (app / "resources/icon.png").write_bytes(b"icon-" + tag.encode())
            exe = app / ("ao-remote.exe" if target == WINDOWS else "ao-remote")
            exe.write_text('#!/bin/sh\nprintf "%s\\n" "$AO_DATA_DIR" "${ELECTRON_RUN_AS_NODE-unset}" '
                           '"${CHROME_DEVEL_SANDBOX-unset}" "$AO_MANAGED_CLIENT_ROOT" "$@"\n')
            exe.chmod(0o755)
        for name in ("scripts/releases/run-thin-client.cmd", "scripts/prepare-thin-sandbox.sh",
                     "run-thin-client.sh", "run-thin-client.ps1", "LICENSE", "ACKNOWLEDGEMENTS.md", "docs/release-install.md"):
            (source / name).parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(ROOT / name, source / name)
        def launcher(_, path):
            path.write_text(tag)

        write_json = release.write_json

        def package_json(path, data):
            if legacy and path.name == "BUILD_INFO.json":
                data.pop("managedDesktopName", None)
            write_json(path, data)

        with patch.object(release, "write_json", side_effect=package_json), \
                patch.object(release, "native_target", return_value=target), patch.object(release, "run"), \
                patch.object(release, "build_windows_launcher", side_effect=launcher):
            release.client(source, directory, info, target)
        manifest = directory / (release.basename(info, target) + ".manifest.json")
        entry = json.loads(manifest.read_bytes())
        if bad_build:
            entry["sourceCommit"] = "c" * 40
            release.write_json(manifest, entry)
        feed = directory / "ao-client.json"
        release.write_json(feed, next(release.feeds([entry])))
        self.serve(tag, directory)
        return directory

    def install(self, *, access="gh", windows=False, error=None, cpu=None, version=None):
        (self.work / "routes").write_text(json.dumps(self.routes))
        # Both offline desktop packages are x64 fixtures, even on an ARM64 daemon runner.
        if windows:
            # Exercise the real pwsh 7.4 byte pipeline, ZIP and activation on Linux.
            # Substitute platform detection and the Start Menu COM writer.
            script = (ROOT / "install-client.ps1").read_text().replace("-not $IsWindows", "$false")
            script = script.replace("[Runtime.InteropServices.RuntimeInformation]::OSArchitecture", repr(cpu or "X64"))
            script = script.replace("[Environment]::GetFolderPath('Programs')", "$HOME")
            script = script.replace("(New-Object -ComObject WScript.Shell)", "$shell")
            run = """
                $ErrorActionPreference='Stop'
                $shell = [pscustomobject]@{}
                $shell | Add-Member ScriptMethod CreateShortcut {
                    param($file)
                    $link = if (Test-Path -LiteralPath $file) {
                        Get-Content -LiteralPath $file -Raw | ConvertFrom-Json
                    } else {
                        [pscustomobject]@{TargetPath=''; WorkingDirectory=''; IconLocation=''; Arguments=''}
                    }
                    $link | Add-Member ScriptMethod Save {
                        $this | ConvertTo-Json | Set-Content -LiteralPath $file
                    }.GetNewClosure()
                    return $link
                }
            """
            if access != "gh":
                run += """
                    function Invoke-WebRequest($Uri, $Headers, $OutFile) {
                        curl -q -fsSL --proto '=https' -H $Headers.Accept $Uri > $OutFile
                        if ($LASTEXITCODE) { throw 'Missing fixture' }
                    }
                """
            run += "& ([scriptblock]::Create([Console]::In.ReadToEnd()))"
            if access:
                run += " " + access
            if version is not None:
                self.env["REQUESTED_VERSION"] = version
                run += " -Version $env:REQUESTED_VERSION"
            command = ["pwsh", "-NoProfile", "-NonInteractive", "-Command", run]
        else:
            script = (ROOT / "install-client.sh").read_text()
            script = script.replace("platform.machine()", repr(cpu or "x86_64"))
            command = ["bash", "-s", "--"] + ([access] if access else [])
            if version is not None:
                command.extend(["--version", version])
        result = subprocess.run(command, input=script, text=True, env=self.env, cwd=self.work, capture_output=True)
        output = result.stdout + result.stderr
        self.assertNotIn("simulated private diagnostic", output)
        self.assertFalse(list((self.home / ".ao").glob(".install-client-*")), output)
        if error:
            self.assertNotEqual(result.returncode, 0, output)
            self.assertIn(error, output)
        else:
            self.assertEqual(result.returncode, 0, output)
        return output

    def test_documented_bootstrap_checks_installer_before_execution(self):
        guide = "\n".join((ROOT / name).read_text(encoding="utf-8") for name in ("README.md", "docs/release-install.md"))
        commands = [block for block in re.findall(r"```bash\n(.*?)\n```", guide, re.S) if "releases/" in block]
        self.assertEqual(len(commands), 3)
        script = self.work / "fixture"
        script.write_text('echo "$@" > ran\n')
        ran = self.work / "ran"
        for command in commands:
            client = "install-client.sh" in command
            name = "install-client.sh" if client else "install-daemon.sh"
            asset = dict(id=12, name=name, state="uploaded", digest="sha256:" + release.digest(script))
            latest = dict(immutable=True, assets=[asset])
            for case in ("valid", "mutable", "tampered", "interrupted"):
                with self.subTest(name=name, case=case):
                    latest["immutable"] = case != "mutable"
                    actual = dict(asset, digest="sha256:bad") if case == "tampered" else asset
                    latest["assets"] = [actual]
                    (self.work / "routes").write_text(json.dumps({"/latest": latest, "/assets/12": str(script)}))
                    env = dict(self.env, FAIL_DOWNLOAD="fixture" if case == "interrupted" else "never")
                    result = subprocess.run(["bash", "-c", command], cwd=self.work, env=env, text=True, capture_output=True)
                    if case == "valid":
                        self.assertEqual(result.returncode, 0, result.stderr)
                        expected = "public" if client else "--public" + (" --update" if "--update" in command else "")
                        self.assertEqual(ran.read_text().strip(), expected)
                        ran.unlink()
                    else:
                        self.assertNotEqual(result.returncode, 0)
                        self.assertFalse(ran.exists())

    def test_private_bootstrap_stops_on_signature_failure(self):
        guide = (ROOT / "docs/release-install.md").read_text()
        commands = [block for block in re.findall(r"```bash\n(.*?)\n```", guide, re.S) if "gh release download" in block]
        self.assertEqual(len(commands), 2)
        (self.work / "gh").write_text("""#!/bin/bash
if [[ $2 == download ]]; then
  echo 'touch ran' > "$8/$6"
else
  exit 17
fi
""")
        for command in commands:
            result = subprocess.run(["bash", "-c", command], cwd=self.work, env=self.env, text=True, capture_output=True)
            self.assertEqual(result.returncode, 17, result.stderr)
            self.assertFalse((self.work / "ran").exists())

    def test_reinstall_rejects_invalid_version_line_endings(self):
        self.package()
        self.install()
        versions = self.root / "versions"
        for data in (b"v1.2.3", b"v1.2.3\r\n", b"v1.2.3\nv1.2.2", b"v1.2.3\nv1.2.2\r\n"):
            with self.subTest(data=data):
                versions.write_bytes(data)
                self.install(error="Invalid managed versions")
                self.assertEqual(versions.read_bytes(), data)

    def assert_shortcut(self, tag):
        self.assertEqual((self.root / "versions").read_text().splitlines()[0], tag)
        entry = dict(line.split("=", 1) for line in self.desktop.read_text().splitlines() if "=" in line)
        self.assertEqual(entry["Exec"], f'"{self.root}/launch"')
        self.assertEqual(entry["StartupWMClass"], "ao-managed-client")
        icon = Path(entry["Icon"])
        package = self.root / "releases" / tag / "frontend/out/ao-remote-linux-x64/resources/icon.png"
        self.assertEqual(icon, package)
        self.assertEqual(icon.read_bytes(), b"icon-" + tag.encode())
        self.assertEqual((self.root / "icon.png").read_bytes(), icon.read_bytes())
        return self.root / "icon.png"

    def test_explicit_legacy_release_keeps_its_window_class_until_upgrade(self):
        self.package("v0.6.2", legacy=True)
        self.package("v1.2.3")
        self.install(version="v0.6.2")
        self.assertIn("StartupWMClass=orchestrator\n", self.desktop.read_text())
        (self.root / "icon.png").unlink()
        self.install(version="v0.6.2")
        self.assertIn("StartupWMClass=orchestrator\n", self.desktop.read_text())
        self.assertEqual((self.root / "icon.png").read_bytes(), b"icon-v0.6.2")
        self.install()
        self.assert_shortcut("v1.2.3")

    def test_pinned_launcher_tracks_upgrades_and_retries_stale_installs(self):
        data = self.work / "custom XDG path"
        self.env["XDG_DATA_HOME"] = str(data)
        self.desktop = data / "applications" / self.desktop.name
        self.package()
        self.install()
        icon = self.assert_shortcut("v1.2.3")
        first = icon.read_bytes()
        legacy = re.sub(r"^Icon=.*$", f"Icon={icon}", self.desktop.read_text(), flags=re.M)
        self.desktop.write_text(legacy.replace("=ao-managed-client", "=orchestrator"))
        other = self.desktop.with_name("ao-remote.desktop")
        other.write_text("unmanaged")
        self.package("v1.2.4")
        self.install()
        self.assert_shortcut("v1.2.4")
        self.package("v1.2.5")
        self.install()
        # An installation affected since initial install can be several
        # releases behind, including older than the rollback tag.
        icon.write_bytes(first)
        self.desktop.write_text(legacy.replace("=ao-managed-client", "=orchestrator"))
        self.install()
        self.assert_shortcut("v1.2.5")
        identity = (self.desktop.stat().st_ino, icon.stat().st_ino)
        self.install()
        self.assertEqual(identity, (self.desktop.stat().st_ino, icon.stat().st_ino))
        self.assertEqual(other.read_text(), "unmanaged")
        icon.unlink()
        self.install()
        self.assert_shortcut("v1.2.5")

    @unittest.skipIf(getattr(os, "geteuid", lambda: 0)() == 0, "requires unprivileged user")
    def test_unwritable_launcher_does_not_block_upgrade_or_later_repair(self):
        self.package()
        self.install()
        self.package("v1.2.4")
        self.desktop.parent.chmod(0o500)
        try:
            self.assertIn("Could not refresh", self.install())
            self.assertEqual((self.root / "versions").read_text(), "v1.2.4\nv1.2.3\n")
            self.assertIn(f'Exec="{self.root}/launch"', self.desktop.read_text())
            self.assertIn("Usage:", subprocess.check_output([self.root / "launch", "--help"], text=True))
            self.assertFalse((self.root / ".activate").exists())
        finally:
            self.desktop.parent.chmod(0o700)
        self.install()
        self.assert_shortcut("v1.2.4")

    def test_upgrade_leaves_custom_artwork_entries_and_links_alone(self):
        self.package()
        self.install()
        icon = self.assert_shortcut("v1.2.3")
        old = icon.read_bytes()
        icon.write_bytes(b"custom")
        self.package("v1.2.4")
        self.install()
        self.assertEqual(icon.read_bytes(), b"custom")
        icon.write_bytes(old)
        target = self.home / "artwork"
        icon.rename(target)
        icon.symlink_to(target)
        self.install()
        self.assertTrue(icon.is_symlink())
        self.assertEqual(target.read_bytes(), old)
        icon.unlink()
        target.rename(icon)
        entry = self.desktop.read_text()
        self.desktop.write_text(entry + "Actions=Custom;\n")
        self.install()
        self.assertEqual(icon.read_bytes(), old)
        self.assertEqual(self.desktop.read_text(), entry + "Actions=Custom;\n")
        self.desktop.write_text(entry)
        self.desktop.rename(target)
        self.desktop.symlink_to(target)
        self.install()
        self.assertTrue(self.desktop.is_symlink())
        self.assertEqual(icon.read_bytes(), old)
        self.assertEqual(target.read_text(), entry)
        self.assertEqual((self.root / "versions").read_text(), "v1.2.4\nv1.2.3\n")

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
        self.assertIn('Name=Agent Orchestrator\n', self.desktop.read_text())
        self.assertIn('StartupWMClass=ao-managed-client', self.desktop.read_text())
        self.assertFalse(self.desktop.with_name("ao-remote.desktop").exists())
        # The packaged shell launcher detects its CPU independently of the installer.
        uname = self.work / "uname"
        uname.write_text('#!/bin/sh\nif [ "$1" = -m ]; then echo x86_64; else exec /usr/bin/uname "$@"; fi\n')
        uname.chmod(0o755)
        for override in ("", str(self.work / "custom data")):
            env = dict(self.env, PATH=f"{self.work}:/usr/bin:/bin", AO_DATA_DIR="wrong", ELECTRON_RUN_AS_NODE="1",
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
        self.assertTrue((self.root / "releases/v1.2.3/ao-client.json").exists())
        self.releases.pop()
        self.install(error="downgrade")
        self.assertEqual(hosts.read_text(), "keep")

    def test_new_install_defaults_to_public_and_preserves_receipt_on_reinstall(self):
        self.package()
        self.install(access=None)
        self.assertIn("already installed", self.install(access=None))
        self.assertNotIn("gh ", (self.work / "requests").read_text())
        self.assertEqual(json.loads((self.root / "install.json").read_bytes())["access"], "public")
        self.install(access="gh", error="incompatible installation")

    def test_public_pagination_and_omitted_component(self):
        self.package()
        self.releases.insert(0, dict(id=999, tag_name="v3.0.0", draft=False, immutable=True, prerelease=False))
        self.routes["/999/assets?per_page=100&page=1"] = []
        self.routes["?per_page=100&page=1"] = [dict(tag_name="ignored", draft=False)] * 100
        self.routes["?per_page=100&page=2"] = self.releases
        self.routes["/1/assets?per_page=100&page=2"] = self.routes["/1/assets?per_page=100&page=1"]
        self.routes["/1/assets?per_page=100&page=1"] = [dict(name="other")] * 100
        self.install(access="public")
        calls = (self.work / "requests").read_text()
        self.assertIn("curl /1/assets?per_page=100&page=2", calls)
        self.assertNotIn("gh ", calls)

    def check_exact_versions(self, target):
        windows = target == WINDOWS
        def install(**kwargs):
            return self.install(windows=windows, **kwargs)

        stable, preview, newer = "v0.9.0", "v1.0.0-rc.1", "v1.0.0-rc.10"
        self.package(stable, target)
        assets = self.package(preview, target)
        self.package(newer, target)
        self.package("v1.0.0", target)
        self.releases.append(dict(id=999, tag_name="v1.0.0-rc.2", draft=True, prerelease=True))
        install(version=stable)
        launcher = self.root / ("launch.cmd" if windows else "launch")
        launcher.write_text("old launcher")
        install(version=preview)
        self.assertNotEqual(launcher.read_text(), "old launcher")
        if not windows:
            self.assertIn("Usage:", subprocess.check_output([launcher, "--help"], text=True))
        self.assertIn("already installed", install(version=preview))
        install(version="v1.0.0-rc.2", error="No matching published")
        install(version="v1.0.0-rc.4", error="No matching published")
        install(version="v1.0.0-rc.01", error="version tag")
        self.assertEqual((self.root / "versions").read_text(), f"{preview}\n{stable}\n")
        feed = assets / "ao-client.json"
        release.write_json(feed, {**json.loads(feed.read_bytes()), "channel": "stable"})
        install(version=preview, error="SHA-256 mismatch" if target == WINDOWS else "feed digest mismatch")
        install(version=newer)
        install(version=stable, error="downgrade")
        install()
        self.assertEqual((self.root / "versions").read_text(), f"v1.0.0\n{newer}\n")

    def test_exact_versions(self):
        self.check_exact_versions(LINUX)

    @unittest.skipUnless(shutil.which("pwsh"), "PowerShell 7.4+ required")
    def test_powershell_exact_versions(self):
        self.check_exact_versions(WINDOWS)

    def test_requires_immutable_release_and_github_archive_digest(self):
        self.package()
        self.releases[0]["immutable"] = False
        self.install(error="No matching published")
        self.releases[0]["immutable"] = True
        for row in self.routes["/1/assets?per_page=100&page=1"]:
            if row["name"].endswith(".tar.gz"):
                row["digest"] = "sha256:" + "0" * 64
        self.install(error="archive digest mismatch")
        self.assertFalse(self.root.exists())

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
        self.install(error="feed digest mismatch")
        self.assertEqual((self.root / "versions").read_bytes(), b"v1.2.3\n")
        self.assertFalse((self.root / "releases/v1.2.4").exists())
        self.assert_shortcut("v1.2.3")

    def test_unsupported_cpu_prerequisites_and_unrelated_paths(self):
        self.install(cpu="aarch64", error="Unsupported platform")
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
        # The desktop publishes its completed journal as a hard link.
        journal = self.root / "update.json"
        journal.write_text("{}")
        os.link(journal, lock)
        self.install(error="activation is in progress")
        self.assertTrue(lock.samefile(journal))
        self.assert_shortcut("v1.2.3")
        lock.unlink()
        other = self.root / "releases/v1.2.4"
        other.mkdir()
        (other / "sentinel").write_text("keep")
        self.install(error="existing release")
        self.assertEqual((other / "sentinel").read_text(), "keep")
        self.assertEqual((self.root / "versions").read_bytes(), b"v1.2.3\n")
        (self.root / "versions").write_text("../../other\n")
        self.install(error="Invalid managed versions")

    def test_shared_feed_vectors(self):
        directory = self.work / "vectors"
        directory.mkdir()
        catalog = json.loads((FEEDS / "catalog.json").read_bytes())
        for stem, error in (("publisher", "identity"), ("target", "target"), ("desktop", "size")):
            with self.subTest(stem=stem):
                self.releases.clear()
                for name in catalog[stem]["assets"]:
                    (directory / name).write_text("fake")
                shutil.copyfile(FEEDS / (stem + ".json"), directory / "ao-client.json")
                feed = json.loads((directory / "ao-client.json").read_bytes())
                entry = feed["targets"][0]
                release.write_json(directory / "ao-client-v1.2.3-linux-x64.manifest.json", {**INFO, **entry})
                (directory / "ao-client-v1.2.3-linux-x64.tar.gz.sha256").write_text(entry["sha256"] + "  " + entry["archive"])
                self.serve("v1.2.3", directory)
                self.install(error=error)

    @unittest.skipUnless(shutil.which("pwsh"), "PowerShell 7.4+ required")
    def test_public_powershell_pipeline(self):
        self.package("v1.0.0-rc.1", WINDOWS)
        self.install(windows=True, access=None, version="v1.0.0-rc.1")
        shortcut = self.home / "Agent Orchestrator.lnk"
        self.assertEqual(json.loads(shortcut.read_text())["TargetPath"], str(self.root / "launch.exe"))
        self.package("v1.0.0", WINDOWS)
        self.install(windows=True, access=None)
        self.assertEqual(json.loads(shortcut.read_text())["TargetPath"], str(self.root / "launch.exe"))
        self.assertNotIn("gh ", (self.work / "requests").read_text())
        self.assertEqual(json.loads((self.root / "install.json").read_bytes())["access"], "public")

    @unittest.skipUnless(shutil.which("pwsh"), "PowerShell 7.4+ required")
    def test_powershell_pipeline(self):
        self.install(windows=True, cpu="Arm64", error="Unsupported platform")
        self.package(target=WINDOWS)
        self.package("v1.9.0")
        self.install(windows=True)
        shortcut = self.home / "Agent Orchestrator.lnk"
        link = json.loads(shortcut.read_text())
        self.assertEqual(link["TargetPath"], str(self.root / "launch.exe"))
        self.assertEqual((self.root / "launch.exe").read_text(), "v1.2.3")
        self.assertIn("already installed", self.install(windows=True))
        shortcut.write_text(json.dumps({**link, "TargetPath": "unrelated"}))
        directory = self.package("v1.10.0", WINDOWS)
        self.install(windows=True)
        self.assertEqual(json.loads(shortcut.read_text())["TargetPath"], "unrelated")
        self.assertEqual((self.root / "launch.exe").read_text(), "v1.10.0")
        self.assertEqual((self.root / "versions").read_bytes(), (FIXTURES / "versions").read_bytes())
        (directory / "ao-client.json").write_text("{}")
        self.install(windows=True, error="SHA-256 mismatch")


if __name__ == "__main__":
    unittest.main()
