#!/usr/bin/env python3
"""Install the bundle's pinned browser under /opt inside Ubuntu ASB only.

Package maintainer scripts are never run; no Google updater/repository is
installed. The root-owned Chromium sandbox helper remains enabled. Browser
profiles/cache/temp files are created by the daemon beneath AO_DATA_DIR.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import tempfile

ROOT = Path("/opt/ao-remote-browser")
DEPENDENCIES = ("libnss3", "libnspr4", "libatk1.0-0t64", "libatk-bridge2.0-0t64",
                "libcups2t64", "libxcomposite1", "libxdamage1", "libxrandr2",
                "libgbm1", "libasound2t64", "libxkbcommon0", "libgtk-3-0t64", "fonts-liberation")


def verified_install(directory, expected):
    try:
        if json.loads((directory / "ao-browser.json").read_text()) != expected:
            return False
        for name, mode in (("chrome", 0o755), ("chrome-sandbox", 0o4755)):
            path = directory / "opt/google/chrome" / name
            info = path.lstat()
            if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or stat.S_IMODE(info.st_mode) != mode:
                return False
        return directory.stat().st_uid == 0 and not directory.stat().st_mode & 0o022
    except (OSError, ValueError):
        return False


def install(check_only):
    here = Path(__file__).resolve().parent
    manifest = json.loads((here / "manifest.json").read_text())
    if not re.fullmatch(r"\d+\.\d+\.\d+\.\d+", manifest["version"]):
        raise ValueError("Invalid pinned browser version")
    target = ROOT / manifest["version"]
    if verified_install(target, manifest) and (ROOT / "current").resolve() == target:
        print("Remote browser " + manifest["version"] + " ready (sandbox enabled)")
        return
    if check_only:
        raise ValueError("ASB browser runtime needs installation")
    if os.geteuid() != 0:
        raise ValueError("Use sudo -n python3 install.py --install inside ASB")
    release = dict(line.split("=", 1) for line in Path("/etc/os-release").read_text().splitlines() if "=" in line)
    if release.get("ID", "").strip('"') != "ubuntu" or release.get("VERSION_ID", "").strip('"') != "24.04":
        raise ValueError("Automatic browser installation requires Ubuntu 24.04 ASB")
    package = here / "chrome.deb"
    with package.open("rb") as source:
        if hashlib.file_digest(source, "sha256").hexdigest() != manifest["sha256"]:
            raise ValueError("Chrome package checksum does not match the bundle")
    missing = []
    for name in DEPENDENCIES:
        result = subprocess.run(["dpkg-query", "-W", "-f=${db:Status-Status}", name], capture_output=True, text=True, check=False)
        if result.returncode or result.stdout != "installed":
            missing.append(name)
    if missing:
        env = dict(os.environ, DEBIAN_FRONTEND="noninteractive")
        subprocess.run(["apt-get", "update", "-qq"], check=True, env=env)
        subprocess.run(["apt-get", "install", "-y", "--no-install-recommends", *missing], check=True, env=env)
    ROOT.mkdir(mode=0o755, parents=True, exist_ok=True)
    if ROOT.is_symlink() or ROOT.stat().st_uid != 0 or ROOT.stat().st_mode & 0o022:
        raise ValueError("Browser install root must be root-owned and not writable by other users")
    with tempfile.TemporaryDirectory(prefix=".install-", dir=ROOT) as temporary:
        stage = Path(temporary)
        subprocess.run(["dpkg-deb", "--extract", str(package), str(stage)], check=True)
        for name, mode in (("chrome", 0o755), ("chrome-sandbox", 0o4755)):
            path = stage / "opt/google/chrome" / name
            os.chown(path, 0, 0)
            path.chmod(mode)
        (stage / "ao-browser.json").write_text(json.dumps(manifest, indent=2) + "\n")
        stage.chmod(0o755)
        # Replacing a damaged pinned install is explicit, bounded to this root.
        if target.exists():
            shutil.rmtree(target)
        os.rename(stage, target)
    link = ROOT / ".current-new"
    link.unlink(missing_ok=True)
    link.symlink_to(target.name)
    os.replace(link, ROOT / "current")
    if not verified_install(target, manifest):
        raise ValueError("Installed browser verification failed")
    print("Installed remote browser " + manifest["version"] + " (sandbox enabled; no updater)")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    group = parser.add_mutually_exclusive_group(required=True)
    group.add_argument("--check", action="store_true")
    group.add_argument("--install", action="store_true")
    args = parser.parse_args()
    install(args.check)
