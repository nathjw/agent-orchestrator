#!/usr/bin/env python3
"""Install a verified Linux x64 release without a source checkout or build tools."""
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


def launcher(root):
    return "#!/bin/sh\nset -eu\n" + "\n".join(
        f"export {key}={shlex.quote(str(value))}" for key, value in {
            "AO_DATA_DIR": root / "data", "AO_RUN_FILE": root / "running.json",
            "AO_ACP_RUNTIME_DIR": root / "current/resources/acp-runtime",
            "AO_TMUX_BINARY": root / "current/resources/tmux/bin/tmux",
        }.items()) + '\nexec ' + shlex.quote(str(root / "current/resources/daemon/ao")) + ' "$@"\n'


def unit(root):
    access = "gh" if os.getenv("AO_DAEMON_RELEASE_ACCESS") == "gh" else "public"
    executable = str(root / "ao").replace("\\", "\\\\").replace('"', '\\"').replace("%", "%%")
    return ("[Unit]\nDescription=Agent Orchestrator daemon\nAfter=network.target\n\n"
            f'[Service]\nType=simple\nEnvironment=AO_DAEMON_RELEASE_ACCESS={access}\nExecStart="{executable}" daemon\n'
            "KillMode=process\nRestart=on-failure\nRestartSec=3\nUMask=0077\n\n"
            "[Install]\nWantedBy=default.target\n")


def install(args, local):
    feed = local.read_json(args.bundle.parent / "ao-daemon.json")
    request = feed["tag"], feed["targets"][0]["sha256"]
    if args.update:
        return local.update_release(args.root, args.service, args.bundle, *request, timeout=args.timeout, adopt=args.adopt)
    root = local.state_path(args.root)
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
    if root.is_symlink() or root.exists():
        raise ValueError("Fresh installation requires a new directory; use --update for an existing service")
    if not args.foreground:
        # Refuse to replace a service belonging to another installation.
        try:
            info = local.command(["systemctl", "--user", "show", args.service, "-p", "LoadState", "-p", "FragmentPath"])
        except subprocess.CalledProcessError as error:
            # Some systemd versions return EXIT_PROGRAM_OR_SERVICES_STATUS_UNKNOWN
            # while still supplying the requested not-found properties.
            if error.returncode != 4:
                raise
            info = error.stdout or ""
        fields = dict(line.split("=", 1) for line in info.splitlines() if "=" in line)
        if fields.get("LoadState") != "not-found" or fields.get("FragmentPath"):
            raise ValueError("Service already exists or could not be checked; choose a different --service")
    root.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    # Validate executable/runtime and checksum before claiming an installation directory.
    with tempfile.TemporaryDirectory(prefix=".ao-install-", dir=root.parent) as temporary:
        stage = Path(temporary)
        payload = stage / "payload"
        payload.mkdir(mode=0o700)
        metadata, _ = local.stage_release(args.bundle, payload, *request)
        relative = Path("releases") / metadata["sourceCommit"]
        (stage / "releases").mkdir(mode=0o700)
        payload.rename(stage / relative)
        (stage / "data").mkdir(mode=0o700)
        release = root / relative
        local.switch(stage, release)
        (stage / "ao").write_text(launcher(root))
        (stage / "ao").chmod(0o700)
        if not args.foreground:
            (stage / args.service).write_text(unit(root))
        stage.rename(root)
    wrapper = root / "ao"
    if args.foreground:
        print(f"Installed. Run in your supervisor: {shlex.quote(str(wrapper))} daemon")
        return
    service = root / args.service
    linked = False
    try:
        local.command(["systemctl", "--user", "link", service])
        linked = True
        local.command(["systemctl", "--user", "daemon-reload"])
        local.command(["systemctl", "--user", "enable", "--now", args.service])
        local.wait_ready(root, args.service, release, args.timeout)
    except BaseException as error:
        if linked:
            try:
                local.command(["systemctl", "--user", "disable", "--now", args.service])
            except Exception:
                pass
        raise ValueError(f"Installation retained at {root}; service startup failed: {error}") from error
    print(f"Installed {args.service}. CLI: {wrapper}")
    print(f"Pair this host: {shlex.quote(str(wrapper))} remote-host enable --loopback-only; {shlex.quote(str(wrapper))} remote-host pair")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--bundle", required=True, type=Path, help="downloaded archive with adjacent checksum, manifest and ao-daemon.json")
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
    args.bundle = args.bundle.expanduser().resolve()
    local = updater()
    local.prerequisites(args.foreground)
    install(args, local)


if __name__ == "__main__":
    try:
        main()
    except Exception as error:
        print("Install daemon: " + str(error), file=sys.stderr)
        sys.exit(1)
