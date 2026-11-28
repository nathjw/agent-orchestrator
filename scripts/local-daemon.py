#!/usr/bin/env python3
"""Build and update an existing Linux private local-host service."""
import argparse
import contextlib
import datetime
import hashlib
import importlib.util
import json
import os
from pathlib import Path, PurePosixPath
import platform
import posixpath
import re
import shutil
import sqlite3
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.error
import urllib.request

HERE = Path(__file__).resolve().parent


def digest(path):
    with path.open("rb") as source:
        return hashlib.file_digest(source, "sha256").hexdigest()


def read_json(path):
    value = json.loads(path.read_text())
    if not isinstance(value, dict):
        raise ValueError("Expected a JSON object: " + str(path))
    return value


def write_json(path, value):
    path.write_text(json.dumps(value, indent=2) + "\n")
    path.chmod(0o600)


def command(args, timeout=45):
    # Management commands must not inherit an invoking agent's scoped CLI role.
    env = {k: v for k, v in os.environ.items()
           if not k.startswith("AO_CLI_") and k not in
           ("AO_SESSION_ID", "AO_PROJECT_ID", "AO_REVIEW_SESSION_ID", "AO_DAEMON_URL")}
    return subprocess.run([str(a) for a in args], env=env, check=True,
                          capture_output=True, text=True, timeout=timeout).stdout.strip()


def service_info(service):
    text = command(["systemctl", "--user", "show", service,
                    "-p", "FragmentPath", "-p", "KillMode", "-p", "MainPID", "-p", "ActiveState"])
    return dict(line.split("=", 1) for line in text.splitlines() if "=" in line)


def service_action(service, action):
    command(["systemctl", "--user", action, service])


def state_path(path):
    path = path.expanduser().absolute()
    if not path.resolve().is_relative_to((Path.home() / ".ao").resolve()):
        raise ValueError("Local daemon state must be beneath ~/.ao")
    return path


def preflight(root, service):
    if platform.system() != "Linux" or platform.machine() not in ("x86_64", "amd64"):
        raise ValueError("Local deployment currently supports Linux x64 with a systemd user service")
    if not re.fullmatch(r"ao-[A-Za-z0-9_.-]+\.service", service):
        raise ValueError("Expected an ao-*.service user service")
    if not (root / "ao").is_file() or not (root / "data/ao.db").is_file():
        raise ValueError("An existing local-host installation is required; see docs/operations.md")
    state_path(root / "data")
    if not (root / "current").is_symlink():
        raise ValueError("The local installation must use a current release symlink")
    previous = (root / "current").resolve()
    if previous.parent != (root / "releases").resolve():
        raise ValueError("Current release leaves the installation's releases directory")
    metadata = read_json(previous / "resources/asb-bundle.json")
    if metadata.get("profile") != "ao_local":
        raise ValueError("The installed daemon must use the private ao_local profile")
    unit = service_info(service)
    if Path(unit.get("FragmentPath", "")).resolve() != (root / service).resolve():
        raise ValueError("The selected service does not belong to this local installation")
    if unit.get("KillMode") != "process":
        raise ValueError("The service must use KillMode=process to preserve provider processes")
    if unit.get("ActiveState") == "active":
        status = json.loads(command([root / "ao", "status", "--json"], timeout=10))
        if (status.get("state") != "ready" or status.get("pid") != int(unit.get("MainPID", "0"))
                or Path(status.get("dataDir", "")).resolve() != (root / "data").resolve()
                or Path(status.get("runFile", "")).resolve() != (root / "running.json").resolve()
                or Path(status.get("executablePath", "")).resolve() != (previous / "resources/daemon/ao").resolve()):
            raise ValueError("Cannot confirm this service owns the expected data/run paths and release; stop it before retrying")
    config = root / "data/mobile/config.json"
    if config.exists():
        paired = read_json(config)
        if paired.get("enabled") and not paired.get("loopbackOnly"):
            raise ValueError("The existing paired-host endpoint must be loopback-only")
    return previous, metadata, unit.get("ActiveState") == "active"


