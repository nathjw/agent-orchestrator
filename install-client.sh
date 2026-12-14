#!/usr/bin/env bash
# Self-contained so "gh api ... | bash" needs neither a checkout nor a script path.
set -eu
command -v python3 >/dev/null || { echo 'Install Python 3.9+ to install Orchestrator.' >&2; exit 1; }
python3 -I - "${1:-gh}" <<'PYTHON'
import base64
from contextlib import contextmanager
import hashlib
import json
import os
from pathlib import Path
import platform
import plistlib
import re
import shlex
import shutil
import subprocess
import sys
import tarfile
import tempfile

PUBLISHER = "nathanw-io/agent-orchestrator"
STABLE = re.compile(r"v(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}")
TARGETS = {"client-linux-x64", "client-windows-x64", "client-macos-arm64", "client-macos-x64"}
FEED = "ao-client.json"
HOME = Path.home()
ROOT = HOME / ".ao/client"


def require(condition, message):
    if not condition:
        raise ValueError(message)


def native_target():
    system, cpu = platform.system(), platform.machine()
    if system == "Linux" and cpu in ("x86_64", "amd64"):
        return "client-linux-x64"
    if system == "Darwin":
        # A translated shell can report Intel on Apple Silicon.
        if cpu == "arm64" or subprocess.run(
            ["/usr/sbin/sysctl", "-n", "hw.optional.arm64"], capture_output=True
        ).stdout.strip() == b"1":
            return "client-macos-arm64"
        if cpu == "x86_64":
            return "client-macos-x64"
    raise ValueError(f"Unsupported platform or CPU: {system} {cpu}")


def version(tag):
    require(STABLE.fullmatch(tag), "Expected stable client version")
    return tuple(map(int, tag[1:].split(".")))


class GitHub:
    def __init__(self, access):
        require(access in ("gh", "public"), "Use bash install-client.sh [public]")
        self.private = access == "gh"
        program = "gh" if self.private else "curl"
        require(shutil.which(program), f"Install {program} before installing Orchestrator")

    def get(self, endpoint, output=None):
        path = f"repos/{PUBLISHER}/releases{endpoint}"
        accept = "application/octet-stream" if output else "application/vnd.github+json"
        if self.private:
            args = ["gh", "api", "--hostname", "github.com", path, "-H", "Accept: " + accept]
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


def check_feed(path, signature, key, tag, assets, target):
    raw = signature.read_bytes().strip()
    binary = base64.b64decode(raw, validate=True)
    require(base64.b64encode(binary) == raw, "Invalid signature encoding")
    sig = path.parent / "signature.bin"
    sig.write_bytes(binary)
    result = subprocess.run(["openssl", "dgst", "-sha256", "-verify", key, "-signature", sig, path],
                            capture_output=True)
    require(result.returncode == 0, "Invalid client feed signature or signing key")
    feed = json.loads(path.read_text(encoding="utf-8"))
    api = feed["apiCompatibility"]
    require(type(feed["formatVersion"]) is int and feed["formatVersion"] == 1
            and feed["publisher"] == PUBLISHER and feed["component"] == "client"
            and feed["channel"] == "stable" and feed["tag"] == tag and feed["version"] == tag[1:]
            and re.fullmatch("[0-9a-f]{40}", feed["sourceCommit"])
            and isinstance(feed["releaseNotes"], str) and feed["releaseNotes"].strip()
            and type(api["min"]) is int and type(api["max"]) is int and api["min"] <= 1 <= api["max"],
            "Invalid feed identity or incompatible API")
    seen = set()
    selected = None
    for item in feed["targets"]:
        name = item["target"]
        stem = f"ao-client-{tag}-{name[7:]}"
        archive = stem + (".tar.gz" if name == "client-linux-x64" else ".zip")
        require(name in TARGETS and name not in seen and item["archive"] == archive
                and type(item["size"]) is int and 0 < item["size"] < 2**53
                and re.fullmatch("[0-9a-f]{64}", item["sha256"]), "Invalid feed target")
        require({archive, archive + ".sha256", stem + ".manifest.json"} <= assets.keys(),
                "Incomplete client release assets")
        seen.add(name)
        if name == target:
            selected = item
    require(seen, "Empty client feed")
    return feed, selected


