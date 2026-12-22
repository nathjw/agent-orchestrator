#!/usr/bin/env bash
# Pipe from GitHub or run locally. The verified bundle owns service setup and updates.
set -eu
python=python3
# Git for Windows ships Bash. Use the native Windows Python on PATH.
case "$OSTYPE" in msys*) python=python.exe ;; esac
command -v "$python" >/dev/null || { echo 'Install Python 3.12+ to install Agent Orchestrator.' >&2; exit 1; }
"$python" -I - "$@" <<'PYTHON'
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile

PUBLISHER = "nathjw/agent-orchestrator"
mac = platform.system() == "Darwin"
windows = platform.system() == "Windows"
linux = platform.system() == "Linux"
arch = {"arm64": "arm64", "aarch64": "arm64", "x86_64": "x64", "amd64": "x64"}.get(platform.machine().lower())
system = "macos" if mac else platform.system().lower()
target = f"daemon-{system}-{arch}"
component = ("daemon" if arch == "x64" else target) if linux else f"daemon-{system}"
FEED = f"ao-{component}.json"
parser = argparse.ArgumentParser(prog="install-daemon.sh", allow_abbrev=False, description="Install the Linux, macOS or Windows Agent Orchestrator daemon")
parser.add_argument("--version", "--tag", dest="tag", help="published tag, including previews (default: latest stable)")
access = parser.add_mutually_exclusive_group()
access.add_argument("--public", action="store_const", dest="access", const="public", default="public",
                    help="download anonymously over HTTPS (default)")
access.add_argument("--gh", action="store_const", dest="access", const="gh",
                    help="download with an authenticated GitHub CLI")
access.add_argument("--bundle", type=Path, help="install a trusted Mac or Windows CI archive with adjacent manifest and checksum")
mode = parser.add_mutually_exclusive_group()
mode.add_argument("--sandbox", action="store_true", help="provision the persistent Linux sandbox service")
mode.add_argument("--update", action="store_true", help="update an existing service (stop it first on macOS or Windows)")
parser.add_argument("--adopt", action="store_true", help="switch an existing local service from source to releases")
mode.add_argument("--foreground", action="store_true", help="install without a service")
args = parser.parse_args()
if sys.version_info < (3, 12) or not arch or not (mac or linux or (windows and arch == "x64")):
    parser.error("Windows x64 or Linux/macOS arm64/x64 with Python 3.12+ required")
if not linux and (args.sandbox or args.adopt):
    parser.error("--sandbox and --adopt require Linux")
if args.bundle and (linux or args.tag):
    parser.error("--bundle requires macOS or Windows and cannot be combined with --version")
if args.adopt and (args.foreground or args.sandbox):
    parser.error("--adopt requires an existing systemd user service")
if args.adopt:
    args.update = True
if linux:
    try:
        libc = re.fullmatch(r"glibc (\d+)\.(\d+)", os.confstr("CS_GNU_LIBC_VERSION") or "")
    except (ValueError, OSError):
        libc = None
    if not libc or tuple(map(int, libc.groups())) < (2, 36):
        parser.error("glibc 2.36+ required")
if not shutil.which("git"):
    parser.error("Install Git on the daemon host")
if linux and not args.foreground and not shutil.which("systemctl"):
    parser.error("A systemd user session is required (or use --foreground)")
number = r"(?:0|[1-9][0-9]*)"
identifier = rf"(?:{number}|[0-9A-Za-z-]*[A-Za-z-][0-9A-Za-z-]*)"
TAG = re.compile(rf"v{number}\.{number}\.{number}(?:-{identifier}(?:\.{identifier})*)?")
if args.tag is not None and not TAG.fullmatch(args.tag):
    parser.error("expected a version tag such as v1.2.3 or v1.2.3-rc.1")


def require(condition, message):
    if not condition:
        raise ValueError(message)


def version(tag):
    core, _, pre = tag[1:].partition("-")
    identifiers = tuple((0, int(s)) if s.isdigit() else (1, s) for s in pre.split("."))
    return (*map(int, core.split(".")), not pre, identifiers)


