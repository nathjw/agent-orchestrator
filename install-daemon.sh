#!/usr/bin/env bash
# Pipe from GitHub or run locally. The verified bundle owns service setup and updates.
set -eu
python3 -I - "$@" <<'PYTHON'
import argparse
import hashlib
import json
from pathlib import Path
import platform
import re
import subprocess
import sys
import tarfile
import tempfile

repo = "nathanw-io/agent-orchestrator"
parser = argparse.ArgumentParser(description="Install the Linux x64 Orchestrator daemon")
parser.add_argument("--version", "--tag", dest="tag", help="published tag, including previews (default: latest stable)")
parser.add_argument("--public", action="store_true", help="use anonymous HTTPS instead of GitHub CLI")
mode = parser.add_mutually_exclusive_group()
mode.add_argument("--update", action="store_true", help="update the existing systemd user service")
mode.add_argument("--foreground", action="store_true", help="install without systemd")
args = parser.parse_args()
if sys.version_info < (3, 12) or platform.system() != "Linux" or platform.machine() != "x86_64":
    parser.error("Linux x64 with Python 3.12+ required")
number = r"(?:0|[1-9][0-9]*)"
identifier = rf"(?:{number}|[0-9A-Za-z-]*[A-Za-z-][0-9A-Za-z-]*)"
version = re.compile(rf"v{number}\.{number}\.{number}(?:-{identifier}(?:\.{identifier})*)?")
if args.tag is not None and not version.fullmatch(args.tag):
    parser.error("expected a version tag such as v1.2.3 or v1.2.3-rc.1")


def download(name, tag):
    path = scratch / name
    if args.public:
        release = "download/" + tag if tag else "latest/download"
        cmd = ["curl", "-q", "-fsSL", "--proto", "=https", "-o", str(path),
               f"https://github.com/{repo}/releases/{release}/{name}"]
    else:
        cmd = ["gh", "release", "download", *([tag] if tag else []),
               "--repo", repo, "--pattern", name, "--dir", str(scratch)]
    subprocess.run(cmd, check=True, stdin=subprocess.DEVNULL)
    return path


def install():
    if args.tag and not args.public:
        # Authenticated GitHub CLI can also download assets from incomplete drafts.
        status = subprocess.check_output(["gh", "release", "view", args.tag, "--repo", repo,
                                          "--json", "isDraft", "--jq", ".isDraft"], text=True)
        if status.strip() != "false":
            sys.exit("Expected a published daemon release")
    feed = json.loads(download("ao-daemon.json", args.tag).read_bytes())
    tag = feed["tag"]
    if (feed["formatVersion"] != 1 or feed["publisher"] != repo or feed["component"] != "daemon"
            or not version.fullmatch(tag) or feed["version"] != tag[1:]
            or (args.tag and tag != args.tag) or (not args.tag and "-" in tag)
            or feed["channel"] != ("prerelease" if "-" in tag else "stable")):
        sys.exit("Unexpected daemon release")
    entry, = feed["targets"]
    stem = f"ao-daemon-{tag}-linux-x64"
    name = stem + ".tar.gz"
    manifest = json.loads(download(stem + ".manifest.json", tag).read_bytes())
    checksum = download(name + ".sha256", tag).read_text().split()
    if (entry["target"] != "daemon-linux-x64" or entry["archive"] != name
            or checksum != [entry["sha256"], name] or not entry.items() <= manifest.items()
            or any(manifest[key] != feed[key] for key in ("tag", "version", "sourceCommit", "schemaCompatibility"))):
        sys.exit("Daemon release metadata mismatch")
    archive = download(name, tag)
    with archive.open("rb") as stream:
        if archive.stat().st_size != entry["size"] or hashlib.file_digest(stream, "sha256").hexdigest() != entry["sha256"]:
            sys.exit("Daemon archive size or SHA-256 mismatch")
    with tarfile.open(archive) as bundle:
        for filename in ("BUILD_INFO.json", "install/install-daemon.py", "install/local-daemon.py"):
            member = bundle.getmember("resources/" + filename)
            if not member.isfile():
                sys.exit("Invalid daemon installer")
            (scratch / Path(filename).name).write_bytes(bundle.extractfile(member).read())
    info = json.loads((scratch / "BUILD_INFO.json").read_bytes())
    if info != {k: v for k, v in manifest.items() if k not in ("archive", "sha256", "size")}:
        sys.exit("Daemon build identity mismatch")
    options = ["--update"] if args.update else ["--foreground"] if args.foreground else []
    subprocess.run([sys.executable, "-I", scratch / "install-daemon.py", "--bundle", archive, *options], check=True)


try:
    with tempfile.TemporaryDirectory(prefix="ao-daemon-") as tmp:
        scratch = Path(tmp)
        install()
except (OSError, KeyError, ValueError, TypeError, tarfile.TarError, subprocess.CalledProcessError) as error:
    sys.exit(f"Daemon installation failed: {error}")
PYTHON
