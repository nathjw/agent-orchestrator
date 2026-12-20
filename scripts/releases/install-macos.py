"""Install a verified native daemon for the current Mac user."""
import argparse
import contextlib
import fcntl
import hashlib
import json
import os
from pathlib import Path
import plistlib
import shlex
import subprocess
import sys
import tarfile
import tempfile
import time

LABEL = "io.nathanw.ao-host"


def launcher(root, mode="pinned"):
    resources = root / "current/resources"
    env = {"AO_DATA_DIR": root / "data", "AO_RUN_FILE": root / "running.json",
           "AO_ACP_RUNTIME_DIR": resources / "acp-runtime", "AO_DAEMON_UPDATE_MODE": mode}
    return ("#!/bin/sh\nset -eu\numask 077\n"
            + "".join(f"export {k}={shlex.quote(str(v))}\n" for k, v in env.items())
            + 'exec ' + shlex.quote(str(resources / "daemon/ao")) + ' "$@"\n')


def agent(home, root):
    # launchd has a minimal PATH. Don't import credentials or evaluate a login shell.
    path = f"{home}/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
    return plistlib.dumps({
        "Label": LABEL, "ProgramArguments": [str(root / "ao"), "daemon"],
        "WorkingDirectory": str(home), "RunAtLoad": True,
        "KeepAlive": {"SuccessfulExit": False}, "ThrottleInterval": 10,
        "EnvironmentVariables": {"PATH": path, "HOME": str(home)},
        "StandardErrorPath": str(root / "launchd.log"),
    })


def start(domain, plist, root):
    subprocess.run(["launchctl", "bootstrap", domain, plist], check=True)
    try:
        deadline = time.monotonic() + 60
        while time.monotonic() < deadline:
            result = subprocess.run([root / "ao", "status", "--json"], capture_output=True, timeout=8)
            status = json.loads(result.stdout) if result.returncode == 0 else {}
            if status.get("state") == "ready":
                if Path(status["executablePath"]).samefile(root / "current/resources/daemon/ao"):
                    return status
                raise ValueError("Another daemon answered the readiness check")
            time.sleep(0.5)
        raise ValueError(f"Startup failed. Check {root}/launchd.log and {root}/data/daemon.log")
    except BaseException:
        subprocess.run(["launchctl", "bootout", f"{domain}/{LABEL}"], check=False)
        raise


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def extract(bundle, stage, sha256, access):
    if sha256 and (access not in ("public", "gh") or digest(bundle) != sha256):
        raise ValueError("Unexpected release receipt")
    with tarfile.open(bundle, "r:gz") as packed:
        for entry in packed:
            if (entry.name.split("/")[0] != "resources" or ".." in entry.name.split("/")
                    or not (entry.isfile() or entry.isdir())):
                raise ValueError("Unexpected Mac archive member")
            packed.extract(entry, stage, filter="data")
    resources = stage / "resources"
    info = json.loads((resources / "BUILD_INFO.json").read_bytes())
    daemon = resources / "daemon/ao"
    subprocess.run(["codesign", "--verify", "--strict", daemon], check=True)
    if info["sourceCommit"] not in subprocess.check_output([daemon, "version"], text=True):
        raise ValueError("Unexpected daemon build")
    subprocess.run([resources / "acp-runtime/node/bin/node", "--version"], check=True)
    if sha256:
        receipt = dict(managedBy="release", tag=info["tag"], sourceCommit=info["sourceCommit"],
                       compatibility=info["schemaCompatibility"], access=access, python=sys.executable,
                       bundleSHA256=sha256, daemonSHA256=digest(daemon))
        with (resources / "local-install.json").open("x") as stream:
            json.dump(receipt, stream)
    return info


@contextlib.contextmanager
def exclusive(path):
    with path.open("a") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise ValueError(f"Stop the daemon or wait for the update to finish ({path.name})")
        yield


