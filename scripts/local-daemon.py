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
import signal
import sqlite3
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.error
import urllib.request

HERE = Path(__file__).resolve().parent


SANDBOX_ROOT = Path("/data/.config/harness/orchestrator")


def run_file(root):
    return Path.home() / ".ao/running.json" if root == SANDBOX_ROOT else root / "running.json"


def digest(path):
    with path.open("rb") as source:
        return hashlib.file_digest(source, "sha256").hexdigest()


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


def command(args, timeout=45):
    # Management commands must not inherit an invoking agent's scoped CLI role.
    env = {k: v for k, v in os.environ.items()
           if not k.startswith("AO_CLI_") and k not in
           ("AO_SESSION_ID", "AO_PROJECT_ID", "AO_REVIEW_SESSION_ID", "AO_DAEMON_URL")}
    return subprocess.run([str(a) for a in args], env=env, check=True,
                          capture_output=True, text=True, timeout=timeout).stdout.strip()


def linux_arch():
    return {"x86_64": "x64", "amd64": "x64", "arm64": "arm64", "aarch64": "arm64"}.get(platform.machine())


def release_component():
    return "daemon-linux-arm64" if linux_arch() == "arm64" else "daemon"


def prerequisites(foreground=False):
    if sys.version_info < (3, 12) or platform.system() != "Linux" or not linux_arch():
        raise ValueError("Linux x64/arm64 and Python 3.12+ required")
    try:
        libc = re.fullmatch(r"glibc (\d+)\.(\d+)", os.confstr("CS_GNU_LIBC_VERSION") or "")
    except (ValueError, OSError):
        libc = None
    if not libc or tuple(map(int, libc.groups())) < (2, 36):
        raise ValueError("glibc 2.36+ required")
    if not shutil.which("git"):
        raise ValueError("Install Git on the daemon host")
    command(["git", "--version"])
    if not foreground and not shutil.which("systemctl"):
        raise ValueError("A systemd user session is required (or use --foreground)")


def service_info(service):
    text = command(["systemctl", "--user", "show", service,
                    "-p", "FragmentPath", "-p", "KillMode", "-p", "MainPID", "-p", "ActiveState", "-p", "ExecStart"])
    return dict(line.split("=", 1) for line in text.splitlines() if "=" in line)


def service_action(service, action):
    command(["systemctl", "--user", action, service])


def state_path(path):
    path = path.expanduser().absolute()
    if path in (SANDBOX_ROOT, SANDBOX_ROOT / "data"):
        if path.resolve() != path:
            raise ValueError("Refusing redirected sandbox installation paths")
        return path
    if not path.resolve().is_relative_to((Path.home() / ".ao").resolve()):
        raise ValueError("Local daemon state must be beneath ~/.ao")
    return path


def preflight(root, service):
    if platform.system() != "Linux" or not linux_arch():
        raise ValueError("Local deployment currently supports Linux x64/arm64 with a systemd user service")
    if not re.fullmatch(r"ao-[A-Za-z0-9_.-]+\.service", service):
        raise ValueError("Expected an ao-*.service user service")
    if any((root / name).is_symlink() for name in (service, "releases", "ao", "data", "data/ao.db")):
        raise ValueError("Refusing redirected installation paths")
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
    receipt = previous / "resources/local-install.json"
    if receipt.exists():
        installed = read_json(receipt)
        if any(metadata.get(key) != installed.get(key) for key in ("compatibility", "sourceCommit")):
            raise ValueError("Installed daemon provenance is inconsistent")
    unit = service_info(service)
    if (not (root / service).is_file() or Path(unit.get("FragmentPath", "")).resolve() != (root / service).resolve()
            or not any(unit.get("ExecStart", "").startswith("{ path=" + str(root / name) + " ;")
                       for name in ("ao", "current/resources/daemon/ao"))
            or unit.get("ActiveState") not in ("active", "inactive", "failed")):
        raise ValueError("The selected service does not belong to this local installation")
    if unit.get("KillMode") != "process":
        raise ValueError("The service must use KillMode=process to preserve provider processes")
    if unit.get("ActiveState") == "active":
        status = json.loads(command([root / "ao", "status", "--json"], timeout=10))
        if (status.get("state") != "ready" or not status.get("pid") or status.get("pid") != int(unit.get("MainPID", "0"))
                or Path(status.get("dataDir", "")).resolve() != (root / "data").resolve()
                or Path(status.get("runFile", "")).resolve() != run_file(root).resolve()
                or Path(status.get("executablePath", "")).resolve() != (previous / "resources/daemon/ao").resolve()):
            raise ValueError("Cannot confirm this service owns the expected data/run paths and release; stop it before retrying")
    config = root / "data/mobile/config.json"
    if config.exists():
        paired = read_json(config)
        if root != SANDBOX_ROOT and paired.get("enabled") and not paired.get("loopbackOnly"):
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
            options = argparse.Namespace(ref=commit, arch=linux_arch(), local_runtime=previous / "resources",
                                         runtime_bundle=None, runtime_ref=None, sandbox=None)
            return builder.build_reusing_runtime(options, None, cache)
        return builder.build_container(argparse.Namespace(ref=commit, arch=linux_arch(), docker=args.docker, rebuild=False), cache)


