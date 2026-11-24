#!/usr/bin/env python3
"""Verify an exported Linux bundle against empty data, without installing it."""
import hashlib
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.request


def smoke(bundle):
    expected = bundle.with_suffix(".gz.sha256").read_text().split()[0]
    with bundle.open("rb") as source:
        if hashlib.file_digest(source, "sha256").hexdigest() != expected:
            raise ValueError("Bundle checksum mismatch")
    with tempfile.TemporaryDirectory(prefix="ao-bundle-smoke-") as temporary:
        stage = Path(temporary)
        with tarfile.open(bundle) as archive:
            archive.extractall(stage, filter="data")
        resources = stage / "resources"
        metadata = json.loads((resources / "asb-bundle.json").read_text())
        if metadata.get("profile") != "ao_local" or metadata.get("sourceCommit") != metadata.get("runtimeSourceCommit"):
            raise ValueError("Not a self-contained private bundle")
        daemon = str(resources / "daemon/ao")
        node = str(resources / "acp-runtime/node/bin/node")
        tmux = str(resources / "tmux/bin/tmux")
        for command in ([daemon, "version"], [node, "--version"], [tmux, "-V"],
                        [node, "--check", str(resources / "acp-runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist/acp-agent.js")]):
            subprocess.run(command, check=True, timeout=30)
        tmux_command = [tmux, "-S", str(stage / "tmux.sock"), "-f", "/dev/null"]
        try:
            subprocess.run([*tmux_command, "new-session", "-d", "-s", "bundle-smoke", "sleep 60"], check=True, timeout=15)
            result = subprocess.check_output([*tmux_command, "display-message", "-p", "#{session_name}"], text=True, timeout=15)
            if result.strip() != "bundle-smoke":
                raise ValueError("Bundled tmux cannot create/control a session")
        finally:
            subprocess.run([*tmux_command, "kill-server"], check=False, timeout=15)
        with socket.socket() as probe:
            probe.bind(("127.0.0.1", 0))
            port = probe.getsockname()[1]
        env = dict(os.environ, AO_DATA_DIR=str(stage / "data"), AO_RUN_FILE=str(stage / "data/running.json"),
                   AO_PORT=str(port), AO_TMUX_BINARY=tmux, AO_ACP_RUNTIME_DIR=str(resources / "acp-runtime"))
        with (stage / "daemon.log").open("w+") as log:
            process = subprocess.Popen([daemon, "daemon"], env=env, stdout=log, stderr=log)
            try:
                deadline = time.monotonic() + 60
                while time.monotonic() < deadline:
                    if process.poll() is not None:
                        raise ValueError("Scratch daemon exited during startup")
                    result = subprocess.run([daemon, "status", "--json"], env=env, capture_output=True, text=True, timeout=10)
                    status = json.loads(result.stdout) if result.returncode == 0 else {}
                    if status.get("state") == "ready":
                        if Path(status["executablePath"]).resolve() != Path(daemon).resolve():
                            raise ValueError("Readiness reported a different executable")
                        # Ignore inherited proxies for this strictly loopback probe.
                        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
                        with opener.open(f"http://127.0.0.1:{port}/api/v1/projects", timeout=5) as response:
                            if response.status != 200:
                                raise ValueError("Scratch project API is unavailable")
                        print("Bundle smoke passed: Node, patched ACP, tmux and fresh-data daemon readiness")
                        return
                    time.sleep(0.5)
                raise ValueError("Scratch daemon did not become ready")
            except BaseException:
                log.seek(0)
                print(log.read()[-16000:], file=sys.stderr)
                raise
            finally:
                process.terminate()
                try:
                    process.wait(timeout=15)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait(timeout=5)


if __name__ == "__main__":
    smoke(Path(sys.argv[1]).resolve())
