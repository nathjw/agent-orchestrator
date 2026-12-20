"""Local deployment boundaries; no real services, credentials or network calls."""
import argparse
from contextlib import closing, redirect_stderr
import errno
import hashlib
import io
import json
import os
from pathlib import Path
import shlex
import sqlite3
import subprocess
import sys
import tarfile
import tempfile
import unittest
import urllib.error
from unittest.mock import MagicMock, patch

from test_asb_daemon import HERE, fixture, module, packager

local = module("local_daemon", HERE / "local-daemon.py")
wait_ready_impl = local.wait_ready
OLD = "a" * 40
NEW = "b" * 40
SCHEMA = "ao-sqlite-" + "c" * 40


@unittest.skipUnless(sys.platform == "linux", "Linux systemd user-service updater")
class DeploymentTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.home = Path(self.temp.name) / "home"
        self.root = self.home / ".ao/local-host"
        self.old = self.root / "releases/old"
        fixture(self.old / "resources", local.linux_arch())
        packager.package_bundle(self.old / "resources", self.home / "old-artifacts", OLD, SCHEMA, local.linux_arch())
        self.metadata = local.read_json(self.old / "resources/asb-bundle.json")
        (self.root / "current").symlink_to(self.old)
        (self.root / "ao").write_text("#!/bin/sh\n")
        (self.root / "ao-host.service").write_text("[Service]\nKillMode=process\n")
        data = self.root / "data"
        data.mkdir()
        with closing(sqlite3.connect(data / "ao.db")) as db, db:
            db.execute("create table saved_history(id text primary key, content text)")
            db.execute("insert into saved_history values('native-session', 'keep this history')")
        (data / "artifacts").mkdir()
        (data / "artifacts/report.md").write_text("keep this report")
        (data / "mobile").mkdir()
        local.write_json(data / "mobile/config.json", {"enabled": True, "loopbackOnly": True,
                         "password": "private-test-password", "lastPort": 3011})
        (data / "settings.json").write_text('{"approval":"bypass"}')
        local.write_json(data / "mobile/access-devices.json", {"devices": [{"id": "desktop", "tokenHash": "fixture"}]})
        local.write_json(data / "mobile/identity.json", {"hostId": "host"})
        self.unit = {"ExecStart": f"{{ path={self.root}/ao ; argv[]={self.root}/ao daemon ; }}",
                     "FragmentPath": str(self.root / "ao-host.service"), "KillMode": "process", "ActiveState": "active", "MainPID": "123"}
        self.addCleanup(patch.stopall)
        patch.object(local.Path, "home", return_value=self.home).start()
        self.actions = []
        self.config = self.home / "user config"
        patch.dict(os.environ, XDG_CONFIG_HOME=str(self.config)).start()
        self.guard = self.config / "systemd/user/ao-host.service.d/90-ao-update-guard.conf"
        patch.object(local, "service_action", side_effect=lambda service, action: self.actions.append(action)).start()
        patch.object(local, "service_info", return_value=self.unit).start()
        def command(args, **kwargs):
            if "ExecCondition" in args:
                return str(self.guard)
            if args[-2:] == ["status", "--json"]:
                return json.dumps({"state": "ready", "pid": 123, "dataDir": str(data), "runFile": str(self.root / "running.json"), "executablePath": str((self.root / "current").resolve() / "resources/daemon/ao")})
            return "ao private (commit " + NEW + ")"
        patch.object(local, "command", side_effect=command).start()
        self.wait = patch.object(local, "wait_ready", return_value={"ready": True, "sourceCommit": NEW, "pairedHost": "http://127.0.0.1:3011"}).start()

    def bundle(self, compatibility=SCHEMA):
        resources = self.home / "package/resources"
        resources.mkdir(parents=True, exist_ok=True)
        fixture(resources, local.linux_arch())
        return packager.package_bundle(resources, self.home / "artifacts", NEW, compatibility, local.linux_arch())

    def deploy(self, bundle):
        return local.deploy(self.root, "ao-host.service", bundle, self.old, self.metadata, True, 1)

    def test_success_backups_history_and_credentials_and_keeps_artifacts(self):
        result = self.deploy(self.bundle())
        self.assertEqual(self.actions, ["stop", "start"])
        self.assertFalse(self.guard.exists())
        self.assertNotEqual((self.root / "current").resolve(), self.old)
        backup = Path(result["backup"])
        with closing(sqlite3.connect(backup / "ao.db")) as db:
            self.assertEqual(db.execute("select * from saved_history").fetchall(), [("native-session", "keep this history")])
        self.assertEqual((backup / "mobile/config.json").read_bytes(), (self.root / "data/mobile/config.json").read_bytes())
        for name in ("mobile/access-devices.json", "mobile/identity.json"):
            self.assertEqual((backup / name).read_bytes(), (self.root / "data" / name).read_bytes())
        with closing(sqlite3.connect(self.root / "data/ao.db")) as db:
            self.assertEqual(db.execute("select id from saved_history").fetchone(), ("native-session",))
        self.assertEqual(local.read_json(self.root / "update-status.json")["phase"], "ready")
        self.assertEqual((backup / "settings.json").read_text(), '{"approval":"bypass"}')
        self.assertEqual((self.root / "data/artifacts/report.md").read_text(), "keep this report")
        self.assertTrue(self.old.exists())
        receipt = local.read_json(self.root / "current/resources/local-install.json")
        self.assertEqual(receipt["managedBy"], "source")
        self.assertEqual(receipt["profile"], "ao_local")
        self.assertEqual(receipt["sourceCommit"], NEW)
        self.assertEqual((backup / "ao.db").stat().st_mode & 0o077, 0)

    def test_checksum_failure_does_not_stop_service(self):
        bundle = self.bundle()
        bundle.write_bytes(b"bad archive")
        with self.assertRaisesRegex(ValueError, "checksum"):
            self.deploy(bundle)
        self.assertEqual(self.actions, [])
        self.assertEqual((self.root / "current").resolve(), self.old)

    def test_removed_tunnel_field_does_not_reject_healthy_upgrade(self):
        path = self.root / "data/mobile/config.json"
        config = local.read_json(path)
        local.write_json(path, {**config, "noPublicTunnel": True})

        def ready(*_):
            local.write_json(path, config)
            return {"ready": True, "pairedHost": "http://127.0.0.1:3011"}

        self.wait.side_effect = ready
        self.deploy(self.bundle())
        self.assertEqual(self.actions, ["stop", "start"])
        self.assertNotEqual((self.root / "current").resolve(), self.old)

    def test_missing_checksum_and_wrong_version_do_not_stop_service(self):
        bundle = self.bundle()
        bundle.with_suffix(".gz.sha256").unlink()
        with self.assertRaisesRegex(ValueError, "checksum"):
            self.deploy(bundle)
        bundle = self.bundle()
        with patch.object(local, "command", return_value="ao (commit " + OLD + ")"):
            with self.assertRaisesRegex(ValueError, "version"):
                self.deploy(bundle)
        self.assertEqual(self.actions, [])

    def test_escaping_links_paths_duplicates_and_devices_are_rejected_before_stop(self):
        for kind in ("absolute", "traversal", "symlink", "hardlink", "duplicate", "device", "dot"):
            with self.subTest(kind=kind):
                original = self.bundle()
                bad = self.home / (kind + ".tar.gz")
                with tarfile.open(original) as source, tarfile.open(bad, "w:gz") as target:
                    for member in source:
                        target.addfile(member, source.extractfile(member) if member.isfile() else None)
                    entry = tarfile.TarInfo({"absolute": "/outside", "traversal": "resources/../../outside", "duplicate": "resources/daemon/ao", "dot": "."}.get(kind, "resources/escape"))
                    if kind in ("symlink", "hardlink"):
                        entry.type = tarfile.SYMTYPE if kind == "symlink" else tarfile.LNKTYPE
                        entry.linkname = "../../outside"
                    elif kind == "device":
                        entry.type = tarfile.CHRTYPE
                    target.addfile(entry, io.BytesIO())
                bad.with_suffix(".gz.sha256").write_text(local.digest(bad))
                with self.assertRaisesRegex(ValueError, "Unsafe|Unsupported|leaves resources"):
                    self.deploy(bad)
                self.assertEqual(self.actions, [])
                self.assertFalse((self.home / "outside").exists())

    def test_wrong_profile_architecture_and_missing_adapter_never_stop_service(self):
        for failure in ("profile", "architecture", "adapter"):
            with self.subTest(failure=failure):
                original = self.bundle()
                bad = self.home / (failure + ".tar.gz")
                with tarfile.open(original) as source, tarfile.open(bad, "w:gz") as target:
                    for member in source:
                        if failure == "adapter" and member.name.endswith("/dist/acp-agent.js"):
                            continue
                        contents = source.extractfile(member).read() if member.isfile() else None
                        if failure == "profile" and member.name == "resources/asb-bundle.json":
                            metadata = json.loads(contents);metadata["profile"] = "upstream"
                            contents = json.dumps(metadata).encode();member.size = len(contents)
                        if failure == "architecture" and member.name == "resources/tmux/VERSIONS.json":
                            contents = b'{"platform":"darwin","arch":"x64"}';member.size = len(contents)
                        target.addfile(member, io.BytesIO(contents) if contents is not None else None)
                bad.with_suffix(".gz.sha256").write_text(local.digest(bad))
                with self.assertRaisesRegex(ValueError, "private ao_local|incompatible|Missing patched"):
                    self.deploy(bad)
                self.assertEqual(self.actions, [])

    def test_same_schema_failed_health_restores_previous_release(self):
        self.wait.side_effect = [ValueError("unhealthy"), {"ready": True}]
        with self.assertRaisesRegex(ValueError, "previous release retained/restored"):
            self.deploy(self.bundle())
        self.assertEqual(self.actions, ["stop", "start", "stop", "start"])
        self.assertFalse(self.guard.exists())
        self.assertEqual((self.root / "current").resolve(), self.old)
        self.assertEqual(self.wait.call_args.args[2], self.old)
        self.assertEqual(local.read_json(self.root / "update-status.json")["phase"], "rolled-back")

    def test_failed_rollback_preserves_recovery_guidance(self):
        self.wait.side_effect = [ValueError("failed startup"), ValueError("failed rollback")]
        with self.assertRaisesRegex(ValueError, "Rollback failed.*private-update-backups"):
            self.deploy(self.bundle())
        status = local.read_json(self.root / "update-status.json")
        self.assertEqual(status["phase"], "recovery-required")
        self.assertTrue(Path(status["backup"]).is_dir())
        self.assertEqual(self.actions, ["stop", "start", "stop", "start", "stop"])

    def test_schema_changed_failed_health_never_rewinds_database_or_starts_old_binary(self):
        def migrated_then_failed(*_):
            with closing(sqlite3.connect(self.root / "data/ao.db")) as db, db:
                db.execute("alter table saved_history add column migrated text")
            raise ValueError("startup failed after migration")
        self.wait.side_effect = migrated_then_failed
        with self.assertRaisesRegex(ValueError, "schema compatibility change; service left stopped.*Cause: startup failed after migration"):
            self.deploy(self.bundle("ao-sqlite-" + "d" * 40))
        self.assertEqual(self.actions, ["stop", "start", "stop"])
        self.assertNotEqual((self.root / "current").resolve(), self.old)
        with closing(sqlite3.connect(self.root / "data/ao.db")) as db:
            self.assertEqual(db.execute("pragma table_info(saved_history)").fetchall()[-1][1], "migrated")
        saved = next((self.root / "data/private-update-backups").iterdir())
        status = local.read_json(self.root / "update-status.json")
        self.assertEqual(status["phase"], "recovery-required")
        self.assertEqual(status["backup"], str(saved))
        with self.assertRaisesRegex(ValueError, "Matching backup"):
            local.main(["--bundle", "unused"])
        self.assertEqual(self.actions, ["stop", "start", "stop"])
        with closing(sqlite3.connect(saved / "ao.db")) as db:
            self.assertEqual(len(db.execute("pragma table_info(saved_history)").fetchall()), 2)

    def test_interruption_after_switch_with_unknown_schema_never_starts_previous(self):
        switch = local.switch

        def interrupt(root, release):
            switch(root, release)
            raise KeyboardInterrupt()

        del self.metadata["compatibility"]
        local.write_json(self.old / "resources/asb-bundle.json", self.metadata)
        with patch.object(local, "switch", side_effect=interrupt):
            with self.assertRaisesRegex(ValueError, "service left stopped"):
                self.deploy(self.bundle())
        self.assertEqual(self.actions, ["stop", "stop"])
        self.assertNotEqual((self.root / "current").resolve(), self.old)
        self.assertEqual(local.read_json(self.root / "update-status.json")["phase"], "recovery-required")

    def test_rejects_unfinished_deployment_without_losing_recovery_path(self):
        path = self.root / "update-status.json"
        local.write_json(path, {"phase": "starting", "backup": "saved-state"})
        with self.assertRaisesRegex(ValueError, "saved-state"):
            local.main(["--bundle", "unused"])
        self.assertEqual(local.read_json(path)["phase"], "starting")
        self.assertEqual(self.actions, [])

    def test_source_pin_requires_adoption_and_foreign_units_cannot_be_adopted(self):
        def update(adopt):
            local.update_release(self.root, "ao-host.service", self.bundle(), "v1.2.3", "c" * 64, adopt=adopt)
        with patch.object(local, "deploy") as deploy:
            with self.assertRaisesRegex(ValueError, "pinned"):
                update(False)
            update(True)
            deploy.assert_called_once()
            self.unit["FragmentPath"] = "/foreign"
            with self.assertRaisesRegex(ValueError, "does not belong"):
                update(True)
            deploy.assert_called_once()
        self.assertEqual(self.actions, [])

    def test_asb_backup_and_verify_are_service_independent(self):
        data = self.root / "data"
        saved = local.backup_data(data, self.old, {"sourceCommit": NEW})
        path = data / "mobile/access-devices.json"
        registry = local.read_json(path)
        registry["devices"][0]["lastSeenAt"] = "later"
        local.write_json(path, registry)
        local.verify_pairings(data, saved)
        registry["devices"].clear()
        local.write_json(path, registry)
        with self.assertRaisesRegex(ValueError, "access-devices"):
            local.verify_pairings(data, saved)
        self.assertEqual(self.actions, [])

    def test_backup_and_status_disk_full_still_restarts_previous(self):
        original = local.write_json
        attempts = []

        def write(path, status):
            if status.get("phase") in ("rolling-back", "rolled-back"):
                attempts.append(status["phase"])
                raise OSError(errno.ENOSPC, "status disk full")
            original(path, status)

        error = sqlite3.Error("backup disk full")
        with patch.object(local, "backup", side_effect=error), patch.object(local, "write_json", side_effect=write):
            with self.assertRaisesRegex(ValueError, "backup disk full") as raised:
                self.deploy(self.bundle())
        self.assertIs(raised.exception.__cause__, error)
        self.assertEqual(attempts, ["rolling-back", "rolled-back"])
        self.assertFalse(self.guard.exists())
        self.assertEqual(self.actions, ["stop", "stop", "start"])
        self.assertEqual((self.root / "current").resolve(), self.old)
        self.wait.assert_called_once_with(self.root, "ao-host.service", self.old, 1)

    def test_inactive_service_losing_devices_requires_manual_recovery(self):
        self.unit["ActiveState"] = "inactive"
        devices = self.root / "data/mobile/access-devices.json"

        def lose_devices(*_):
            local.write_json(devices, {"devices": []})
            return {"ready": True}

        self.wait.side_effect = lose_devices
        with self.assertRaisesRegex(ValueError, "Rollback failed.*access-devices"):
            local.main(["--bundle", str(self.bundle())])
        self.assertEqual(self.actions, ["stop", "start", "stop", "stop"])
        self.assertEqual((self.root / "current").resolve(), self.old)
        status = local.read_json(self.root / "update-status.json")
        self.assertEqual(status["phase"], "recovery-required")
        self.assertTrue(local.read_json(Path(status["backup"]) / "mobile/access-devices.json")["devices"])
        self.assertTrue(self.guard.exists())
        self.assertFalse((self.config / "systemd/user/default.target.wants/ao-host.service").exists())

    def guard_command(self):
        condition = self.guard.read_text().split("ExecCondition=:")[1].strip()
        argv = shlex.split(condition)
        argv[-2] = argv[-2].replace(r"\n", "\n")  # systemd string escaping
        return argv

    def test_guard_permits_updater_and_blocks_unverified_exit(self):
        with local.startup_guard("ao-host.service"):
            argv = self.guard_command()
            self.assertEqual(subprocess.run(argv).returncode, 0)
        self.assertEqual(subprocess.run(argv).returncode, 1)
        with self.assertRaises(FileExistsError):
            with local.startup_guard("ao-host.service"):
                self.fail("A later deployment replaced an unresolved guard")
        self.assertEqual(subprocess.run(argv).returncode, 1)

    def test_reload_revalidates_service_before_stop_and_removes_guard_on_refusal(self):
        original = local.command
        for field, value, reason in (("KillMode", "control-group", "KillMode=process"),
                                     ("ExecStart", "{ path=/foreign/ao ; }", "does not belong"),
                                     ("FragmentPath", "/foreign/ao-host.service", "does not belong"),
                                     ("ActiveState", "inactive", "changed")):
            with self.subTest(field=field), patch.dict(self.unit):
                reloads = []

                def command(args, **kwargs):
                    if args == ["systemctl", "--user", "daemon-reload"]:
                        reloads.append(self.guard.exists())
                        self.unit[field] = value
                    return original(args, **kwargs)

                with patch.object(local, "command", side_effect=command):
                    with self.assertRaisesRegex(ValueError, reason):
                        local.main(["--bundle", str(self.bundle())])
                self.assertEqual(reloads, [True, False])
                self.assertFalse(self.guard.exists())
                self.assertFalse((self.root / "update-status.json").exists())
                self.assertEqual((self.root / "current").resolve(), self.old)
                self.assertEqual(self.actions, [])

    def test_ignored_guard_aborts_before_stopping_service(self):
        with patch.object(local, "command", return_value="ao commit " + NEW):
            with self.assertRaisesRegex(ValueError, "did not load"):
                self.deploy(self.bundle())
        self.assertFalse(self.guard.exists())
        self.assertEqual(self.actions, [])

    def test_migration_failure_blocks_automatic_start_until_manual_recovery(self):
        unit = self.root / "ao-host.service"
        enabled = self.config / "systemd/user/default.target.wants/ao-host.service"
        enabled.parent.mkdir(parents=True)
        enabled.symlink_to(unit)
        self.wait.side_effect = ValueError("migration failed")
        with self.assertRaisesRegex(ValueError, "service left stopped"):
            self.deploy(self.bundle("ao-sqlite-" + "d" * 40))
        self.assertTrue(self.guard.is_file())
        self.assertEqual(enabled.resolve(), unit)
        self.assertEqual(self.actions, ["stop", "start", "stop"])
        # Run the condition as a fresh process, with the updater gone.
        argv = self.guard_command()
        self.assertEqual(subprocess.run(argv).returncode, 1)
        status = local.read_json(self.root / "update-status.json")
        saved = Path(status["backup"])
        (self.root / "data/ao.db").write_bytes((saved / "ao.db").read_bytes())
        local.switch(self.root, Path(status["previousRelease"]))
        self.guard.unlink()
        self.assertEqual(subprocess.run(argv).returncode, 0)
        self.assertEqual(enabled.resolve(), unit)

    def test_backup_failure_restarts_original_service_without_switch(self):
        with patch.object(local, "backup", side_effect=sqlite3.Error("backup failed")):
            with self.assertRaisesRegex(ValueError, "previous release retained/restored"):
                self.deploy(self.bundle())
        self.assertEqual((self.root / "current").resolve(), self.old)
        self.assertEqual(self.actions, ["stop", "stop", "start"])

    def test_preflight_rejects_foreign_service_unsafe_kill_mode_and_lan_endpoint(self):
        self.assertEqual(local.preflight(self.root, "ao-host.service")[0], self.old)
        for key, value in (("FragmentPath", "/etc/systemd/user/unrelated.service"), ("KillMode", "control-group"),
                           ("ExecStart", "{ path=/other/ao ; }"), ("ActiveState", "activating")):
            with self.subTest(key=key), patch.object(local, "service_info", return_value={**self.unit, key: value}):
                with self.assertRaises(ValueError):
                    local.preflight(self.root, "ao-host.service")
        config = self.root / "data/mobile/config.json"
        local.write_json(config, {"enabled": True, "loopbackOnly": False, "noPublicTunnel": True})
        with self.assertRaisesRegex(ValueError, "loopback-only"):
            local.preflight(self.root, "ao-host.service")
        with self.assertRaisesRegex(ValueError, "beneath ~/.ao"):
            local.state_path(self.home / "outside")

    def test_preflight_refuses_running_service_with_unrelated_data_directory(self):
        wrong = {"state": "ready", "pid": 123, "dataDir": str(self.home / ".ao/unrelated"), "runFile": str(self.root / "running.json"), "executablePath": str(self.old / "resources/daemon/ao")}
        with patch.object(local, "command", return_value=json.dumps(wrong)):
            with self.assertRaisesRegex(ValueError, "expected data/run paths"):
                local.preflight(self.root, "ao-host.service")
        self.assertEqual(self.actions, [])

    def test_existing_bundle_needs_no_builder_and_concurrent_deployment_is_refused(self):
        import fcntl
        bundle = self.bundle()
        with patch.object(local, "build", side_effect=AssertionError("no build allowed")):
            local.main(["--bundle", str(bundle)])
        with (self.root / ".deploy.lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            with self.assertRaisesRegex(ValueError, "already running"):
                local.main(["--bundle", str(bundle)])

    def test_invalid_cli_options_fail_before_service_or_build(self):
        for arguments in (("--timeout", "nan"), ("--timeout", "0"), ("--bundle", "unused", "--ref", "HEAD")):
            with self.subTest(arguments=arguments), redirect_stderr(io.StringIO()):
                with self.assertRaises(SystemExit) as error:
                    local.main(list(arguments))
                self.assertEqual(error.exception.code, 2)
        self.assertEqual(self.actions, [])

    def test_build_auto_uses_local_runtime_and_disk_scratch_without_selecting_origin(self):
        builder = local.builder_module()
        options = argparse.Namespace(ref=None, builder="auto", docker="docker")
        def git(*args):
            return OLD if args[0] == "rev-parse" else ""
        with patch.object(local, "builder_module", return_value=builder), patch.object(builder, "source_snapshot", return_value=NEW) as snapshot, \
                patch.object(builder, "git", side_effect=git), patch.object(local.shutil, "which", return_value="go"), \
                patch.object(builder, "build_reusing_runtime", return_value=self.home / "bundle") as reuse, \
                patch.object(builder, "build_container", side_effect=AssertionError("no Docker expected")), \
                patch.dict(os.environ, {}, clear=False):
            os.environ.pop("TMPDIR", None)
            def built(args, asb, cache):
                self.assertEqual(args.local_runtime, self.old / "resources")
                self.assertIsNone(asb)
                self.assertEqual(Path(os.environ["TMPDIR"]), cache / "tmp")
                return self.home / "bundle"
            reuse.side_effect = built
            local.build(options, self.old)
            self.assertIsNone(snapshot.call_args.args[0])
            self.assertNotIn("TMPDIR", os.environ)

    def test_changed_runtime_or_missing_go_selects_complete_docker_build(self):
        builder = local.builder_module()
        options = argparse.Namespace(ref="HEAD", builder="auto", docker="docker")
        for changed, go in (("runtime/acp/package-lock.json", "go"), ("", None)):
            with self.subTest(changed=changed, go=go), patch.object(local, "builder_module", return_value=builder), \
                    patch.object(builder, "source_snapshot", return_value=NEW), \
                    patch.object(builder, "git", side_effect=lambda *args: OLD if args[0] == "rev-parse" else changed), \
                    patch.object(local.shutil, "which", return_value=go), \
                    patch.object(builder, "build_container", return_value=self.home / "bundle") as docker, \
                    patch.object(builder, "build_reusing_runtime", side_effect=AssertionError("runtime cannot be reused")):
                local.build(options, self.old)
                self.assertEqual(docker.call_args.args[0].ref, NEW)

    def test_management_cli_drops_inherited_agent_identity(self):
        with patch.object(local.subprocess, "run", return_value=subprocess.CompletedProcess([], 0, "ok")) as run, \
                patch.dict(os.environ, {"AO_CLI_SIGNING_SEED": "private-test-seed", "AO_CLI_IDENTITY": "agent", "AO_SESSION_ID": "child", "AO_DAEMON_URL": "http://unrelated"}):
            # Call the original helper, rather than this class's version stub.
            helper = module("local_command_test", HERE / "local-daemon.py")
            self.assertEqual(helper.command(["ao", "status"]), "ok")
            env = run.call_args.kwargs["env"]
            for name in ("AO_CLI_SIGNING_SEED", "AO_CLI_IDENTITY", "AO_SESSION_ID", "AO_DAEMON_URL"):
                self.assertNotIn(name, env)

    def test_readiness_rejects_wrong_service_pid_or_actual_binary(self):
        for pid, actual in ((456, "expected"), (123, "wrong")):
            with self.subTest(pid=pid, binary=actual), \
                    patch.object(local, "command", return_value=json.dumps({"state": "ready", "pid": pid, "dataDir": str(self.root / "data"), "runFile": str(self.root / "running.json"), "executablePath": str(self.old / "resources/daemon/ao")})), \
                    patch.object(local, "digest", side_effect=lambda p: actual if str(p).startswith("/proc/") else "expected"), \
                    patch.object(local.time, "monotonic", side_effect=[0, 2]), \
                    patch.object(local, "probe_paired_host", side_effect=AssertionError("unverified daemon")):
                with self.assertRaisesRegex(ValueError, "timed out"):
                    wait_ready_impl(self.root, "ao-host.service", self.old, 1)

    def test_paired_probe_checks_identity_and_api_before_authentication(self):
        for hostname, api in (("other", 1), ("host", 2)):
            opener = MagicMock()
            response = opener.open.return_value.__enter__.return_value
            response.status = 200
            response.read.return_value = json.dumps(dict(hostId=hostname, apiVersion=api))
            with patch.object(local.state.urllib.request, "build_opener", return_value=opener):
                with self.assertRaisesRegex(ValueError, "paired host or API"):
                    local.probe_paired_host(self.root)
            opener.open.assert_called_once()

    def test_paired_host_probe_keeps_disabled_and_device_only_modes(self):
        config_path = self.root / "data/mobile/config.json"
        original = local.read_json(config_path)
        for enabled, device_only, count in ((False, False, 0), (True, True, 2), (True, False, 3)):
            config = {**original, "enabled": enabled, "requireDeviceCredentials": device_only}
            local.write_json(config_path, config)
            success = MagicMock();success.__enter__.return_value.status = 200
            success.__enter__.return_value.read.return_value = b'{"hostId":"host","apiVersion":1}'
            unauthorized = urllib.error.HTTPError("http://127.0.0.1", 401, "Unauthorized", {}, None)
            opener = MagicMock()
            opener.open.side_effect = [success, unauthorized, success]
            with patch.object(local.state.urllib.request, "build_opener", return_value=opener):
                result = local.probe_paired_host(self.root)
            unauthorized.close()
            self.assertEqual(opener.open.call_count, count)
            self.assertEqual(result, "http://127.0.0.1:3011" if enabled else None)
            self.assertEqual(local.read_json(config_path), config)
            if count == 3:
                self.assertEqual(opener.open.call_args_list[-1].args[0].get_header("Authorization"), "Bearer " + original["password"])


if __name__ == "__main__":
    unittest.main()
