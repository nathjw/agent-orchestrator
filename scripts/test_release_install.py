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
from test_release_client import TRANSPORT

installer = module("install_release", HERE / "releases/install-daemon.py")
local = installer.updater()
COMMIT = "a" * 40
ARCH = local.linux_arch()
FEED = f"ao-{local.release_component()}.json"


def package_release(home, tag, **fields):
    def build(source, exported, dockerfile, info, platform):
        resources = home / "resources"
        fixture(resources, ARCH)
        version = f"{info['version']} commit {COMMIT} built {info['sourceDate']}"
        for binary in ("daemon/ao", "acp-runtime/node/bin/node", "tmux/bin/tmux"):
            (resources / binary).write_text("#!/bin/sh\necho " + version + "\n")
        packager.package_bundle(resources, exported, COMMIT, info["schemaCompatibility"], ARCH)

    directory = home / tag
    directory.mkdir()
    info = dict(INFO, tag=tag, version=tag[1:])
    with patch.object(release, "docker_build", side_effect=build):
        release.daemon(HERE.parent, directory, info, "daemon-linux-" + ARCH)
    manifest = json.loads(next(directory.glob("*.manifest.json")).read_bytes())
    release.write_json(directory / FEED, {**next(release.feeds([manifest])), **fields})
    return directory / manifest["archive"]