class GitHub:
    def __init__(self, access):
        self.private = access == "gh"
        program = "gh" if self.private else "curl"
        require(shutil.which(program), f"Install {program} before installing Agent Orchestrator")

    def get(self, endpoint, output=None):
        path = f"repos/{PUBLISHER}/releases{endpoint}"
        accept = "application/octet-stream" if output else "application/vnd.github+json"
        if self.private:
            args = ["gh", "api", path, "--hostname", "github.com", "-H", "Accept: " + accept]
        else:
            args = ["curl", "-q", "-fsSL", "--proto", "=https", "-H", "Accept: " + accept,
                    "https://api.github.com/" + path]
        result = subprocess.run(args, stdin=subprocess.DEVNULL, stdout=output or subprocess.PIPE,
                                stderr=subprocess.DEVNULL)
        hint = " Check gh auth status for github.com and repository access." if self.private else ""
        require(not result.returncode, "GitHub download failed." + hint)
        if output is None:
            return json.loads(result.stdout)

    def pages(self, endpoint):
        page = 1
        while True:
            rows = self.get(f"{endpoint}?per_page=100&page={page}")
            require(isinstance(rows, list), "Invalid GitHub page")
            yield from rows
            if len(rows) < 100:
                return
            page += 1

    def download(self, assets, name, directory):
        path = directory / name
        asset_id, digest = assets[name]
        with path.open("wb") as stream:
            self.get(f"/assets/{asset_id}", stream)
        if name == FEED:
            require(digest == "sha256:" + hashlib.sha256(path.read_bytes()).hexdigest(),
                    "GitHub feed digest mismatch")
        return path


def github_id(row):
    require(type(row["id"]) is int and row["id"] > 0, "Invalid GitHub ID")
    return row["id"]


def resolve(github):
    releases = {}
    for row in github.pages(""):
        tag = row["tag_name"]
        if row.get("immutable") is not True or row["draft"] is not False or not TAG.fullmatch(tag):
            continue
        if args.tag:
            if tag != args.tag:
                continue
        elif "-" in tag or row["prerelease"] is not False:
            continue
        require(row["prerelease"] is ("-" in tag), "Inconsistent release channel")
        require(tag not in releases, "Ambiguous daemon release")
        releases[tag] = github_id(row)
    for tag in sorted(releases, key=version, reverse=True):
        assets = {}
        for row in github.pages(f"/{releases[tag]}/assets"):
            name = row["name"]
            if name == FEED or name.startswith("ao-daemon-"):
                require(name not in assets and row["state"] == "uploaded", "Invalid daemon asset")
                assets[name] = (github_id(row), row["digest"])
        if FEED not in assets:
            continue
        feed = json.loads(github.download(assets, FEED, scratch).read_bytes())
        api = feed["apiCompatibility"]
        require(type(feed["formatVersion"]) is int and feed["formatVersion"] == 1
                and feed["publisher"] == PUBLISHER and feed["component"] == component
                and feed["tag"] == tag and feed["version"] == tag[1:]
                and feed["channel"] == ("prerelease" if "-" in tag else "stable")
                and re.fullmatch("[0-9a-f]{40}", feed["sourceCommit"])
                and re.fullmatch("ao-sqlite-[0-9a-f]{40}", feed["schemaCompatibility"])
                and isinstance(feed["releaseNotes"], str) and feed["releaseNotes"].strip()
                and type(api["min"]) is int and type(api["max"]) is int and 0 < api["min"] <= api["max"],
                "Invalid daemon feed identity or compatibility")
        if not api["min"] <= 1 <= api["max"]:
            continue
        entries = feed["targets"]
        if mac:
            allowed = {"daemon-macos-arm64", "daemon-macos-x64"}
            require(entries and len({e["target"] for e in entries}) == len(entries)
                    and all(e["target"] in allowed for e in entries), "Invalid Mac daemon targets")
            entries = [e for e in entries if e["target"] == target]
            if not entries:
                continue
        entry, = entries
        stem = f"ao-daemon-{tag}-{target.removeprefix('daemon-')}"
        archive = stem + ".tar.gz"
        require(entry["target"] == target and entry["archive"] == archive
                and type(entry["size"]) is int and 0 < entry["size"] < 2**53
                and re.fullmatch("[0-9a-f]{64}", entry["sha256"]), "Invalid daemon target")
        require({archive, archive + ".sha256", stem + ".manifest.json"} <= assets.keys(),
                "Incomplete daemon release assets")
        return feed, entry, assets
    raise ValueError("No compatible published daemon release for " + (args.tag or "latest stable"))


