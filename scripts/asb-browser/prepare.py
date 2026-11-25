#!/usr/bin/env python3
"""Stage a checksum-pinned ASB browser; never install or run it on the builder."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import urllib.request


def prepare(destination, cache):
    here = Path(__file__).resolve().parent
    manifest = json.loads((here / "manifest.json").read_text())
    cache.mkdir(parents=True, exist_ok=True)
    package = cache / (manifest["sha256"] + ".deb")
    if not package.exists():
        temporary = package.with_suffix(".part")
        try:
            with urllib.request.urlopen(manifest["url"], timeout=60) as response, temporary.open("wb") as target:
                shutil.copyfileobj(response, target)
            with temporary.open("rb") as source:
                if hashlib.file_digest(source, "sha256").hexdigest() != manifest["sha256"]:
                    raise ValueError("Chrome package checksum does not match the pinned manifest")
            os.replace(temporary, package)
        finally:
            temporary.unlink(missing_ok=True)
    with package.open("rb") as source:
        if hashlib.file_digest(source, "sha256").hexdigest() != manifest["sha256"]:
            raise ValueError("Cached Chrome package checksum does not match")
    destination.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(package, destination / "chrome.deb")
    for name in ("manifest.json", "install.py"):
        shutil.copyfile(here / name, destination / name)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("destination", type=Path)
    parser.add_argument("--cache", type=Path, required=True)
    args = parser.parse_args()
    prepare(args.destination, args.cache)