@unittest.skipUnless(sys.platform == "linux", "Linux daemon installer")
class InstallTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.home = Path(self.temp.name)
        self.root = self.home / ".ao/new host"
        self.bundle = package_release(self.home, INFO["tag"])
        self.version = f"{INFO['version']} commit {COMMIT} built {INFO['sourceDate']}"
        self.args = argparse.Namespace(root=self.root, bundle=self.bundle, foreground=False, update=False,
                                       service="ao-host.service", timeout=1)
        patch.object(local.Path, "home", return_value=self.home).start()
        patch.dict(os.environ, XDG_CONFIG_HOME=str(self.home / ".config")).start()
        self.command = patch.object(local, "command", side_effect=lambda args, **kw:
            "90-ao-update-guard.conf" if "ExecCondition" in args else
            "LoadState=not-found\nFragmentPath=" if "show" in args else self.version).start()
        self.ready = patch.object(local, "wait_ready").start()
        self.addCleanup(patch.stopall)

    def test_prerequisites_reject_incompatible_hosts(self):
        with patch.object(local.os, "confstr", return_value="glibc 2.35"):
            with self.assertRaisesRegex(ValueError, "glibc"):
                local.prerequisites()
        with patch.object(local.shutil, "which", return_value=None):
            with self.assertRaisesRegex(ValueError, "Git"):
                local.prerequisites(True)
        with patch.object(local.shutil, "which", side_effect=lambda name: name == "git"):
            with self.assertRaisesRegex(ValueError, "systemd"):
                local.prerequisites()
            local.prerequisites(True)

    def test_install_sets_runtime_and_preserves_service_process_lifecycle(self):
        installer.install(self.args, local)
        self.assertTrue((self.root / "current").is_symlink())
        wrapper = (self.root / "ao").read_text()
        for name in ("AO_DATA_DIR", "AO_RUN_FILE", "AO_ACP_RUNTIME_DIR", "AO_TMUX_BINARY"):
            self.assertIn(name, wrapper)
        self.assertIn("KillMode=process", (self.root / "ao-host.service").read_text())
        self.assertEqual((self.root / "ao").stat().st_mode & 0o777, 0o700)
        self.ready.assert_called_once()

    def test_adopt_source_and_update_keeps_the_unit_and_wrapper(self):
        installer.install(self.args, local)
        data = self.root / "data"
        (data / "ao.db").touch()
        (data / "settings.json").write_text('{"keep":true}')
        original = {path: path.read_bytes() for path in (self.root / "ao", self.root / self.args.service)}
        unit = {"ExecStart": f"{{ path={self.root}/ao ; argv[]={self.root}/ao daemon ; }}",
                "ActiveState": "inactive", "KillMode": "process", "FragmentPath": str(self.root / self.args.service)}
        self.ready.return_value = {"ready": True, "pairedHost": None}
        source = packager.package_bundle(self.home / "resources", self.home / "source", COMMIT, INFO["schemaCompatibility"], ARCH)
        with patch.object(local, "service_info", return_value=unit), patch.object(local, "service_action") as action:
            local.main(["--root", str(self.root), "--bundle", str(source)])
            action.reset_mock()
            self.args.update = True
            self.args.adopt = False
            with self.assertRaisesRegex(ValueError, "pinned"):
                installer.install(self.args, local)
            action.assert_not_called()
            self.args.adopt = True
            installer.install(self.args, local)
            self.args.adopt = False
            self.args.bundle = package_release(self.home, "v1.2.4")
            self.version = self.version.replace("1.2.3", "1.2.4")
            installer.install(self.args, local)
            self.assertEqual([call.args[1] for call in action.call_args_list], ["stop", "start"] * 2)
        for path, content in original.items():
            self.assertEqual(path.read_bytes(), content)
        receipt = local.read_json(self.root / "current/resources/local-install.json")
        self.assertEqual(receipt["managedBy"], "release")
        self.assertEqual(receipt["tag"], "v1.2.4")
        self.assertEqual(local.read_json(data / "settings.json"), {"keep": True})
        self.assertEqual(local.read_json(self.root / "update-status.json")["phase"], "ready")

    def test_sandbox_migration_reuses_data_and_restores_offline(self):
        root = self.home / "persistent"
        data = root / "data"
        (data / "mobile").mkdir(parents=True)
        (data / "ao.db").touch()
        (data / "mobile/identity.json").write_text('{"hostId":"retained"}')
        (data / "mobile/config.json").write_text('{"enabled":true,"loopbackOnly":false}')
        self.args.root, self.args.sandbox = root, True
        with patch.object(local, "SANDBOX_ROOT", root), patch.dict(os.environ, AO_DAEMON_RELEASE_ACCESS="gh"):
            installer.install(self.args, local)
            service = root / "ao-host.service"
            self.assertIn("AO_DAEMON_RELEASE_ACCESS=gh", service.read_text())
            self.assertIn("WorkingDirectory=/data/workspace", service.read_text())
            self.assertIn(str(self.home / ".ao/running.json"), (root / "ao").read_text())
            self.assertEqual(local.read_json(data / "mobile/identity.json")["hostId"], "retained")
            status = local.read_json(root / "update-status.json")
            self.assertTrue((Path(status["backup"]) / "ao.db").exists())
            target = (root / "current").resolve()
            unit = {"ExecStart": f"{{ path={root}/ao ; argv[]={root}/ao daemon ; }}",
                    "ActiveState": "inactive", "KillMode": "process", "FragmentPath": str(service)}
            with patch.object(local, "service_info", return_value=unit):
                self.command.reset_mock()
                installer.restore_sandbox(local, 1)
                self.command.assert_any_call(["systemctl", "--user", "link", service])
                self.command.assert_any_call(["systemctl", "--user", "enable", "--now", service.name])
                self.assertEqual((root / "current").resolve(), target)
                self.ready.assert_called_with(root, service.name, target, 1)
                local.write_json(root / "update-status.json", {"phase": "starting"})
                with self.assertRaisesRegex(ValueError, "interrupted"):
                    installer.restore_sandbox(local, 1)

    def test_sandbox_migration_failure_allows_only_safe_legacy_restarts(self):
        previous = self.home / ".ao/host/current/resources/BUILD_INFO.json"
        previous.parent.mkdir(parents=True)
        incompatible = "ao-sqlite-" + "c" * 40
        for failure in ("link", "daemon-reload", "enable", "readiness", "pairing", "legacy-bundle",
                        "schema", "unknown", "disable", "active"):
            with self.subTest(failure=failure):
                root = self.home / failure
                self.args.root, self.args.sandbox = root, True
                data = root / "data"
                (data / "mobile").mkdir(parents=True)
                (data / "ao.db").touch()
                identity = data / "mobile/identity.json"
                identity.write_text('{"hostId":"original"}')
                old = dict(INFO, tag="v1.2.2")
                if failure in ("schema", "link"):
                    old["schemaCompatibility"] = incompatible
                if failure == "unknown":
                    del old["schemaCompatibility"]
                if failure == "legacy-bundle":
                    previous.unlink(missing_ok=True)
                    local.write_json(previous.with_name("asb-bundle.json"), {"compatibility": old["schemaCompatibility"]})
                else:
                    local.write_json(previous, old)
                self.command.reset_mock()
                self.ready.reset_mock()

                def command(args, **kwargs):
                    if "show" in args:
                        if failure == "active" and self.ready.called:
                            return "LoadState=not-found\nFragmentPath=\nActiveState=active\nMainPID=42"
                        return "LoadState=not-found\nFragmentPath=\nActiveState=inactive\nMainPID=0"
                    if failure in args:
                        raise subprocess.CalledProcessError(1, args)
                    return self.version

                def ready(*args):
                    if failure == "pairing":
                        identity.write_text('{"hostId":"changed"}')
                    else:
                        raise ValueError("readiness failed")

                self.command.side_effect, self.ready.side_effect = command, ready
                with patch.object(local, "SANDBOX_ROOT", root):
                    with self.assertRaises(ValueError):
                        installer.install(self.args, local)
                    backups = list((data / "private-update-backups").iterdir())
                    self.assertEqual(len(backups), 1)
                    self.assertTrue((backups[0] / "ao.db").is_file())
                    self.assertTrue((data / "ao.db").exists())
                    disabled = any("disable" in call.args[0] for call in self.command.call_args_list)
                    self.assertEqual(disabled, failure != "link")
                    if failure in ("schema", "unknown", "disable", "active"):
                        self.assertEqual(local.read_json(root / "update-status.json")["phase"], "recovery-required")
                        with self.assertRaisesRegex(ValueError, "interrupted"):
                            installer.restore_sandbox(local, 1)
                        continue
                    # The ASB legacy restart guard requires all three markers absent.
                    for name in ("update-status.json", "ao-host.service", "current", "ao", "releases"):
                        self.assertFalse(os.path.lexists(root / name), name)
                    self.assertEqual(local.read_json(identity)["hostId"], "original")
                    self.ready.side_effect = None
                    self.command.side_effect = lambda args, **kw: (
                        "LoadState=not-found\nFragmentPath=" if "show" in args else self.version)
                    installer.install(self.args, local)
                    self.assertEqual(local.read_json(root / "update-status.json")["phase"], "ready")

    def test_sandbox_update_retains_selected_release_on_next_launch(self):
        root = self.home / "persistent"
        (root / "data/mobile").mkdir(parents=True)
        (root / "data/ao.db").touch()
        (root / "data/mobile/config.json").write_text('{"enabled":true,"loopbackOnly":false}')
        self.args.root, self.args.sandbox = root, True
        service = root / self.args.service
        unit = {"ExecStart": f"{{ path={root}/ao ; argv[]={root}/ao daemon ; }}",
                "ActiveState": "inactive", "KillMode": "process", "FragmentPath": str(service)}
        self.ready.return_value = {"ready": True, "pairedHost": "http://127.0.0.1:3011"}
        with patch.object(local, "SANDBOX_ROOT", root), patch.object(local, "service_info", return_value=unit):
            installer.install(self.args, local)
            previous = (root / "current").resolve()
            archive = package_release(self.home, "v1.2.4")
            self.version = self.version.replace("1.2.3", "1.2.4")
            with patch.object(local, "service_action") as action:
                local.update_release(root, service.name, archive, "v1.2.4", local.digest(archive), timeout=1,
                                     transaction="guest-update")
                self.assertEqual([call.args[1] for call in action.call_args_list], ["stop", "start"])
            status = local.read_json(root / "update-status.json")
            self.assertEqual((status["phase"], status["transaction"]), ("ready", "guest-update"))
            updated = (root / "current").resolve()
            self.assertNotEqual(updated, previous)
            installer.restore_sandbox(local, 1)
            self.ready.assert_called_with(root, service.name, updated, 1)
            self.assertEqual(local.read_json(updated / "resources/local-install.json")["tag"], "v1.2.4")

    def test_sandbox_migration_rejects_redirected_data(self):
        self.root.mkdir(parents=True)
        target = self.home / ".ao/existing"
        target.mkdir()
        (self.root / "data").symlink_to(target)
        self.args.sandbox = True
        with patch.object(local, "SANDBOX_ROOT", self.root):
            with self.assertRaisesRegex(ValueError, "redirected"):
                installer.install(self.args, local)
        self.command.assert_not_called()
        self.assertEqual(list(target.iterdir()), [])

    def test_sandbox_reopen_does_not_restart_active_service(self):
        self.root.mkdir(parents=True)
        self.args.sandbox = True
        with patch.object(local, "SANDBOX_ROOT", self.root):
            installer.install(self.args, local)
            self.command.reset_mock()
            with patch.object(installer, "unit_status", return_value={"LoadState": "loaded"}), patch.object(
                    local, "preflight", return_value=((self.root / "current").resolve(), {}, True)):
                installer.restore_sandbox(local, 1)
            self.command.assert_not_called()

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
        with self.assertRaisesRegex(ValueError, "SHA-256"):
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

    def test_service_keeps_selected_release_access(self):
        for access in ("public", "gh"):
            with self.subTest(access=access), patch.dict(os.environ, AO_DAEMON_RELEASE_ACCESS=access):
                self.args.root = self.home / ".ao" / access
                installer.install(self.args, local)
                service = (self.args.root / self.args.service).read_text()
                self.assertIn(f"Environment=AO_DAEMON_RELEASE_ACCESS={access}\n", service)

    def test_systemd_path_escapes_percent_specifiers(self):
        self.assertIn("with%%percent", installer.unit(self.home / "with%percent"))

    def test_systemd_not_found_exit_status_is_accepted_only_with_properties(self):
        def command(args, **kwargs):
            if "show" in args:
                raise subprocess.CalledProcessError(4, args, output="LoadState=not-found\nFragmentPath=")
            return self.version
        self.command.side_effect = command
        installer.install(self.args, local)
        self.ready.assert_called_once()

    def test_failed_service_link_never_stops_another_installation(self):
        def command(args, **kwargs):
            if "show" in args:
                return "LoadState=not-found\nFragmentPath="
            if "link" in args:
                raise subprocess.CalledProcessError(1, args, stderr="File exists")
            return self.version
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
        self.releases = []
        self.routes = {"?per_page=100&page=1": self.releases}
        for name in ("gh", "curl"):
            path = self.home / name
            path.write_text("#!" + sys.executable + "\n" + TRANSPORT)
            path.chmod(0o755)

    def package(self, tag, **fields):
        archive = package_release(self.home, tag, **fields)
        directory = archive.parent
        number = len(self.releases) + 1
        self.releases.append(dict(id=number, tag_name=tag, draft=False, immutable=True, prerelease="-" in tag))
        assets = []
        for index, path in enumerate(sorted(directory.iterdir())):
            asset = number * 1000 + index
            assets.append(dict(id=asset, name=path.name, state="uploaded", digest="sha256:" + release.digest(path)))
            self.routes[f"/assets/{asset}"] = str(path)
        self.routes[f"/{number}/assets?per_page=100&page=1"] = assets
        return archive

    def bootstrap(self, *args):
        (self.home / "routes").write_text(json.dumps(self.routes))
        return subprocess.run(["bash", "-s", "--", "--foreground", *args], capture_output=True, text=True,
                              input=(HERE.parent / "install-daemon.sh").read_text(), cwd=self.home,
                              env=dict(os.environ, HOME=str(self.home), PATH=f"{self.home}:{os.environ['PATH']}"))

    def test_packaged_helper_detaches_and_rechecks_the_selected_download(self):
        archive = self.package("v1.2.3")
        result = self.bootstrap()
        self.assertEqual(result.returncode, 0, result.stderr)
        root = self.cli.parent
        helper = root / "current/resources/install/update-daemon.py"
        manager = self.home / "systemd-run"
        manager.write_text('#!/bin/sh\nprintf "%s\\n" "$@" > "$HOME/args"\n')
        manager.chmod(0o755)
        env = dict(HOME=str(self.home), PATH=f"{self.home}:{os.environ['PATH']}")
        command = [sys.executable, "-I", str(helper), "--bundle", str(archive),
                   "--tag", "v1.2.3", "--sha256", release.digest(archive)]
        subprocess.run([*command, "--detach"], env=env, check=True)
        submitted = (self.home / "args").read_text().splitlines()
        self.assertEqual(submitted[:4], ["--user", "--collect", "--property=Type=exec", "--"])
        self.assertEqual(submitted[6], str(helper.resolve()))
        self.assertNotIn("--detach", submitted)
        transaction = "9e5dc32c-8b61-40e2-8231-09279284c331"
        subprocess.run([*command, "--detach", "--transaction", transaction], env=env, check=True)
        named = (self.home / "args").read_text().splitlines()
        self.assertEqual(named[3], "--unit=ao-update-" + transaction)
        self.assertEqual(named[5:], [*submitted[4:], "--transaction", transaction])
        (root / "ao-host.service").write_text(installer.unit(root))
        (root / "data/ao.db").touch()
        systemctl = self.home / "systemctl"
        systemctl.write_text(f"""#!/bin/sh
test "$2" = show || exit 1
echo "FragmentPath={root}/ao-host.service"
echo "ExecStart={{ path={root}/ao ; }}"
echo "KillMode=process"
echo "ActiveState=inactive"
""")
        systemctl.chmod(0o755)
        result = subprocess.run(submitted[4:], env=env, capture_output=True, text=True)
        self.assertIn("Already installed", result.stdout, result.stderr)
        old = self.package("v1.0.0")
        result = subprocess.run([*command[:4], str(old), "--tag", "v1.0.0", "--sha256", release.digest(old)],
                                env=env, capture_output=True, text=True)
        self.assertIn("downgrade", result.stderr)
        archive.write_bytes(b"bad")
        result = subprocess.run(named[5:], env=env, capture_output=True, text=True)
        self.assertIn("SHA-256", result.stderr)
        status = local.read_json(root / "update-status.json")
        self.assertEqual(status["phase"], "rejected")
        self.assertEqual(status["transaction"], transaction)

    def test_private_stable_installs_without_checkout_and_is_repeatable(self):
        self.package("v1.2.3")
        selected = self.package("v1.10.0")
        self.package("v1.11.0", apiCompatibility={"min": 2, "max": 3})
        self.package("v1.9.0")
        self.package("v3.0.0-rc.1")
        self.package("v4.0.0")
        self.releases[-1]["draft"] = True
        self.package("v5.0.0")
        self.releases[-1]["prerelease"] = True
        self.releases.append(dict(id=99, tag_name="v6.0.0", draft=False, immutable=True, prerelease=False))
        self.routes["/99/assets?per_page=100&page=1"] = [dict(name="ao-client.json")]
        result = self.bootstrap("--gh")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(self.cli.is_file())
        self.assertNotIn("curl ", (self.home / "requests").read_text())
        current = self.cli.parent / "current"
        for path in selected.parent.iterdir():
            self.assertEqual(path.read_bytes(), (current / "download" / path.name).read_bytes())
        self.assertIn("Already installed: v1.10.0", self.bootstrap("--gh").stdout)
        self.assertFalse((self.cli.parent / "ao-host.service").exists())

    def test_public_preview_requires_explicit_tag(self):
        self.package("v1.2.3-rc.1")
        self.assertIn("No compatible published", self.bootstrap("--public").stderr)
        self.assertFalse(self.cli.exists())
        result = self.bootstrap("--tag", "v1.2.3-rc.1")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(self.cli.is_file())
        self.assertNotIn("gh ", (self.home / "requests").read_text())

    def test_auth_failure_or_interrupted_download_never_installs(self):
        self.package("v1.2.3")
        for suffix in (FEED, ".tar.gz"):
            with patch.dict(os.environ, FAIL_DOWNLOAD=suffix):
                result = self.bootstrap("--gh")
            self.assertIn("gh auth status", result.stderr)
            self.assertNotIn("simulated private diagnostic", result.stderr)
            self.assertFalse(self.cli.exists())

    def test_reject_mutable_release_and_untrusted_feed(self):
        self.package("v1.2.3")
        self.releases[0]["immutable"] = False
        self.assertIn("No compatible published", self.bootstrap().stderr)
        self.releases[0]["immutable"] = True
        for row in self.routes["/1/assets?per_page=100&page=1"]:
            if row["name"] == FEED:
                row["digest"] = "sha256:" + "0" * 64
        self.assertIn("feed digest mismatch", self.bootstrap().stderr)
        self.assertFalse(self.cli.exists())

    def test_damaged_archive_rejected_before_install(self):
        archive = self.package("v1.2.3")
        archive.write_bytes(b"x" * archive.stat().st_size)
        self.assertIn("SHA-256 mismatch", self.bootstrap().stderr)
        self.assertFalse(self.cli.exists())

    def test_feed_and_manifest_rejected_before_install(self):
        archive = self.package("v1.2.3")
        path = archive.parent / FEED
        original = local.read_json(path)
        for fields in (dict(publisher="foreign"), dict(schemaCompatibility="unknown"),
                       dict(component="client"), dict(apiCompatibility={"min": True, "max": 1}),
                       dict(targets=[{**original["targets"][0], "target": "daemon-linux-x64" if ARCH == "arm64" else "daemon-linux-arm64"}])):
            with self.subTest(fields=fields):
                release.write_json(path, {**original, **fields})
                self.assertNotEqual(self.bootstrap().returncode, 0)
                self.assertFalse(self.cli.exists())
        release.write_json(path, original)
        manifest = next(archive.parent.glob("*.manifest.json"))
        release.write_json(manifest, {**local.read_json(manifest), "sourceDate": "other"})
        self.assertIn("identity mismatch", self.bootstrap().stderr)
        self.assertFalse(self.cli.exists())

    def test_private_version_requires_published_matching_tag(self):
        tag = "v0.1.0-rc.3"
        self.package(tag)
        self.releases[0]["draft"] = True
        self.assertIn("published daemon release", self.bootstrap("--gh", "--version", tag).stderr)
        self.releases[0]["draft"] = False
        self.assertIn("No compatible published", self.bootstrap("--gh", "--version", "v0.1.0-rc.2").stderr)
        self.assertFalse(self.cli.exists())
        result = self.bootstrap("--gh", "--version", tag)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(self.cli.is_file())


if __name__ == "__main__":
    unittest.main()