def release_feed():
    spec = importlib.util.spec_from_file_location("release_feed", HERE / "release_feed.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def stage_release(bundle, stage, tag, sha256, installed=None):
    # Verify the private copy that will actually be extracted and retained.
    download = stage / "download"
    download.mkdir(mode=0o700)
    for path in (bundle, bundle.with_suffix(".gz.sha256"), bundle.parent / f"ao-{release_component()}.json",
                 bundle.with_name(bundle.name.removesuffix(".tar.gz") + ".manifest.json")):
        if path.is_symlink() or not path.is_file():
            raise ValueError("Missing release file: " + path.name)
        shutil.copyfile(path, download / path.name)
    archive = download / bundle.name
    info = release_feed().verify_daemon_download(archive, tag, sha256, installed, target="daemon-linux-" + linux_arch())
    return extract_bundle(archive, stage, info)


def extract_bundle(bundle, stage, info=None):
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
                    or path.parts[0] != "resources" or name != str(path) or name in seen):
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
    if (metadata.get("formatVersion") != 1 or metadata.get("profile") != "ao_local"
            or metadata.get("target", "linux/amd64") != ("linux/arm64" if linux_arch() == "arm64" else "linux/amd64")
            or not re.fullmatch(r"[0-9a-f]{40}", metadata.get("sourceCommit", ""))
            or not re.fullmatch(r"ao-sqlite-[0-9a-f]{40}", metadata.get("compatibility", ""))):
        raise ValueError("Expected a private ao_local bundle with source and schema provenance")
    acp = read_json(resources / "acp-runtime/.ao-acp-runtime.json")
    tmux = read_json(resources / "tmux/VERSIONS.json")
    if (not re.fullmatch(r"[0-9a-f]{64}", acp.get("signature", ""))
            or acp["signature"] != metadata.get("acpSignature")
            or metadata.get("tmux") != tmux or tmux.get("platform") != "linux" or tmux.get("arch") != linux_arch()):
        raise ValueError("Bundle runtime is missing, incompatible or has inconsistent provenance")
    for name in ("daemon/ao", "acp-runtime/node/bin/node", "tmux/bin/tmux"):
        path = resources / name
        if not path.is_file() or not os.access(path, os.X_OK):
            raise ValueError("Missing bundle executable: " + name)
    for name in ("index.js", "acp-agent.js"):
        if not (resources / "acp-runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist" / name).is_file():
            raise ValueError("Missing patched Claude ACP adapter: " + name)
    command([resources / "acp-runtime/node/bin/node", "--version"])
    command([resources / "tmux/bin/tmux", "-V"])
    version = command([resources / "daemon/ao", "version"])
    if metadata["sourceCommit"] not in version:
        raise ValueError("Daemon version does not match the bundle source commit")
    receipt = {"managedBy": "source", "sourceCommit": metadata["sourceCommit"], "profile": "ao_local", "version": version,
               "daemonSHA256": digest(resources / "daemon/ao"), "bundleSHA256": archive_hash,
               "compatibility": metadata["compatibility"]}
    if info:
        if version != f"{info['version']} commit {info['sourceCommit']} built {info['sourceDate']}":
            raise ValueError("Daemon version does not match the published build")
        receipt.update(managedBy="release", tag=info["tag"])
    write_json(resources / "local-install.json", receipt)
    return metadata, receipt


def backup(root, previous, planned):
    return backup_data(root / "data", previous, planned)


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
    if root != SANDBOX_ROOT and not config.get("loopbackOnly"):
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