def install():
    if args.bundle:
        # A CI artifact is a trusted local input. Copy before checking and executing it.
        name = args.bundle.name
        manifest = json.loads(args.bundle.with_name(name.removesuffix(".tar.gz") + ".manifest.json").read_bytes())
        tag = manifest["tag"]
        require(TAG.fullmatch(tag) and manifest["target"] == target and manifest["version"] == tag[1:]
                and manifest["archive"] == name == f"ao-daemon-{tag}-{target.removeprefix('daemon-')}.tar.gz"
                and re.fullmatch("[0-9a-f]{40}", manifest["sourceCommit"])
                and re.fullmatch("ao-sqlite-[0-9a-f]{40}", manifest["schemaCompatibility"])
                and manifest["formatVersion"] == 1 and re.fullmatch("[0-9a-f]{64}", manifest["sha256"]),
                "Unexpected CI bundle version or architecture")
        checksum = args.bundle.with_name(name + ".sha256").read_text().split()
        archive = scratch / name
        shutil.copyfile(args.bundle, archive)
    else:
        github = GitHub(args.access)
        feed, entry, assets = resolve(github)
        name = entry["archive"]
        manifest = json.loads(github.download(assets, name.removesuffix(".tar.gz") + ".manifest.json", scratch).read_bytes())
        checksum = github.download(assets, name + ".sha256", scratch).read_text().split()
        require(all(manifest[k] == v for k, v in entry.items())
                and all(manifest[k] == feed[k] for k in ("formatVersion", "tag", "version", "sourceCommit", "schemaCompatibility")),
                "Daemon release metadata mismatch")
        require(assets[name][1] == "sha256:" + entry["sha256"], "GitHub daemon archive digest mismatch")
        archive = github.download(assets, name, scratch)
    require(checksum == [manifest["sha256"], name] and type(manifest["size"]) is int
            and type(manifest["formatVersion"]) is int and isinstance(manifest["sourceDate"], str)
            and manifest["sourceDate"], "Daemon release metadata mismatch")
    with archive.open("rb") as stream:
        require(archive.stat().st_size == manifest["size"] and hashlib.file_digest(stream, "sha256").hexdigest() == manifest["sha256"],
                "Daemon archive size or SHA-256 mismatch")
    with tarfile.open(archive) as bundle:
        names = bundle.getnames()
        files = ["BUILD_INFO.json", "install/install-daemon.py"]
        if linux:
            files.extend(["install/local-daemon.py", "install/release_feed.py"])
            if "resources/install/daemon_state.py" in names:
                files.append("install/daemon_state.py")
        for filename in files:
            path = "resources/" + filename
            member = bundle.getmember(path)
            require(names.count(path) == 1 and member.isfile() and member.size > 0, "Invalid daemon installer")
            (scratch / Path(filename).name).write_bytes(bundle.extractfile(member).read())
    info = json.loads((scratch / "BUILD_INFO.json").read_bytes())
    require(type(info["formatVersion"]) is int
            and info == {k: v for k, v in manifest.items() if k not in ("archive", "sha256", "size")},
            "Daemon build identity mismatch")
    options = ["--update"] if args.update else ["--foreground"] if args.foreground else []
    if mac and not args.bundle and "resources/install/update-daemon.py" in names:
        options.extend(["--release-sha256", manifest["sha256"]])
    if not linux and args.update:
        current = json.loads((Path.home() / ".ao/local-host/current/resources/BUILD_INFO.json").read_bytes())
        require(current["target"] == target and TAG.fullmatch(current["tag"])
                and version(current["tag"]) < version(info["tag"]),
                "Expected a newer daemon for the installed architecture")
        options.extend(["--from-tag", current["tag"]])
    if args.sandbox:
        options.append("--sandbox")
    if args.adopt:
        options.append("--adopt")
    subprocess.run([sys.executable, "-I", scratch / "install-daemon.py", "--bundle", archive, *options],
                   env=dict(os.environ, AO_DAEMON_RELEASE_ACCESS=args.access), check=True)


try:
    with tempfile.TemporaryDirectory(prefix="ao-daemon-") as tmp:
        scratch = Path(tmp)
        install()
except (OSError, EOFError, KeyError, ValueError, TypeError, tarfile.TarError, subprocess.CalledProcessError) as error:
    sys.exit(f"Daemon installation failed: {error}")
PYTHON
