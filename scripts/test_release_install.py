"""Fresh installation tests use fake bundles, scratch HOME and mocked systemd."""
import argparse
import json
import os
from pathlib import Path
import sys
import subprocess
import tempfile
import unittest
from unittest.mock import patch

from test_asb_daemon import HERE, fixture, module, packager
from test_release import INFO, release

installer = module("install_release", HERE / "releases/install-daemon.py")
local = installer.updater()
COMMIT = "a" * 40


@unittest.skipUnless(sys.platform == "linux", "Linux daemon installer")
class InstallTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.home = Path(self.temp.name)
        self.root = self.home / ".ao/new host"
        resources = self.home / "build/resources"
        fixture(resources)
        self.bundle = packager.package_bundle(resources, self.home / "artifacts", COMMIT, "ao-sqlite-" + "b" * 40)
        self.args = argparse.Namespace(root=self.root, bundle=self.bundle, foreground=False,
                                       service="ao-host.service", timeout=1)
        patch.object(local.Path, "home", return_value=self.home).start()
        self.command = patch.object(local, "command", side_effect=lambda args, **kw:
            "LoadState=not-found\nFragmentPath=" if "show" in args else "ao version commit " + COMMIT).start()
        self.ready = patch.object(local, "wait_ready").start()
        self.addCleanup(patch.stopall)

    def test_install_sets_runtime_and_preserves_service_process_lifecycle(self):
        installer.install(self.args, local)
        self.assertTrue((self.root / "current").is_symlink())
        wrapper = (self.root / "ao").read_text()
        for name in ("AO_DATA_DIR", "AO_RUN_FILE", "AO_ACP_RUNTIME_DIR", "AO_TMUX_BINARY"):
            self.assertIn(name, wrapper)
        self.assertIn("KillMode=process", (self.root / "ao-host.service").read_text())
        self.assertEqual((self.root / "ao").stat().st_mode & 0o777, 0o700)
        self.ready.assert_called_once()

    def test_foreground_install_does_not_touch_service_manager(self):
        self.args.foreground = True
        installer.install(self.args, local)
        self.assertTrue((self.root / "ao").exists())
        self.assertFalse((self.root / "ao-host.service").exists())
        self.assertFalse(any("systemctl" in call.args[0] for call in self.command.call_args_list))
        self.ready.assert_not_called()

    def test_existing_installation_and_service_are_not_overwritten(self):
        self.root.mkdir(parents=True)
        (self.root / "sentinel").write_text("keep")
        with self.assertRaisesRegex(ValueError, "new directory"):
            installer.install(self.args, local)
        self.command.assert_not_called()
        (self.root / "sentinel").unlink()
        self.root.rmdir()
        self.command.side_effect = lambda *a, **k: "LoadState=loaded\nFragmentPath=/another/host"
        with self.assertRaisesRegex(ValueError, "Service already exists"):
            installer.install(self.args, local)
        self.assertFalse(self.root.exists())

    def test_invalid_bundle_never_activates_installation(self):
        self.bundle.write_bytes(b"corrupt")
        with self.assertRaisesRegex(ValueError, "checksum"):
            installer.install(self.args, local)
        self.assertFalse(self.root.exists())
        self.assertFalse(any("enable" in call.args[0] for call in self.command.call_args_list))

    def test_startup_failure_stops_service_and_retains_diagnostics(self):
        self.ready.side_effect = ValueError("not ready")
        with self.assertRaisesRegex(ValueError, "startup failed"):
            installer.install(self.args, local)
        self.assertTrue((self.root / "ao").exists())
        self.assertIn(["systemctl", "--user", "disable", "--now", "ao-host.service"],
                      [call.args[0] for call in self.command.call_args_list])

    def test_systemd_path_escapes_percent_specifiers(self):
        self.assertIn("with%%percent", installer.unit(self.home / "with%percent"))

    def test_systemd_not_found_exit_status_is_accepted_only_with_properties(self):
        def command(args, **kwargs):
            if "show" in args:
                raise subprocess.CalledProcessError(4, args, output="LoadState=not-found\nFragmentPath=")
            return "ao version commit " + COMMIT
        self.command.side_effect = command
        installer.install(self.args, local)
        self.ready.assert_called_once()

    def test_failed_service_link_never_stops_another_installation(self):
        def command(args, **kwargs):
            if "show" in args:
                return "LoadState=not-found\nFragmentPath="
            if "link" in args:
                raise subprocess.CalledProcessError(1, args, stderr="File exists")
            return "ao version commit " + COMMIT
        self.command.side_effect = command
        with self.assertRaisesRegex(ValueError, "startup failed"):
            installer.install(self.args, local)
        self.assertFalse(any("disable" in call.args[0] for call in self.command.call_args_list))