@contextlib.contextmanager
def deployment_lock(root):
    with exclusive(root / ".deploy.lock"):
        status = root / "update-status.json"
        if status.exists() and json.loads(status.read_bytes())["phase"] not in ("ready", "rolled-back", "rejected"):
            raise ValueError(f"Check the interrupted update and matching backup in {status} before retrying")
        yield


def switch(root, stage, release):
    (stage / "current").symlink_to(release.relative_to(root))
    (stage / "current").replace(root / "current")


def install(bundle, update, foreground, from_tag=None, release_sha256=None):
    home = Path.home()
    root = home / ".ao/local-host"
    plist = home / f"Library/LaunchAgents/{LABEL}.plist"
    domain = f"gui/{os.getuid()}"
    if os.getuid() == 0 or sys.platform != "darwin":
        raise ValueError("Install as your regular Mac user")
    if root.is_symlink() or root.exists() != update:
        raise ValueError("Expected an existing Mac install for --update" if update else
                         f"Refusing to replace {root}. See the Mac update instructions.")
    if update:
        if (not (root / "current").is_symlink() or (root / "ao").read_text() not in (launcher(root), launcher(root, "launchd"))
                or not (root / "releases").is_dir()):
            raise ValueError("Unrecognized installation")
        foreground = (root / "foreground").exists()
        if not foreground and plist.read_bytes() != agent(home, root):
            raise ValueError("Unexpected LaunchAgent configuration")
    if not foreground:
        if not update and os.path.lexists(plist):
            raise ValueError(f"Refusing to overwrite {plist}")
        subprocess.run(["launchctl", "print", domain], check=True, stdout=subprocess.DEVNULL)
        if not subprocess.run(["launchctl", "print", f"{domain}/{LABEL}"], capture_output=True).returncode:
            raise ValueError("Stop the existing LaunchAgent before updating")

    root.parent.mkdir(mode=0o700, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=root.parent) as tmp:
        stage = Path(tmp)
        managed = bool(release_sha256) and not foreground
        info = extract(bundle, stage, release_sha256 if managed else None, os.environ.get("AO_DAEMON_RELEASE_ACCESS"))
        if not update:
            root.mkdir(mode=0o700)
            (root / "releases").mkdir()
            (root / "data").mkdir()
            if foreground:
                (root / "foreground").touch()
            else:
                plist.parent.mkdir(parents=True, exist_ok=True)
                with plist.open("xb") as out:
                    out.write(agent(home, root))

        # Use the daemon's own lock, even if running.json is stale or missing.
        with deployment_lock(root), exclusive(root / "data/daemon.lock"):
            if update and (root / "current").readlink() != Path("releases") / from_tag:
                raise ValueError("Active release changed during update")
            release = root / "releases" / info["tag"]
            release.mkdir()
            (stage / "resources").rename(release / "resources")
            wrapper = stage / "ao"
            wrapper.write_text(launcher(root, "launchd" if managed else "pinned"))
            wrapper.chmod(0o700)
            wrapper.replace(root / "ao")
            switch(root, stage, release)

    print(f"Installed {info['tag']} under {root}", flush=True)
    if foreground:
        print("Start in a terminal with ~/.ao/local-host/ao daemon")
    else:
        start(domain, plist, root)
        print("Ready. Pair with ~/.ao/local-host/ao remote-host enable --loopback-only")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--bundle", required=True, type=Path)
    parser.add_argument("--update", action="store_true")
    parser.add_argument("--foreground", action="store_true")
    parser.add_argument("--from-tag")
    parser.add_argument("--release-sha256")
    args = parser.parse_args()
    if args.update != bool(args.from_tag):
        parser.error("Updates require the previous tag")
    os.umask(0o077)
    try:
        install(args.bundle, args.update, args.foreground, args.from_tag, args.release_sha256)
    except (ValueError, KeyError, OSError, tarfile.TarError, subprocess.SubprocessError) as error:
        sys.exit(f"Mac daemon installation failed: {error}")
