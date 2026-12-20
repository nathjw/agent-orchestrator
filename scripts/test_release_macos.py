"""Offline native installer tests. No connections to GitHub or the user's launchd."""
import json
import os
from pathlib import Path
import platform
import plistlib
import subprocess
import sys
import tarfile
import tempfile
import unittest

from test_release import INFO, release
from test_release_client import TRANSPORT


@unittest.skipUnless(sys.platform == "darwin", "macOS installer")
class MacInstallerTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix="Mac home ")
        self.addCleanup(temp.cleanup)
        self.home = Path(temp.name)
        self.root = self.home / ".ao/local-host"
        self.plist = self.home / "Library/LaunchAgents/io.nathanw.ao-host.plist"
        self.target = "daemon-macos-" + ("arm64" if platform.machine() == "arm64" else "x64")
        self.env = {"HOME": str(self.home), "PATH": f"{self.home}:{os.environ['PATH']}"}
        for name, content in {
            "curl": "#!" + sys.executable + "\n" + TRANSPORT,
            "codesign": "#!/bin/sh\nexit 0",
            "launchctl": """#!/bin/sh
echo "$@" >> "$HOME/calls"
case "$1 $2" in
  "print gui/"*/*) exit 113 ;;
esac
""",
        }.items():
            (self.home / name).write_text(content)
            (self.home / name).chmod(0o700)

    def package(self, tag="v1.2.3", target=None):
        target = target or self.target
        info = {**INFO, "tag": tag, "version": tag[1:]}
        out = self.home / tag
        out.mkdir(exist_ok=True)
        bundle = out / release.archive_name(info, target)
        with tempfile.TemporaryDirectory() as tmp:
            tree = Path(tmp) / "resources"
            for name in ("install", "daemon", "acp-runtime/node/bin"):
                (tree / name).mkdir(parents=True)
            release.write_json(tree / "BUILD_INFO.json", {**info, "target": target})
            (tree / "install/install-daemon.py").write_bytes(
                (release.ROOT / "scripts/releases/install-macos.py").read_bytes())
            binary = tree / "daemon/ao"
            binary.write_text(f"""#!/bin/sh
case "$1" in
 version) echo '{info["sourceCommit"]}' ;;
 status) echo "{{\\"state\\":\\"ready\\",\\"executablePath\\":\\"$0\\"}}" ;;
 *) echo "$AO_RUN_FILE|$AO_DATA_DIR|$AO_ACP_RUNTIME_DIR|$AO_DAEMON_UPDATE_MODE" ;;
esac
""")
            binary.chmod(0o700)
            node = tree / "acp-runtime/node/bin/node"
            node.write_text("#!/bin/sh\nexit 0")
            node.chmod(0o700)
            with tarfile.open(bundle, "w:gz") as packed:
                packed.add(tree, "resources")
        release.finish(bundle, info, target)
        return bundle

    def bootstrap(self, *args):
        return subprocess.run(["bash", release.ROOT / "install-daemon.sh", *args], env=self.env,
                              cwd=self.home, capture_output=True, text=True, timeout=20)

    def test_feed_selects_native_archive_and_registers_private_agent(self):
        bundle = self.package()
        self.package(target="daemon-macos-x64" if self.target.endswith("arm64") else "daemon-macos-arm64")
        manifests = [json.loads(p.read_bytes()) for p in bundle.parent.glob("*.manifest.json")]
        feed, = release.feeds(manifests)
        release.write_json(bundle.parent / "ao-daemon-macos.json", feed)
        assets = []
        routes = {"?per_page=100&page=1": [dict(tag_name=INFO["tag"], draft=False, prerelease=False, id=1)],
                  "/1/assets?per_page=100&page=1": assets}
        for index, path in enumerate(sorted(bundle.parent.iterdir()), 10):
            assets.append(dict(id=index, name=path.name, state="uploaded"))
            routes[f"/assets/{index}"] = str(path)
        release.write_json(self.home / "routes", routes)
        result = self.bootstrap("--public")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads((self.root / "current/resources/BUILD_INFO.json").read_bytes())["target"], self.target)
        agent = plistlib.loads(self.plist.read_bytes())
        self.assertEqual(agent["ProgramArguments"], [str(self.root / "ao"), "daemon"])
        self.assertEqual(set(agent["EnvironmentVariables"]), {"HOME", "PATH"})
        self.assertIn(f"bootstrap gui/{os.getuid()} {self.plist}", (self.home / "calls").read_text())
        self.assertEqual(self.root.stat().st_mode & 0o077, 0)
        self.assertNotEqual(self.bootstrap("--bundle", bundle).returncode, 0)

    def test_foreground_update_honors_live_lock_and_retains_data(self):
        bundle = self.package()
        result = self.bootstrap("--foreground", "--bundle", bundle)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(subprocess.check_output([self.root / "ao"], text=True).strip(),
                         f"{self.root}/running.json|{self.root}/data|{self.root}/current/resources/acp-runtime|pinned")
        sentinel = self.root / "data/fixture"
        sentinel.write_text("kept")
        newer = self.package("v1.3.0")
        import fcntl
        with (self.root / "data/daemon.lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            self.assertIn("Stop the daemon", self.bootstrap("--bundle", newer, "--update").stderr)
        self.assertEqual((self.root / "current").resolve().name, "v1.2.3")
        result = self.bootstrap("--update", "--bundle", newer)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((self.root / "current").resolve().name, "v1.3.0")
        self.assertEqual(sentinel.read_text(), "kept")
        self.assertIn("newer daemon", self.bootstrap("--update", "--bundle", bundle).stderr)
        self.assertFalse(self.plist.exists())
        self.assertFalse((self.home / "calls").exists())

    def test_invalid_inputs_do_not_create_state_or_replace_a_service(self):
        bundle = self.package()
        for option in ("--sandbox", "--adopt"):
            self.assertIn("require Linux", self.bootstrap(option).stderr)
        self.plist.parent.mkdir(parents=True)
        self.plist.write_text("foreign")
        self.assertIn("Refusing to overwrite", self.bootstrap("--bundle", bundle).stderr)
        self.assertEqual(self.plist.read_text(), "foreign")
        bundle.write_bytes(b"damaged")
        self.assertIn("SHA-256 mismatch", self.bootstrap("--bundle", bundle).stderr)
        self.assertFalse(self.root.exists())
