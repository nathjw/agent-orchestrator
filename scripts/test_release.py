"""Release contract and GitHub orchestration tests; no network or publication."""
import argparse
from functools import cache
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import unittest
from unittest.mock import patch
import zipfile

from test_asb_daemon import HERE, fixture, module, packager

release = module("release", HERE / "release.py")
INFO = {"formatVersion": 1, "tag": "v1.2.3", "version": "1.2.3", "sourceCommit": "a" * 40,
        "sourceDate": "2026-01-01T00:00:00Z", "schemaCompatibility": "ao-sqlite-" + "b" * 40}


ADAPTER = "resources/acp-runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist"
ACP = "resources/acp-runtime/.ao-acp-runtime.json"
TMUX = "resources/tmux/VERSIONS.json"


def artifact(directory, target="client-linux-x64", info=None, *, modify=None):
    info = {**INFO, **(info or {})}
    path = directory / release.archive_name(info, target)
    name = ("resources" if target.startswith("daemon-") else release.basename(info, target)) + "/BUILD_INFO.json"
    entries = {name: {**info, "target": target}}
    executables = set()
    if target.startswith("daemon-"):
        for binary in ("daemon/ao", "acp-runtime/node/bin/node", "tmux/bin/tmux"):
            entries["resources/" + binary] = "fixture"
            executables.add("resources/" + binary)
        entries[ACP] = {"signature": "c" * 64}
        entries[TMUX] = {"platform": "linux", "arch": "x64", "tmux": "test"}
        for adapter in ("index.js", "acp-agent.js"):
            entries[f"{ADAPTER}/{adapter}"] = "fixture"
        entries["resources/install/install-daemon.py"] = "installer"
        entries["resources/install/local-daemon.py"] = "updater"
        entries["resources/asb-bundle.json"] = {"profile": "ao_local", "target": "linux/amd64",
            "sourceCommit": info["sourceCommit"], "runtimeSourceCommit": info["sourceCommit"],
            "acpSignature": "c" * 64, "tmux": entries[TMUX].copy(),
            "compatibility": info["schemaCompatibility"]}
    else:
        for script in ("run-thin-client.sh", "run-thin-client.ps1", "run-thin-client.cmd",
                       "scripts/prepare-thin-sandbox.sh"):
            entries[release.basename(info, target) + "/" + script] = "launcher"
        app = release.basename(info, target) + "/frontend/out/ao-remote-"
        if target.startswith("client-macos-"):
            app += "darwin-" + target.split("-")[-1] + "/ao-remote.app/Contents/"
            executable = app + "MacOS/ao-remote"
            entries[app + "Resources/app.asar"] = "app"
        else:
            windows = target == "client-windows-x64"
            app += "win32-x64/" if windows else "linux-x64/"
            executable = app + ("ao-remote.exe" if windows else "ao-remote")
            entries[app + "resources/app.asar"] = "app"
        executables.add(executable)
        entries[executable] = "client"
    if modify:
        modify(entries)
    if path.name.endswith("zip"):
        with zipfile.ZipFile(path, "w") as archive:
            for name, value in entries.items():
                member = zipfile.ZipInfo(name)
                member.external_attr = (0o100755 if name in executables else 0o100644) << 16
                archive.writestr(member, json.dumps(value))
    else:
        with tarfile.open(path, "w:gz") as archive:
            for name, value in entries.items():
                data = json.dumps(value).encode()
                member = tarfile.TarInfo(name)
                member.mode = 0o755 if name in executables else 0o644
                member.size = len(data)
                archive.addfile(member, io.BytesIO(data))
    release.finish(path, info, target)
    return path


class ReleaseTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.directory = Path(self.temp.name)

    def test_manifest_verifies_every_supported_archive_format(self):
        for target in release.TARGETS:
            artifact(self.directory, target)
        self.assertEqual(len(release.verify(self.directory, INFO["tag"], release.TARGETS)), 5)

    def test_layout_requires_launchers_and_resources_only_installer(self):
        for target, modify, reason in (
            ("client-linux-x64", lambda e: e.pop("ao-client-v1.2.3-linux-x64/run-thin-client.sh"), "run-thin-client"),
            ("daemon-linux-x64", lambda e: e.pop("resources/install/install-daemon.py"), "install-daemon"),
            ("daemon-linux-x64", lambda e: e.update(outside="fixture"), "resources-only"),
        ):
            with self.subTest(target=target, reason=reason), tempfile.TemporaryDirectory() as scratch:
                artifact(Path(scratch), target, modify=modify)
                with self.assertRaisesRegex(ValueError, reason):
                    release.verify(Path(scratch), INFO["tag"])

    def test_partial_release_requires_exact_declared_targets(self):
        artifact(self.directory)
        release.verify(self.directory, INFO["tag"], ["client-linux-x64"])
        with self.assertRaisesRegex(ValueError, "Target set"):
            release.verify(self.directory, INFO["tag"], ["client-linux-x64", "daemon-linux-x64"])

    def test_corruption_wrong_tag_and_mixed_commits_fail(self):
        archive = artifact(self.directory)
        with self.assertRaisesRegex(ValueError, "Invalid release manifest"):
            release.verify(self.directory, "v1.2.4")
        archive.write_bytes(b"corrupt")
        with self.assertRaisesRegex(ValueError, "checksum"):
            release.verify(self.directory, INFO["tag"])
        artifact(self.directory)
        artifact(self.directory, "client-windows-x64", {"sourceCommit": "c" * 40})
        with self.assertRaisesRegex(ValueError, "one source commit"):
            release.verify(self.directory, INFO["tag"])

    def test_manifest_path_traversal_and_embedded_identity_mismatch_fail(self):
        artifact(self.directory)
        manifest = next(self.directory.glob("*.manifest.json"))
        value = json.loads(manifest.read_text())
        value["archive"] = "../outside.tar.gz"
        release.write_json(manifest, value)
        with self.assertRaisesRegex(ValueError, "Invalid release manifest"):
            release.verify(self.directory, INFO["tag"])
        artifact(self.directory)
        value = json.loads(manifest.read_text())
        value["sourceCommit"] = "c" * 40
        release.write_json(manifest, value)
        with self.assertRaisesRegex(ValueError, "Embedded build identity"):
            release.verify(self.directory, INFO["tag"])

    def test_extra_files_and_missing_sidecars_fail(self):
        archive = artifact(self.directory)
        extra = self.directory / "credentials.json"
        extra.write_text("must not upload")
        with self.assertRaisesRegex(ValueError, "unexpected"):
            release.verify(self.directory, INFO["tag"])
        extra.unlink()
        archive.with_name(archive.name + ".sha256").write_text("0" * 64)
        with self.assertRaisesRegex(ValueError, "sidecar"):
            release.verify(self.directory, INFO["tag"])

    def test_windows_defaults_include_both_clients_and_linux_daemon(self):
        with patch.object(release, "native_target", return_value="client-windows-x64"):
            self.assertEqual(release.default_targets(), ["client-windows-x64", "client-linux-x64", "daemon-linux-x64"])

    def test_build_rejects_non_native_windows_before_running_builds(self):
        args = argparse.Namespace(tag=INFO["tag"], target=["client-windows-x64"], directory=self.directory)
        with patch.object(release, "source_info", return_value=INFO), patch.object(release, "native_target", return_value="client-linux-x64"), patch.object(release, "run") as run:
            with self.assertRaisesRegex(ValueError, "native OS"):
                release.build(args)
            run.assert_not_called()

    def test_source_requires_exact_version_tag(self):
        with patch.object(release, "output", side_effect=[INFO["sourceCommit"], '{"version":"1.2.4"}']):
            with self.assertRaisesRegex(ValueError, "does not match"):
                release.source_info(INFO["tag"])
        with patch.object(release, "output") as command:
            for tag in ("main", "--help", "v1.2", "v01.2.3", "v1.2.3/../../other"):
                with self.assertRaises(ValueError):
                    release.source_info(tag)
            command.assert_not_called()

    def test_build_does_not_overwrite_existing_output(self):
        artifact(self.directory)
        args = argparse.Namespace(tag=INFO["tag"], target=["client-linux-x64"], directory=self.directory)
        with patch.object(release, "source_info", return_value=INFO), patch.object(release, "run") as run:
            with self.assertRaisesRegex(ValueError, "already exists"):
                release.build(args)
            run.assert_not_called()

    def test_docker_uses_exported_directory_context_and_version_arguments(self):
        source = self.directory / "source with spaces"
        with patch.object(release, "run") as run:
            release.docker_build(source, self.directory / 'out,quoted', "scripts/releases/Dockerfile.client", INFO)
        command = run.call_args.args[0]
        self.assertEqual(command[-1], source)
        self.assertIn(source / "scripts/releases/Dockerfile.client", command)
        self.assertIn("SOURCE_VERSION=1.2.3", command)

    def test_daemon_repack_preserves_linux_modes_and_links_without_host_extraction(self):
        source = self.directory / "source"
        for name in ("scripts/releases/install-daemon.py", "scripts/local-daemon.py", "LICENSE", "docs/release-install.md"):
            path = source / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("fixture")
        destination = self.directory / "out"
        destination.mkdir()

        def docker(source, exported, dockerfile, info):
            original = exported / (info["sourceCommit"] + "-local-linux-x64.tar.gz")
            with tarfile.open(original, "w:gz") as packed:
                member = tarfile.TarInfo("resources/daemon/ao")
                member.mode = 0o700
                member.size = 3
                packed.addfile(member, io.BytesIO(b"bin"))
                link = tarfile.TarInfo("resources/daemon/alias")
                link.type = tarfile.SYMTYPE
                link.linkname = "ao"
                packed.addfile(link)
            original.with_name(original.name + ".sha256").write_text(release.digest(original))

        with patch.object(release, "docker_build", side_effect=docker), patch.object(tarfile.TarFile, "extractall", side_effect=AssertionError("must not extract on Windows")):
            release.daemon(source, destination, INFO)
        with tarfile.open(destination / release.archive_name(INFO, "daemon-linux-x64")) as packed:
            self.assertEqual(packed.getmember("resources/daemon/ao").mode, 0o700)
            self.assertEqual(packed.getmember("resources/daemon/alias").linkname, "ao")
            self.assertTrue(packed.getmember("resources/daemon/alias").issym())
            self.assertIn("resources/install/install-daemon.py", packed.getnames())

    def test_build_exports_tagged_source_and_leaves_dirty_checkout_untouched(self):
        source = self.directory / "repo"
        source.mkdir()
        for name, content in (("frontend/package.json", '{"version":"1.2.3"}'),
                              ("backend/internal/storage/sqlite/migrations/001.sql", "-- fixture"),
                              ("tracked.txt", "tagged")):
            path = source / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(content)
        def git(*args):
            return subprocess.check_output(["git", "-C", str(source), *args], text=True).strip()
        git("init", "-q")
        git("add", ".")
        git("-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "-qm", "fixture")
        head = git("rev-parse", "HEAD")
        # Resolve the synthetic tag without creating refs.
        original = release.output
        def output(command, **kwargs):
            if command[-1] == "refs/tags/v1.2.3^{commit}":
                return head
            return original(command, **kwargs)
        self.enterContext(patch.object(release, "output", side_effect=output))
        index = (source / ".git/index").read_bytes()
        (source / "tracked.txt").write_text("uncommitted")
        (source / "credential.txt").write_text("untracked")
        def client(exported, destination, info, target):
            self.assertEqual((exported / "tracked.txt").read_text(), "tagged")
            self.assertFalse((exported / "credential.txt").exists())
            self.assertFalse((exported / ".git").exists())
            artifact(destination, target, info)
        args = argparse.Namespace(tag=INFO["tag"], target=["client-linux-x64"],
                                  directory=self.directory / "out", linux_client_builder="native")
        with patch.object(release, "ROOT", source), patch.object(release, "client", side_effect=client):
            release.build(args)
        self.assertEqual(git("rev-parse", "HEAD"), head)
        self.assertEqual((source / ".git/index").read_bytes(), index)
        self.assertEqual((source / "tracked.txt").read_text(), "uncommitted")

    @unittest.skipUnless(sys.platform == "linux", "Linux launcher permission preservation")
    def test_linux_client_restores_launcher_modes_from_windows_source_export(self):
        source = self.directory / "source"
        for name in ("frontend/out/ao-remote-linux-x64/ao-remote", "frontend/out/ao-remote-linux-x64/resources/app.asar",
                     "run-thin-client.sh", "run-thin-client.ps1",
                     "scripts/releases/run-thin-client.cmd", "scripts/prepare-thin-sandbox.sh", "LICENSE", "docs/release-install.md"):
            path = source / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("fixture")
            path.chmod(0o700 if name.endswith("/ao-remote") else 0o600)
        destination = self.directory / "out"
        destination.mkdir()
        with patch.object(release, "run"), patch.object(release.shutil, "which", return_value="npm"), patch.object(release, "native_target", return_value="client-linux-x64"):
            release.client(source, destination, INFO, "client-linux-x64")
        release.verify(destination, INFO["tag"], ["client-linux-x64"])
        with tarfile.open(destination / release.archive_name(INFO, "client-linux-x64")) as packed:
            member = packed.getmember(release.basename(INFO, "client-linux-x64") + "/run-thin-client.sh")
            self.assertEqual(member.mode, 0o755)


@cache
def keys():
    # Ephemeral, never written to the repository or printed by tests.
    return json.loads(subprocess.check_output(["node", "-e", """
        const keys = require("node:crypto").generateKeyPairSync("rsa", {
          modulusLength: 3072,
          privateKeyEncoding: {type: "pkcs8", format: "pem"},
          publicKeyEncoding: {type: "spki", format: "pem"}
        });
        process.stdout.write(JSON.stringify(keys));
    """]))


class SignedTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.directory = Path(self.temp.name) / "release"
        self.directory.mkdir()
        self.public = self.directory.parent / "key.pem"
        self.public.write_text(keys()["publicKey"])
        self.args = argparse.Namespace(command="sign", tag=INFO["tag"], directory=self.directory,
                                       target=["client-linux-x64"], repo=release.PUBLISHER,
                                       notes_file=None, public_key=self.public)
        self.source = self.enterContext(patch.object(release, "source_info", return_value=INFO))

    def assert_signing_rejected(self, target, modify, reason):
        with tempfile.TemporaryDirectory(dir=self.directory) as scratch:
            self.args.directory = Path(scratch)
            self.args.target = [target]
            artifact(self.args.directory, target, modify=modify)
            with self.assertRaisesRegex(ValueError, reason):
                release.sign(self.args, keys()["privateKey"])
            self.assertFalse(list(self.args.directory.glob("*.sig")))

    def test_client_signing_requires_native_payload(self):
        def wrong_arch(entries):
            for path in list(entries):
                if "darwin-arm64" in path:
                    entries[path.replace("darwin-arm64", "darwin-x64")] = entries.pop(path)

        self.assert_signing_rejected("client-macos-arm64", wrong_arch, "darwin-arm64")
        self.assert_signing_rejected("client-linux-x64",
                                     lambda e: e.pop(next(k for k in e if k.endswith("/app.asar"))), "app.asar")
        self.assert_signing_rejected("client-windows-x64",
                                     lambda e: e.pop(next(k for k in e if k.endswith(".exe"))), "ao-remote.exe")

    def test_daemon_signing_requires_installable_runtimes(self):
        for path in (ACP, TMUX, ADAPTER + "/index.js", ADAPTER + "/acp-agent.js"):
            with self.subTest(missing=path):
                self.assert_signing_rejected("daemon-linux-x64", lambda e: e.pop(path), "Expected exactly one")
        self.assert_signing_rejected("daemon-linux-x64", lambda e: e[ACP].update(signature="d" * 64), "ACP")
        self.assert_signing_rejected("daemon-linux-x64", lambda e: e[TMUX].update(arch="arm64"), "tmux")

    @unittest.skipUnless(sys.platform == "linux", "Linux daemon bundle permissions")
    def test_sign_repacked_asb_bundle(self):
        def docker(source, exported, dockerfile, info):
            resources = exported / "resources"
            fixture(resources)
            packager.package_bundle(resources, exported, info["sourceCommit"], info["schemaCompatibility"])

        with patch.object(release, "docker_build", side_effect=docker):
            release.daemon(release.ROOT, self.directory, INFO)
        self.args.target = ["daemon-linux-x64"]
        release.sign(self.args, keys()["privateKey"])
        self.assertTrue((self.directory / "ao-daemon.json.sig").is_file())

    def test_full_matrix_and_signed_notes(self):
        for target in release.TARGETS:
            artifact(self.directory, target)
        notes = self.directory.parent / "notes.md"
        notes.write_text("Faster startup – fixes #1", encoding="utf-8")
        self.args.notes_file = notes
        self.args.target = release.TARGETS
        release.sign(self.args, keys()["privateKey"])
        self.assertEqual(len(list(self.directory.iterdir())), 19)
        for component in ("client", "daemon"):
            feed = json.loads((self.directory / f"ao-{component}.json").read_bytes())
            self.assertEqual(feed["releaseNotes"], notes.read_text(encoding="utf-8"))
            self.assertEqual(feed["apiCompatibility"], {"min": 1, "max": 1})
            self.assertEqual({e["target"] for e in feed["targets"]},
                             {t for t in release.TARGETS if t.startswith(component)})
            if component == "daemon":
                self.assertEqual(feed["schemaCompatibility"], INFO["schemaCompatibility"])
        with self.assertRaisesRegex(ValueError, "unexpected"):
            release.sign(self.args, keys()["privateKey"])

    def test_signing_requires_correct_keys_source_and_target_set(self):
        artifact(self.directory)
        for key in (None, "invalid-private-material"):
            with self.assertRaisesRegex(ValueError, "signing"):
                release.sign(self.args, key)
        self.source.return_value = {**INFO, "schemaCompatibility": "ao-sqlite-" + "f"*40}
        with self.assertRaisesRegex(ValueError, "tagged source"):
            release.sign(self.args, keys()["privateKey"])
        self.args.target = release.TARGETS
        with self.assertRaisesRegex(ValueError, "Target set"):
            release.sign(self.args, keys()["privateKey"])
        self.assertEqual(len(list(self.directory.iterdir())), 3)

    def test_offline_cli_sign_and_verify_subset(self):
        artifact(self.directory)
        flags = ["--tag", INFO["tag"], "--directory", str(self.directory),
                 "--targets", "client-linux-x64", "--public-key", str(self.public)]
        with patch.dict(os.environ, AO_RELEASE_SIGNING_KEY=keys()["privateKey"]):
            release.main(["sign", *flags])
            self.assertNotIn("AO_RELEASE_SIGNING_KEY", os.environ)
        self.assertFalse((self.directory / "ao-daemon.json").exists())
        subprocess.run([sys.executable, HERE / "release.py", "verify", *flags], check=True)
        with self.assertRaisesRegex(ValueError, "unexpected"):
            release.verify(self.directory, INFO["tag"])
        path = self.directory / "ao-client.json"
        path.write_bytes(path.read_bytes() + b" ")
        with self.assertRaisesRegex(ValueError, "signature"):
            release.main(["verify", *flags])

    def test_signed_feed_cannot_be_reused_with_another_build(self):
        artifact(self.directory)
        release.sign(self.args, keys()["privateKey"])
        artifact(self.directory, info={"sourceCommit": "e"*40})
        with self.assertRaisesRegex(ValueError, "differs"):
            release.verify(self.directory, INFO["tag"], public_key=keys()["publicKey"])

    def test_matrix_rejects_unknown_or_duplicate_targets(self):
        for value in ("", "client-linux-x64,", "client-linux-x64,client-linux-x64", "other"):
            with patch("sys.stderr", io.StringIO()), self.assertRaises(SystemExit):
                release.main(["matrix", "--targets", value])
        for value, targets in (("all", release.TARGETS), ("daemon-linux-x64", release.TARGETS[:1])):
            with patch("sys.stdout", io.StringIO()) as stdout:
                release.main(["matrix", "--targets", value])
            self.assertEqual([row["target"] for row in json.loads(stdout.getvalue())["include"]], list(targets))


class PublishingTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.directory = Path(self.temp.name) / "out"
        self.directory.mkdir()
        artifact(self.directory)
        public = self.directory.parent / "key.pem"
        public.write_text(keys()["publicKey"])
        self.args = argparse.Namespace(command="upload", tag=INFO["tag"], directory=self.directory,
                                       target=["client-linux-x64"], repo=release.PUBLISHER,
                                       public_key=public, notes_file=None)
        self.source = self.enterContext(patch.object(release, "source_info", return_value=INFO))
        release.sign(self.args, keys()["privateKey"])
        self.assets = [{"name": p.name, "digest": "sha256:" + release.digest(p), "state": "uploaded"}
                       for p in self.directory.iterdir()]
        self.remote = patch.object(release, "remote_release", return_value={"id": 1, "draft": True, "prerelease": False}).start()
        self.gh = patch.object(release, "gh_json", side_effect=self.api).start()
        self.run = patch.object(release, "run").start()
        self.addCleanup(patch.stopall)

    def api(self, *args):
        return [self.assets] if "--paginate" in args else {"sha": INFO["sourceCommit"]}

    def test_upload_is_idempotent_for_identical_assets(self):
        release.publish(self.args)
        self.run.assert_not_called()

    def test_upload_missing_assets_never_clobbers(self):
        self.assets = []
        release.publish(self.args)
        self.assertEqual(self.run.call_count, 5)
        for call in self.run.call_args_list:
            self.assertEqual(call.args[0][:3], ["gh", "release", "upload"])
            self.assertNotIn("--clobber", call.args[0])

    def test_upload_creates_only_a_draft_for_an_existing_verified_tag(self):
        self.remote.side_effect = [None, {"id": 1, "draft": True, "prerelease": False}]
        self.assets = []
        release.publish(self.args)
        create = self.run.call_args_list[0].args[0]
        self.assertEqual(create[:3], ["gh", "release", "create"])
        self.assertIn("--verify-tag", create)
        self.assertIn("--draft", create)
        self.assertFalse(any("--draft=false" in call.args[0] for call in self.run.call_args_list))

    def test_published_release_and_wrong_commit_are_rejected(self):
        self.remote.return_value = {"id": 1, "draft": False}
        with self.assertRaisesRegex(ValueError, "already published"):
            release.publish(self.args)
        self.remote.return_value = {"id": 1, "draft": True, "prerelease": False}
        self.gh.side_effect = lambda *args: {"sha": "b" * 40}
        with self.assertRaisesRegex(ValueError, "must match"):
            release.publish(self.args)
        self.run.assert_not_called()

    def test_conflicting_asset_is_not_replaced(self):
        self.assets[0]["digest"] = "sha256:" + "0" * 64
        with self.assertRaisesRegex(ValueError, "Existing asset differs"):
            release.publish(self.args)
        self.run.assert_not_called()

    def test_publish_checks_exact_remote_assets_before_finalization(self):
        self.args.command = "publish"
        self.args.target = ["client-linux-x64"]
        self.assets.append({"name": "unverified-file", "state": "uploaded"})
        with self.assertRaisesRegex(ValueError, "exactly match"):
            release.publish(self.args)
        self.run.assert_not_called()
        self.assets.pop()
        release.publish(self.args)
        self.assertIn("--draft=false", self.run.call_args.args[0])

    def test_wrong_channel_publisher_partial_or_pending_draft_blocks_publication(self):
        self.args.command = "publish"
        self.remote.return_value["prerelease"] = True
        with self.assertRaisesRegex(ValueError, "channel"):
            release.publish(self.args)
        self.remote.return_value["prerelease"] = False
        self.assets[0]["state"] = "starter"
        with self.assertRaisesRegex(ValueError, "incomplete"):
            release.publish(self.args)
        self.assets.pop(0)
        with self.assertRaisesRegex(ValueError, "exactly match"):
            release.publish(self.args)
        self.args.repo = "other/agent-orchestrator"
        with self.assertRaisesRegex(ValueError, "publisher"):
            release.publish(self.args)
        self.run.assert_not_called()

    def test_remote_auth_failure_is_not_treated_as_missing_release(self):
        with patch.object(release, "gh_json", side_effect=subprocess.CalledProcessError(1, ["gh"], stderr="HTTP 403 forbidden")):
            with self.assertRaises(subprocess.CalledProcessError):
                # Use the real function, bypassing this test class's ordinary API mock.
                remote_release_impl(self.args.repo, self.args.tag)

    def test_draft_lookup_paginates_and_rejects_ambiguous_tags(self):
        draft = {"id": 2, "tag_name": INFO["tag"], "draft": True}
        with patch.object(release, "gh_json", return_value=[[{"tag_name": "v0.1.0"}], [draft]]) as api:
            self.assertEqual(remote_release_impl(self.args.repo, self.args.tag), draft)
            self.assertIn("--paginate", api.call_args.args)
        with patch.object(release, "gh_json", return_value=[[draft, draft]]):
            with self.assertRaisesRegex(ValueError, "Multiple releases"):
                remote_release_impl(self.args.repo, self.args.tag)


remote_release_impl = release.remote_release


if __name__ == "__main__":
    unittest.main()