@unittest.skipUnless(sys.platform == "linux", "Linux daemon bootstrap")
class BootstrapTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.home = Path(temp.name)
        self.cli = self.home / ".ao/local-host/ao"
        self.assets = self.home / "assets"
        self.assets.mkdir()
        # Simulate only the network and native binaries. Use the real release
        # packager, feed, piped script and bundled foreground installer.
        for name, script in {
            "gh": ('if [[ "$1 $2" == "release view" ]]; then echo "${DRAFT:-false}"; exit; fi\n'
                   'test "$1 $2" = "release download" || exit 1\ncp "$HOME/assets/${@: -3:1}" "${@: -1}/"'),
            "curl": 'url=${@: -1}\ncp "$HOME/assets/${url##*/}" "${@: -2:1}"',
        }.items():
            path = self.home / name
            path.write_text("#!/bin/bash\n" + script + "\n")
            path.chmod(0o755)

    def package(self, tag):
        def build(source, exported, dockerfile, info):
            resources = self.home / "resources"
            fixture(resources)
            for binary in ("daemon/ao", "acp-runtime/node/bin/node", "tmux/bin/tmux"):
                (resources / binary).write_text("#!/bin/sh\necho " + COMMIT + "\n")
            packager.package_bundle(resources, exported, COMMIT, info["schemaCompatibility"])

        info = dict(INFO, tag=tag, version=tag[1:])
        with patch.object(release, "docker_build", side_effect=build):
            release.daemon(HERE.parent, self.assets, info)
        manifest = json.loads(next(self.assets.glob("*.manifest.json")).read_bytes())
        release.write_json(self.assets / "ao-daemon.json", next(release.feeds([manifest])))
        return self.assets / manifest["archive"]

    def bootstrap(self, *args):
        return subprocess.run(["bash", "-s", "--", "--foreground", *args], capture_output=True, text=True,
                              input=(HERE.parent / "install-daemon.sh").read_text(),
                              env=dict(os.environ, HOME=str(self.home), PATH=f"{self.home}:{os.environ['PATH']}"))

    def test_private_stable_installs_without_checkout(self):
        self.package("v1.2.3")
        result = self.bootstrap()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(self.cli.is_file())

    def test_public_preview_requires_explicit_tag(self):
        self.package("v1.2.3-rc.1")
        self.assertIn("Unexpected daemon release", self.bootstrap("--public").stderr)
        self.assertFalse(self.cli.exists())
        result = self.bootstrap("--public", "--tag", "v1.2.3-rc.1")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(self.cli.is_file())

    def test_damaged_archive_rejected_before_install(self):
        archive = self.package("v1.2.3")
        archive.write_bytes(b"x" * archive.stat().st_size)
        self.assertIn("SHA-256 mismatch", self.bootstrap().stderr)
        self.assertFalse(self.cli.exists())

    def test_private_version_requires_published_matching_tag(self):
        tag = "v0.1.0-rc.3"
        self.package(tag)
        with patch.dict(os.environ, DRAFT="true"):
            self.assertIn("published daemon release", self.bootstrap("--version", tag).stderr)
        self.assertIn("Unexpected daemon release", self.bootstrap("--version", "v0.1.0-rc.2").stderr)
        self.assertFalse(self.cli.exists())
        result = self.bootstrap("--version", tag)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(self.cli.is_file())


if __name__ == "__main__":
    unittest.main()
