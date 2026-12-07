#!/usr/bin/env python3
"""Install a verified Linux x64 release without a source checkout or build tools."""
import argparse
import importlib.util
import os
from pathlib import Path
import platform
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
    executable = str(root / "ao").replace("\\", "\\\\").replace('"', '\\"').replace("%", "%%")
    return ("[Unit]\nDescription=Orchestrator daemon\nAfter=network.target\n\n"
            f'[Service]\nType=simple\nExecStart="{executable}" daemon\n'
            "KillMode=process\nRestart=on-failure\nRestartSec=3\nUMask=0077\n\n"
            "[Install]\nWantedBy=default.target\n")


def install(args, local):
    root = local.state_path(args.root)
    if any(ord(c) < 32 for c in str(root)):
        raise ValueError("Installation path must not contain control characters")
    if not re.fullmatch(r"ao-[A-Za-z0-9_.-]+\.service", args.service):
        raise ValueError("Expected an ao-*.service service name")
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
        metadata, _ = local.extract_bundle(args.bundle, stage)
        for binary, flag in (("acp-runtime/node/bin/node", "--version"), ("tmux/bin/tmux", "-V")):
            local.command([stage / "resources" / binary, flag])
        root.mkdir(mode=0o700)  # exclusive: another installer cannot claim the same root
        (root / "releases").mkdir(mode=0o700)
        release = root / "releases" / metadata["sourceCommit"]
        stage.rename(release)
    (root / "data").mkdir(mode=0o700)
    local.switch(root, release)
    wrapper = root / "ao"
    wrapper.write_text(launcher(root))
    wrapper.chmod(0o700)
    if args.foreground:
        print(f"Installed. Run in your supervisor: {shlex.quote(str(wrapper))} daemon")
        return
    service = root / args.service
    service.write_text(unit(root))
    linked = False
    try:
        local.command(["systemctl", "--user", "link", service])
        linked = True
        local.command(["systemctl", "--user", "daemon-reload"])
        local.command(["systemctl", "--user", "enable", "--now", args.service])
        local.wait_ready(root, args.service, release, args.timeout)
    except Exception as error:
        if linked:
            try:
                local.command(["systemctl", "--user", "disable", "--now", args.service])
            except Exception:
                pass
        raise ValueError(f"Installation retained at {root}; service startup failed: {error}") from error
    print(f"Installed {args.service}. CLI: {wrapper}")
    print(f"Pair this host: {shlex.quote(str(wrapper))} remote-host enable --loopback-only; {shlex.quote(str(wrapper))} remote-host pair")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--bundle", required=True, type=Path, help="downloaded archive with adjacent .sha256")
    parser.add_argument("--root", type=Path, default=Path.home() / ".ao/local-host")
    parser.add_argument("--service", default="ao-host.service")
    parser.add_argument("--foreground", action="store_true", help="install without touching systemd; your supervisor starts the daemon")
    parser.add_argument("--update", action="store_true", help="update an existing systemd installation with backups and schema-safe rollback")
    parser.add_argument("--timeout", type=float, default=45)
    args = parser.parse_args(argv)
    if sys.version_info < (3, 12):
        parser.error("Python 3.12 or later is required")
    if platform.system() != "Linux" or platform.machine().lower() not in ("x86_64", "amd64"):
        parser.error("Only Linux x64 daemon installation is supported")
    if args.update and args.foreground:
        parser.error("--update supports systemd installations; stop your external supervisor before managing its bundle")
    if not 0 < args.timeout <= 300:
        parser.error("--timeout must be between 0 and 300 seconds")
    os.umask(0o077)
    args.bundle = args.bundle.expanduser().resolve()
    local = updater()
    if args.update:
        local.main(["--bundle", str(args.bundle), "--root", str(args.root), "--service", args.service,
                    "--timeout", str(args.timeout)])
    else:
        install(args, local)


if __name__ == "__main__":
    try:
        main()
    except Exception as error:
        print("Install daemon: " + str(error), file=sys.stderr)
        sys.exit(1)
