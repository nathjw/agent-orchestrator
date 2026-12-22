"""Offline native installer tests. No connections to GitHub or the user's launchd."""
import json
import os
from pathlib import Path
import platform
import plistlib
import shutil
import sqlite3
import uuid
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
        self.home = Path(temp.name).resolve()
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

    def package(self, tag="v1.2.3", target=None, *, native=False, schema=INFO["schemaCompatibility"]):
        target = target or self.target
        info = {**INFO, "tag": tag, "version": tag[1:], "schemaCompatibility": schema}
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
            scripts = release.ROOT / "scripts"
            for name in ("daemon_state.py", "release_feed.py"):
                shutil.copyfile(scripts / name, tree / "install" / name)
            shutil.copyfile(scripts / "releases/update-macos.py", tree / "install/update-daemon.py")
            binary = tree / "daemon/ao"
            binary.write_text(f"""#!/bin/sh
case "$1" in
 version) echo '{info["sourceCommit"]}' ;;
 status) echo "{{\\"pid\\":42,\\"dataDir\\":\\"$AO_DATA_DIR\\",\\"runFile\\":\\"$AO_RUN_FILE\\",\\"state\\":\\"ready\\",\\"executablePath\\":\\"$0\\"}}" ;;
 *) echo "$AO_RUN_FILE|$AO_DATA_DIR|$AO_ACP_RUNTIME_DIR|$AO_DAEMON_UPDATE_MODE" ;;
esac
""")
            binary.chmod(0o700)
            node = tree / "acp-runtime/node/bin/node"
            node.write_text("#!/bin/sh\nexit 0")
            node.chmod(0o700)
            if native:
                # Exercise real Mach-O verification with a disposable CLI and no daemon.
                subprocess.run(["cc", "-x", "c", "-", "-o", binary], check=True, text=True, input=r'''#include <stdio.h>
#include <stdlib.h>
#include <string.h>
int main(int argc, char **argv) {
    if (!strcmp(argv[1], "status")) {
        printf("{\"state\":\"ready\",\"pid\":%d,\"dataDir\":\"%s\",\"runFile\":\"%s\",\"executablePath\":\"%s\"}",
               getenv("BAD_PID") ? 17 : 42, getenv("AO_DATA_DIR"), getenv("AO_RUN_FILE"), argv[0]);
    } else puts("COMMIT");
}
'''.replace("COMMIT", info["sourceCommit"]))
                shutil.copyfile(binary, node)
                adapter = tree / "acp-runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist"
                adapter.mkdir(parents=True)
                for name in ("index.js", "acp-agent.js"):
                    (adapter / name).write_text("fixture")
                release.write_json(tree / "acp-runtime/.ao-acp-runtime.json", {"signature": "c" * 64})
            with tarfile.open(bundle, "w:gz") as packed:
                packed.add(tree, "resources")
        release.finish(bundle, info, target)
        return bundle

    def bootstrap(self, *args):
        return subprocess.run(["bash", release.ROOT / "install-daemon.sh", *args], env=self.env,
                              cwd=self.home, capture_output=True, text=True, timeout=20)

    def published(self, tag=INFO["tag"]):
        bundle = self.package(tag)
        self.package(tag, target="daemon-macos-x64" if self.target.endswith("arm64") else "daemon-macos-arm64")
        manifests = [json.loads(p.read_bytes()) for p in bundle.parent.glob("*.manifest.json")]
        feed, = release.feeds(manifests)
        release.write_json(bundle.parent / "ao-daemon-macos.json", feed)
        assets = []
        routes = {"?per_page=100&page=1": [dict(tag_name=tag, draft=False, immutable=True, prerelease=False, id=1)],
                  "/1/assets?per_page=100&page=1": assets}
        for index, path in enumerate(sorted(bundle.parent.iterdir()), 10):
            assets.append(dict(id=index, name=path.name, state="uploaded", digest="sha256:" + release.digest(path)))
            routes[f"/assets/{index}"] = str(path)
        release.write_json(self.home / "routes", routes)
        return bundle

    def test_feed_selects_native_archive_and_registers_private_agent(self):
        bundle = self.published()
        result = self.bootstrap("--public")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads((self.root / "current/resources/BUILD_INFO.json").read_bytes())["target"], self.target)
        self.assertIn("AO_DAEMON_UPDATE_MODE=launchd", (self.root / "ao").read_text())
        receipt = json.loads((self.root / "current/resources/local-install.json").read_bytes())
        self.assertEqual((receipt["access"], receipt["bundleSHA256"]), ("public", release.digest(bundle)))
        self.assertTrue(Path(receipt["python"]).samefile(sys.executable))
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

    def test_manual_upgrade_migrates_pinned_launcher_only_for_published_release(self):
        result = self.bootstrap("--bundle", self.package())
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("AO_DAEMON_UPDATE_MODE=pinned", (self.root / "ao").read_text())
        self.published("v1.3.0")
        result = self.bootstrap("--public", "--update")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("AO_DAEMON_UPDATE_MODE=launchd", (self.root / "ao").read_text())

    def worker(self, *, schema=INFO["schemaCompatibility"]):
        self.published()
        result = self.bootstrap("--public")
        self.assertEqual(result.returncode, 0, result.stderr)
        sqlite3.connect(self.root / "data/ao.db").close()
        (self.root / "data/settings.json").write_text("{}")
        # The fake launchd only records the detached job. Run its exact arguments below.
        (self.home / "launchctl").write_text(r"""#!/bin/sh
echo "$@" >> "$HOME/calls"
case "$1" in
 print)
    case "$2" in gui/*/*) ;; *) exit 0 ;; esac
    test ! -f "$HOME/stopped" || exit 113
    printf '\tpath = %s/Library/LaunchAgents/io.nathanw.ao-host.plist\n\tprogram = %s/.ao/local-host/ao\n\tpid = 42\n' "$HOME" "$HOME"
    ;;
 bootout) touch "$HOME/stopped" ;;
 bootstrap) rm -f "$HOME/stopped" ;;
esac
""")
        tx = str(uuid.uuid4())
        stage = self.root / (".ao-update-" + tx)
        bundle = self.package("v1.3.0", native=True, schema=schema)
        manifest = json.loads(next(bundle.parent.glob("*.manifest.json")).read_bytes())
        release.write_json(bundle.parent / "ao-daemon-macos.json", next(release.feeds([manifest])))
        bundle.parent.rename(stage)
        archive = stage / bundle.name
        helper = self.root / "current/resources/install/update-daemon.py"
        subprocess.run([sys.executable, "-I", helper, "--detach", "--transaction", tx,
                        "--bundle", archive, "--pid", "42", "--tag", "v1.3.0",
                        "--sha256", release.digest(archive)], env=self.env, check=True)
        job = plistlib.loads((stage / "worker.plist").read_bytes())
        self.assertEqual(job["Label"], "io.nathanw.ao-update-" + tx)
        self.assertEqual(set(job["EnvironmentVariables"]), {"HOME", "PATH"})
        return job["ProgramArguments"], tx, archive

    def test_worker_switches_and_checks_the_started_process(self):
        command, tx, archive = self.worker()
        subprocess.run(command, env=self.env, check=True, timeout=20)
        status = json.loads((self.root / "update-status.json").read_bytes())
        self.assertEqual((status["phase"], status["transaction"]), ("ready", tx))
        self.assertTrue((Path(status["backup"]) / "settings.json").is_file())
        self.assertEqual((self.root / "current").resolve().name, "v1.3.0")
        receipt = json.loads((self.root / "current/resources/local-install.json").read_bytes())
        self.assertEqual(receipt["bundleSHA256"], release.digest(archive))

    def test_worker_rechecks_download_before_stopping(self):
        command, _, archive = self.worker()
        archive.write_bytes(b"wrong")
        result = subprocess.run(command, env=self.env, capture_output=True, timeout=20)
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn("bootout", (self.home / "calls").read_text())
        self.assertEqual(json.loads((self.root / "update-status.json").read_bytes())["phase"], "rejected")

    def test_worker_refuses_downgrade_after_possible_migration(self):
        command, _, _ = self.worker(schema="ao-sqlite-" + "f" * 40)
        result = subprocess.run(command, env=dict(self.env, BAD_PID="1"), capture_output=True, timeout=20)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(json.loads((self.root / "update-status.json").read_bytes())["phase"], "recovery-required")
        self.assertTrue((self.home / "stopped").exists())
        # An unresolved migration must also prevent a competing manual update.
        result = self.bootstrap("--update", "--bundle", self.package("v1.4.0"))
        self.assertIn("interrupted update", result.stderr)
        self.assertEqual((self.root / "current").resolve().name, "v1.3.0")

    def test_worker_rolls_back_a_failed_same_schema_restart(self):
        command, _, _ = self.worker()
        result = subprocess.run(command, env=dict(self.env, BAD_PID="1"), capture_output=True, timeout=20)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(json.loads((self.root / "update-status.json").read_bytes())["phase"], "rolled-back", result.stderr)
        self.assertEqual((self.root / "current").resolve().name, "v1.2.3")
        self.assertFalse((self.home / "stopped").exists())
