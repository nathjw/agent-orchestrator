"""Install a Mac CI artifact into a short throwaway HOME and pair a real device."""
import json
import os
from pathlib import Path
import re
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request


def pair(cli, env):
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


def smoke(bundle):
    with tempfile.TemporaryDirectory(dir="/tmp", prefix="ao-mac-") as tmp:
        root = Path(tmp) / ".ao/local-host"
        cli = root / "ao"
        with socket.socket() as probe:
            probe.bind(("127.0.0.1", 0))
            port = probe.getsockname()[1]
        env = {"HOME": tmp, "PATH": os.environ["PATH"], "AO_PORT": str(port)}
        installer = Path(__file__).resolve().parents[2] / "install-daemon.sh"
        subprocess.run(["bash", installer, "--bundle", bundle, "--foreground"], check=True, env=env)
        resources = root / "current/resources"
        acp = resources / "acp-runtime"
        subprocess.run([acp / "node/bin/node", "--check",
                        acp / "node_modules/@agentclientprotocol/claude-agent-acp/dist/acp-agent.js"], check=True)
        process = subprocess.Popen([cli, "daemon"], env=env, cwd=tmp, stderr=subprocess.DEVNULL)
        try:
            deadline = time.monotonic() + 60
            while time.monotonic() < deadline:
                if process.poll() is not None:
                    raise ValueError("Mac daemon exited before readiness")
                result = subprocess.run([cli, "status", "--json"], capture_output=True, env=env, timeout=8)
                status = json.loads(result.stdout) if result.returncode == 0 else {}
                if status.get("state") == "ready":
                    if (status["pid"] != process.pid or status["port"] != port
                            or not Path(status["executablePath"]).samefile(resources / "daemon/ao")):
                        raise ValueError("Unexpected daemon process")
                    pair(cli, env)
                    print("Mac installer, daemon readiness, access control and device pairing passed")
                    return
                time.sleep(0.5)
            raise ValueError("Mac daemon readiness timed out")
        finally:
            process.terminate()
            try:
                process.wait(timeout=15)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()


if __name__ == "__main__":
    smoke(Path(sys.argv[1]).resolve())