def wait_ready(root, service, release, timeout):
    deadline = time.monotonic() + timeout
    expected = digest(release / "resources/daemon/ao")
    while True:
        try:
            status = json.loads(command([root / "ao", "status", "--json"], timeout=5))
            unit = service_info(service)
            pid = int(unit.get("MainPID", "0"))
            if (unit.get("ActiveState") == "active" and status.get("state") == "ready" and pid > 0 and status.get("pid") == pid
                    and Path(status.get("dataDir", "")).resolve() == (root / "data").resolve()
                    and Path(status.get("runFile", "")).resolve() == run_file(root).resolve()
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


@contextlib.contextmanager
def deployment_lock(root):
    import fcntl
    if not root.is_dir() or root.is_symlink():
        raise ValueError("An existing local-host installation is required")
    with (root / ".deploy.lock").open("a") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise ValueError("Another local daemon deployment is already running") from None
        path = root / "update-status.json"
        if path.exists():
            last = read_json(path)
            if last.get("phase") not in ("ready", "rolled-back", "rejected"):
                raise ValueError(f"Check interrupted update or failed migration in {path} before retrying. "
                                 f"Matching backup: {last.get('backup')}")
        yield


# ExecCondition runs in a fresh process, including after a reboot. An unlocked
# drop-in means the updater exited without verifying either release.
STARTUP_CHECK = """import fcntl, sys
try:
    guard = open(sys.argv[1])
except FileNotFoundError:
    sys.exit(0)
try:
    fcntl.flock(guard, fcntl.LOCK_SH | fcntl.LOCK_NB)
except BlockingIOError:
    sys.exit(0)
sys.exit(1)
"""


@contextlib.contextmanager
def startup_guard(service):
    """Keep a persistent start condition until deployment or rollback is verified."""
    import fcntl
    config = Path(os.environ.get("XDG_CONFIG_HOME") or Path.home() / ".config")
    if not config.is_absolute():
        raise ValueError("XDG_CONFIG_HOME must be absolute")
    directory = config / "systemd/user" / (service + ".d")
    directory.mkdir(parents=True, exist_ok=True, mode=0o700)
    path = directory / "90-ao-update-guard.conf"
    # The ':' prefix disables environment expansion. Escape unit specifiers too.
    argv = [sys.executable, "-I", "-c", STARTUP_CHECK, str(path)]
    condition = " ".join(json.dumps(arg, ensure_ascii=False).replace("%", "%%") for arg in argv)
    with tempfile.NamedTemporaryFile("w", dir=directory) as guard:
        guard.write("[Service]\nExecCondition=:" + condition + "\n")
        guard.flush()
        os.fsync(guard.fileno())
        fcntl.flock(guard, fcntl.LOCK_EX)
        # Publish the already locked file atomically without replacing a prior guard.
        os.link(guard.name, path)
        try:
            directory_fd = os.open(directory, os.O_DIRECTORY)
            try:
                os.fsync(directory_fd)
            finally:
                os.close(directory_fd)
            command(["systemctl", "--user", "daemon-reload"])
            loaded = command(["systemctl", "--user", "show", service, "-p", "ExecCondition", "--value"])
            if path.name not in loaded:
                raise ValueError(f"User service manager did not load {path}")
        except BaseException:
            path.unlink()
            raise
        try:
            yield path
        finally:
            if not path.exists():
                # A cached condition also passes once the file has been removed.
                with contextlib.suppress(OSError, subprocess.SubprocessError):
                    command(["systemctl", "--user", "daemon-reload"])


def installed_release(previous, tag, sha256, adopt):
    resources = previous / "resources"
    path = resources / "local-install.json"
    receipt = read_json(path) if path.exists() else {}
    if receipt.get("managedBy") != "release":
        if not adopt:
            raise ValueError("Source or unmanaged service is pinned. Use --adopt to switch to releases")
        return None
    info = read_json(resources / "BUILD_INFO.json")
    installed = receipt["tag"]
    if (info["tag"] != installed or info["sourceCommit"] != receipt["sourceCommit"]
            or info["schemaCompatibility"] != receipt["compatibility"]
            or digest(resources / "daemon/ao") != receipt["daemonSHA256"]):
        raise ValueError("Installed daemon identity mismatch")
    if tag == installed and receipt["bundleSHA256"] != sha256:
        raise ValueError("Conflicting release for installed version")
    return installed


def update_release(root, service, bundle, tag, sha256, timeout=45, adopt=False, transaction=None):
    root = state_path(root)
    with deployment_lock(root):
        previous, metadata, active = preflight(root, service)
        installed = installed_release(previous, tag, sha256, adopt)
        return deploy(root, service, bundle, previous, metadata, active, timeout, (tag, sha256, installed), transaction)


def deploy(root, service, bundle, previous, old_metadata, was_active, timeout, request=None, transaction=None):
    status = {"previousRelease": str(previous), "previousCompatibility": old_metadata.get("compatibility"),
              "tag": request[0] if request else None, "backup": None}

    if transaction:
        status["transaction"] = transaction

    def record(phase, **fields):
        status.update(phase=phase, **fields)
        write_json(root / "update-status.json", status)

    def recovery_status(phase, **fields):
        try:
            record(phase, **fields)
        except OSError as failure:
            # A full disk can prevent both the backup and subsequent status writes.
            with contextlib.suppress(OSError):
                print(f"Could not save update phase {phase}: {failure}", file=sys.stderr)

    with tempfile.TemporaryDirectory(prefix=".local-deploy-", dir=root / "releases") as temporary:
        stage = Path(temporary)
        try:
            if request:
                tag, sha256, installed = request
                metadata, receipt = stage_release(bundle, stage, tag, sha256, installed)
                if tag == installed:
                    print("Already installed: " + tag)
                    return
            else:
                metadata, receipt = extract_bundle(bundle, stage)
        except BaseException as error:
            recovery_status("rejected", error=str(error))
            raise
        stamp = datetime.datetime.now(datetime.timezone.utc).strftime("%Y%m%d%H%M%S%f")
        release = root / "releases" / (stamp + "-" + metadata["sourceCommit"][:12])
        stage.rename(release)

    def interrupted(*_):
        # OSError (including InterruptedError) is retried by wait_ready.
        raise RuntimeError("Daemon update interrupted")

    with startup_guard(service) as guard:
        try:
            # Loading the guard also applies pending unit edits. Recheck before
            # entering the transaction, whose error handler can itself issue a stop.
            if preflight(root, service) != (previous, old_metadata, was_active):
                raise ValueError("Local daemon installation or service state changed during deployment")
            record("stopping", release=str(release), compatibility=metadata["compatibility"])
        except BaseException:
            guard.unlink()
            raise
        previous_handler = signal.signal(signal.SIGTERM, interrupted)
        try:
            service_action(service, "stop")
            record("backing-up")
            saved = backup(root, previous, receipt)
            record("switching", backup=str(saved))
            switch(root, release)
            record("starting")
            service_action(service, "start")
            result = wait_ready(root, service, release, timeout)
            verify_pairings(root / "data", saved)
            result["backup"] = str(saved)
            write_json(root / "verification.json", result)
            record("ready")
        except BaseException as error:
            # Inspect the actual link: interruption may follow the atomic rename.
            service_action(service, "stop")
            activated = (root / "current").resolve(strict=True) != previous
            if activated and old_metadata.get("compatibility") != metadata["compatibility"]:
                message = ("Deployment failed after a schema compatibility change; service left stopped. "
                           "Do not downgrade the binary without restoring its matching database backup: "
                           + str(status["backup"]) + ". Cause: " + str(error))
                recovery_status("recovery-required", error=message)
                raise ValueError(message) from error
            recovery_status("rolling-back", error=str(error))
            try:
                if activated:
                    switch(root, previous)
                if was_active:
                    service_action(service, "start")
                    wait_ready(root, service, previous, timeout)
                if status["backup"]:
                    verify_pairings(root / "data", Path(status["backup"]))
            except BaseException as recovery:
                service_action(service, "stop")
                message = f"Rollback failed. Check backup {status['backup']} before restarting: {recovery}"
                recovery_status("recovery-required", error=message)
                raise ValueError(message) from recovery
            recovery_status("rolled-back")
            guard.unlink()
            raise ValueError("Deployment failed; previous release retained/restored: " + str(error)) from error
        finally:
            signal.signal(signal.SIGTERM, previous_handler)
        guard.unlink()
    print("Local daemon deployed: " + metadata["sourceCommit"], flush=True)
    if result["pairedHost"]:
        print("Paired host: " + result["pairedHost"], flush=True)
    return result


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
    if platform.system() != "Linux" or not linux_arch():
        parser.error("Local deployment currently supports Linux x64/arm64 with a systemd user service")
    os.umask(0o077)
    root = state_path(args.root)
    with deployment_lock(root):
        previous, metadata, active = preflight(root, args.service)
        bundle = args.bundle.expanduser().resolve() if args.bundle else build(args, previous)
        deploy(root, args.service, bundle, previous, metadata, active, args.timeout)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, RuntimeError, OSError, sqlite3.Error, tarfile.TarError, subprocess.SubprocessError) as error:
        print("Local daemon: " + str(error), file=sys.stderr)
        sys.exit(1)
