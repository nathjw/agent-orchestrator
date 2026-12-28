#!/usr/bin/env bash
# Self-contained so "gh api ... | bash" needs neither a checkout nor a script path.
set -eu
command -v python3 >/dev/null || { echo 'Install Python 3.9+ to install Agent Orchestrator.' >&2; exit 1; }
python3 -I - "$@" <<'PYTHON'
import argparse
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

PUBLISHER = "nathjw/agent-orchestrator"
NUMBER = r"(?:0|[1-9][0-9]*)"
IDENTIFIER = rf"(?:{NUMBER}|[0-9A-Za-z-]*[A-Za-z-][0-9A-Za-z-]*)"
TAG = re.compile(rf"v{NUMBER}\.{NUMBER}\.{NUMBER}(?:-{IDENTIFIER}(?:\.{IDENTIFIER})*)?")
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


def check_feed(path, tag, assets, target):
    feed = json.loads(path.read_text(encoding="utf-8"))
    api = feed["apiCompatibility"]
    require(type(feed["formatVersion"]) is int and feed["formatVersion"] == 1
            and feed["publisher"] == PUBLISHER and feed["component"] == "client"
            and feed["channel"] == ("prerelease" if "-" in tag else "stable")
            and feed["tag"] == tag and feed["version"] == tag[1:]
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


def resolve(github, target, scratch, requested):
    releases = {}
    for row in github.pages(""):
        tag = row["tag_name"]
        if row.get("immutable") is not True or row["draft"] is not False or not TAG.fullmatch(tag):
            continue
        if requested:
            if tag != requested:
                continue
        elif "-" in tag:
            continue
        require(row["prerelease"] is ("-" in tag), "Inconsistent release channel")
        require(tag not in releases, "Ambiguous release")
        releases[tag] = github_id(row)
    for tag in sorted(releases, key=version, reverse=True):
        assets = {}
        for row in github.pages(f"/{releases[tag]}/assets"):
            name = row["name"]
            if name.startswith(("ao-client-", FEED)):
                require(name not in assets and row["state"] == "uploaded", "Invalid GitHub asset")
                assets[name] = (github_id(row), row["digest"])
        if not assets:
            continue
        require(FEED in assets, "Incomplete client feed")
        feed, entry = check_feed(github.download(assets, FEED, scratch), tag, assets, target)
        if entry:
            return feed, entry, assets
    raise ValueError(f"No matching published release for {target} ({requested or 'latest stable'})")


def regular(path):
    return not path.is_symlink() and path.is_file() and path.stat().st_size > 0


def mac_contents(package, target):
    return package / "frontend/out" / ("ao-remote-darwin-" + target.split("-")[-1]) / "ao-remote.app/Contents"


def check_package(package, target, tag):
    require(package.is_dir() and not package.is_symlink() and regular(package / "BUILD_INFO.json"),
            "Missing client build identity")
    info = json.loads((package / "BUILD_INFO.json").read_bytes())
    require(info["profile"] == "remote-only" and info["target"] == target and info["tag"] == tag
            and info["version"] == tag[1:] and type(info["formatVersion"]) is int and info["formatVersion"] == 1
            and re.fullmatch("[0-9a-f]{40}", info["sourceCommit"]), "Wrong client build identity")
    mac = target.startswith("client-macos-")
    app = mac_contents(package, target) if mac else package / "frontend/out/ao-remote-linux-x64"
    exe = app / ("MacOS/ao-remote" if mac else "ao-remote")
    asar = app / ("Resources/app.asar" if mac else "resources/app.asar")
    icons = (app / "Resources/electron.icns", app / "Resources/Assets.car") if mac else ()
    for path in (exe, asar, *icons, package / "run-thin-client.sh", package / "scripts/prepare-thin-sandbox.sh"):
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
    require(digest.hexdigest() == entry["sha256"] and assets[archive][1] == "sha256:" + entry["sha256"], "Client archive digest mismatch")
    stage = scratch / "extract"
    stage.mkdir()
    if archive.endswith(".zip"):
        # Preserve the app bundle's framework links and resource forks.
        subprocess.run(["/usr/bin/ditto", "-x", "-k", path, stage], check=True)
    else:
        with tarfile.open(path, "r:gz") as packed:
            packed.extractall(stage, filter="data")
    package = stage / stem
    info = check_package(package, entry["target"], feed["tag"])
    require(all(info[k] == manifest[k] for k in ("sourceCommit", "sourceDate", "schemaCompatibility")),
            "Embedded build identity differs from manifest")
    require(not os.path.lexists(package / FEED), "Unexpected feed inside client archive")
    (scratch / FEED).rename(package / FEED)
    return package


def write_launcher(root, target):
    launcher = root / "launch"
    command = "/usr/bin/arch -arm64 /bin/bash " if target == "client-macos-arm64" else ""
    launcher.write_text('''#!/bin/bash
set -eu
root="$(cd -- "$(dirname -- "$0")" && pwd)"
IFS= read -r tag < "$root/versions"
[[ $tag =~ ^v[0-9]+\\.[0-9]+\\.[0-9]+(-[0-9A-Za-z-]+(\\.[0-9A-Za-z-]+)*)?$ ]] || { echo "Invalid Agent Orchestrator version" >&2; exit 1; }
export AO_MANAGED_CLIENT_ROOT="$root"
exec ''' + command + '''"$root/releases/$tag/run-thin-client.sh" "$@"
''')
    launcher.chmod(0o755)


def shortcut_path(target):
    if target == "client-linux-x64":
        data = Path(os.getenv("XDG_DATA_HOME") or HOME / ".local/share")
        require(data.is_absolute(), "XDG_DATA_HOME must be absolute")
        return data / "applications/ao-managed-client.desktop"
    return HOME / "Applications/Agent Orchestrator.app"


def plain_path(path):
    # Reject links anywhere below home, including dangling links. XDG may
    # instead point outside home, in which case check the full path.
    base = HOME if path.is_relative_to(HOME) else Path("/")
    return ".." not in path.parts and path.resolve() == base.resolve() / path.relative_to(base)


def resources(package, target):
    if target == "client-linux-x64":
        return package / "frontend/out/ao-remote-linux-x64/resources"
    return mac_contents(package, target) / "Resources"


def standard_artwork(installed, source, names, target):
    # The first install's artwork may predate BOTH tags in versions. Compare
    # each file with retained packages independently. An interrupted Mac
    # refresh can leave the icon and catalog on different releases.
    pending = {}
    for name in names:
        path = installed / name
        if not regular(path) or path.stat().st_nlink != 1:
            return False
        if path.read_bytes() != (source / name).read_bytes():
            pending[name] = path
    if not pending:
        return True
    for package in (ROOT / "releases").iterdir():
        if not TAG.fullmatch(package.name) or package.is_symlink() or not regular(package / FEED):
            continue
        try:
            check_package(package, target, package.name)
            old = resources(package, target)
            if not plain_path(old):
                continue
            for name, path in list(pending.items()):
                if regular(old / name) and (old / name).read_bytes() == path.read_bytes():
                    del pending[name]
            if not pending:
                return True
        except (ValueError, OSError, KeyError, TypeError):
            continue
    return False


def linux_entry(icon, wm_class):
    value = str(ROOT / "launch").replace("%", "%%")
    for char in '\\"$`':
        value = value.replace(char, "\\" + char)
    value = value.replace("\\", "\\\\")
    return f"""[Desktop Entry]
Type=Application
Name=Agent Orchestrator
Exec="{value}"
Icon={icon}
StartupWMClass={wm_class}
Categories=Development;
""".encode()


def linux_launcher(stage, shortcut, package, repair):
    # GNOME can retain a cached texture even after the PNG and desktop
    # file are replaced. Change the icon URI, never the pin or Exec path.
    def entry_for(tag, wm_class):
        icon = resources(ROOT / "releases" / tag, "client-linux-x64") / "icon.png"
        return linux_entry(icon, wm_class)

    info = json.loads((package / "BUILD_INFO.json").read_bytes())
    managed = info.get("managedDesktopName") == "ao-managed-client.desktop"
    entry = entry_for(package.name, "ao-managed-client" if managed else "orchestrator")
    source = resources(package, "client-linux-x64")
    if not repair:
        stage.write_bytes(entry)
        os.link(stage, shortcut)
        return
    if not regular(shortcut) or shortcut.stat().st_nlink != 1:
        return
    original = shortcut.read_bytes()
    icon = ROOT / "icon.png"
    if original not in (entry, linux_entry(icon, "orchestrator")) and not any(
            original == entry_for(p.name, wm_class)
            for p in (ROOT / "releases").iterdir() if TAG.fullmatch(p.name)
            for wm_class in ("orchestrator", "ao-managed-client")):
        return
    if os.path.lexists(icon) and not standard_artwork(ROOT, source, ["icon.png"], "client-linux-x64"):
        return
    if not icon.exists() or icon.read_bytes() != (source / "icon.png").read_bytes():
        with tempfile.TemporaryDirectory(dir=ROOT) as directory:
            temporary = Path(directory) / "icon.png"
            shutil.copyfile(source / "icon.png", temporary)
            temporary.replace(icon)
    elif original == entry:
        return
    # Publish the same desktop ID last, signalling just this entry to file monitors.
    stage.write_bytes(entry)
    shutil.copymode(shortcut, stage)
    stage.replace(shortcut)


def mac_launcher(stage, shortcut, source, repair, target):
    identity = {
        "CFBundleIdentifier": "io.nathanw.orchestrator.launcher",
        "CFBundleName": "Agent Orchestrator", "CFBundlePackageType": "APPL",
        "CFBundleExecutable": "launch",
    }
    script = '#!/bin/bash\nexec ' + shlex.quote(str(ROOT / "launch")) + ' "$@"\n'
    info = plistlib.dumps({
        **identity, "CFBundleVersion": "1", "CFBundleIconFile": "electron.icns", "CFBundleIconName": "AppIcon",
        "LSApplicationCategoryType": "public.app-category.developer-tools",
    })
    contents = shortcut / "Contents"
    names = ("electron.icns", "Assets.car")
    existing = os.path.lexists(shortcut)
    if existing:
        require(repair, f"Refusing to replace existing shortcut {shortcut}")
        plist = contents / "Info.plist"
        executable = contents / "MacOS/launch"
        if (not plain_path(executable) or not regular(plist) or not regular(executable)
                or executable.read_bytes() != script.encode() or plist.stat().st_nlink != 1):
            return
        legacy = plist.read_bytes() == plistlib.dumps({**identity, "LSUIElement": True})
        if not legacy and plist.read_bytes() != info:
            return
        installed = contents / "Resources"
        if os.path.lexists(installed):
            if not plain_path(installed) or not standard_artwork(installed, source, names, target):
                return
            if not legacy and all((installed / n).read_bytes() == (source / n).read_bytes() for n in names):
                return
        elif not legacy:
            return
    else:
        (stage / "Contents/MacOS").mkdir(parents=True)
        executable = stage / "Contents/MacOS/launch"
        executable.write_text(script, encoding="utf-8")
        executable.chmod(0o755)

    staged = stage / "Contents/Resources"
    staged.mkdir(parents=True)
    for name in names:
        shutil.copyfile(source / name, staged / name)
    plist = stage / "Contents/Info.plist"
    plist.write_bytes(info)
    if not existing:
        stage.rename(shortcut)
        return

    if not os.path.lexists(installed):
        staged.rename(installed)
    else:
        for name in names:
            (staged / name).replace(installed / name)
    if legacy:
        plist.replace(contents / "Info.plist")
    os.utime(shortcut, None)
    print(f"Repaired macOS launcher at {shortcut}.")


def create_shortcut(shortcut, target, package, repair=False):
    require(plain_path(shortcut), "Unsafe shortcut path")
    source = resources(package, target)
    names = ("icon.png",) if target == "client-linux-x64" else ("electron.icns", "Assets.car")
    require(plain_path(source) and all(regular(source / name) for name in names), "Missing launcher artwork")
    shortcut.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=shortcut.parent) as directory:
        stage = Path(directory) / shortcut.name
        if target == "client-linux-x64":
            linux_launcher(stage, shortcut, package, repair)
        else:
            mac_launcher(stage, shortcut, source, repair, target)


