"""Install a native CI artifact into a throwaway home and pair a real device."""
import json
import os
from pathlib import Path
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request


def pair(cli, env, tag):
    output = subprocess.check_output([cli, "remote-host", "enable", "--loopback-only"],
                                     env=env, text=True, timeout=20)
    base = re.search(r"^Address: (http://127\.0\.0\.1:\d+)$", output, re.M)[1] + "/api/v1"
    code = re.search(r"^Pairing code: (\S+)$", output, re.M)[1]
    host = re.search(r"^Host ID: (\S+)$", output, re.M)[1]
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with opener.open(base + "/identity", timeout=5) as res:
        if json.load(res)["hostId"] != host:
            raise ValueError("Unexpected host identity")
    try:
        opener.open(base + "/projects", timeout=5)
    except urllib.error.HTTPError as error:
        if error.code != 401:
            raise
    else:
        raise ValueError("Remote project API allowed an anonymous request")
    headers = {"X-AO-Expected-Host-ID": host, "Authorization": "Bearer " + code}
    request = urllib.request.Request(base + "/remote-host/devices", headers=headers, method="POST")
    with opener.open(request, timeout=5) as res:
        device = json.load(res)
    if device["hostId"] != host or not device["token"]:
        raise ValueError("Pairing failed")
    headers["Authorization"] = "Bearer " + device["token"]
    with opener.open(urllib.request.Request(base + "/projects", headers=headers), timeout=5) as res:
        if res.status != 200:
            raise ValueError("Paired device cannot read projects")
    with opener.open(urllib.request.Request(base + "/daemon-update", headers=headers), timeout=5) as res:
        status = json.load(res)
        if status["mode"] != "pinned" or status["installedTag"] != tag:
            raise ValueError("A foreground build must report its version and stay pinned")


def smoke(bundle):
    windows = sys.platform == "win32"
    # Shared Windows temp directories may grant other users write access.
    # Use an isolated profile with private ancestors for the credential store.
    with tempfile.TemporaryDirectory(dir=Path.home() if windows else "/tmp", prefix="ao native ") as tmp:
        root = Path(tmp) / ".ao/local-host"
        cli = root / ("ao.cmd" if windows else "ao")
        with socket.socket() as probe:
            probe.bind(("127.0.0.1", 0))
            port = probe.getsockname()[1]
        env = {"HOME": tmp, "PATH": os.environ["PATH"], "AO_PORT": str(port)}
        source = Path(__file__).resolve().parents[2]
        if windows:
            # Python 3.13+ grants OWNER RIGHTS on mkdtemp directories. Give the
            # empty fixture the same inherited ACL as a normal profile child.
            subprocess.run(["icacls.exe", tmp, "/reset"], check=True, stdout=subprocess.DEVNULL)
            # Use only the native PowerShell bootstrap. Exclude Git Bash and Python from PATH.
            git = Path(shutil.which("git.exe")).resolve()
            pwsh = Path(shutil.which("pwsh.exe")).resolve()
            path = [git.parent, pwsh.parent, Path(os.environ["SystemRoot"]) / "System32"]
            if dotnet := shutil.which("dotnet.exe"):
                path.append(Path(dotnet).parent)  # PowerShell installed as a .NET tool
            install = [pwsh, "-NoProfile", "-NonInteractive", "-File", source / "install-daemon.ps1",
                       "-Bundle", bundle, "-Foreground"]
            env.update(USERPROFILE=tmp, APPDATA=tmp, LOCALAPPDATA=tmp, TEMP=tmp, TMP=tmp,
                       PROCESSOR_ARCHITECTURE=os.environ["PROCESSOR_ARCHITECTURE"], PATHEXT=os.environ["PATHEXT"],
                       SystemRoot=os.environ["SystemRoot"], ComSpec=os.environ["ComSpec"],
                       PATH=os.pathsep.join(map(str, path)))
        else:
            install = ["bash", source / "install-daemon.sh", "--bundle", bundle, "--foreground"]
        subprocess.run(install, check=True, env=env)
        resources = root / "current/resources"
        acp = resources / "acp-runtime"
        subprocess.run([acp / ("node/node.exe" if windows else "node/bin/node"), "--check",
                        acp / "node_modules/@agentclientprotocol/claude-agent-acp/dist/acp-agent.js"], check=True)
        process = subprocess.Popen([cli, "daemon"], env=env, cwd=tmp, stdin=subprocess.DEVNULL,
                                   creationflags=subprocess.CREATE_NO_WINDOW if windows else 0)
        try:
            deadline = time.monotonic() + 60
            while time.monotonic() < deadline:
                if process.poll() is not None:
                    raise ValueError("Daemon exited before readiness")
                result = subprocess.run([cli, "status", "--json"], capture_output=True, env=env, timeout=8)
                status = json.loads(result.stdout) if result.returncode == 0 else {}
                if status.get("state") == "ready":
                    binary = resources / ("daemon/ao.exe" if windows else "daemon/ao")
                    if ((not windows and status["pid"] != process.pid) or status["port"] != port
                            or not Path(status["executablePath"]).samefile(binary)):
                        raise ValueError("Unexpected daemon process")
                    if windows:
                        log = (root / "data/daemon.log").read_text(encoding="utf-8")
                        if "native event spool" in log or "Codex account store initialization failed" in log:
                            raise ValueError("Private Windows state initialization failed")
                    pair(cli, env, json.loads((resources / "BUILD_INFO.json").read_bytes())["tag"])
                    print("Native installer, daemon readiness, access control and device pairing passed")
                    return
                time.sleep(0.5)
            raise ValueError("Daemon readiness timed out")
        finally:
            if windows:
                subprocess.run([cli, "stop"], env=env, timeout=20)
            else:
                process.terminate()
            try:
                process.wait(timeout=15)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()


if __name__ == "__main__":
    smoke(Path(sys.argv[1]).resolve())