def resolve(github, target, key, scratch):
    releases = {}
    for row in github.pages(""):
        tag = row["tag_name"]
        if row["draft"] or not STABLE.fullmatch(tag):
            continue
        require(row["prerelease"] is False, "Inconsistent stable release channel")
        require(tag not in releases, "Ambiguous stable release")
        releases[tag] = github_id(row)
    for tag in sorted(releases, key=version, reverse=True):
        assets = {}
        for row in github.pages(f"/{releases[tag]}/assets"):
            name = row["name"]
            if name.startswith(("ao-client-", FEED)):
                require(name not in assets and row["state"] == "uploaded", "Invalid GitHub asset")
                assets[name] = github_id(row)
        if not assets:
            continue
        require({FEED, FEED + ".sig"} <= assets.keys(), "Incomplete client feed")
        feed, entry = check_feed(github.download(assets, FEED, scratch),
                                 github.download(assets, FEED + ".sig", scratch), key, tag, assets, target)
        if entry:
            return feed, entry, assets
    raise ValueError(f"No matching stable release for {target}")


def regular(path):
    return not path.is_symlink() and path.is_file() and path.stat().st_size > 0


def check_package(package, target, tag):
    require(package.is_dir() and not package.is_symlink() and regular(package / "BUILD_INFO.json"),
            "Missing client build identity")
    info = json.loads((package / "BUILD_INFO.json").read_bytes())
    require(info["profile"] == "remote-only" and info["target"] == target and info["tag"] == tag
            and info["version"] == tag[1:] and type(info["formatVersion"]) is int and info["formatVersion"] == 1
            and re.fullmatch("[0-9a-f]{40}", info["sourceCommit"]), "Wrong client build identity")
    mac = target.startswith("client-macos-")
    app = package / "frontend/out" / ("ao-remote-darwin-" + target.split("-")[-1] if mac else "ao-remote-linux-x64")
    if mac:
        app /= "ao-remote.app/Contents"
    exe = app / ("MacOS/ao-remote" if mac else "ao-remote")
    asar = app / ("Resources/app.asar" if mac else "resources/app.asar")
    for path in (exe, asar, package / "run-thin-client.sh", package / "scripts/prepare-thin-sandbox.sh"):
        require(regular(path) and path.resolve().is_relative_to(package.resolve()), "Incomplete client package")
    require(os.access(exe, os.X_OK) and os.access(package / "run-thin-client.sh", os.X_OK),
            "Missing client execute permissions")
    return info


def unpack(github, feed, entry, assets, scratch):
    archive = entry["archive"]
    stem = archive.removesuffix(".tar.gz").removesuffix(".zip")
    manifest = json.loads(github.download(assets, stem + ".manifest.json", scratch).read_bytes())
    checksum = github.download(assets, archive + ".sha256", scratch).read_text().split()
    expected = {k: feed[k] for k in ("formatVersion", "version", "tag", "sourceCommit")}
    require(all(manifest[k] == v for k, v in {**expected, **entry}.items())
            and type(manifest["formatVersion"]) is int and type(manifest["size"]) is int
            and re.fullmatch("ao-sqlite-[0-9a-f]{40}", manifest["schemaCompatibility"])
            and isinstance(manifest["sourceDate"], str) and manifest["sourceDate"]
            and checksum == [entry["sha256"], archive], "Client manifest or checksum mismatch")
    path = github.download(assets, archive, scratch)
    require(path.stat().st_size == entry["size"], "Client archive size mismatch")
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    require(digest.hexdigest() == entry["sha256"], "Client archive digest mismatch")
    stage = scratch / "extract"
    stage.mkdir()
    if archive.endswith(".zip"):
        # Preserve the signed app bundle's framework links and resource forks.
        subprocess.run(["/usr/bin/ditto", "-x", "-k", path, stage], check=True)
    else:
        with tarfile.open(path, "r:gz") as packed:
            packed.extractall(stage, filter="data")
    package = stage / stem
    info = check_package(package, entry["target"], feed["tag"])
    require(all(info[k] == manifest[k] for k in ("sourceCommit", "sourceDate", "schemaCompatibility")),
            "Embedded build identity differs from manifest")
    for name in (FEED, FEED + ".sig"):
        require(not os.path.lexists(package / name), "Unexpected feed inside client archive")
        (scratch / name).rename(package / name)
    return package


