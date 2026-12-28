#!/usr/bin/env python3
"""Build, verify and publish tagged releases. Build never modifies Git or GitHub."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import hashlib
import io
import json
import os
from pathlib import Path
import platform
import re
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile
from urllib.parse import quote
import zipfile

from release_feed import (COMPONENTS, LINUX_TARGETS, PUBLISHER, RUNNERS as ARCHIVE_RUNNERS, TAG,
                          TARGETS as ARCHIVE_TARGETS, archive_name, basename,
                          feed_name, feeds, verify_daemon_layout, verify_daemon_runtime, verify_feed)

ROOT = Path(__file__).resolve().parents[1]
# Android is a standalone install, never an updater target.
RUNNERS = {**ARCHIVE_RUNNERS, "android": "ubuntu-24.04"}
TARGETS = tuple(RUNNERS)
RELEASE_TARGETS = {
    "all": TARGETS,
    "no-macos": tuple(t for t in TARGETS if "-macos-" not in t),
}
INSTALLERS = ("install-client.sh", "install-client.ps1", "install-daemon.sh", "install-daemon.ps1")


def tagged_installer(commit, name):
    return run(["git", "-C", ROOT, "show", f"{commit}:{name}"], capture_output=True).stdout


def run(args, **kwargs):
    return subprocess.run([str(a) for a in args], check=True, **kwargs)


def run_parallel(commands, **kwargs):
    # Wait for all started commands and propagate failures to the caller.
    with ThreadPoolExecutor(max_workers=4) as pool:
        tasks = [pool.submit(run, command, **kwargs) for command in commands]
        for task in tasks:
            task.result()


def output(args, **kwargs):
    return run(args, capture_output=True, text=True, **kwargs).stdout.strip()


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def write_json(path, value):
    path.write_text(json.dumps(value, indent=2) + "\n", encoding="utf-8")


def source_info(tag, *, snapshot=False):
    if not TAG.fullmatch(tag):
        raise ValueError("Use a version tag such as v1.2.3 or v1.2.3-rc.1")
    def git(*args):
        return output(["git", "-C", ROOT, *args])
    if snapshot and not re.fullmatch(r"v0\.0\.0-ci\.[0-9]+\.[0-9]+", tag):
        raise ValueError("Snapshots require a v0.0.0-ci.<run>.<attempt> version")
    ref = "HEAD" if snapshot else f"refs/tags/{tag}"
    commit = git("rev-parse", "--verify", f"{ref}^{{commit}}")
    version = tag[1:]
    return {"formatVersion": 1, "tag": tag, "version": version, "sourceCommit": commit,
            "sourceDate": git("show", "-s", "--format=%cI", commit),
            "schemaCompatibility": "ao-sqlite-" + git("rev-parse", commit + ":backend/internal/storage/sqlite/migrations")}


def native_target():
    arch = {"x86_64": "x64", "amd64": "x64", "arm64": "arm64", "aarch64": "arm64"}.get(platform.machine().lower())
    system = {"Linux": "linux", "Windows": "windows", "Darwin": "macos"}.get(platform.system())
    return f"client-{system}-{arch}"


def default_targets():
    native = native_target()
    if native not in TARGETS:
        raise ValueError("Unsupported native client target; select --target daemon-linux-x64 explicitly")
    return list(dict.fromkeys([native, "client-linux-x64", "daemon-linux-x64"]))


def finish(archive, info, target):
    checksum = digest(archive)
    archive.with_name(archive.name + ".sha256").write_text(f"{checksum}  {archive.name}\n", encoding="utf-8")
    write_json(archive.parent / (basename(info, target) + ".manifest.json"),
               {**info, "target": target, "archive": archive.name, "sha256": checksum,
                "size": archive.stat().st_size})


def client_package(target):
    _, system, arch = target.split("-")
    platform = {"linux": "linux", "windows": "win32", "macos": "darwin"}[system]
    return platform, f"ao-remote-{platform}-{arch}"


def build_windows_launcher(source, output):
    compiler = Path(os.environ["SystemRoot"]) / "Microsoft.NET/Framework64/v4.0.30319/csc.exe"
    run([compiler, "/nologo", "/target:winexe", "/platform:x64", "/optimize+",
         "/reference:System.Windows.Forms.dll", f"/win32icon:{source / 'frontend/assets/icon.ico'}",
         f"/out:{output}", source / "scripts/releases/launch.cs"])


def client(source, destination, info, target):
    if native_target() != target:
        raise ValueError(f"{target} requires its native host (current: {native_target()})")
    npm = shutil.which("npm")
    if not npm:
        raise ValueError("Install Node.js 24 and npm to build the native client")
    run([npm, "ci", "--ignore-scripts", "--no-audit", "--no-fund"], cwd=source)
    run([npm, "--prefix", "frontend", "run", "typecheck"], cwd=source)
    # Keep one queue of files so a free worker can pick up the next test even
    # when the slowest files would have landed on the same fixed shard.
    workers = 4 if target in ("client-windows-x64", "client-linux-x64") else 2
    run([npm, "--prefix", "frontend", "run", "thin:test", "--", f"--maxWorkers={workers}"], cwd=source)
    run([npm, "--prefix", "frontend", "run", "thin:package"], cwd=source)
    run([npm, "--prefix", "frontend", "run", "thin:audit"], cwd=source)
    system, packaged = client_package(target)
    with tempfile.TemporaryDirectory(prefix="ao-client-stage-") as temporary:
        stage = Path(temporary) / basename(info, target)
        app = stage / "frontend/out" / packaged
        app.parent.mkdir(parents=True)
        if system == "darwin":
            run(["ditto", source / "frontend/out" / packaged, app])
        else:
            shutil.copytree(source / "frontend/out" / packaged, app, symlinks=True)
        (stage / "scripts").mkdir()
        if system == "win32":
            build_windows_launcher(source, stage / "scripts/launch.exe")
        for name in ("run-thin-client.sh", "run-thin-client.ps1"):
            shutil.copy2(source / name, stage / name)
        shutil.copy2(source / "scripts/releases/run-thin-client.cmd", stage)
        shutil.copy2(source / "scripts/prepare-thin-sandbox.sh", stage / "scripts")
        # A Windows Git export sent to the Linux Docker builder can lose its
        # executable bits. The shipped Linux launcher must still be runnable.
        (stage / "run-thin-client.sh").chmod(0o755)
        (stage / "scripts/prepare-thin-sandbox.sh").chmod(0o755)
        for name in ("LICENSE", "ACKNOWLEDGEMENTS.md"):
            shutil.copy2(source / name, stage)
        notices = stage / "licenses"
        notices.mkdir()
        # Vite collects the dependencies in the final JS bundles. Fonts come
        # through CSS, so include their OFL notices separately.
        for path in ("build/main-licenses.md", "renderer/main_window/renderer-licenses.md"):
            shutil.copy2(source / "frontend/.vite" / path, notices)
        for font in ("geist", "geist-mono"):
            shutil.copy2(source / "node_modules/@fontsource-variable" / font / "LICENSE",
                         notices / f"LICENSE-{font}.txt")
        for notice in (source / "frontend/src/renderer/assets/agents").glob("LICENSE-*.txt"):
            shutil.copy2(notice, notices)
        shutil.copy2(source / "docs/release-install.md", stage / "README.md")
        build = {**info, "target": target, "profile": "remote-only"}
        if system == "linux":
            # Older clients use the default window class, even when installed
            # by a newer bootstrapper with --version.
            build["managedDesktopName"] = "ao-managed-client.desktop"
        write_json(stage / "BUILD_INFO.json", build)
        archive = destination / archive_name(info, target)
        if system == "darwin":
            run(["ditto", "-c", "-k", "--sequesterRsrc", "--keepParent", stage, archive])
        elif system == "win32":
            with zipfile.ZipFile(archive, "w", zipfile.ZIP_DEFLATED) as zipped:
                for path in sorted(stage.rglob("*")):
                    if path.is_file():
                        zipped.write(path, path.relative_to(stage.parent).as_posix())
        else:
            with tarfile.open(archive, "w:gz") as packed:
                packed.add(stage, arcname=stage.name)
        finish(archive, info, target)


def docker_build(source, destination, dockerfile, info, platform="linux/amd64"):
    # This directory is a fresh Git export, never the user's checkout or node_modules.
    export = 'type=local,"dest=' + str(destination).replace('"', '""') + '"'
    cache = os.environ.get("AO_TMUX_CACHE")
    layers = ["--cache-from", f"type=local,src={cache}"] if cache and dockerfile == "scripts/asb-container/Dockerfile" else []
    run(["docker", "buildx", "build", "--platform", platform, "--progress", "plain", *layers,
         "--file", source / dockerfile, "--output", export,
         "--build-arg", "SOURCE_COMMIT=" + info["sourceCommit"],
         "--build-arg", "SOURCE_VERSION=" + info["version"],
         "--build-arg", "SOURCE_DATE=" + info["sourceDate"],
         "--build-arg", "SCHEMA_COMPATIBILITY=" + info["schemaCompatibility"], source])


def daemon(source, destination, info, target="daemon-linux-x64"):
    arch = target.split("-")[-1]
    with tempfile.TemporaryDirectory(prefix="ao-daemon-export-") as temporary:
        exported = Path(temporary)
        docker_build(source, exported, "scripts/asb-container/Dockerfile", info, LINUX_TARGETS[target])
        original = exported / (info["sourceCommit"] + f"-local-linux-{arch}.tar.gz")
        checksum = original.with_name(original.name + ".sha256").read_text().split()[0]
        if digest(original) != checksum:
            raise ValueError("Docker bundle checksum mismatch")
        archive = destination / archive_name(info, target)
        additions = {
            "resources/install/install-daemon.py": (source / "scripts/releases/install-daemon.py").read_bytes(),
            "resources/install/daemon_state.py": (source / "scripts/daemon_state.py").read_bytes(),
            "resources/install/local-daemon.py": (source / "scripts/local-daemon.py").read_bytes(),
            "resources/install/release_feed.py": (source / "scripts/release_feed.py").read_bytes(),
            "resources/install/update-daemon.py": (source / "scripts/releases/update-daemon.py").read_bytes(),
            "resources/LICENSE": (source / "LICENSE").read_bytes(),
            "resources/ACKNOWLEDGEMENTS.md": (source / "ACKNOWLEDGEMENTS.md").read_bytes(),
            "resources/README.md": (source / "docs/release-install.md").read_bytes(),
            "resources/BUILD_INFO.json": (json.dumps({**info, "target": target}, indent=2) + "\n").encode(),
        }
        # Never extract a Linux runtime onto Windows: that loses POSIX modes and
        # requires host symlink privileges. Copy original tar headers and data.
        with tarfile.open(original) as base, tarfile.open(archive, "w:gz") as packed:
            for member in base:
                if member.name in additions:
                    raise ValueError("Bundle already contains release installation metadata")
                packed.addfile(member, base.extractfile(member) if member.isfile() else None)
            for name, data in additions.items():
                member = tarfile.TarInfo(name)
                member.mode = 0o600
                member.size = len(data)
                packed.addfile(member, io.BytesIO(data))
        finish(archive, info, target)


def native_daemon(source, destination, info, target):
    system = target.split("-")[1]
    resources = source / "resources"
    binary = resources / ("daemon/ao.exe" if system == "windows" else "daemon/ao")
    binary.parent.mkdir(parents=True)
    package = "github.com/aoagents/agent-orchestrator/backend/internal/cli"
    flags = (f"-s -w -X {package}.Version={info['version']} "
             f"-X {package}.Commit={info['sourceCommit']} -X {package}.Date={info['sourceDate']}")
    run(["go", "build", "-tags", "ao_local", "-trimpath", "-buildvcs=false",
         "-ldflags", flags, "-o", binary, "./cmd/ao"], cwd=source / "backend")
    if system == "macos":
        run(["codesign", "--force", "--sign", "-", binary])
    if info["sourceCommit"] not in output([binary, "version"]):
        raise ValueError("Daemon source version does not match the bundle")
    run(["node", "scripts/runtime/build-acp-runtime.mjs"], cwd=source)
    # ACP invokes its adapter by absolute path. Omit npm's symlink farm.
    shutil.rmtree(resources / "acp-runtime/node_modules/.bin")
    (resources / "install").mkdir()
    if system == "macos":
        for script in ("release_feed.py", "daemon_state.py"):
            shutil.copyfile(source / "scripts" / script, resources / "install" / script)
        shutil.copyfile(source / "scripts/releases/update-macos.py", resources / "install/update-daemon.py")
    shutil.copyfile(source / f"scripts/releases/install-{system}.py", resources / "install/install-daemon.py")
    if system == "windows":
        shutil.copyfile(source / "install-daemon.ps1", resources / "install/install-daemon.ps1")
    for name in ("LICENSE", "ACKNOWLEDGEMENTS.md"):
        shutil.copyfile(source / name, resources / name)
    shutil.copyfile(source / f"docs/{system}-daemon.md", resources / "README.md")
    write_json(resources / "BUILD_INFO.json", {**info, "target": target})
    archive = destination / archive_name(info, target)
    with tarfile.open(archive, "w:gz") as packed:
        packed.add(resources, "resources")
    finish(archive, info, target)


def build(args, *, snapshot=False):
    info = source_info(args.tag, snapshot=snapshot)
    targets = args.target or default_targets()
    native = native_target()
    for target in targets:
        if target not in (*LINUX_TARGETS, "client-linux-x64", native, native.replace("client-", "daemon-")):
            raise ValueError(f"Build {target} on its native OS/architecture or use GitHub Actions")
    destination = args.directory.expanduser().resolve()
    destination.mkdir(parents=True, exist_ok=True)
    for target in targets:
        if any(destination.glob(basename(info, target) + ".*")):
            raise ValueError(f"Output already exists for {target}; use a new directory")
    for target in targets:
        # A fresh source tree per target also isolates native builds from Linux Docker builds.
        # Use the runner workspace for short paths and expand Windows aliases
        # (RUNNER~1) so Vite and Node resolve the same source tree.
        with tempfile.TemporaryDirectory(prefix="ao-release-", dir=os.environ.get("RUNNER_TEMP")) as temporary:
            stage = Path(temporary).resolve()
            archive = stage / "source.tar"
            run(["git", "-C", ROOT, "archive", "--format=tar", "--output=" + str(archive), info["sourceCommit"]])
            source = stage / "source"
            with tarfile.open(archive) as packed:
                packed.extractall(source, filter="data")
            if target.startswith("client-"):
                # Version only the disposable Git export. The tag owns the release version.
                package = source / "frontend/package.json"
                lock = source / "package-lock.json"
                metadata = json.loads(package.read_bytes())
                workspace = json.loads(lock.read_bytes())
                metadata["version"] = workspace["packages"]["frontend"]["version"] = info["version"]
                write_json(package, metadata)
                write_json(lock, workspace)
            write_json(source / ".release-source.json", info)
            exported = stage / "artifacts"
            exported.mkdir()
            if target in LINUX_TARGETS:
                daemon(source, exported, info, target)
            elif target.startswith("daemon-"):
                native_daemon(source, exported, info, target)
            elif target == "client-linux-x64" and args.linux_client_builder == "docker":
                docker_build(source, exported, "scripts/releases/Dockerfile.client", info)
            else:
                client(source, exported, info, target)
            verify(exported, args.tag, [target])
            for file in exported.iterdir():
                shutil.copy2(file, destination / file.name)
            print(f"Built {target}: {destination / archive_name(info, target)}", flush=True)


def verify_layout(packed, item):
    target = item["target"]
    zipped = isinstance(packed, zipfile.ZipFile)
    names = packed.namelist() if zipped else packed.getnames()
    if target.startswith("daemon-"):
        return verify_daemon_layout(packed, target)
    else:
        root = basename(item, target)
        system, package = client_package(target)
        app = f"frontend/out/{package}"
        if system == "darwin":
            app += "/ao-remote.app/Contents"
            executable, asar = f"{app}/MacOS/ao-remote", f"{app}/Resources/app.asar"
        else:
            executable = f"{app}/ao-remote" + (".exe" if system == "win32" else "")
            asar = f"{app}/resources/app.asar"
        required = ("run-thin-client.sh", "run-thin-client.ps1", "run-thin-client.cmd",
                    "scripts/prepare-thin-sandbox.sh", asar)
        executables = (executable, "scripts/launch.exe") if system == "win32" else (executable,)
    for path in ("BUILD_INFO.json", *required, *executables):
        name = f"{root}/{path}"
        if names.count(name) != 1:
            raise ValueError(f"Expected exactly one {path} for {target}")
        if zipped:
            entry = packed.getinfo(name)
            mode = entry.external_attr >> 16
            # Windows ZIP entries may omit Unix mode and file type entirely.
            regular = stat.S_IFMT(mode) in (0, stat.S_IFREG) and entry.file_size > 0
        else:
            entry = packed.getmember(name)
            mode = entry.mode
            regular = entry.isfile() and entry.size > 0
        if not regular:
            raise ValueError(f"Expected nonempty regular file: {name}")
        if path in executables and target != "client-windows-x64" and not mode & stat.S_IXUSR:
            raise ValueError(f"Missing executable permission: {name}")
    return root + "/BUILD_INFO.json"


def verify(directory, tag, targets=None):
    if not TAG.fullmatch(tag):
        raise ValueError("Invalid release tag")
    if any(p.is_symlink() or not p.is_file() for p in directory.iterdir()):
        raise ValueError("Release assets must be regular files")
    manifests = []
    for path in sorted(directory.glob("*.manifest.json")):
        item = json.loads(path.read_text(encoding="utf-8"))
        target = item.get("target")
        if (item.get("formatVersion") != 1 or target not in ARCHIVE_TARGETS or item.get("tag") != tag
                or item.get("version") != tag[1:]
                or not re.fullmatch(r"[0-9a-f]{40}", item.get("sourceCommit", ""))
                or not re.fullmatch(r"ao-sqlite-[0-9a-f]{40}", item.get("schemaCompatibility", ""))
                or item.get("archive") != archive_name(item, target)
                or path.name != basename(item, target) + ".manifest.json"):
            raise ValueError(f"Invalid release manifest: {path.name}")
        archive = directory / item["archive"]
        if type(item["size"]) is not int or item["sha256"] != digest(archive) or item["size"] != archive.stat().st_size:
            raise ValueError(f"Archive checksum/size mismatch: {archive.name}")
        if archive.with_name(archive.name + ".sha256").read_text().split() != [item["sha256"], archive.name]:
            raise ValueError(f"Invalid checksum sidecar: {archive.name}")
        if archive.name.endswith(".zip"):
            with zipfile.ZipFile(archive) as packed:
                embedded = json.loads(packed.read(verify_layout(packed, item)))
        else:
            with tarfile.open(archive) as packed:
                embedded = json.load(packed.extractfile(verify_layout(packed, item)))
                if target.startswith("daemon-"):
                    verify_daemon_runtime(packed, item)
        if any(embedded.get(key) != item.get(key) for key in
               ("formatVersion", "tag", "version", "sourceCommit", "sourceDate", "schemaCompatibility", "target")):
            raise ValueError("Embedded build identity differs from manifest")
        manifests.append(item)
    expected = {name for m in manifests for name in
                (m["archive"], m["archive"] + ".sha256", basename(m, m["target"]) + ".manifest.json")}
    if any(directory.glob("*.apk")):
        import android_release as apk
        source = source_info(tag)
        identity = apk.production_identity(tag, 0, source["sourceCommit"])
        name = apk.filename(identity)
        if [p.name for p in directory.glob("*.apk")] != [name]:
            raise ValueError(f"Expected only the signed production APK {name}")
        data = apk.verify_files(directory, identity, apk.certificate_pin())
        expected.update(name + suffix for suffix in ("", ".sha256", ".json"))
        manifests.append({**source, **data, "target": "android"})
    if not manifests or len({(m["sourceCommit"], m["schemaCompatibility"], m["sourceDate"]) for m in manifests}) != 1:
        raise ValueError("Expected release manifests from exactly one source commit")
    found = [m["target"] for m in manifests]
    if len(set(found)) != len(found) or (targets is not None and set(found) != set(targets)):
        raise ValueError(f"Target set mismatch: found {found}, expected {targets}")
    # Builders produce archives and sidecars. Upload adds one feed per component.
    if any((directory / feed_name(c)).exists() for c in COMPONENTS):
        for wanted in feeds(manifests):
            name = feed_name(wanted["component"])
            expected.add(name)
            actual = verify_feed((directory / name).read_bytes(), wanted["component"], tag)
            if actual != wanted:
                raise ValueError("Feed differs from verified manifests")
    if any((directory / name).exists() for name in INSTALLERS):
        expected.update(INSTALLERS)
        for name in INSTALLERS:
            path = directory / name
            if not path.is_file() or path.read_bytes() != tagged_installer(manifests[0]["sourceCommit"], name):
                raise ValueError(f"Installer differs from tagged source: {name}")
    if set(p.name for p in directory.iterdir()) != expected:
        raise ValueError("Release directory contains unexpected or incomplete assets")
    return manifests


def check_source(manifests, tag):
    info = source_info(tag)
    if any(any(m.get(k) != v for k, v in info.items()) for m in manifests):
        raise ValueError("Release manifests must match the tagged source")
    return info


def gh_json(*args):
    return json.loads(output(["gh", *args]))


def published_android_code(tag):
    """Both channels share one package. Read the latest immutable APK manifest."""
    import android_release as apk
    pin = apk.certificate_pin()
    pages = gh_json("api", "--paginate", "--slurp", f"repos/{PUBLISHER}/releases?per_page=100")
    previous = 0
    latest = None
    for page in pages:
        for release in page:
            if release["draft"]:
                continue
            assets = {a["name"]: a for a in release["assets"] if a["name"].startswith("ao-android-")}
            if not assets:  # Prior to Android support.
                continue
            prior = release["tag_name"]
            code = apk.version_code(prior, 0)
            name = apk.filename({"tag": prior, "testOnly": False})
            if (release.get("immutable") is not True or set(assets) != {name, name + ".json", name + ".sha256"}
                    or any(a["state"] != "uploaded" for a in assets.values())):
                raise ValueError(f"Expected a complete immutable Android release for {prior}")
            if code > previous:
                previous = code
                latest = prior, assets[name], assets[name + ".json"]
    if latest:
        prior, binary, manifest = latest
        raw = run(["gh", "api", "-H", "Accept: application/octet-stream",
                   f"repos/{PUBLISHER}/releases/assets/{manifest['id']}"], capture_output=True).stdout
        if manifest.get("digest") != "sha256:" + hashlib.sha256(raw).hexdigest():
            raise ValueError("Published Android manifest digest mismatch")
        data = json.loads(raw)
        if (data["formatVersion"] != 1 or data["tag"] != prior or data["version"] != prior[1:]
                or data["versionCode"] != previous or data["file"] != binary["name"]
                or data["applicationId"] != apk.APP or data["testOnly"] is not False
                or data["certificateSha256"] != pin or "sha256:" + data["sha256"] != binary["digest"]):
            raise ValueError("Published Android version, signing certificate or APK digest mismatch")
    apk.version_code(tag, previous)
    return previous


def remote_release(repo, tag):
    # The by-tag endpoint is documented for published releases. Listing with
    # push credentials also returns drafts, including ones created locally.
    pages = gh_json("api", "--paginate", "--slurp", f"repos/{repo}/releases?per_page=100")
    matches = [item for page in pages for item in page if item["tag_name"] == tag]
    if len(matches) > 1:
        raise ValueError("Multiple releases use this tag; select a single draft in GitHub before continuing")
    return matches[0] if matches else None


def publish(args):
    if args.repo != PUBLISHER:
        raise ValueError("Unexpected release publisher")
    directory = args.directory.expanduser().resolve()
    manifests = verify(directory, args.tag, args.target)
    info = check_source(manifests, args.tag)
    if any(set(args.target) == set(targets) for targets in RELEASE_TARGETS.values()):
        for name in INSTALLERS:
            path = directory / name
            if args.command == "upload" and not path.exists():
                path.write_bytes(tagged_installer(info["sourceCommit"], name))
            if not path.is_file():
                raise ValueError(f"Missing release installer: {name}")
    notes = f"Source: `{info['sourceCommit']}`\n\n"
    for feed in feeds(manifests):
        path = directory / feed_name(feed["component"])
        if args.command == "upload" and not path.exists():
            write_json(path, feed)
        if not path.is_file():
            raise ValueError(f"Missing release feed: {path.name}")
        title = "Desktop" if feed["component"] == "client" else feed["component"].title()
        notes += f"## {title}\n\n"
        notes += "".join(f"- `{entry['target']}`\n" for entry in feed["targets"]) + "\n"
    if "android" in args.target:
        android = next(m for m in manifests if m["target"] == "android")
        notes += (f"## Android\n\nInstall `{android['file']}` on Android 9 or later. "
                  f"[Verify, install and pair](https://github.com/{args.repo}/blob/{args.tag}/docs/android-release.md)\n\n"
                  f"APK SHA-256 `{android['sha256']}`  \nSigner SHA-256 `{android['certificateSha256']}`\n\n")
    notes += f"[Install Agent Orchestrator](https://github.com/{args.repo}/blob/{args.tag}/README.md)\n"
    remote = gh_json("api", f"repos/{args.repo}/commits/{quote('refs/tags/' + args.tag, safe='')}")
    if remote["sha"] != info["sourceCommit"]:
        raise ValueError("Local tag, remote tag and built source must match")
    if "android" in args.target:
        # Refresh under the cross-tag publish lock, on both upload and finalization.
        published_android_code(args.tag)
    release = remote_release(args.repo, args.tag)
    if release is not None and not release["draft"]:
        raise ValueError("Release is already published; use a new tag, never replace published assets")
    if args.command == "upload" and release is None:
        with tempfile.TemporaryDirectory(prefix="ao-release-notes-") as temporary:
            body = Path(temporary) / "notes.md"
            body.write_text(notes, encoding="utf-8")
            run(["gh", "release", "create", args.tag, "--repo", args.repo, "--verify-tag", "--draft",
                 "--target", info["sourceCommit"], "--title", args.tag, "--notes-file", body,
                 *(["--prerelease"] if "-" in args.tag else [])])
        release = remote_release(args.repo, args.tag)
    if release is None:
        raise ValueError("Upload assets to a draft before publishing")
    if not release["draft"] or release["prerelease"] != ("-" in args.tag):
        raise ValueError("Expected a draft matching the release channel")
    # Paginate: a release can accumulate more than the embedded API asset page.
    assets = gh_json("api", "--paginate", "--slurp", f"repos/{args.repo}/releases/{release['id']}/assets?per_page=100")
    listed = [a for page in assets for a in page]
    assets = {a["name"]: a for a in listed}
    if len(assets) != len(listed) or any(a["state"] != "uploaded" for a in listed):
        raise ValueError("Duplicate or incomplete draft assets")
    local = {p.name: p for p in directory.iterdir()}
    if set(assets) - set(local) or (args.command == "publish" and set(assets) != set(local)):
        raise ValueError("Draft assets must exactly match the verified local directory and declared targets")
    # Check bytes, not just asset names, so reruns cannot quietly replace different builds.
    for name, path in local.items():
        if name in assets:
            remote_hash = assets[name].get("digest")
            if remote_hash != "sha256:" + digest(path):
                raise ValueError(f"Existing asset differs or has no GitHub digest: {name}")
    if args.command == "upload":
        run_parallel(["gh", "release", "upload", args.tag, path, "--repo", args.repo]
                     for name, path in local.items() if name not in assets)
    if args.command == "publish":
        with tempfile.TemporaryDirectory(prefix="ao-release-notes-") as temporary:
            body = Path(temporary) / "notes.md"
            body.write_text(notes, encoding="utf-8")
            run(["gh", "release", "edit", args.tag, "--repo", args.repo, "--draft=false", "--notes-file", body])


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    previous = sub.add_parser("android-previous", help="check Android pin and published version before tagging")
    previous.add_argument("--tag", required=True)
    matrix = sub.add_parser("matrix", help="select native Actions runners")
    targets_help = "all, no-macos or comma-separated targets"
    matrix.add_argument("--targets", required=True, help=targets_help)
    matrix.add_argument("--tag", required=True)
    for name in ("build", "verify", "upload", "publish"):
        command = sub.add_parser(name)
        command.add_argument("--tag", required=True)
        command.add_argument("--directory", type=Path, required=True, help="dedicated artifact directory")
        selection = command.add_mutually_exclusive_group(required=name in ("upload", "publish"))
        selection.add_argument("--target", action="append", choices=TARGETS)
        selection.add_argument("--targets", help=targets_help)
        if name == "build":
            command.add_argument("--snapshot", action="store_true",
                                 help="build an unpublished CI version from HEAD without creating a tag")
            command.add_argument("--linux-client-builder", choices=("docker", "native"), default="docker",
                                 help="Linux client builder (default: docker, including on Windows)")
        if name in ("upload", "publish"):
            command.add_argument("--repo", required=True, choices=[PUBLISHER])
    internal = sub.add_parser("_client", help="internal Linux container packaging step")
    internal.add_argument("--directory", type=Path, required=True)
    args = parser.parse_args(argv)
    if sys.version_info < (3, 12) and args.command != "_client":
        parser.error("Python 3.12 or later is required")
    if args.command == "android-previous":
        print(published_android_code(args.tag))
        return
    if args.command != "_client":
        if args.targets is not None:
            if args.targets in RELEASE_TARGETS:
                args.target = list(RELEASE_TARGETS[args.targets])
            else:
                args.target = [t.strip() for t in args.targets.split(",")]
            if any(t not in TARGETS for t in args.target):
                parser.error("Expected " + targets_help)
        if args.target and len(args.target) != len(set(args.target)):
            parser.error("Specify each target only once")
        if not TAG.fullmatch(args.tag):
            parser.error("Use a version tag such as v1.2.3 or v1.2.3-rc.1")
        if args.command in ("upload", "publish") and not any(
                set(args.target) == set(group) for group in RELEASE_TARGETS.values()):
            parser.error("Publication requires all or no-macos, including Android")
        if args.command == "matrix":
            if "android" in args.target:
                import android_release as apk
                apk.version_code(args.tag, 0)
            print(json.dumps({"include": [{"target": t, "os": RUNNERS[t]} for t in args.target]}))
            return
    if args.command == "build":
        if args.target and "android" in args.target:
            parser.error("Use scripts/android_release.py build for the isolated unsigned Android build")
        build(args, snapshot=args.snapshot)
    elif args.command == "verify":
        manifests = verify(args.directory, args.tag, args.target)
        print("Verified: " + ", ".join(m["target"] for m in manifests))
    elif args.command == "_client":
        args.directory.mkdir(parents=True, exist_ok=True)
        client(ROOT, args.directory, json.loads((ROOT / ".release-source.json").read_text()), "client-linux-x64")
    else:
        publish(args)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, OSError, tarfile.TarError, zipfile.BadZipFile, subprocess.SubprocessError) as error:
        print("Release: " + str(error), file=sys.stderr)
        sys.exit(1)
