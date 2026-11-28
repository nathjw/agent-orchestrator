"""Run with: python3 -m unittest discover -s scripts -p 'test_asb_daemon.py'."""
import argparse
import csv
import importlib.util
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import unittest
from unittest.mock import patch


def module(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


HERE = Path(__file__).resolve().parent
builder = module("asb_daemon", HERE / "asb-daemon.py")
packager = module("asb_package", HERE / "asb-container/package.py")
COMMIT = "a" * 40
COMPATIBILITY = "ao-sqlite-" + "b" * 40


def fixture(root):
    for filename in ("daemon/ao", "acp-runtime/node/bin/node", "tmux/bin/tmux",
                     "acp-runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist/index.js",
                     "acp-runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist/acp-agent.js"):
        path = root / filename
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("test content\n")
        path.chmod(0o755 if filename in ("daemon/ao", "acp-runtime/node/bin/node", "tmux/bin/tmux") else 0o644)
    (root / "acp-runtime/.ao-acp-runtime.json").write_text(json.dumps({"signature": "c" * 64}))
    (root / "tmux/VERSIONS.json").write_text(json.dumps({"platform": "linux", "arch": "x64", "tmux": "test"}))
    (root / "browser").mkdir(exist_ok=True)
    (root / "browser/chrome.deb").write_bytes(b"pinned browser package")
    (root / "browser/install.py").write_text("# test installer\n")
    (root / "browser/manifest.json").write_text(json.dumps({"target": "linux/amd64", "version": "1.2.3.4", "sha256": hashlib.sha256(b"pinned browser package").hexdigest()}))


class PackagingTests(unittest.TestCase):
    def test_complete_reproducible_bundle_preserves_executables_and_relative_links(self):
        with tempfile.TemporaryDirectory() as temp:
            stage = Path(temp)
            root = stage / "resources"
            fixture(root)
            (root / "tmux/bin/alias").symlink_to("tmux")
            artifact = packager.package_bundle(root, stage / "first", COMMIT, COMPATIBILITY)
            # File timestamps and source ownership/modes are not host provenance.
            os.utime(root / "daemon/ao", (1234, 1234))
            other = packager.package_bundle(root, stage / "second", COMMIT, COMPATIBILITY)
            self.assertEqual(artifact.read_bytes(), other.read_bytes())
            self.assertTrue(builder.verify_checksum(artifact))
            with tarfile.open(artifact) as archive:
                metadata = json.load(archive.extractfile("resources/asb-bundle.json"))
                self.assertEqual(metadata["runtimeSourceCommit"], COMMIT)
                self.assertEqual(metadata["profile"], "ao_local")
                self.assertEqual(archive.getmember("resources/daemon/ao").mode, 0o700)
                self.assertEqual(archive.getmember("resources/asb-bundle.json").mode, 0o600)
                self.assertEqual(archive.getmember("resources/tmux/bin/alias").linkname, "tmux")
                self.assertTrue(all(item.uid == item.gid == item.mtime == 0 for item in archive.getmembers()))
            artifact.write_bytes(b"corrupted")
            self.assertFalse(builder.verify_checksum(artifact))

    def test_rejects_missing_executable_wrong_arch_and_escaping_symlink(self):
        for failure in ("missing", "architecture", "browser", "link"):
            with self.subTest(failure=failure), tempfile.TemporaryDirectory() as temp:
                root = Path(temp) / "resources"
                fixture(root)
                if failure == "missing":
                    (root / "acp-runtime/node/bin/node").unlink()
                elif failure == "architecture":
                    (root / "tmux/VERSIONS.json").write_text('{"platform":"darwin","arch":"arm64"}')
                elif failure == "browser":
                    (root / "browser/chrome.deb").write_bytes(b"tampered browser package")
                else:
                    (root / "escape").symlink_to("../../outside")
                with self.assertRaises(ValueError):
                    packager.package_bundle(root, Path(temp) / "out", COMMIT, COMPATIBILITY)


class BuildTests(unittest.TestCase):
    def test_working_directory_snapshot_includes_source_without_changing_branch_or_index(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            subprocess.run(["git", "init", "-q", str(root)], check=True)
            for name in builder.CONTAINER_SOURCES:
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                if path.suffix:
                    path.write_text("original\n")
                else:
                    path.mkdir(exist_ok=True)
                    (path / "tracked.go").write_text("original\n")
            subprocess.run(["git", "-C", str(root), "add", "."], check=True)
            subprocess.run(["git", "-C", str(root), "-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "-qm", "fixture"], check=True)
            original_index = (root / ".git/index").read_bytes()
            (root / "backend/tracked.go").write_text("modified source\n")
            (root / "backend/new.go").write_text("new source\n")
            (root / "backend/secret.env").write_text("must not enter build\n")
            (root / "backend/credentials.json").write_text("must not enter build\n")
            (root / "backend/local-binary").write_bytes(b"binary output")
            cache = root / "cache"
            cache.mkdir()
            with patch.object(builder, "ROOT", root):
                head = builder.git("rev-parse", "HEAD")
                snapshot = builder.source_snapshot(None, cache)
                self.assertEqual(snapshot, builder.source_snapshot(None, cache))
                self.assertEqual(builder.git("rev-parse", "HEAD"), head)
                self.assertEqual((root / ".git/index").read_bytes(), original_index)
                self.assertEqual(builder.git("show", snapshot + ":backend/tracked.go"), "modified source")
                self.assertEqual(builder.git("show", snapshot + ":backend/new.go"), "new source")
                files = builder.git("ls-tree", "-r", "--name-only", snapshot)
                for excluded in ("secret.env", "credentials.json", "local-binary"):
                    self.assertNotIn(excluded, files)
                self.assertEqual(builder.source_snapshot("HEAD", cache), head)

    def test_preflight_reports_missing_buildx_and_engine_permissions_together(self):
        def failed(command, **_kwargs):
            raise subprocess.CalledProcessError(1, command, stderr="permission denied: private daemon diagnostic" if command[1] == "info" else "unknown command")
        with patch.object(builder.shutil, "which", return_value="docker"), patch.object(builder, "run", side_effect=failed):
            with self.assertRaises(ValueError) as error:
                builder.check_docker("docker")
        message = str(error.exception)
        self.assertIn("Docker Buildx is unavailable", message)
        self.assertIn("Your user cannot access", message)
        self.assertIn("No bundle was deployed", message)
        self.assertNotIn("private daemon diagnostic", message)

    def test_preflight_distinguishes_stopped_engine_and_non_linux_containers(self):
        for failure in ("stopped", "windows"):
            with self.subTest(failure=failure):
                def result(command, **_kwargs):
                    if command[1] == "info" and failure == "stopped":
                        raise subprocess.CalledProcessError(1, command, stderr="cannot connect")
                    return subprocess.CompletedProcess(command, 0, "windows" if command[1] == "info" else "version")
                with patch.object(builder.shutil, "which", return_value="docker"), patch.object(builder, "run", side_effect=result):
                    with self.assertRaisesRegex(ValueError, "engine is unavailable" if failure == "stopped" else "Linux containers"):
                        builder.check_docker("docker")

    def test_docker_build_uses_committed_snapshot_without_asb_and_reuses_checked_cache(self):
        with tempfile.TemporaryDirectory(prefix="ao test,") as temp:
            stage = Path(temp)
            source = stage / "source"
            source.mkdir()
            subprocess.run(["git", "init", "-q", str(source)], check=True)
            for name in builder.CONTAINER_SOURCES:
                path = source / name
                if path.suffix:
                    path.parent.mkdir(parents=True, exist_ok=True)
                    path.write_text(json.dumps({"version": "0.15.3"}) if name == "frontend/package.json" else "tracked\n")
                else:
                    path.mkdir(parents=True, exist_ok=True)
                    (path / "tracked").write_text("tracked\n")
            migrations = source / "backend/internal/storage/sqlite/migrations"
            migrations.mkdir(parents=True)
            (migrations / "test.sql").write_text("-- test")
            subprocess.run(["git", "-C", str(source), "add", "."], check=True)
            subprocess.run(["git", "-C", str(source), "-c", "user.name=Test", "-c", "user.email=test@localhost",
                            "commit", "-qm", "fixture"], check=True)
            (source / "backend/secret.env").write_text("must not enter Docker")
            (source / "backend/tracked").write_text("uncommitted modification")
            args = argparse.Namespace(ref="HEAD", docker=sys.executable, rebuild=False)
            cache = stage / "cache"
            cache.mkdir()
            calls = []
            real_run = builder.run

            def fake_run(command, **kwargs):
                if str(command[0]) == "git":
                    return real_run(command, **kwargs)
                self.assertEqual(command[0], sys.executable)  # no ASB/SSH/native build commands
                calls.append(command)
                if command[1] == "info":
                    return subprocess.CompletedProcess(command, 0, "linux\n")
                if command[1:3] == ["buildx", "build"]:
                    self.assertEqual(command[command.index("--platform") + 1], "linux/amd64")
                    self.assertIn("SOURCE_VERSION=0.15.3-private." + builder.git("rev-parse", "HEAD")[:12], command)
                    with tarfile.open(fileobj=kwargs["stdin"], mode="r:") as archive:
                        self.assertNotIn("backend/secret.env", archive.getnames())
                        self.assertFalse(any(".git/" in name for name in archive.getnames()))
                        self.assertEqual(archive.extractfile("backend/tracked").read(), b"tracked\n")
                    fields = next(csv.reader([command[command.index("--output") + 1]]))
                    export = Path(fields[1].removeprefix("dest="))
                    resources = stage / "fixture/resources"
                    fixture(resources)
                    packager.package_bundle(resources, export, builder.git("rev-parse", "HEAD"), builder.schema("HEAD"))
                return subprocess.CompletedProcess(command, 0, "")

            with patch.object(builder, "ROOT", source), patch.object(builder, "run", side_effect=fake_run):
                artifact = builder.build_container(args, cache)
                count = len(calls)
                self.assertEqual(builder.build_container(args, cache), artifact)
                self.assertEqual(len(calls), count)
                artifact.write_bytes(b"broken cache")
                builder.build_container(args, cache)
                self.assertGreater(len(calls), count)

    def test_deploy_existing_bundle_needs_neither_docker_nor_git(self):
        with tempfile.TemporaryDirectory() as temp:
            bundle = Path(temp) / "bundle with spaces.tar.gz"
            bundle.write_bytes(b"ASB validates this archive")
            argv = ["asb-daemon.py", "deploy", "test-sandbox", "--bundle", str(bundle), "--no-tunnel", "--asb", "asb"]
            with patch.object(sys, "argv", argv), patch.dict(os.environ, AO_FORK_BUILD_DIR=temp), \
                    patch.object(builder.shutil, "which", return_value="asb"), patch.object(builder, "run") as run:
                builder.main()
            run.assert_called_once_with(["asb", "harness", "orchestrator", "test-sandbox", "--bundle", str(bundle), "--no-tunnel"])

    def test_missing_sandbox_fails_before_build_or_deploy(self):
        with patch.object(sys, "argv", ["asb-daemon.py", "deploy"]), patch.object(builder, "build_container") as build:
            with self.assertRaises(SystemExit) as error:
                builder.main()
            self.assertEqual(error.exception.code, 2)
            build.assert_not_called()

    def test_build_failure_never_reaches_asb_install(self):
        with tempfile.TemporaryDirectory() as temp, \
                patch.object(sys, "argv", ["asb-daemon.py", "deploy", "test-sandbox"]), \
                patch.dict(os.environ, AO_FORK_BUILD_DIR=temp), \
                patch.object(builder.shutil, "which", return_value="asb"), \
                patch.object(builder, "build_container", side_effect=ValueError("build failed")), \
                patch.object(builder, "run") as run:
            with self.assertRaisesRegex(ValueError, "build failed"):
                builder.main()
            run.assert_not_called()

    def test_native_local_runtime_build_needs_no_asb_or_ssh(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            resources = root / "installed/resources"
            fixture(resources)
            packager.package_bundle(resources, root / "old-bundle", COMMIT, COMPATIBILITY)
            cache = root / "cache"
            cache.mkdir()
            args = argparse.Namespace(ref="HEAD", local_runtime=resources, runtime_bundle=None, runtime_ref=None, sandbox=None)

            def git(*args):
                if args[:2] == ("worktree", "add"):
                    source = Path(args[3]) / "backend/internal/service/remotebrowser/service.go"
                    source.parent.mkdir(parents=True)
                    source.write_text("package remotebrowser\n")
                if args == ("show", COMMIT + ":frontend/package.json"):
                    return json.dumps({"version": "0.15.3"})
                return COMMIT if args[0] == "rev-parse" else ""

            def run(command, **kwargs):
                command = [str(value) for value in command]
                self.assertIn(command[0], ("git", "go"))
                result = ""
                if command[0] == "go":
                    if command[1] == "build":
                        binary = Path(command[command.index("-o") + 1])
                        binary.write_bytes(b"private daemon")
                        binary.chmod(0o700)
                    elif command[1] == "version":
                        result = "CGO_ENABLED=0 ao_local"
                else:
                    result = "2026-11-27T00:00:00Z"
                return subprocess.CompletedProcess(command, 0, result)

            with patch.object(builder, "source_snapshot", return_value=COMMIT), patch.object(builder, "git", side_effect=git), \
                    patch.object(builder, "schema", return_value=COMPATIBILITY), patch.object(builder, "run", side_effect=run):
                artifact = builder.build_reusing_runtime(args, None, cache)
            self.assertTrue(builder.verify_checksum(artifact))
            with tarfile.open(artifact) as archive:
                meta = json.load(archive.extractfile("resources/asb-bundle.json"))
                self.assertEqual(meta["profile"], "ao_local")
                self.assertEqual(meta["runtimeSourceCommit"], COMMIT)
                self.assertEqual(archive.extractfile("resources/daemon/ao").read(), b"private daemon")


if __name__ == "__main__":
    unittest.main()
