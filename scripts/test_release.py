"""Release contract and GitHub orchestration tests; no network or publication."""
import argparse
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
from threading import Barrier
import unittest
from unittest.mock import patch
import zipfile

import android_release as apk
from release_feed import COMPONENTS, component_for
from test_asb_daemon import HERE, fixture, module, packager

release = module("release", HERE / "release.py")
PIN = "c" * 64
INFO = {"formatVersion": 1, "tag": "v1.2.3", "version": "1.2.3", "sourceCommit": "a" * 40,
        "sourceDate": "2026-01-01T00:00:00Z", "schemaCompatibility": "ao-sqlite-" + "b" * 40}


ADAPTER = "resources/acp-runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist"
ACP = "resources/acp-runtime/.ao-acp-runtime.json"
TMUX = "resources/tmux/VERSIONS.json"


def client_license_fixtures(source):
    for name in ("frontend/.vite/build/main-licenses.md",
                 "frontend/.vite/renderer/main_window/renderer-licenses.md",
                 "node_modules/@fontsource-variable/geist/LICENSE",
                 "node_modules/@fontsource-variable/geist-mono/LICENSE"):
        path = source / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("fixture")


def artifact(directory, target="client-linux-x64", info=None, *, modify=None):
    info = {**INFO, **(info or {})}
    if target == "android":
        identity = apk.production_identity(info["tag"], 0, info["sourceCommit"])
        path = directory / apk.filename(identity)
        path.write_bytes(b"signed fixture")
        data = dict(**identity, file=path.name,
                    sha256=release.digest(path), size=path.stat().st_size, certificateSha256=PIN)
        path.with_suffix(".apk.json").write_bytes((json.dumps(data, indent=2) + "\n").encode())
        path.with_suffix(".apk.sha256").write_bytes(f"{data['sha256']}  {path.name}\n".encode())
        return path
    path = directory / release.archive_name(info, target)
    name = ("resources" if target.startswith("daemon-") else release.basename(info, target)) + "/BUILD_INFO.json"
    entries = {name: {**info, "target": target}}
    executables = set()
    if target == "daemon-windows-x64":
        for binary in ("daemon/ao.exe", "acp-runtime/node/node.exe"):
            entries["resources/" + binary] = b"MZ" + bytes(58) + b"\x40\0\0\0PE\0\0\x64\x86"
        entries[ACP] = {"signature": "c" * 64}
        for adapter in ("index.js", "acp-agent.js"):
            entries[f"{ADAPTER}/{adapter}"] = "fixture"
        entries["resources/install/install-daemon.py"] = "installer"
        entries["resources/install/install-daemon.ps1"] = "worker"
    elif target.startswith("daemon-macos-"):
        cpu = {"arm64": "0c000001", "x64": "07000001"}[target.split("-")[-1]]
        for binary in ("daemon/ao", "acp-runtime/node/bin/node"):
            entries["resources/" + binary] = bytes.fromhex("cffaedfe" + cpu)
            executables.add("resources/" + binary)
        entries[ACP] = {"signature": "c" * 64}
        for adapter in ("index.js", "acp-agent.js"):
            entries[f"{ADAPTER}/{adapter}"] = "fixture"
        entries["resources/install/install-daemon.py"] = "installer"
    elif target.startswith("daemon-"):
        for binary in ("daemon/ao", "acp-runtime/node/bin/node", "tmux/bin/tmux"):
            entries["resources/" + binary] = "fixture"
            executables.add("resources/" + binary)
        entries[ACP] = {"signature": "c" * 64}
        entries[TMUX] = {"platform": "linux", "arch": target.split("-")[-1], "tmux": "test"}
        for adapter in ("index.js", "acp-agent.js"):
            entries[f"{ADAPTER}/{adapter}"] = "fixture"
        entries["resources/install/install-daemon.py"] = "installer"
        entries["resources/install/local-daemon.py"] = "updater"
        entries["resources/install/update-daemon.py"] = "worker"
        entries["resources/install/release_feed.py"] = "verifier"
        entries["resources/asb-bundle.json"] = {"profile": "ao_local", "target": release.LINUX_TARGETS[target],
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
        if target == "client-windows-x64":
            entries[release.basename(info, target) + "/scripts/launch.exe"] = "launcher"
    if target.startswith(("daemon-macos-", "daemon-linux-")):
        for script in ("daemon_state.py", "update-daemon.py", "release_feed.py"):
            entries["resources/install/" + script] = "helper"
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
                data = value if isinstance(value, bytes) else json.dumps(value).encode()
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
        for target in release.ARCHIVE_TARGETS:
            artifact(self.directory, target)
        self.assertEqual(len(release.verify(self.directory, INFO["tag"], release.ARCHIVE_TARGETS)), 7)

    def test_layout_requires_launchers_and_resources_only_installer(self):
        for target, modify, reason in (
            ("client-linux-x64", lambda e: e.pop("ao-client-v1.2.3-linux-x64/run-thin-client.sh"), "run-thin-client"),
            ("daemon-linux-x64", lambda e: e.pop("resources/install/install-daemon.py"), "install-daemon"),
            ("daemon-linux-x64", lambda e: e.pop("resources/install/update-daemon.py"), "update-daemon"),
            ("daemon-linux-x64", lambda e: e.pop("resources/install/release_feed.py"), "release_feed"),
            ("daemon-linux-x64", lambda e: e.update(outside="fixture"), "resources-only"),
            ("daemon-linux-arm64", lambda e: e[TMUX].update(arch="x64"), "tmux"),
            ("daemon-linux-arm64", lambda e: e["resources/asb-bundle.json"].update(target="linux/amd64"), "provenance"),
            ("daemon-windows-x64", lambda e: e.pop("resources/daemon/ao.exe"), "ao.exe"),
            ("daemon-windows-x64", lambda e: e.pop("resources/install/install-daemon.ps1"), "install-daemon.ps1"),
            ("daemon-windows-x64", lambda e: e.update({"resources/acp-runtime/node/node.exe": b"MZ"}), "architecture"),
            ("daemon-macos-arm64", lambda e: e.pop("resources/install/install-daemon.py"), "install-daemon"),
            ("daemon-macos-arm64", lambda e: e.update({"resources/daemon/ao": bytes.fromhex("cffaedfe07000001")}), "architecture"),
            ("daemon-macos-arm64", lambda e: e.pop("resources/acp-runtime/node/bin/node"), "node"),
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

    def test_source_requires_version_tag(self):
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

    def test_only_linux_daemon_builds_import_prepared_tmux_layers(self):
        with patch.dict(os.environ, AO_TMUX_CACHE="/runner/tmux-layers"), patch.object(release, "run") as run:
            for dockerfile in ("scripts/releases/Dockerfile.client", "scripts/asb-container/Dockerfile"):
                release.docker_build(self.directory, self.directory / "output", dockerfile, INFO)
        client, daemon = [call.args[0] for call in run.call_args_list]
        self.assertNotIn("--cache-from", client)
        self.assertEqual(daemon[daemon.index("--cache-from") + 1], "type=local,src=/runner/tmux-layers")
        self.assertNotIn("--cache-to", daemon)

    def test_daemon_repack_preserves_linux_modes_and_links_without_host_extraction(self):
        source = self.directory / "source"
        for name in ("scripts/releases/install-daemon.py", "scripts/local-daemon.py", "scripts/daemon_state.py",
                     "scripts/releases/update-daemon.py", "scripts/release_feed.py", "LICENSE", "ACKNOWLEDGEMENTS.md", "docs/release-install.md"):
            path = source / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("fixture")
        destination = self.directory / "out"
        destination.mkdir()

        def docker(source, exported, dockerfile, info, platform):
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
            for notice in ("LICENSE", "ACKNOWLEDGEMENTS.md"):
                self.assertEqual(packed.extractfile("resources/" + notice).read(), b"fixture")
            self.assertEqual(packed.getmember("resources/daemon/ao").mode, 0o700)
            self.assertEqual(packed.getmember("resources/daemon/alias").linkname, "ao")
            self.assertTrue(packed.getmember("resources/daemon/alias").issym())
            for script in ("install-daemon.py", "local-daemon.py", "update-daemon.py", "release_feed.py"):
                self.assertIn("resources/install/" + script, packed.getnames())

    def test_snapshot_reads_head_without_creating_a_release_tag(self):
        tag = "v0.0.0-ci.123.4"
        with patch.object(release, "output", side_effect=[INFO["sourceCommit"], INFO["sourceDate"], "b" * 40]) as git:
            info = release.source_info(tag, snapshot=True)
            self.assertEqual(info["sourceCommit"], INFO["sourceCommit"])
            self.assertEqual(git.call_args_list[0].args[0][-3:], ["rev-parse", "--verify", "HEAD^{commit}"])
            with self.assertRaisesRegex(ValueError, "Snapshots require"):
                release.source_info("v1.2.3", snapshot=True)
        with patch.object(release, "output", side_effect=subprocess.CalledProcessError(1, "git")) as git:
            with self.assertRaises(subprocess.CalledProcessError):
                release.check_source([info], tag)
            self.assertEqual(git.call_args.args[0][-1], f"refs/tags/{tag}^{{commit}}")

    def test_build_exports_tagged_source_and_leaves_dirty_checkout_untouched(self):
        source = self.directory / "repo"
        source.mkdir()
        for name, content in (("frontend/package.json", '{"version":"0.1.0"}'),
                              ("package-lock.json", '{"packages":{"frontend":{"version":"0.1.0"}}}'),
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
        scratch = self.directory / "runner temp"
        scratch.mkdir()
        alias = scratch
        if sys.platform == "linux":
            alias = self.directory / "RUNNER~1"
            alias.symlink_to(scratch.resolve(), target_is_directory=True)
        self.enterContext(patch.dict(os.environ, {"RUNNER_TEMP": str(alias)}))

        def client(exported, destination, info, target):
            self.assertEqual(exported.parent.parent, scratch.resolve())
            self.assertEqual(exported, exported.resolve())
            self.assertEqual(json.loads((exported / "frontend/package.json").read_bytes())["version"], "1.2.3")
            self.assertEqual(json.loads((exported / "package-lock.json").read_bytes())["packages"]["frontend"]["version"], "1.2.3")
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
        self.assertEqual(json.loads((source / "frontend/package.json").read_bytes())["version"], "0.1.0")
        self.assertEqual((source / "tracked.txt").read_text(), "uncommitted")

    def test_native_clients_require_the_full_test_pool_before_packaging(self):
        def command(args, cwd):
            if "thin:test" in args:
                raise subprocess.CalledProcessError(1, args)

        for target, workers in (("client-windows-x64", 4), ("client-linux-x64", 4), ("client-macos-arm64", 2)):
            with self.subTest(target=target), patch.object(release, "run", side_effect=command) as run, \
                    patch.object(release.shutil, "which", return_value="npm"), \
                    patch.object(release, "native_target", return_value=target):
                with self.assertRaises(subprocess.CalledProcessError):
                    release.client(self.directory, self.directory, INFO, target)
                commands = [call.args[0] for call in run.call_args_list]
                self.assertEqual([args for args in commands if "thin:test" in args],
                                 [["npm", "--prefix", "frontend", "run", "thin:test", "--", f"--maxWorkers={workers}"]])
                self.assertFalse(any("thin:package" in args for args in commands))

    @unittest.skipUnless(sys.platform == "linux", "Linux launcher permission preservation")
    def test_linux_client_restores_launcher_modes_from_windows_source_export(self):
        source = self.directory / "source"
        client_license_fixtures(source)
        for name in ("frontend/out/ao-remote-linux-x64/ao-remote", "frontend/out/ao-remote-linux-x64/resources/app.asar",
                     "run-thin-client.sh", "run-thin-client.ps1",
                     "scripts/releases/run-thin-client.cmd", "scripts/prepare-thin-sandbox.sh", "LICENSE", "ACKNOWLEDGEMENTS.md", "docs/release-install.md"):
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
            root = release.basename(INFO, "client-linux-x64")
            for notice in ("LICENSE", "ACKNOWLEDGEMENTS.md",
                           "licenses/main-licenses.md", "licenses/renderer-licenses.md",
                           "licenses/LICENSE-geist.txt", "licenses/LICENSE-geist-mono.txt"):
                self.assertEqual(packed.extractfile(root + "/" + notice).read(), b"fixture")
            member = packed.getmember(root + "/run-thin-client.sh")
            self.assertEqual(member.mode, 0o755)


class FeedGenerationTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.directory = Path(self.temp.name) / "release"
        self.directory.mkdir()
        self.args = argparse.Namespace(command="upload", tag=INFO["tag"], directory=self.directory,
                                       target=["client-linux-x64"], repo=release.PUBLISHER)
        self.enterContext(patch.object(release, "gh_json", side_effect=lambda *a:
            [[]] if "--paginate" in a else {"sha": INFO["sourceCommit"]}))
        self.enterContext(patch.object(release, "remote_release", return_value={"id": 1, "draft": True, "prerelease": False}))
        self.enterContext(patch.object(release, "run"))
        self.source = self.enterContext(patch.object(release, "source_info", return_value=INFO))
        self.enterContext(patch.dict(os.environ, {apk.PIN: PIN, "ANDROID_HOME": "mock-sdk"}))
        self.enterContext(patch.object(apk, "run"))
        self.enterContext(patch.object(apk, "inspect"))
        self.enterContext(patch.object(apk, "output", return_value=(
            "Verified using v3 scheme (APK Signature Scheme v3): true\n"
            f"Signer #1 certificate DN: CN=Fixture\nSigner #1 certificate SHA-256 digest: {PIN}")))

    def assert_upload_rejected(self, target, modify, reason):
        with tempfile.TemporaryDirectory(dir=self.directory) as scratch:
            self.args.directory = Path(scratch)
            self.args.target = [target]
            artifact(self.args.directory, target, modify=modify)
            with self.assertRaisesRegex(ValueError, reason):
                release.publish(self.args)
            self.assertFalse((self.args.directory / release.feed_name(target.split("-")[0])).exists())

    def test_client_upload_requires_native_payload(self):
        def wrong_arch(entries):
            for path in list(entries):
                if "darwin-arm64" in path:
                    entries[path.replace("darwin-arm64", "darwin-x64")] = entries.pop(path)

        self.assert_upload_rejected("client-macos-arm64", wrong_arch, "darwin-arm64")
        self.assert_upload_rejected("client-linux-x64",
                                     lambda e: e.pop(next(k for k in e if k.endswith("/app.asar"))), "app.asar")
        self.assert_upload_rejected("client-windows-x64",
                                     lambda e: e.pop(next(k for k in e if k.endswith(".exe"))), "ao-remote.exe")
        self.assert_upload_rejected("client-windows-x64",
                                     lambda e: e.pop(next(k for k in e if k.endswith("/launch.exe"))), "launch.exe")

    def test_daemon_upload_requires_installable_runtimes(self):
        for path in (ACP, TMUX, ADAPTER + "/index.js", ADAPTER + "/acp-agent.js"):
            with self.subTest(missing=path):
                self.assert_upload_rejected("daemon-linux-x64", lambda e: e.pop(path), "Expected exactly one")
        self.assert_upload_rejected("daemon-linux-x64", lambda e: e[ACP].update(signature="d" * 64), "ACP")
        self.assert_upload_rejected("daemon-linux-x64", lambda e: e[TMUX].update(arch="arm64"), "tmux")

    @unittest.skipUnless(sys.platform == "linux", "Linux daemon bundle permissions")
    def test_upload_repacked_asb_bundle(self):
        def docker(source, exported, dockerfile, info, platform):
            resources = exported / "resources"
            fixture(resources)
            packager.package_bundle(resources, exported, info["sourceCommit"], info["schemaCompatibility"])

        with patch.object(release, "docker_build", side_effect=docker):
            release.daemon(release.ROOT, self.directory, INFO)
        self.args.target = ["daemon-linux-x64"]
        release.publish(self.args)
        self.assertTrue((self.directory / "ao-daemon.json").is_file())

    @patch.object(release, "tagged_installer", side_effect=lambda commit, name: (commit + name).encode())
    def test_full_matrix_feeds(self, _installer):
        for target in release.TARGETS:
            artifact(self.directory, target)
        self.args.target = release.TARGETS
        release.publish(self.args)
        self.assertEqual(len(list(self.directory.iterdir())), 3 * len(release.TARGETS) + len(COMPONENTS) + len(release.INSTALLERS))
        for component in COMPONENTS:
            feed = json.loads((self.directory / f"ao-{component}.json").read_bytes())
            self.assertIn(f"Agent Orchestrator {component} {INFO['tag']}", feed["releaseNotes"])
            self.assertEqual(feed["apiCompatibility"], {"min": 1, "max": 1})
            self.assertEqual({e["target"] for e in feed["targets"]},
                             {t for t in release.TARGETS if component_for(t) == component})
            if component != "client":
                self.assertEqual(feed["schemaCompatibility"], INFO["schemaCompatibility"])
        release.verify(self.directory, INFO["tag"], release.TARGETS)
        for name in release.INSTALLERS:
            self.assertEqual((self.directory / name).read_bytes(), (INFO["sourceCommit"] + name).encode())
        (self.directory / "install-client.sh").write_bytes(b"changed")
        with self.assertRaisesRegex(ValueError, "Installer differs"):
            release.publish(self.args)

    @patch.object(release, "tagged_installer", side_effect=lambda commit, name: (commit + name).encode())
    def test_release_without_macos(self, _installer):
        selection = ["--tag", INFO["tag"], "--targets", "no-macos"]
        with patch("sys.stdout", io.StringIO()) as stdout:
            release.main(["matrix", *selection])
        rows = json.loads(stdout.getvalue())["include"]
        expected = {"client-linux-x64", "client-windows-x64", "daemon-linux-x64",
                    "daemon-linux-arm64", "daemon-windows-x64", "android"}
        self.assertEqual({row["target"] for row in rows}, expected)
        for row in rows:
            artifact(self.directory, row["target"])

        args = [*selection, "--repo", release.PUBLISHER, "--directory", str(self.directory)]
        release.main(["upload", *args])
        release.verify(self.directory, INFO["tag"], expected)
        with self.assertRaisesRegex(ValueError, "Target set mismatch"):
            release.verify(self.directory, INFO["tag"], release.TARGETS)
        self.assertFalse(any("macos" in p.name for p in self.directory.iterdir()))
        client = json.loads((self.directory / "ao-client.json").read_bytes())
        self.assertEqual({e["target"] for e in client["targets"]}, {"client-linux-x64", "client-windows-x64"})
        for name in release.INSTALLERS:
            self.assertTrue((self.directory / name).is_file())

        assets = [{"name": p.name, "digest": "sha256:" + release.digest(p), "state": "uploaded"}
                  for p in self.directory.iterdir()]
        release.gh_json.side_effect = [{"sha": INFO["sourceCommit"]}, [[]], [assets]]
        release.main(["publish", *args])
        self.assertIn("--draft=false", release.run.call_args.args[0])

    @patch.object(release, "tagged_installer", return_value=b"installer")
    def test_signed_android_release_and_draft_rechecks(self, installer):
        for group, targets in release.RELEASE_TARGETS.items():
            for tag in ("v1.2.3", "v1.2.4-rc.1"):
                with self.subTest(group=group, tag=tag), tempfile.TemporaryDirectory() as tmp:
                    # Match the publisher's expansion of Windows short paths such as RUNNER~1.
                    root = Path(tmp).resolve()
                    info = dict(INFO, tag=tag, version=tag[1:])
                    self.source.return_value = info
                    release.remote_release.return_value = dict(id=1, draft=True, prerelease="-" in tag)
                    args = ["--tag", tag, "--targets", group, "--repo", release.PUBLISHER, "--directory", tmp]
                    for target in targets:
                        if target != "android":
                            artifact(root, target, info)
                    with self.assertRaisesRegex(ValueError, "Target set"):
                        release.main(["upload", *args])
                    path = artifact(root, "android", info)
                    assets = []
                    def api(*command):
                        if "--paginate" not in command:
                            return {"sha": info["sourceCommit"]}
                        return [assets] if "/assets?" in command[-1] else [[]]
                    release.gh_json.side_effect = api
                    notes = []
                    def github(cmd):
                        if cmd[2] == "edit":
                            notes.append(Path(cmd[-1]).read_text())
                    release.run.reset_mock()
                    release.run.side_effect = github
                    release.main(["upload", *args])
                    self.assertEqual(list(root.glob("*.apk")), [path])
                    self.assertEqual({call.args[0][4] for call in release.run.call_args_list}, set(root.iterdir()))
                    release.run.reset_mock()
                    self.assertNotIn("android", (root / "ao-client.json").read_text())
                    self.assertFalse((root / "ao-android.json").exists())
                    assets.extend(dict(name=p.name, state="uploaded", digest="sha256:" + release.digest(p))
                                  for p in root.iterdir() if p != path)
                    with self.assertRaisesRegex(ValueError, "exactly match"):
                        release.main(["publish", *args])
                    assets.append(dict(name=path.name, state="uploaded", digest="sha256:" + "0" * 64))
                    for op in ("upload", "publish"):
                        with self.assertRaisesRegex(ValueError, "Existing asset differs"):
                            release.main([op, *args])
                    assets[-1]["digest"] = "sha256:" + release.digest(path)
                    with patch.object(release, "published_android_code", side_effect=ValueError("overtaken")):
                        with self.assertRaisesRegex(ValueError, "overtaken"):
                            release.main(["publish", *args])
                    self.assertFalse(notes)
                    release.run.reset_mock()
                    release.main(["upload", *args])
                    release.run.assert_not_called()
                    release.main(["publish", *args])
                    self.assertEqual(len(notes), 1)
                    for value in ("## Android", "## Desktop", "## Daemon", path.name, PIN, release.digest(path)):
                        self.assertIn(value, notes[0])
                    self.assertEqual("macos" in notes[0], group == "all")

    def test_apk_requires_same_source_signed_bytes_and_pinned_identity(self):
        path = artifact(self.directory, "android")
        artifact(self.directory, info={"sourceCommit": "f" * 40})
        with self.assertRaisesRegex(ValueError, "one source"):
            release.verify(self.directory, INFO["tag"])
        artifact(self.directory)
        with patch.dict(os.environ, {apk.PIN: ""}), self.assertRaisesRegex(ValueError, apk.PIN):
            release.verify(self.directory, INFO["tag"])
        with patch.dict(os.environ, {apk.PIN: "0"*64}), self.assertRaisesRegex(ValueError, "pinned"):
            release.verify(self.directory, INFO["tag"])
        with patch.object(apk, "output", return_value=""), self.assertRaisesRegex(ValueError, "Signature"):
            release.verify(self.directory, INFO["tag"])
        extra = self.directory / "unsigned.apk"
        extra.touch()
        with self.assertRaisesRegex(ValueError, "signed production APK"):
            release.verify(self.directory, INFO["tag"])
        extra.unlink()
        path.write_bytes(b"tampered")
        with self.assertRaisesRegex(ValueError, "checksum"):
            release.verify(self.directory, INFO["tag"])
        artifact(self.directory, "android", {"sourceCommit": "f"*40})
        with self.assertRaisesRegex(ValueError, "manifest"):
            release.verify(self.directory, INFO["tag"])

    def test_android_version_history_uses_both_channels_and_immutable_manifest(self):
        for tag in ("v1.2.2", "v1.2.3-rc.1"):
            artifact(self.directory, "android", {"tag": tag})
        def published(tag):
            return dict(draft=False, tag_name=tag, immutable=True, assets=[
                dict(name=p.name, state="uploaded", id=123, digest="sha256:" + release.digest(p))
                for p in self.directory.glob(f"ao-android-{tag}-*")])
        latest = published("v1.2.3-rc.1")
        pages = [[dict(draft=True), dict(draft=False, assets=[])]]
        release.gh_json.side_effect = lambda *args: pages
        self.assertEqual(release.published_android_code("v1.2.3"), 0)
        pages.append([latest, published("v1.2.2")])
        data = next(self.directory.glob("*rc.1*.json")).read_bytes()
        release.run.return_value.stdout = data
        self.assertEqual(release.published_android_code("v1.2.3"), 100200361)
        for tag in ("v1.2.2", "v1.2.3-beta.30", "v1.2.3-rc.1"):
            with self.assertRaisesRegex(ValueError, "exceed"):
                release.published_android_code(tag)
        with patch.dict(os.environ, {apk.PIN: "f"*64}), self.assertRaisesRegex(ValueError, "certificate"):
            release.published_android_code("v1.2.3")
        release.run.return_value.stdout = data + b" "
        with self.assertRaisesRegex(ValueError, "digest"):
            release.published_android_code("v1.2.3")
        latest["immutable"] = False
        with self.assertRaisesRegex(ValueError, "immutable"):
            release.published_android_code("v1.2.3")

    def test_upload_requires_correct_source_and_target_set(self):
        artifact(self.directory)
        self.source.return_value = {**INFO, "schemaCompatibility": "ao-sqlite-" + "f"*40}
        with self.assertRaisesRegex(ValueError, "tagged source"):
            release.publish(self.args)
        self.args.target = release.TARGETS
        with self.assertRaisesRegex(ValueError, "Target set"):
            release.publish(self.args)
        self.assertEqual(len(list(self.directory.iterdir())), 3)

    def test_feed_must_match_the_archives(self):
        artifact(self.directory)
        release.publish(self.args)
        self.assertFalse((self.directory / "ao-daemon.json").exists())
        release.main(["verify", "--tag", INFO["tag"], "--directory", str(self.directory),
                      "--targets", "client-linux-x64"])
        artifact(self.directory, info={"sourceCommit": "e"*40})
        with self.assertRaisesRegex(ValueError, "differs"):
            release.verify(self.directory, INFO["tag"])

    def test_matrix_validates_tag_before_creation(self):
        for bad in ("", "main", "v1.2", "v1.2.3\n", "v1.2.3/other", "v1.0.0-rc.01"):
            with patch("sys.stderr", io.StringIO()), self.assertRaises(SystemExit):
                release.main(["matrix", "--tag", bad, "--targets", "all"])

    def test_combined_matrix_requires_android_versions_and_publication_requires_android(self):
        for group in ("all", "no-macos"):
            with self.assertRaisesRegex(ValueError, "Android prerelease"):
                release.main(["matrix", "--tag", "v1.2.3-nightly.1", "--targets", group])
            with patch("sys.stdout", io.StringIO()) as stdout:
                release.main(["matrix", "--tag", "v1.2.3-rc.1", "--targets", group])
            self.assertIn({"target": "android", "os": "ubuntu-24.04"}, json.loads(stdout.getvalue())["include"])
        for op in ("upload", "publish"):
            with patch("sys.stderr", io.StringIO()), self.assertRaises(SystemExit):
                release.main([op, "--tag", INFO["tag"], "--targets", ",".join(release.ARCHIVE_TARGETS),
                              "--repo", release.PUBLISHER, "--directory", str(self.directory)])

    def test_macos_builds_are_arm64_only(self):
        mac_targets = {target for target in release.TARGETS if "-macos-" in target}
        self.assertEqual(mac_targets, {"client-macos-arm64", "daemon-macos-arm64"})
        for target in ("client-macos-x64", "daemon-macos-x64"):
            with patch("sys.stderr", io.StringIO()), self.assertRaises(SystemExit):
                release.main(["matrix", "--tag", INFO["tag"], "--targets", target])

    def test_matrix_rejects_unknown_or_duplicate_targets(self):
        for value in ("", "client-linux-x64,", "client-linux-x64,client-linux-x64", "other"):
            with patch("sys.stderr", io.StringIO()), self.assertRaises(SystemExit):
                release.main(["matrix", "--tag", INFO["tag"], "--targets", value])
        for value, targets in (("all", release.TARGETS), ("daemon-linux-x64", release.TARGETS[:1])):
            with patch("sys.stdout", io.StringIO()) as stdout:
                release.main(["matrix", "--tag", INFO["tag"], "--targets", value])
            self.assertEqual([row["target"] for row in json.loads(stdout.getvalue())["include"]], list(targets))


class PublishingTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.directory = Path(self.temp.name) / "out"
        self.directory.mkdir()
        artifact(self.directory)
        self.args = argparse.Namespace(command="upload", tag=INFO["tag"], directory=self.directory,
                                       target=["client-linux-x64"], repo=release.PUBLISHER)
        self.source = self.enterContext(patch.object(release, "source_info", return_value=INFO))
        release.write_json(self.directory / "ao-client.json", next(release.feeds(release.verify(self.directory, INFO["tag"]))))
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
        self.assertEqual(self.run.call_count, 4)
        for call in self.run.call_args_list:
            self.assertEqual(call.args[0][:3], ["gh", "release", "upload"])
            self.assertNotIn("--clobber", call.args[0])

    def test_parallel_upload_propagates_failure_and_skips_existing_assets(self):
        self.assets = self.assets[:1]
        missing = {p for p in self.directory.resolve().iterdir() if p.name != self.assets[0]["name"]}
        ready = Barrier(len(missing), timeout=10)
        failed = min(missing)

        def upload(args):
            ready.wait()
            if args[4] == failed:
                raise subprocess.CalledProcessError(1, args)

        self.run.side_effect = upload
        with self.assertRaises(subprocess.CalledProcessError):
            release.publish(self.args)
        self.assertCountEqual([call.args[0][4] for call in self.run.call_args_list], missing)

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
