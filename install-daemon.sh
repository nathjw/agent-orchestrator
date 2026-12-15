#!/usr/bin/env bash
# Pipe from GitHub or run locally. The verified bundle owns service setup and updates.
set -eu
command -v python3 >/dev/null || { echo 'Install Python 3.12+ to install Agent Orchestrator.' >&2; exit 1; }
python3 -I - "$@" <<'PYTHON'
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

PUBLISHER = "nathanw-io/agent-orchestrator"
FEED = "ao-daemon.json"
parser = argparse.ArgumentParser(prog="install-daemon.sh", allow_abbrev=False, description="Install the Linux x64 Agent Orchestrator daemon")
parser.add_argument("--version", "--tag", dest="tag", help="published tag, including previews (default: latest stable)")
access = parser.add_mutually_exclusive_group()
access.add_argument("--public", action="store_const", dest="access", const="public", default="public",
                    help="download anonymously over HTTPS (default)")
access.add_argument("--gh", action="store_const", dest="access", const="gh",
                    help="download with an authenticated GitHub CLI")
mode = parser.add_mutually_exclusive_group()
mode.add_argument("--sandbox", action="store_true", help="provision the persistent Linux sandbox service")
mode.add_argument("--update", action="store_true", help="update the existing systemd user service")
parser.add_argument("--adopt", action="store_true", help="switch an existing local service from source to releases")
mode.add_argument("--foreground", action="store_true", help="install without systemd")
args = parser.parse_args()
if sys.version_info < (3, 12) or platform.system() != "Linux" or platform.machine() != "x86_64":
    parser.error("Linux x64 with Python 3.12+ required")
if args.adopt and (args.foreground or args.sandbox):
    parser.error("--adopt requires an existing systemd user service")
if args.adopt:
    args.update = True
try:
    libc = re.fullmatch(r"glibc (\d+)\.(\d+)", os.confstr("CS_GNU_LIBC_VERSION") or "")
except (ValueError, OSError):
    libc = None
if not libc or tuple(map(int, libc.groups())) < (2, 36):
    parser.error("glibc 2.36+ required")
if not shutil.which("git"):
    parser.error("Install Git on the daemon host")
if not args.foreground and not shutil.which("systemctl"):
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
        with path.open("wb") as stream:
            self.get(f"/assets/{assets[name]}", stream)
        return path


def github_id(row):
    require(type(row["id"]) is int and row["id"] > 0, "Invalid GitHub ID")
    return row["id"]


def resolve(github):
    releases = {}
    for row in github.pages(""):
        tag = row["tag_name"]
        if row["draft"] is not False or not TAG.fullmatch(tag):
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
                assets[name] = github_id(row)
        if FEED not in assets:
            continue
        feed = json.loads(github.download(assets, FEED, scratch).read_bytes())
        api = feed["apiCompatibility"]
        require(type(feed["formatVersion"]) is int and feed["formatVersion"] == 1
                and feed["publisher"] == PUBLISHER and feed["component"] == "daemon"
                and feed["tag"] == tag and feed["version"] == tag[1:]
                and feed["channel"] == ("prerelease" if "-" in tag else "stable")
                and re.fullmatch("[0-9a-f]{40}", feed["sourceCommit"])
                and re.fullmatch("ao-sqlite-[0-9a-f]{40}", feed["schemaCompatibility"])
                and isinstance(feed["releaseNotes"], str) and feed["releaseNotes"].strip()
                and type(api["min"]) is int and type(api["max"]) is int and 0 < api["min"] <= api["max"],
                "Invalid daemon feed identity or compatibility")
        if not api["min"] <= 1 <= api["max"]:
            continue
        entry, = feed["targets"]
        stem = f"ao-daemon-{tag}-linux-x64"
        archive = stem + ".tar.gz"
        require(entry["target"] == "daemon-linux-x64" and entry["archive"] == archive
                and type(entry["size"]) is int and 0 < entry["size"] < 2**53
                and re.fullmatch("[0-9a-f]{64}", entry["sha256"]), "Invalid daemon target")
        require({archive, archive + ".sha256", stem + ".manifest.json"} <= assets.keys(),
                "Incomplete daemon release assets")
        return feed, entry, assets
    raise ValueError("No compatible published daemon release for " + (args.tag or "latest stable"))


def install():
    github = GitHub(args.access)
    feed, entry, assets = resolve(github)
    name = entry["archive"]
    manifest = json.loads(github.download(assets, name.removesuffix(".tar.gz") + ".manifest.json", scratch).read_bytes())
    checksum = github.download(assets, name + ".sha256", scratch).read_text().split()
    require(checksum == [entry["sha256"], name] and type(manifest["size"]) is int
            and type(manifest["formatVersion"]) is int and isinstance(manifest["sourceDate"], str)
            and manifest["sourceDate"] and all(manifest[k] == v for k, v in entry.items())
            and all(manifest[k] == feed[k] for k in ("formatVersion", "tag", "version", "sourceCommit", "schemaCompatibility")),
            "Daemon release metadata mismatch")
    archive = github.download(assets, name, scratch)
    with archive.open("rb") as stream:
        require(archive.stat().st_size == entry["size"] and hashlib.file_digest(stream, "sha256").hexdigest() == entry["sha256"],
                "Daemon archive size or SHA-256 mismatch")
    with tarfile.open(archive) as bundle:
        names = bundle.getnames()
        files = ["BUILD_INFO.json", "install/install-daemon.py", "install/local-daemon.py"]
        # Earlier preview archives have only the fresh installer and local updater.
        legacy = "resources/install/release_feed.py" not in names
        if legacy:
            require(not args.update, "Select a daemon release with managed update support")
            runtime = json.load(bundle.extractfile("resources/asb-bundle.json"))
            require(runtime["sourceCommit"] == runtime["runtimeSourceCommit"] == feed["sourceCommit"]
                    and runtime["compatibility"] == feed["schemaCompatibility"]
                    and runtime["target"] == "linux/amd64" and runtime["profile"] == "ao_local"
                    and runtime["tmux"] == json.load(bundle.extractfile("resources/tmux/VERSIONS.json")),
                    "Daemon runtime mismatch")
        else:
            files.append("install/release_feed.py")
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
    if args.sandbox:
        options.append("--sandbox")
    if args.adopt:
        options.append("--adopt")
    # Pass the selection to new service installs without adding a flag that
    # older preview installers would reject. Updates keep the existing unit.
    subprocess.run([sys.executable, "-I", scratch / "install-daemon.py", "--bundle", archive, *options],
                   env=dict(os.environ, AO_DAEMON_RELEASE_ACCESS=args.access), check=True)
    if legacy:
        download = Path.home() / ".ao/local-host/releases" / feed["sourceCommit"] / "download"
        download.mkdir(mode=0o700)
        for file in (FEED, name, name + ".sha256", name.removesuffix(".tar.gz") + ".manifest.json"):
            shutil.copyfile(scratch / file, download / file)


try:
    with tempfile.TemporaryDirectory(prefix="ao-daemon-") as tmp:
        scratch = Path(tmp)
        install()
except (OSError, EOFError, KeyError, ValueError, TypeError, tarfile.TarError, subprocess.CalledProcessError) as error:
    sys.exit(f"Daemon installation failed: {error}")
PYTHON
