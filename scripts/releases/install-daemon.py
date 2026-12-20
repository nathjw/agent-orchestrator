#!/usr/bin/env python3
"""Install a verified Linux x64/arm64 release without a source checkout or build tools."""
import argparse
import importlib.util
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys
import tempfile


def updater():
    path = Path(__file__).with_name("local-daemon.py")
    # In the source checkout the updater lives one directory above this script.
    if not path.exists():
        path = path.parent.parent / path.name
    spec = importlib.util.spec_from_file_location("release_updater", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def launcher(root, sandbox=False):
    shell = "#!/bin/bash -l" if sandbox else "#!/bin/sh"
    run = Path.home() / ".ao/running.json" if sandbox else root / "running.json"
    return shell + "\nset -eu\n" + "\n".join(
        f"export {key}={shlex.quote(str(value))}" for key, value in {
            "AO_DATA_DIR": root / "data", "AO_RUN_FILE": run,
            "AO_ACP_RUNTIME_DIR": root / "current/resources/acp-runtime",
            "AO_TMUX_BINARY": root / "current/resources/tmux/bin/tmux",
        }.items()) + '\nexec ' + shlex.quote(str(root / "current/resources/daemon/ao")) + ' "$@"\n'


def unit(root, sandbox=False):
    environment = ""
    if sandbox:
        environment = ("WorkingDirectory=/data/workspace\nEnvironmentFile=-/etc/environment\n"
                       "Environment=AO_PORT=3001 OPENCODE_DISABLE_AUTOUPDATE=1 OPENCODE_DISABLE_MODELS_FETCH=1\n"
                       "Environment=DO_NOT_TRACK=1 OTEL_SDK_DISABLED=true DSH_TELEMETRY_DISABLED=1\n")

    access = "gh" if os.getenv("AO_DAEMON_RELEASE_ACCESS") == "gh" else "public"
    executable = str(root / "ao").replace("\\", "\\\\").replace('"', '\\"').replace("%", "%%")
    return ("[Unit]\nDescription=Agent Orchestrator daemon\nAfter=network.target\n\n"
            f'[Service]\nType=simple\n{environment}Environment=AO_DAEMON_RELEASE_ACCESS={access}\nExecStart="{executable}" daemon\n'
            "KillMode=process\nRestart=on-failure\nRestartSec=3\nUMask=0077\n\n"
            "[Install]\nWantedBy=default.target\n")


def unit_status(local, service):
    try:
        info = local.command(["systemctl", "--user", "show", service, "-p", "LoadState", "-p", "FragmentPath",
                              "-p", "ActiveState", "-p", "MainPID"])
    except subprocess.CalledProcessError as error:
        # Some systemd versions return EXIT_PROGRAM_OR_SERVICES_STATUS_UNKNOWN
        # while still supplying the requested not-found properties.
        if error.returncode != 4:
            raise
        info = error.stdout or ""
    fields = dict(line.split("=", 1) for line in info.splitlines() if "=" in line)
    return fields


def restore_sandbox(local, timeout):
    """Attach the existing guest installation to a new user manager, offline."""
    root = local.state_path(local.SANDBOX_ROOT)
    service = "ao-host.service"
    with local.deployment_lock(root):
        release = (root / "current").resolve(strict=True)
        if release.parent != root / "releases" or (root / service).is_symlink():
            raise ValueError("Unexpected sandbox installation layout")
        receipt = local.read_json(release / "resources/local-install.json")
        local.installed_release(release, receipt["tag"], receipt["bundleSHA256"], False)
        fields = unit_status(local, service)
        if fields.get("LoadState") == "not-found" and not fields.get("FragmentPath"):
            local.command(["systemctl", "--user", "link", root / service])
            local.command(["systemctl", "--user", "daemon-reload"])
        previous, _, active = local.preflight(root, service)
        if previous != release:
            raise ValueError("Active release changed during startup")
        if not active:
            local.command(["systemctl", "--user", "enable", "--now", service])
        local.wait_ready(root, service, release, timeout)


def rollback_sandbox(local, root, service, saved, compatible):
    # A failed link can also mean another unit appeared. Never stop that
    # unit or permit the source daemon to race an unconfirmed shutdown.
    fields = unit_status(local, service)
    if (fields.get("LoadState") != "not-found" or fields.get("FragmentPath")
            or fields.get("ActiveState") not in ("inactive", "failed") or fields.get("MainPID") != "0"):
        raise ValueError("Cannot confirm the guest service is stopped and unlinked")
    if not compatible:
        raise ValueError("The previous database schema is different or unknown")

    # Keep the live compatible database. Restore the pre-migration pairing
    # if the candidate rewrote it before failing verification.
    data = root / "data"
    for name in ("mobile/config.json", "mobile/identity.json", "mobile/access-devices.json"):
        source, target = saved / name, data / name
        if source.is_file() and (not target.exists() or target.read_bytes() != source.read_bytes()):
            local.write_json(target, local.read_json(source))
    local.verify_pairings(data, saved)

    # These paths were absent before installation. Clear the status marker
    # last so an interrupted rollback cannot allow a source service restart.
    with tempfile.TemporaryDirectory(prefix=".ao-rollback-", dir=root) as temporary:
        for name in (service, "ao", "current", "releases"):
            (root / name).rename(Path(temporary) / name)
    (root / "update-status.json").unlink()


def install(args, local):
    feed = local.read_json(args.bundle.parent / f"ao-{local.release_component()}.json")
    request = feed["tag"], feed["targets"][0]["sha256"]
    if args.update:
        return local.update_release(args.root, args.service, args.bundle, *request, timeout=args.timeout, adopt=args.adopt)
    root = local.state_path(args.root)
    sandbox = root == local.SANDBOX_ROOT and getattr(args, "sandbox", False)
    saved = None
    if any(ord(c) < 32 for c in str(root)):
        raise ValueError("Installation path must not contain control characters")
    if not re.fullmatch(r"ao-[A-Za-z0-9_.-]+\.service", args.service):
        raise ValueError("Expected an ao-*.service service name")
    if root.is_dir() and not root.is_symlink() and (root / "current").is_symlink():
        with local.deployment_lock(root):
            if args.foreground:
                if (root / args.service).exists():
                    raise ValueError("Existing systemd installation. Use --update")
                previous = (root / "current").resolve()
                if previous.parent != root / "releases" or not (root / "ao").is_file():
                    raise ValueError("Unexpected foreground installation")
            else:
                previous, _, _ = local.preflight(root, args.service)
            if local.installed_release(previous, *request, adopt=False) == request[0]:
                print("Already installed: " + request[0])
                return
    if sandbox:
        if not root.is_dir() or root.is_symlink() or any((root / name).is_symlink() or
                (root / name).exists() for name in ("current", "ao", "releases", args.service, "update-status.json")):
            raise ValueError("Refusing to overwrite an existing sandbox installation")
        local.state_path(root / "data")
        if (root / "data/ao.db").is_symlink():
            raise ValueError("Unexpected sandbox database path")
    elif root.is_symlink() or root.exists():
        raise ValueError("Fresh installation requires a new directory; use --update for an existing service")
    if not args.foreground:
        # Refuse to replace a service belonging to another installation.
        fields = unit_status(local, args.service)
        if fields.get("LoadState") != "not-found" or fields.get("FragmentPath"):
            raise ValueError("Service already exists or could not be checked; choose a different --service")
    root.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    # Validate executable/runtime and checksum before claiming an installation directory.
    with tempfile.TemporaryDirectory(prefix=".ao-install-", dir=root if sandbox else root.parent) as temporary:
        stage = Path(temporary)
        payload = stage / "payload"
        payload.mkdir(mode=0o700)
        installed = previous_schema = None
        if sandbox:
            previous = Path.home() / ".ao/host/current/resources"
            if (previous / "BUILD_INFO.json").exists():
                build = local.read_json(previous / "BUILD_INFO.json")
                installed = build["tag"]
                previous_schema = build.get("schemaCompatibility")
            elif (previous / "asb-bundle.json").exists():
                previous_schema = local.read_json(previous / "asb-bundle.json").get("compatibility")
        metadata, _ = local.stage_release(args.bundle, payload, *request, installed=installed)
        relative = Path("releases") / metadata["sourceCommit"]
        (stage / "releases").mkdir(mode=0o700)
        payload.rename(stage / relative)
        (stage / "data").mkdir(mode=0o700)
        release = root / relative
        local.switch(stage, release)
        (stage / "ao").write_text(launcher(root, sandbox))
        (stage / "ao").chmod(0o700)
        if not args.foreground:
            (stage / args.service).write_text(unit(root, sandbox))
        if sandbox:
            # The workspace disk already contains the paired daemon's data.
            # Publish the unit last so a partial copy cannot be started.
            data = root / "data"
            data.mkdir(mode=0o700, exist_ok=True)
            if (data / "ao.db").exists():
                saved = local.backup_data(data, Path.home() / ".ao/host/current", request)
                local.write_json(root / "update-status.json", {"phase": "starting", "tag": request[0], "backup": str(saved)})
            for name in ("releases", "current", "ao", args.service):
                (stage / name).rename(root / name)
        else:
            stage.rename(root)
    wrapper = root / "ao"
    if args.foreground:
        print(f"Installed. Run in your supervisor: {shlex.quote(str(wrapper))} daemon")
        return
    service = root / args.service
    linked = start_attempted = False
    try:
        local.command(["systemctl", "--user", "link", service])
        linked = True
        local.command(["systemctl", "--user", "daemon-reload"])
        start_attempted = True
        local.command(["systemctl", "--user", "enable", "--now", args.service])
        local.wait_ready(root, args.service, release, args.timeout)
        if saved:
            local.verify_pairings(root / "data", saved)
            local.write_json(root / "update-status.json", {"phase": "ready", "tag": request[0], "backup": str(saved)})
    except BaseException as error:
        try:
            if linked:
                local.command(["systemctl", "--user", "disable", "--now", args.service])
            if saved:
                # enable --now can start the process even if the command fails.
                compatible = not start_attempted or previous_schema == metadata["compatibility"]
                rollback_sandbox(local, root, args.service, saved, compatible)
        except Exception as recovery:
            if saved:
                local.write_json(root / "update-status.json", {"phase": "recovery-required", "tag": request[0],
                                                              "backup": str(saved), "error": str(recovery)})
                raise ValueError(f"Sandbox migration failed: {error}. Check backup {saved} before restarting: {recovery}") from recovery
            raise ValueError(f"Installation retained at {root}; service startup failed: {error}. Cleanup failed: {recovery}") from recovery
        if saved:
            raise ValueError(f"Sandbox migration rolled back. Backup retained at {saved}. Startup failed: {error}") from error
        raise ValueError(f"Installation retained at {root}; service startup failed: {error}") from error
    print(f"Installed {args.service}. CLI: {wrapper}")
    if not sandbox:
        print(f"Pair this host: {shlex.quote(str(wrapper))} remote-host enable --loopback-only; {shlex.quote(str(wrapper))} remote-host pair")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("--restore-sandbox", action="store_true", help="open an existing sandbox installation")
    source.add_argument("--bundle", type=Path, help="downloaded archive with adjacent checksum, manifest and matching daemon feed")
    parser.add_argument("--sandbox", action="store_true", help="install in the persistent sandbox home")
    parser.add_argument("--root", type=Path, default=Path.home() / ".ao/local-host")
    parser.add_argument("--service", default="ao-host.service")
    parser.add_argument("--foreground", action="store_true", help="install without touching systemd; your supervisor starts the daemon")
    parser.add_argument("--update", action="store_true", help="update an existing systemd installation with backups and schema-safe rollback")
    parser.add_argument("--adopt", action="store_true", help="switch a compatible local service from source to releases")
    parser.add_argument("--timeout", type=float, default=45)
    args = parser.parse_args(argv)
    args.update = args.update or args.adopt
    if args.update and args.foreground:
        parser.error("--update supports systemd installations; stop your external supervisor before managing its bundle")
    if not 0 < args.timeout <= 300:
        parser.error("--timeout must be between 0 and 300 seconds")
    os.umask(0o077)
    local = updater()
    if args.restore_sandbox:
        if args.update or args.foreground or args.sandbox:
            parser.error("--restore-sandbox only opens an existing sandbox installation")
        local.prerequisites()
        return restore_sandbox(local, args.timeout)
    args.bundle = args.bundle.expanduser().resolve()
    if args.sandbox:
        if args.update or args.foreground or args.service != "ao-host.service":
            parser.error("--sandbox requires a fresh ao-host.service installation")
        args.root = local.SANDBOX_ROOT
    local.prerequisites(args.foreground)
    install(args, local)


if __name__ == "__main__":
    try:
        main()
    except Exception as error:
        print("Install daemon: " + str(error), file=sys.stderr)
        sys.exit(1)