def builder_module():
    spec = importlib.util.spec_from_file_location("asb_daemon", HERE / "asb-daemon.py")
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


def build(args, previous):
    builder = builder_module()
    cache = state_path(Path(os.environ.get("AO_FORK_BUILD_DIR", Path.home() / ".ao/fork-builds")))
    cache.mkdir(parents=True, exist_ok=True, mode=0o700)
    scratch = cache / "tmp"
    scratch.mkdir(exist_ok=True, mode=0o700)
    # Native Go and any build subprocesses default to disk, rather than /tmp tmpfs.
    with contextlib.ExitStack() as stack:
        if not os.environ.get("TMPDIR"):
            os.environ["TMPDIR"] = str(scratch)
            stack.callback(os.environ.pop, "TMPDIR", None)
        commit = builder.source_snapshot(args.ref, cache)
        selected = args.builder
        if selected == "auto":
            metadata = read_json(previous / "resources/asb-bundle.json")
            try:
                runtime = builder.git("rev-parse", "--verify", metadata["runtimeSourceCommit"] + "^{commit}")
                matching = not builder.git("diff", "--name-only", runtime, commit, "--", *builder.RUNTIME_INPUTS)
            except (KeyError, subprocess.CalledProcessError):
                matching = False
            selected = "reuse" if matching and shutil.which("go") else "docker"
        print("Building local daemon with " + selected + " from " + commit, flush=True)
        if selected == "reuse":
            options = argparse.Namespace(ref=commit, local_runtime=previous / "resources",
                                         runtime_bundle=None, runtime_ref=None, sandbox=None)
            return builder.build_reusing_runtime(options, None, cache)
        return builder.build_container(argparse.Namespace(ref=commit, docker=args.docker, rebuild=False), cache)


def extract_bundle(bundle, stage):
    checksum = bundle.with_suffix(bundle.suffix + ".sha256")
    expected = checksum.read_text().split() if checksum.is_file() else []
    archive_hash = digest(bundle)
    if not expected or expected[0] != archive_hash:
        raise ValueError("Bundle checksum is missing or does not match its .sha256 sidecar")
    with tarfile.open(bundle) as archive:
        seen = set()
        total = 0
        for member in archive.getmembers():
            name = member.name.rstrip("/")
            path = PurePosixPath(name)
            if (not path.parts or path.is_absolute() or ".." in path.parts or "\\" in name
                    or path.parts[0] != "resources" or name in seen):
                raise ValueError("Unsafe or duplicate bundle path: " + member.name)
            if not (member.isfile() or member.isdir() or member.issym() or member.islnk()):
                raise ValueError("Unsupported bundle entry: " + member.name)
            if member.issym() or member.islnk():
                target = (posixpath.join(posixpath.dirname(name), member.linkname)
                          if member.issym() else member.linkname)
                target = posixpath.normpath(target)
                if (PurePosixPath(member.linkname).is_absolute() or "\\" in member.linkname
                        or not (target == "resources" or target.startswith("resources/"))):
                    raise ValueError("Bundle link leaves resources: " + member.name)
            total += member.size
            if total > 8 * 1024 ** 3:
                raise ValueError("Bundle exceeds the 8 GiB unpacked limit")
            seen.add(name)
        archive.extractall(stage, filter="data")
    resources = stage / "resources"
    metadata = read_json(resources / "asb-bundle.json")
    if (metadata.get("profile") != "ao_local"
            or not re.fullmatch(r"[0-9a-f]{40}", metadata.get("sourceCommit", ""))
            or not re.fullmatch(r"ao-sqlite-[0-9a-f]{40}", metadata.get("compatibility", ""))):
        raise ValueError("Expected a private ao_local bundle with source and schema provenance")
    acp = read_json(resources / "acp-runtime/.ao-acp-runtime.json")
    tmux = read_json(resources / "tmux/VERSIONS.json")
    if (not re.fullmatch(r"[0-9a-f]{64}", acp.get("signature", ""))
            or acp["signature"] != metadata.get("acpSignature")
            or tmux.get("platform") != "linux" or tmux.get("arch") != "x64"):
        raise ValueError("Bundle runtime is missing, incompatible or has inconsistent provenance")
    for name in ("daemon/ao", "acp-runtime/node/bin/node", "tmux/bin/tmux"):
        path = resources / name
        if not path.is_file() or not os.access(path, os.X_OK):
            raise ValueError("Missing bundle executable: " + name)
    for name in ("index.js", "acp-agent.js"):
        if not (resources / "acp-runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist" / name).is_file():
            raise ValueError("Missing patched Claude ACP adapter: " + name)
    version = command([resources / "daemon/ao", "version"])
    if metadata["sourceCommit"] not in version:
        raise ValueError("Daemon version does not match the bundle source commit")
    receipt = {"sourceCommit": metadata["sourceCommit"], "profile": "ao_local", "version": version,
               "daemonSHA256": digest(resources / "daemon/ao"), "bundleSHA256": archive_hash,
               "compatibility": metadata["compatibility"]}
    write_json(resources / "local-install.json", receipt)
    return metadata, receipt


