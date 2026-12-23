"""Version 1 component feeds and offline reference resolution. No network access."""
import hashlib
import json
import re
import tarfile

PUBLISHER = "nathjw/agent-orchestrator"
RUNNERS = {
    "daemon-linux-x64": "ubuntu-24.04",
    "daemon-linux-arm64": "ubuntu-24.04-arm",
    "daemon-windows-x64": "windows-2025",
    "daemon-macos-arm64": "macos-15",
    "client-linux-x64": "ubuntu-24.04",
    "client-windows-x64": "windows-2025",
    "client-macos-arm64": "macos-15",
}
TARGETS = tuple(RUNNERS)
# Older immutable releases can list Intel Macs alongside Apple Silicon.
FEED_TARGETS = (*TARGETS, "client-macos-x64", "daemon-macos-x64")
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
    return basename(info, target) + (".tar.gz" if "linux" in target or target.startswith("daemon-") else ".zip")


def feed_name(component):
    return f"ao-{component}.json"


# Installed Linux updaters require exactly one target in ao-daemon.json.
LINUX_TARGETS = {"daemon-linux-x64": "linux/amd64", "daemon-linux-arm64": "linux/arm64"}
COMPONENTS = ("client", "daemon", "daemon-linux-arm64", "daemon-macos", "daemon-windows")


def component_for(target):
    if target == "daemon-linux-arm64":
        return target
    if target.startswith(("daemon-macos-", "daemon-windows-")):
        return target.rsplit("-", 1)[0]
    return target.split("-")[0]


def feeds(manifests):
    for component in COMPONENTS:
        selected = [m for m in manifests if component_for(m["target"]) == component]
        if not selected:
            continue
        info = selected[0]
        tag = info["tag"]
        targets = [{k: m[k] for k in ("target", "archive", "size", "sha256")}
                   for m in sorted(selected, key=lambda item: item["target"])]
        feed = {"formatVersion": 1, "publisher": PUBLISHER, "component": component,
                "tag": tag, "version": info["version"], "channel": channel(tag),
                "sourceCommit": info["sourceCommit"], "apiCompatibility": API,
                "releaseNotes": f"Agent Orchestrator {component} {tag}. Installation instructions are included.",
                "targets": targets}
        if component != "client":
            feed["schemaCompatibility"] = info["schemaCompatibility"]
        yield feed


def verify_feed(payload, component, tag):
    feed = json.loads(payload.decode("utf-8"))
    api = feed["apiCompatibility"]
    if (not TAG.fullmatch(tag) or component not in COMPONENTS
            or type(feed["formatVersion"]) is not int or feed["formatVersion"] != 1 or feed["publisher"] != PUBLISHER
            or feed["component"] != component or feed["tag"] != tag
            or feed["version"] != tag[1:] or feed["channel"] != channel(tag)
            or not re.fullmatch("[0-9a-f]{40}", feed["sourceCommit"])
            or not isinstance(feed["releaseNotes"], str) or not feed["releaseNotes"].strip()
            or type(api["min"]) is not int or type(api["max"]) is not int
            or not 0 < api["min"] <= api["max"] or api["min"] > API["max"] or api["max"] < API["min"]):
        raise ValueError("Invalid feed identity or API compatibility")
    if component != "client" and not re.fullmatch("ao-sqlite-[0-9a-f]{40}", feed["schemaCompatibility"]):
        raise ValueError("Invalid daemon schema compatibility")
    seen = set()
    for entry in feed["targets"]:
        target = entry["target"]
        if (target not in FEED_TARGETS or component_for(target) != component or target in seen
                or entry["archive"] != archive_name(feed, target)
                or type(entry["size"]) is not int or not 0 < entry["size"] < 2**53
                or not re.fullmatch("[0-9a-f]{64}", entry["sha256"])):
            raise ValueError("Invalid feed target")
        seen.add(target)
    if not seen:
        raise ValueError("Empty feed")
    return feed


def resolve(releases, target, policy="stable", installed=None):
    """Resolve validated feeds and their GitHub asset inventories."""
    if target not in FEED_TARGETS or (policy not in ("stable", "prerelease") and not TAG.fullmatch(policy)):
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
    required = {name}
    for item in feed["targets"]:
        required.update((item["archive"], item["archive"] + ".sha256",
                         basename(feed, item["target"]) + ".manifest.json"))
    if not required.issubset(assets):
        raise ValueError("Incomplete release assets")
    return feed, entry


WINDOWS_BINARIES = ("daemon/ao.exe", "acp-runtime/node/node.exe")


