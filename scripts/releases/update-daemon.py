#!/usr/bin/env python3
"""Apply one staged release to the managed ao-host user service."""
import argparse
import importlib.util
import os
from pathlib import Path
import subprocess
import sys
import uuid


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--bundle", type=Path, required=True)
    parser.add_argument("--tag", required=True)
    parser.add_argument("--sha256", required=True)
    parser.add_argument("--detach", action="store_true", help="submit to the user manager before stopping the daemon")
    parser.add_argument("--transaction", type=uuid.UUID)
    args = parser.parse_args()
    transaction = str(args.transaction) if args.transaction else None
    os.umask(0o077)
    helper = Path(__file__).resolve()
    bundle = args.bundle.resolve(strict=True)
    if args.detach:
        # The worker owns its own cgroup and journal streams. No daemon pipes,
        # credentials or checkout are needed after the manager accepts the job.
        unit = ["--unit=ao-update-" + transaction] if transaction else []
        identity = ["--transaction", transaction] if transaction else []
        subprocess.run(["systemd-run", "--user", "--collect", "--property=Type=exec", *unit, "--",
                        sys.executable, "-I", helper, "--bundle", bundle, "--tag", args.tag,
                        "--sha256", args.sha256, *identity], check=True, stdin=subprocess.DEVNULL)
        return
    spec = importlib.util.spec_from_file_location("local_daemon", helper.with_name("local-daemon.py"))
    local = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(local)
    local.prerequisites()
    root = helper.parents[4]
    if root not in (Path.home() / ".ao/local-host", local.SANDBOX_ROOT):
        raise ValueError("Unknown managed service location")
    local.update_release(root, "ao-host.service", bundle, args.tag, args.sha256,
                         transaction=transaction)


if __name__ == "__main__":
    try:
        main()
    except Exception as error:
        sys.exit(f"Daemon update failed: {error}")