def write_launcher(root, target):
    launcher = root / "launch"
    command = "/usr/bin/arch -arm64 /bin/bash " if target == "client-macos-arm64" else ""
    launcher.write_text('''#!/bin/bash
set -eu
root="$(cd -- "$(dirname -- "$0")" && pwd)"
IFS= read -r tag < "$root/versions"
[[ $tag =~ ^v[0-9]+\\.[0-9]+\\.[0-9]+$ ]] || { echo "Invalid Orchestrator version" >&2; exit 1; }
export AO_MANAGED_CLIENT_ROOT="$root"
exec ''' + command + '''"$root/releases/$tag/run-thin-client.sh" "$@"
''')
    launcher.chmod(0o755)


def shortcut_path(target):
    if target == "client-linux-x64":
        data = Path(os.getenv("XDG_DATA_HOME") or HOME / ".local/share")
        require(data.is_absolute(), "XDG_DATA_HOME must be absolute")
        return data / "applications/ao-managed-client.desktop"
    return HOME / "Applications/Orchestrator.app"


def create_shortcut(shortcut, target):
    shortcut.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=shortcut.parent) as directory:
        stage = Path(directory) / shortcut.name
        if target == "client-linux-x64":
            value = str(ROOT / "launch").replace("%", "%%")
            for char in '\\"$`':
                value = value.replace(char, "\\" + char)
            value = value.replace("\\", "\\\\")
            stage.write_text(f"""[Desktop Entry]
Type=Application
Name=Orchestrator
Exec="{value}"
Icon={ROOT}/icon.png
StartupWMClass=orchestrator
Categories=Development;
""", encoding="utf-8")
            os.link(stage, shortcut)
        else:
            mac = stage / "Contents/MacOS"
            mac.mkdir(parents=True)
            (mac.parent / "Info.plist").write_bytes(plistlib.dumps({
                "CFBundleIdentifier": "io.nathanw.orchestrator.launcher",
                "CFBundleName": "Orchestrator", "CFBundlePackageType": "APPL",
                "CFBundleExecutable": "launch", "LSUIElement": True,
            }))
            script = mac / "launch"
            script.write_text('#!/bin/bash\nexec ' + shlex.quote(str(ROOT / "launch")) + ' "$@"\n')
            script.chmod(0o755)
            stage.rename(shortcut)


@contextmanager
def activation(root):
    lock = root / ".activate"
    try:
        lock.mkdir()
    except FileExistsError:
        raise ValueError("Another client activation is in progress")
    try:
        yield
    finally:
        lock.rmdir()