def refresh_shortcut(shortcut, target, package):
    # Only called under activation after the pointer commits. Cosmetic
    # failures can be retried next launch and must never undo activation.
    try:
        create_shortcut(shortcut, target, package, repair=True)
    except (OSError, ValueError, RuntimeError) as error:
        print(f"Could not refresh Agent Orchestrator launcher: {error}", file=sys.stderr)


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
    parser = argparse.ArgumentParser(prog="install-client.sh", allow_abbrev=False)
    parser.add_argument("access", choices=("gh", "public"), nargs="?", default="public")
    parser.add_argument("--version", "--tag", help="published tag, including previews (default: latest stable)")
    args = parser.parse_args()
    if args.version is not None and not TAG.fullmatch(args.version):
        parser.error("expected a version tag such as v1.2.3 or v1.2.3-rc.1")
    target = native_target()
    require(sys.version_info >= (3, 9) and (target != "client-linux-x64" or hasattr(tarfile, "data_filter")),
            "Install updated Python 3.9+ with tarfile extraction filters")
    require(HOME.is_absolute() and not any(c in str(HOME) for c in "\r\n"), "Invalid home directory")
    require(Path(os.getenv("AO_THIN_DATA_DIR") or HOME).is_absolute(), "AO_THIN_DATA_DIR must be absolute")
    github = GitHub(args.access)
    marker = {"formatVersion": 1, "managedBy": "ao-client", "publisher": PUBLISHER,
              "channel": "stable", "target": target, "access": args.access}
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
        require(1 <= len(tags) <= 2 and all(TAG.fullmatch(t) for t in tags), "Invalid managed versions")
        current = tags[0]
        installed = check_package(ROOT / "releases" / current, target, current)
    else:
        require(not os.path.lexists(shortcut), f"Refusing to replace existing shortcut {shortcut}")
    ROOT.parent.mkdir(mode=0o700, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=ROOT.parent, prefix=".install-client-") as directory:
        scratch = Path(directory)
        feed, entry, assets = resolve(github, target, scratch, args.version)
        tag = feed["tag"]
        if current:
            require(version(tag) >= version(current), "Refusing client downgrade")
            if tag == current:
                require(installed["sourceCommit"] == feed["sourceCommit"]
                        and (ROOT / "releases" / tag / FEED).read_bytes() == (scratch / FEED).read_bytes(),
                        "Conflicting release for installed version")
                with activation(ROOT):
                    require((ROOT / "versions").read_bytes() == original, "Client changed during download. Retry.")
                    refresh_shortcut(shortcut, target, ROOT / "releases" / tag)
                print(f"Agent Orchestrator {tag} is already installed.")
                return
        package = unpack(github, feed, entry, assets, scratch)
        root = ROOT if current else scratch / "client"
        if not current:
            (root / "releases").mkdir(parents=True)
            (root / "install.json").write_text(json.dumps(marker, indent=2) + "\n")
            icon = package / "frontend/out/ao-remote-linux-x64/resources/icon.png"
            if regular(icon):
                shutil.copyfile(icon, root / "icon.png")
        write_launcher(scratch, target)
        destination = root / "releases" / tag
        pointer = scratch / "versions"
        pointer.write_text(tag + "\n" + (current + "\n" if current else ""), encoding="ascii")
        with activation(root):
            if current:
                require((root / "versions").read_bytes() == original, "Client changed during download. Retry.")
            require(not os.path.lexists(destination), f"Refusing existing release {destination}")
            package.rename(destination)
            try:
                (scratch / "launch").replace(root / "launch")
                pointer.replace(root / "versions")
            except OSError:
                destination.rename(package)
                raise
            if current:
                refresh_shortcut(shortcut, target, destination)
        if not current:
            create_shortcut(shortcut, target, destination)
            try:
                require(not os.path.lexists(ROOT), f"Refusing existing path {ROOT}")
                root.rename(ROOT)
            except BaseException:
                if shortcut.is_dir():
                    shutil.rmtree(shortcut)
                else:
                    shortcut.unlink()
                raise
    print(f"Installed Agent Orchestrator {tag}. Open Agent Orchestrator or run {ROOT / 'launch'}.")
    print("Add your independently managed daemon under Remote hosts and pair it.")


if __name__ == "__main__":
    try:
        install()
    except (ValueError, OSError, EOFError, tarfile.TarError, subprocess.CalledProcessError) as error:
        sys.exit(f"Client installation failed: {error}")
    except (TypeError, KeyError, AttributeError):
        sys.exit("Client installation failed: malformed release or installation metadata")
PYTHON