def verify_daemon_layout(packed, target="daemon-linux-x64"):
    names = packed.getnames()
    root = "resources"
    if any(n != root and (not n.startswith("resources/") or ".." in n.split("/")) for n in names):
        raise ValueError("Expected a resources-only daemon bundle")
    adapter = "acp-runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist"
    required = ("install/install-daemon.py", "acp-runtime/.ao-acp-runtime.json",
                f"{adapter}/index.js", f"{adapter}/acp-agent.js")
    executables = ("daemon/ao", "acp-runtime/node/bin/node")
    if target == "daemon-windows-x64":
        required += (*WINDOWS_BINARIES, "install/install-daemon.ps1")
        executables = ()
    if target in LINUX_TARGETS or target.startswith("daemon-macos-"):
        required += ("install/daemon_state.py", "install/release_feed.py", "install/update-daemon.py")
    if target in LINUX_TARGETS:
        required += ("asb-bundle.json", "install/local-daemon.py", "tmux/VERSIONS.json")
        executables += ("tmux/bin/tmux",)
    for path in ("BUILD_INFO.json", *required, *executables):
        name = f"{root}/{path}"
        if names.count(name) != 1:
            raise ValueError(f"Expected exactly one {path} for {target}")
        member = packed.getmember(name)
        if not member.isfile() or not member.size:
            raise ValueError(f"Expected nonempty regular file: {name}")
        if path in executables and not member.mode & 0o100:
            raise ValueError(f"Missing executable permission: {name}")
    return root + "/BUILD_INFO.json"


def verify_daemon_runtime(packed, item):
    acp = json.load(packed.extractfile("resources/acp-runtime/.ao-acp-runtime.json"))
    if not re.fullmatch(r"[0-9a-f]{64}", acp.get("signature", "")):
        raise ValueError("Invalid ACP runtime signature")
    if item["target"] == "daemon-windows-x64":
        for path in WINDOWS_BINARIES:
            with packed.extractfile("resources/" + path) as stream:
                header = stream.read(64)
                offset = int.from_bytes(header[60:64], "little")
                if (not header.startswith(b"MZ") or not 64 <= offset <= 65536
                        or stream.seek(offset) != offset or stream.read(6) != b"PE\0\0\x64\x86"):
                    raise ValueError(f"Wrong Windows architecture for {path}")
        return
    if item["target"].startswith("daemon-macos-"):
        # Both Go and the bundled Node distribution are native, thin Mach-O binaries.
        cpu = {"arm64": 0x0100000C, "x64": 0x01000007}[item["target"].split("-")[-1]]
        for path in ("daemon/ao", "acp-runtime/node/bin/node"):
            if packed.extractfile("resources/" + path).read(8) != bytes.fromhex("cffaedfe") + cpu.to_bytes(4, "little"):
                raise ValueError(f"Wrong macOS architecture for {path}")
        return
    bundle = json.load(packed.extractfile("resources/asb-bundle.json"))
    if (bundle.get("sourceCommit") != item["sourceCommit"]
            or bundle.get("runtimeSourceCommit") != item["sourceCommit"]
            or bundle.get("compatibility") != item["schemaCompatibility"]
            or bundle.get("target") != LINUX_TARGETS[item["target"]] or bundle.get("profile") != "ao_local"):
        raise ValueError("Daemon provenance mismatch")
    if acp["signature"] != bundle.get("acpSignature"):
        raise ValueError("Invalid or inconsistent ACP runtime signature")
    tmux = json.load(packed.extractfile("resources/tmux/VERSIONS.json"))
    if tmux.get("platform") != "linux" or tmux.get("arch") != item["target"].split("-")[-1] or tmux != bundle.get("tmux"):
        raise ValueError("Incompatible or inconsistent tmux runtime metadata")


def verify_daemon_download(bundle, tag, sha256, installed=None, *, target):
    """Check a complete local release against the caller's selected tag and digest."""
    if target not in LINUX_TARGETS and target not in ("daemon-macos-arm64", "daemon-macos-x64"):
        raise ValueError("Expected a supported Linux or Mac daemon target")
    component = component_for(target)
    feed_path = bundle.parent / feed_name(component)
    feed = verify_feed(feed_path.read_bytes(), component, tag)
    assets = {p.name for p in bundle.parent.iterdir() if p.is_file() and not p.is_symlink()}
    # Older Mac feeds cover both CPUs. Only the selected archive is staged locally.
    selected = {**feed, "targets": [e for e in feed["targets"] if e["target"] == target]}
    _, entry = resolve([(selected, assets)], target, tag, installed)
    manifest = json.loads((bundle.parent / (basename(feed, target) + ".manifest.json")).read_bytes())
    checksum = bundle.with_suffix(".gz.sha256").read_text().split()
    if (entry["archive"] != bundle.name or entry["sha256"] != sha256 or checksum != [sha256, bundle.name]
            or type(manifest["formatVersion"]) is not int or type(manifest["size"]) is not int
            or not isinstance(manifest["sourceDate"], str) or not manifest["sourceDate"]
            or any(manifest[k] != v for k, v in entry.items())
            or any(manifest[k] != feed[k] for k in ("formatVersion", "tag", "version", "sourceCommit", "schemaCompatibility"))):
        raise ValueError("Daemon manifest or checksum mismatch")
    with bundle.open("rb") as stream:
        if bundle.stat().st_size != entry["size"] or hashlib.file_digest(stream, "sha256").hexdigest() != sha256:
            raise ValueError("Daemon archive size or SHA-256 mismatch")
    with tarfile.open(bundle, "r:gz") as packed:
        info = json.load(packed.extractfile(verify_daemon_layout(packed, target)))
        if type(info["formatVersion"]) is not int or info != {k: v for k, v in manifest.items() if k not in ("archive", "size", "sha256")}:
            raise ValueError("Daemon build identity mismatch")
        verify_daemon_runtime(packed, manifest)
    return info
