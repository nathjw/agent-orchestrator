"""Version 1 component feeds and offline reference resolution. No network access."""
import base64
import json
from pathlib import Path
import re
import subprocess

PUBLISHER = "nathanw-io/agent-orchestrator"
RUNNERS = {
    "daemon-linux-x64": "ubuntu-24.04",
    "client-linux-x64": "ubuntu-24.04",
    "client-windows-x64": "windows-2025",
    "client-macos-arm64": "macos-15",
    "client-macos-x64": "macos-15-intel",
}
TARGETS = tuple(RUNNERS)
NUMBER = r"(?:0|[1-9][0-9]*)"
IDENTIFIER = rf"(?:{NUMBER}|[0-9A-Za-z-]*[A-Za-z-][0-9A-Za-z-]*)"
TAG = re.compile(rf"v{NUMBER}\.{NUMBER}\.{NUMBER}(?:-{IDENTIFIER}(?:\.{IDENTIFIER})*)?")
API = {"min": 1, "max": 1}


def version_key(tag):
    if not TAG.fullmatch(tag):
        raise ValueError("Invalid release tag")
    core, _, pre = tag[1:].partition("-")
    identifiers = tuple((0, int(s)) if s.isdigit() else (1, s) for s in pre.split("."))
    return (*map(int, core.split(".")), not pre, identifiers)


def channel(tag):
    return "prerelease" if "-" in tag else "stable"


def basename(info, target):
    component, system, arch = target.split("-")
    return f"ao-{component}-{info['tag']}-{system}-{arch}"


def archive_name(info, target):
    return basename(info, target) + (".tar.gz" if "linux" in target else ".zip")


def feed_name(component):
    return f"ao-{component}.json"


def signature(payload, public_key, *, private_key=None, signed=None):
    request = {"publicKey": public_key, "privateKey": private_key, "signature": signed,
               "payload": base64.b64encode(payload).decode("ascii")}
    result = subprocess.run(["node", Path(__file__).with_name("releases") / "feed-signature.mjs"],
                            input=json.dumps(request).encode(), capture_output=True)
    if result.returncode or not result.stdout:
        raise ValueError("Invalid release signature or RSA signing configuration")
    return result.stdout.decode("ascii")


def feeds(manifests, notes=None):
    for component in ("client", "daemon"):
        selected = [m for m in manifests if m["target"].startswith(component + "-")]
        if not selected:
            continue
        info = selected[0]
        tag = info["tag"]
        targets = [{k: m[k] for k in ("target", "archive", "size", "sha256")}
                   for m in sorted(selected, key=lambda item: item["target"])]
        feed = {"formatVersion": 1, "publisher": PUBLISHER, "component": component,
                "tag": tag, "version": info["version"], "channel": channel(tag),
                "sourceCommit": info["sourceCommit"], "apiCompatibility": API,
                "releaseNotes": notes or f"Orchestrator {component} {tag}. Installation instructions are included.",
                "targets": targets}
        if component == "daemon":
            feed["schemaCompatibility"] = info["schemaCompatibility"]
        yield feed


def verify_feed(payload, signed, public_key, component, tag):
    signature(payload, public_key, signed=signed)
    feed = json.loads(payload.decode("utf-8"))
    if (not TAG.fullmatch(tag) or component not in ("client", "daemon")
            or feed["formatVersion"] != 1 or feed["publisher"] != PUBLISHER
            or feed["component"] != component or feed["tag"] != tag
            or feed["version"] != tag[1:] or feed["channel"] != channel(tag)
            or not re.fullmatch("[0-9a-f]{40}", feed["sourceCommit"])
            or not isinstance(feed["releaseNotes"], str) or not feed["releaseNotes"].strip()
            or feed["apiCompatibility"] != API):
        raise ValueError("Invalid feed identity or API compatibility")
    if component == "daemon" and not re.fullmatch("ao-sqlite-[0-9a-f]{40}", feed["schemaCompatibility"]):
        raise ValueError("Invalid daemon schema compatibility")
    seen = set()
    for entry in feed["targets"]:
        target = entry["target"]
        if (target not in TARGETS or not target.startswith(component + "-") or target in seen
                or entry["archive"] != archive_name(feed, target)
                or type(entry["size"]) is not int or not 0 < entry["size"] < 2**53
                or not re.fullmatch("[0-9a-f]{64}", entry["sha256"])):
            raise ValueError("Invalid feed target")
        seen.add(target)
    if not seen:
        raise ValueError("Empty feed")
    return feed


def resolve(releases, target, policy="stable", installed=None):
    """Resolve previously authenticated feeds and their GitHub asset inventories."""
    if target not in TARGETS or (policy not in ("stable", "prerelease") and not TAG.fullmatch(policy)):
        raise ValueError("Invalid target or version policy")
    matches = {}
    for feed, assets in releases:
        if feed["channel"] != policy and feed["tag"] != policy:
            continue
        for entry in feed["targets"]:
            if entry["target"] != target:
                continue
            key = version_key(feed["tag"])
            if key in matches:
                raise ValueError("Ambiguous release")
            matches[key] = feed, assets, entry
    if not matches:
        raise ValueError("No matching release")
    highest = max(matches)
    feed, assets, entry = matches[highest]
    if installed and highest < version_key(installed):
        raise ValueError("Refusing downgrade")
    name = feed_name(feed["component"])
    required = {name, name + ".sig"}
    for item in feed["targets"]:
        required.update((item["archive"], item["archive"] + ".sha256",
                         basename(feed, item["target"]) + ".manifest.json"))
    if not required.issubset(assets):
        raise ValueError("Incomplete release assets")
    return feed, entry
