"""Run one verified Mac release switch in an independent, one-shot LaunchAgent."""
import argparse
import importlib.util
import os
from pathlib import Path
import plistlib
import shutil
import subprocess
import sys
import tempfile
import time
import uuid

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import daemon_state as state
import release_feed as feed

spec = importlib.util.spec_from_file_location("mac", HERE / "install-daemon.py")
mac = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mac)


def submit(root, domain, args):
    # Never put a transient job in ~/Library/LaunchAgents. It must not run at login.
    job = args.bundle.parent / "worker.plist"
    log = str(root / "update.log")
    agent = plistlib.loads(mac.agent(root.parent.parent, root))
    with job.open("xb") as stream:
        plistlib.dump({
            "Label": "io.nathanw.ao-update-" + args.transaction,
            "ProgramArguments": [sys.executable, "-I", str(HERE / "update-daemon.py"),
                                 "--transaction", args.transaction, "--pid", str(args.pid),
                                 "--bundle", str(args.bundle), "--tag", args.tag, "--sha256", args.sha256],
            "RunAtLoad": True, "WorkingDirectory": str(root),
            "EnvironmentVariables": agent["EnvironmentVariables"],
            "StandardErrorPath": log, "StandardOutPath": log,
        }, stream)
    subprocess.run(["launchctl", "bootstrap", domain, job], check=True, timeout=20)


def service_pid(domain, plist, root):
    result = subprocess.run(["launchctl", "print", f"{domain}/{mac.LABEL}"],
                            capture_output=True, text=True, timeout=8)
    if result.returncode == 113:
        return None
    result.check_returncode()
    fields = dict(line[1:].split(" = ", 1) for line in result.stdout.splitlines()
                  if line.startswith("\t") and not line.startswith("\t\t") and " = " in line)
    if fields.get("path") != str(plist) or fields.get("program") != str(root / "ao"):
        raise ValueError("Unexpected LaunchAgent owner")
    return int(fields.get("pid", "0"))


def stop(domain, plist, root):
    if service_pid(domain, plist, root) is not None:
        subprocess.run(["launchctl", "bootout", f"{domain}/{mac.LABEL}"], check=True, timeout=60)
    deadline = time.monotonic() + 60
    while service_pid(domain, plist, root) is not None:
        if time.monotonic() >= deadline:
            raise ValueError("Could not verify LaunchAgent shutdown")
        time.sleep(0.25)


def restart(domain, plist, root, saved):
    status = mac.start(domain, plist, root)
    pid = service_pid(domain, plist, root)
    if (not pid or pid != status["pid"] or Path(status["dataDir"]) != root / "data"
            or Path(status["runFile"]) != root / "running.json"):
        raise ValueError("Unexpected daemon process or data directory")
    if saved:
        state.verify_pairings(root / "data", saved)
    state.probe_paired_host(root)


def prepare(stage, args, previous):
    # Reverify a private copy with the installed verifier before executing anything.
    download = stage / "download"
    download.mkdir()
    archive = download / args.bundle.name
    for path in (args.bundle, args.bundle.with_suffix(".gz.sha256"),
                 args.bundle.parent / "ao-daemon-macos.json",
                 args.bundle.with_name(args.bundle.name.removesuffix(".tar.gz") + ".manifest.json")):
        if path.is_symlink() or not path.is_file():
            raise ValueError("Invalid staged release file")
        shutil.copyfile(path, download / path.name)
    info = state.read_json(previous / "resources/BUILD_INFO.json")
    receipt = state.read_json(previous / "resources/local-install.json")
    if (receipt["managedBy"] != "release" or receipt["tag"] != info["tag"]
            or receipt["compatibility"] != info["schemaCompatibility"]
            or receipt["daemonSHA256"] != mac.digest(previous / "resources/daemon/ao")
            or not info["target"].startswith("daemon-macos-") or feed.channel(args.tag) != "stable"
            or feed.version_key(args.tag) <= feed.version_key(info["tag"])):
        raise ValueError("Unexpected installed or requested release")
    candidate = feed.verify_daemon_download(archive, args.tag, args.sha256, info["tag"], target=info["target"])
    if mac.extract(archive, stage, args.sha256, receipt["access"]) != candidate:
        raise ValueError("Extracted identity changed")
    return candidate, info["schemaCompatibility"] == candidate["schemaCompatibility"]


def update(root, domain, args, stage):
    plist = root.parent.parent / f"Library/LaunchAgents/{mac.LABEL}.plist"
    previous = (root / "current").resolve(strict=True)
    release = root / "releases" / args.tag
    if (previous.parent != root / "releases" or HERE != previous / "resources/install"
            or (root / "ao").read_text() != mac.launcher(root, "launchd")
            or plist.read_bytes() != mac.agent(root.parent.parent, root)
            or (root / "foreground").exists() or os.path.lexists(release)):
        raise ValueError("Unrecognized or changed installation")
    status = {"tag": args.tag, "transaction": args.transaction, "previous": str(previous)}

    def record(phase):
        status["phase"] = phase
        state.write_json(root / "update-status.json", status)

    try:
        candidate, compatible = prepare(stage, args, previous)
        state.probe_paired_host(root)
        if service_pid(domain, plist, root) != args.pid:
            raise ValueError("Requesting daemon is no longer the active LaunchAgent")
    except Exception:
        record("rejected")
        raise

    saved = None
    created = False
    attempted = False
    record("stopping")
    try:
        stop(domain, plist, root)
        with mac.exclusive(root / "data/daemon.lock"):
            record("backing-up")
            saved = state.backup_data(root / "data", previous, candidate)
            status["backup"] = str(saved)
            record("switching")
            release.mkdir()
            created = True
            (stage / "resources").rename(release / "resources")
            mac.switch(root, stage, release)
        record("starting")
        attempted = True
        restart(domain, plist, root, saved)
        record("ready")
    except Exception:
        try:
            stop(domain, plist, root)
            if attempted and not compatible:
                raise ValueError("Possible schema change. Restore the matching backup before downgrading.")
            with mac.exclusive(root / "data/daemon.lock"):
                record("rolling-back")
                active = (root / "current").resolve(strict=True)
                if active == release and created:
                    mac.switch(root, stage, previous)
                elif active != previous:
                    raise ValueError("Unexpected active release during rollback")
                if created:
                    release.rename(stage / "failed")
            restart(domain, plist, root, saved)
            record("rolled-back")
        except Exception:
            record("recovery-required")
            raise
        raise


def main():
    parser = argparse.ArgumentParser(allow_abbrev=False)
    parser.add_argument("--transaction", required=True, type=lambda value: str(uuid.UUID(value)))
    parser.add_argument("--bundle", type=Path, required=True)
    parser.add_argument("--tag", required=True)
    parser.add_argument("--sha256", required=True)
    parser.add_argument("--pid", required=True, type=int)
    parser.add_argument("--detach", action="store_true")
    args = parser.parse_args()
    os.umask(0o077)
    root = Path.home() / ".ao/local-host"
    domain = f"gui/{os.getuid()}"
    if (sys.platform != "darwin" or not os.getuid() or args.pid <= 0 or not feed.TAG.fullmatch(args.tag)
            or args.bundle.parent != root / (".ao-update-" + args.transaction)
            or args.bundle.parent.is_symlink() or root.is_symlink()):
        raise ValueError("Invalid Mac update request")
    if args.detach:
        submit(root, domain, args)
    else:
        with mac.deployment_lock(root), tempfile.TemporaryDirectory(dir=root) as stage:
            update(root, domain, args, Path(stage))


if __name__ == "__main__":
    main()