def install():
    target = native_target()
    require(sys.version_info >= (3, 9) and (target != "client-linux-x64" or hasattr(tarfile, "data_filter")),
            "Install updated Python 3.9+ with tarfile extraction filters")
    require(shutil.which("openssl"), "Install OpenSSL to verify releases")
    require(HOME.is_absolute() and not any(c in str(HOME) for c in "\r\n"), "Invalid home directory")
    require(Path(os.getenv("AO_THIN_DATA_DIR") or HOME).is_absolute(), "AO_THIN_DATA_DIR must be absolute")
    github = GitHub(sys.argv[1])
    key = Path(os.getenv("AO_RELEASE_PUBLIC_KEY_FILE") or HOME / ".ao/release.pub")
    require(key.is_absolute() and key.is_file(), "Set AO_RELEASE_PUBLIC_KEY_FILE to a trusted RSA public PEM")
    details = subprocess.run(["openssl", "rsa", "-pubin", "-in", key, "-text", "-noout"], capture_output=True)
    bits = re.search(rb"\(([0-9]+) bit", details.stdout)
    require(not details.returncode and bits and int(bits[1]) >= 3072, "Expected a trusted 3072+ bit RSA public key")
    marker = {"formatVersion": 1, "managedBy": "ao-client", "publisher": PUBLISHER,
              "channel": "stable", "target": target, "access": sys.argv[1]}
    shortcut = shortcut_path(target)
    current = None
    if os.path.lexists(ROOT):
        require(not ROOT.is_symlink() and not (ROOT / ".git").exists() and regular(ROOT / "install.json")
                and json.loads((ROOT / "install.json").read_bytes()) == marker
                and regular(ROOT / "launch") and regular(ROOT / "versions")
                and (ROOT / "releases").is_dir() and not (ROOT / "releases").is_symlink(),
                f"Refusing unrelated or incompatible installation at {ROOT}")
        original = (ROOT / "versions").read_bytes()
        # Match the launcher's LF-delimited read without normalizing CRLF.
        require(original.endswith(b"\n"), "Invalid managed versions")
        tags = original[:-1].decode("ascii").split("\n")
        require(1 <= len(tags) <= 2 and all(STABLE.fullmatch(t) for t in tags), "Invalid managed versions")
        current = tags[0]
        installed = check_package(ROOT / "releases" / current, target, current)
    else:
        require(not os.path.lexists(shortcut), f"Refusing to replace existing shortcut {shortcut}")
    ROOT.parent.mkdir(mode=0o700, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=ROOT.parent, prefix=".install-client-") as directory:
        scratch = Path(directory)
        feed, entry, assets = resolve(github, target, key, scratch)
        tag = feed["tag"]
        if current:
            require(version(tag) >= version(current), "Refusing client downgrade")
            if tag == current:
                require(installed["sourceCommit"] == feed["sourceCommit"]
                        and (ROOT / "releases" / tag / FEED).read_bytes() == (scratch / FEED).read_bytes(),
                        "Conflicting release for installed version")
                print(f"Orchestrator {tag} is already installed.")
                return
        package = unpack(github, feed, entry, assets, scratch)
        root = ROOT if current else scratch / "client"
        if not current:
            (root / "releases").mkdir(parents=True)
            (root / "install.json").write_text(json.dumps(marker, indent=2) + "\n")
            write_launcher(root, target)
            icon = package / "frontend/out/ao-remote-linux-x64/resources/icon.png"
            if regular(icon):
                shutil.copyfile(icon, root / "icon.png")
        destination = root / "releases" / tag
        pointer = scratch / "versions"
        pointer.write_text(tag + "\n" + (current + "\n" if current else ""), encoding="ascii")
        with activation(root):
            if current:
                require((root / "versions").read_bytes() == original, "Client changed during download. Retry.")
            require(not os.path.lexists(destination), f"Refusing existing release {destination}")
            package.rename(destination)
            try:
                pointer.replace(root / "versions")
            except OSError:
                destination.rename(package)
                raise
        if not current:
            create_shortcut(shortcut, target)
            try:
                require(not os.path.lexists(ROOT), f"Refusing existing path {ROOT}")
                root.rename(ROOT)
            except BaseException:
                if shortcut.is_dir():
                    shutil.rmtree(shortcut)
                else:
                    shortcut.unlink()
                raise
    print(f"Installed Orchestrator {tag}. Open Orchestrator or run {ROOT / 'launch'}.")
    print("Add your independently managed daemon under Remote hosts and pair it.")


if __name__ == "__main__":
    try:
        install()
    except (ValueError, OSError, EOFError, tarfile.TarError, subprocess.CalledProcessError) as error:
        sys.exit(f"Client installation failed: {error}")
    except (TypeError, KeyError, AttributeError):
        sys.exit("Client installation failed: malformed release or installation metadata")
PYTHON
