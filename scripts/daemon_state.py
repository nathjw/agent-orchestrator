"""Stopped daemon backups and post-switch identity checks for installed workers."""
import contextlib
import datetime
import json
import os
from pathlib import Path
import shutil
import sqlite3
import tempfile
import urllib.error
import urllib.request


def read_json(path):
    value = json.loads(path.read_text())
    if not isinstance(value, dict):
        raise ValueError("Expected a JSON object: " + str(path))
    return value


def write_json(path, value):
    with tempfile.NamedTemporaryFile("w", dir=path.parent, delete=False) as out:
        temp = Path(out.name)
        try:
            json.dump(value, out, indent=2)
            out.write("\n")
            out.flush()
            os.fsync(out.fileno())
            temp.replace(path)
        finally:
            temp.unlink(missing_ok=True)


def backup_data(data, previous, planned):
    """Snapshot stopped daemon state, independent of the service manager."""
    stamp = datetime.datetime.now(datetime.timezone.utc).strftime("%Y%m%dT%H%M%S.%fZ")
    destination = data / "private-update-backups" / ("local-deploy-" + stamp)
    destination.mkdir(parents=True, mode=0o700)
    with contextlib.closing(sqlite3.connect((data / "ao.db").as_uri() + "?mode=ro", uri=True)) as source:
        with contextlib.closing(sqlite3.connect(destination / "ao.db")) as target:
            source.backup(target)
            if target.execute("PRAGMA integrity_check").fetchone()[0] != "ok":
                raise ValueError("Local database backup failed its integrity check")
    (destination / "ao.db").chmod(0o600)
    for name in ("mobile", "settings.json", "config.json", "config.yaml",
                 "provider-api-keys-device.json", "provider-api-keys-device-user.json"):
        path = data / name
        if path.is_dir():
            shutil.copytree(path, destination / name)
        elif path.is_file():
            shutil.copy2(path, destination / name)
    write_json(destination / "manifest.json", {"previousRelease": str(previous), "planned": planned})
    print("Verified database/settings backup: " + str(destination), flush=True)
    return destination


def verify_pairings(data, saved):
    """Check durable identity and credentials, ignoring usage timestamps."""
    for name in ("mobile/config.json", "mobile/identity.json", "mobile/access-devices.json"):
        if not (saved / name).exists():
            continue
        before, after = read_json(saved / name), read_json(data / name)
        if name == "mobile/config.json":
            for config in (before, after):
                config.pop("noPublicTunnel", None)  # retired field
        if name == "mobile/identity.json":
            before, after = before["hostId"], after["hostId"]
        if name == "mobile/access-devices.json":
            def credentials(registry):
                return sorted((device["id"], device["tokenHash"]) for device in registry["devices"])
            before, after = credentials(before), credentials(after)
        if before != after:
            raise ValueError("Paired-host configuration changed during deployment: " + name)


def probe_paired_host(root, *, sandbox=False):
    path = root / "data/mobile/config.json"
    if not path.exists():
        return None
    config = read_json(path)
    if not config.get("enabled"):
        return None
    if not sandbox and not config.get("loopbackOnly"):
        raise ValueError("Paired-host endpoint is no longer strictly loopback-only")
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    base = "http://127.0.0.1:" + str(config["lastPort"])
    probes = [("identity", False, 200), ("projects", False, 401)]
    if not config.get("requireDeviceCredentials"):
        probes.append(("projects", True, 200))
    for endpoint, authenticated, expected in probes:
        request = urllib.request.Request(base + "/api/v1/" + endpoint)
        if authenticated:
            request.add_header("Authorization", "Bearer " + config["password"])
        try:
            with opener.open(request, timeout=3) as response:
                status = response.status
                if endpoint == "identity":
                    identity = json.loads(response.read(4096))
                    host = read_json(path.with_name("identity.json"))["hostId"]
                    if (not host or identity["hostId"] != host or type(identity["apiVersion"]) is not int
                            or identity["apiVersion"] != 1):
                        raise ValueError("Unexpected paired host or API version")
        except urllib.error.HTTPError as error:
            status = error.code
            error.close()
        if status != expected:
            raise ValueError("Paired-host identity/authentication check failed")
    return base
