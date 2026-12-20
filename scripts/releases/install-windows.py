"""Install a verified daemon for the signed-in Windows user."""
import argparse
import json
import msvcrt
import os
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import time
import winreg

RUN_KEY = r"Software\Microsoft\Windows\CurrentVersion\Run"
VALUE = "AgentOrchestratorDaemon"
LAUNCHER = r"""@echo off
setlocal DisableDelayedExpansion
set "AO_DATA_DIR=%~dp0data"
set "AO_RUN_FILE=%~dp0running.json"
set "AO_ACP_RUNTIME_DIR=%~dp0current\resources\acp-runtime"
set "AO_DAEMON_UPDATE_MODE=pinned"
"%~dp0current\resources\daemon\ao.exe" %*
"""


def login_command():
    powershell = Path(os.environ["SystemRoot"]) / "System32/WindowsPowerShell/v1.0/powershell.exe"
    return (f'"{powershell}" -NoProfile -NonInteractive -WindowStyle Hidden '
            r'''-Command "& (Join-Path $HOME '.ao\local-host\ao.cmd') daemon"''')


def check_login(key, update):
    try:
        existing = winreg.QueryValueEx(key, VALUE)
    except FileNotFoundError:
        existing = None
    if existing != ((login_command(), winreg.REG_SZ) if update else None):
        raise ValueError("Unexpected Windows login entry. Check the daemon installation.")


def start(root):
    cli = root / "ao.cmd"
    log = root / "startup.log"
    with log.open("wb") as out:
        process = subprocess.Popen([cli, "daemon"], cwd=Path.home(), stdin=subprocess.DEVNULL,
                                   stdout=out, stderr=out, creationflags=subprocess.CREATE_NO_WINDOW)
    deadline = time.monotonic() + 60
    while process.poll() is None and time.monotonic() < deadline:
        result = subprocess.run([cli, "status", "--json"], capture_output=True, timeout=8)
        status = json.loads(result.stdout) if result.returncode == 0 else {}
        if status.get("state") == "ready":
            if not Path(status["executablePath"]).samefile(root / "current/resources/daemon/ao.exe"):
                raise ValueError("Another daemon answered the readiness check")
            return
        time.sleep(0.5)
    raise ValueError(f"Startup failed. Check {log} and {root}/data/daemon.log")


def unsafe_part(part):
    if part in ("", ".", "..") or "\\" in part or ":" in part or part.endswith((" ", ".")):
        return True
    return os.path.isreserved(part) if hasattr(os.path, "isreserved") else Path(part).is_reserved()


def unpack(bundle, stage):
    with tarfile.open(bundle, "r:gz") as packed:
        for entry in packed:
            parts = entry.name.split("/")
            if (parts[0] != "resources" or not (entry.isdir() or entry.isfile())
                    or any(unsafe_part(p) for p in parts)):
                raise ValueError("Unexpected Windows archive member")
            packed.extract(entry, stage, filter="data")
    resources = stage / "resources"
    info = json.loads((resources / "BUILD_INFO.json").read_bytes())
    daemon = resources / "daemon/ao.exe"
    if info["sourceCommit"] not in subprocess.check_output([daemon, "version"], text=True):
        raise ValueError("Unexpected daemon build")
    acp = resources / "acp-runtime"
    subprocess.run([acp / "node/node.exe", "--check",
                    acp / "node_modules/@agentclientprotocol/claude-agent-acp/dist/acp-agent.js"], check=True)
    return info


def activate(root, stage, update, foreground, from_tag):
    if not update:
        root.mkdir()
        (root / "data").mkdir()
        (root / "ao.cmd").write_text(LAUNCHER, encoding="ascii")
        if foreground:
            (root / "foreground").touch()

    # Match backend/internal/datadirlock/flock_windows.go, including its byte beyond EOF.
    with (root / "data/daemon.lock").open("a+b") as lock:
        lock.seek(1 << 30)
        try:
            msvcrt.locking(lock.fileno(), msvcrt.LK_NBLCK, 1)
        except OSError as error:
            raise ValueError("Stop the daemon before updating") from error
        current = root / "current"
        if update:
            previous = json.loads((current / "resources/BUILD_INFO.json").read_bytes())
            if previous["tag"] != from_tag or previous["target"] != "daemon-windows-x64":
                raise ValueError("Active release changed during update")
            old = root / from_tag
            current.rename(old)
        try:
            stage.rename(current)
        except OSError:
            if update:
                old.rename(current)
            raise


def install(bundle, update, foreground, from_tag):
    root = Path.home() / ".ao/local-host"
    if root.is_symlink() or root.is_junction() or root.exists() != update:
        raise ValueError("Expected an existing Windows install for --update" if update else
                         f"Refusing to replace {root}. See the Windows update instructions.")
    if update:
        if (any(p.is_symlink() or p.is_junction() for p in (root / "current", root / "data", root / "ao.cmd"))
                or (root / "ao.cmd").read_text(encoding="ascii") != LAUNCHER):
            raise ValueError("Unrecognized Windows installation")
        foreground = (root / "foreground").exists()

    root.parent.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=root.parent) as tmp:
        stage = Path(tmp) / "current"
        info = unpack(bundle, stage)
        if foreground:
            activate(root, stage, update, foreground, from_tag)
        else:
            with winreg.CreateKeyEx(winreg.HKEY_CURRENT_USER, RUN_KEY, access=winreg.KEY_READ | winreg.KEY_WRITE) as key:
                check_login(key, update)
                activate(root, stage, update, foreground, from_tag)
                if not update:
                    winreg.SetValueEx(key, VALUE, 0, winreg.REG_SZ, login_command())

    print(f"Installed {info['tag']} under {root}", flush=True)
    if foreground:
        print(r'Start in PowerShell with & "$HOME\.ao\local-host\ao.cmd" daemon')
    else:
        start(root)
        print(r'Ready. Pair in PowerShell with & "$HOME\.ao\local-host\ao.cmd" remote-host enable --loopback-only')


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--bundle", required=True, type=Path)
    parser.add_argument("--update", action="store_true")
    parser.add_argument("--foreground", action="store_true")
    parser.add_argument("--from-tag")
    args = parser.parse_args()
    if args.update != bool(args.from_tag):
        parser.error("Updates require the previous tag")
    try:
        install(args.bundle, args.update, args.foreground, args.from_tag)
    except (ValueError, KeyError, OSError, tarfile.TarError, subprocess.SubprocessError) as error:
        sys.exit(f"Windows daemon installation failed: {error}")