def backup(root, previous, planned):
    data = root / "data"
    stamp = datetime.datetime.now(datetime.timezone.utc).strftime("%Y%m%dT%H%M%S.%fZ")
    destination = data / "private-update-backups" / ("local-deploy-" + stamp)
    destination.mkdir(parents=True, mode=0o700)
    with contextlib.closing(sqlite3.connect((data / "ao.db").as_uri() + "?mode=ro", uri=True)) as source:
        with contextlib.closing(sqlite3.connect(destination / "ao.db")) as target:
            source.backup(target)
            if target.execute("PRAGMA integrity_check").fetchone()[0] != "ok":
                raise ValueError("Local database backup failed its integrity check")
    (destination / "ao.db").chmod(0o600)
    for name in ("mobile", "settings.json", "config.json", "config.yaml"):
        path = data / name
        if path.is_dir():
            shutil.copytree(path, destination / name)
        elif path.is_file():
            shutil.copy2(path, destination / name)
    write_json(destination / "manifest.json", {"previousRelease": str(previous), "planned": planned})
    print("Verified database/settings backup: " + str(destination), flush=True)
    return destination


def switch(root, release):
    with tempfile.TemporaryDirectory(prefix=".deploy-link-", dir=root) as temporary:
        link = Path(temporary) / "current"
        link.symlink_to(release)
        os.replace(link, root / "current")


def probe_paired_host(root):
    path = root / "data/mobile/config.json"
    if not path.exists():
        return None
    config = read_json(path)
    if not config.get("enabled"):
        return None
    if not config.get("loopbackOnly"):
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
        except urllib.error.HTTPError as error:
            status = error.code
            error.close()
        if status != expected:
            raise ValueError("Paired-host identity/authentication check failed")
    return base


def wait_ready(root, service, release, timeout):
    deadline = time.monotonic() + timeout
    expected = digest(release / "resources/daemon/ao")
    while True:
        try:
            status = json.loads(command([root / "ao", "status", "--json"], timeout=5))
            unit = service_info(service)
            pid = int(unit.get("MainPID", "0"))
            if (status.get("state") == "ready" and pid > 0 and status.get("pid") == pid
                    and Path(status.get("dataDir", "")).resolve() == (root / "data").resolve()
                    and Path(status.get("runFile", "")).resolve() == (root / "running.json").resolve()
                    and Path(status["executablePath"]).resolve() == (release / "resources/daemon/ao").resolve()
                    and digest(Path("/proc") / str(pid) / "exe") == expected):
                paired = probe_paired_host(root)
                return {"ready": True, "pid": pid, "sourceCommit": read_json(release / "resources/asb-bundle.json")["sourceCommit"],
                        "daemonSHA256": expected, "pairedHost": paired}
        except (ValueError, KeyError, OSError, subprocess.SubprocessError):
            pass
        if time.monotonic() >= deadline:
            raise ValueError("Local daemon readiness/authentication check timed out; inspect "
                             + str(root / "daemon.log") + " and " + str(root / "data/daemon.log")
                             + "; service diagnostics: journalctl --user -u " + service)
        time.sleep(0.25)


def deploy(root, service, bundle, previous, old_metadata, was_active, timeout):
    with tempfile.TemporaryDirectory(prefix=".local-deploy-", dir=root / "releases") as temporary:
        stage = Path(temporary)
        metadata, receipt = extract_bundle(bundle, stage)
        stamp = datetime.datetime.now(datetime.timezone.utc).strftime("%Y%m%d%H%M%S%f")
        release = root / "releases" / (stamp + "-" + metadata["sourceCommit"][:12])
        stage.rename(release)
        print("Stopping local daemon; provider processes and saved work are retained", flush=True)
        service_action(service, "stop")
        saved = None
        activated = False
        try:
            saved = backup(root, previous, receipt)
            switch(root, release)
            activated = True
            service_action(service, "start")
            result = wait_ready(root, service, release, timeout)
            if (saved / "mobile/config.json").exists():
                before = read_json(saved / "mobile/config.json")
                after = read_json(root / "data/mobile/config.json")
                # The fork removed tunnel support and drops this obsolete field
                # when saving the config. Credentials and listener settings must
                # still match exactly.
                before.pop("noPublicTunnel", None)
                after.pop("noPublicTunnel", None)
                if before != after:
                    raise ValueError("Paired-host configuration changed during deployment")
            result["backup"] = str(saved)
            write_json(root / "verification.json", result)
            print("Local daemon deployed: " + metadata["sourceCommit"], flush=True)
            if result["pairedHost"]:
                print("Paired host: " + result["pairedHost"], flush=True)
            return result
        except BaseException as error:
            service_action(service, "stop")
            if not activated or old_metadata.get("compatibility") == metadata["compatibility"]:
                if activated:
                    switch(root, previous)
                if was_active:
                    service_action(service, "start")
                    wait_ready(root, service, previous, timeout)
                raise ValueError("Deployment failed; previous release retained/restored: " + str(error)) from error
            raise ValueError("Deployment failed after a schema compatibility change; service left stopped. "
                             "Do not downgrade the binary without restoring its matching database backup: " + str(saved)
                             + ". Cause: " + str(error)) from error


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--bundle", type=Path, help="install a checksummed existing bundle without Git, Go or Docker")
    parser.add_argument("--ref", help="build a committed ref instead of the working directory; no implicit pull")
    parser.add_argument("--builder", choices=("auto", "reuse", "docker"), default="auto")
    parser.add_argument("--docker", default="docker")
    parser.add_argument("--root", type=Path, default=Path.home() / ".ao/local-host")
    parser.add_argument("--service", default="ao-host.service")
    parser.add_argument("--timeout", type=float, default=45, help="readiness timeout in seconds (default: 45)")
    args = parser.parse_args(argv)
    if sys.version_info < (3, 12):
        parser.error("Python 3.12 or later is required")
    if not 0 < args.timeout <= 300:
        parser.error("--timeout must be between 0 and 300 seconds")
    if args.bundle and args.ref:
        parser.error("--bundle and --ref cannot be combined")
    if platform.system() != "Linux" or platform.machine() not in ("x86_64", "amd64"):
        parser.error("Local deployment currently supports Linux x64 with a systemd user service")
    import fcntl
    os.umask(0o077)
    root = state_path(args.root)
    if not root.is_dir():
        parser.error("An existing local-host installation is required; see docs/operations.md")
    with (root / ".deploy.lock").open("a") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise ValueError("Another local daemon deployment is already running") from None
        previous, metadata, active = preflight(root, args.service)
        bundle = args.bundle.expanduser().resolve() if args.bundle else build(args, previous)
        deploy(root, args.service, bundle, previous, metadata, active, args.timeout)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, OSError, sqlite3.Error, tarfile.TarError, subprocess.SubprocessError) as error:
        print("Local daemon: " + str(error), file=sys.stderr)
        sys.exit(1)
