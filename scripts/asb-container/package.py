#!/usr/bin/env python3
"""Container-only build checks and deterministic ASB host-bundle packaging."""
import gzip
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys
import tarfile


def output(args, **kwargs):
    return subprocess.check_output(args, text=True, **kwargs).strip()


def source_commit():
    commit = os.environ["SOURCE_COMMIT"]
    if not re.fullmatch(r"[0-9a-f]{40}", commit):
        raise ValueError("Expected a full source commit")
    return commit


def build_daemon():
    commit = source_commit()
    backend = Path("backend")
    required = re.search(r"^go (\S+)$", (backend / "go.mod").read_text(), re.MULTILINE)[1]
    if output(["go", "env", "GOVERSION"]) != "go" + required:
        raise ValueError("Update the Dockerfile Go image to match backend/go.mod")
    dependencies = output(["go", "list", "-tags", "ao_local", "-deps", "./cmd/ao"], cwd=backend)
    if any("/adapters/" in dep and "/unrealagent" in dep for dep in dependencies.splitlines()):
        raise ValueError("Local daemon still depends on the embedded Unreal provider")
    package = "github.com/aoagents/agent-orchestrator/backend/internal/cli"
    flags = (f"-s -w -X {package}.Version={os.environ['SOURCE_VERSION']} "
             f"-X {package}.Commit={commit} -X {package}.Date={os.environ['SOURCE_DATE']}")
    binary = Path("resources/daemon/ao").resolve()
    binary.parent.mkdir(parents=True, exist_ok=True)
    subprocess.run(["go", "build", "-tags", "ao_local", "-trimpath", "-buildvcs=false",
                    "-ldflags", flags, "-o", str(binary), "./cmd/ao"], cwd=backend, check=True)
    info = output(["go", "version", "-m", str(binary)])
    if not all(value in info for value in ("CGO_ENABLED=0", "ao_local", "GOOS=linux", "GOARCH=amd64")):
        raise ValueError("Daemon lacks static Linux x64 local-profile provenance")
    if commit not in output([str(binary), "version"]):
        raise ValueError("Daemon source version does not match the bundle")


def package_bundle(root, destination, commit, compatibility):
    acp = json.loads((root / "acp-runtime/.ao-acp-runtime.json").read_text())
    tmux = json.loads((root / "tmux/VERSIONS.json").read_text())
    if not re.fullmatch(r"[0-9a-f]{64}", acp.get("signature", "")):
        raise ValueError("ACP runtime is missing its build signature")
    if tmux.get("platform") != "linux" or tmux.get("arch") != "x64":
        raise ValueError("Expected a Linux x64 tmux runtime")
    if not re.fullmatch(r"ao-sqlite-[0-9a-f]{40}", compatibility):
        raise ValueError("Expected the source migration-tree compatibility marker")
    browser = json.loads((root / "browser/manifest.json").read_text())
    if browser.get("target") != "linux/amd64" or not (root / "browser/install.py").is_file():
        raise ValueError("Expected the pinned Linux x64 browser runtime installer")
    with (root / "browser/chrome.deb").open("rb") as source:
        if hashlib.file_digest(source, "sha256").hexdigest() != browser.get("sha256"):
            raise ValueError("Browser runtime package checksum does not match")
    for executable in ("daemon/ao", "acp-runtime/node/bin/node", "tmux/bin/tmux"):
        path = root / executable
        if not path.is_file() or not os.access(path, os.X_OK):
            raise ValueError("Missing bundle executable: " + executable)
    for adapter in ("index.js", "acp-agent.js"):
        if not (root / "acp-runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist" / adapter).is_file():
            raise ValueError("Missing patched Claude ACP adapter: " + adapter)
    metadata = {"formatVersion": 1, "profile": "ao_local", "sourceCommit": commit,
                "compatibility": compatibility, "runtimeSourceCommit": commit,
                "acpSignature": acp["signature"], "tmux": tmux,
                "builder": "docker-bookworm", "target": "linux/amd64", "browser": browser}
    # Previous-release compatibility belongs to ASB's deployment receipt, not a
    # portable artifact built without contacting the destination host.
    (root / "asb-bundle.json").write_text(json.dumps(metadata, indent=2) + "\n")
    destination.mkdir(parents=True, exist_ok=True)
    artifact = destination / (commit + "-local-linux-x64.tar.gz")
    with artifact.open("wb") as target, gzip.GzipFile(filename="", fileobj=target, mode="wb", mtime=0) as zipped:
        with tarfile.open(fileobj=zipped, mode="w", format=tarfile.GNU_FORMAT) as archive:
            for path in (root, *sorted(root.rglob("*"))):
                header = archive.gettarinfo(str(path), arcname=path.relative_to(root.parent).as_posix())
                if not (header.isfile() or header.isdir() or header.issym()):
                    raise ValueError("Unsupported runtime file: " + str(path))
                if header.issym():
                    if Path(header.linkname).is_absolute() or not path.resolve().is_relative_to(root.resolve()):
                        raise ValueError("Runtime symlink leaves resources: " + str(path))
                header.mode = 0o777 if header.issym() else (0o700 if header.isdir() or path.stat().st_mode & stat.S_IXUSR else 0o600)
                header.uid = header.gid = header.mtime = 0
                header.uname = header.gname = ""
                if header.isfile():
                    with path.open("rb") as data:
                        archive.addfile(header, data)
                else:
                    archive.addfile(header)
    digest = hashlib.sha256(artifact.read_bytes()).hexdigest()
    artifact.with_suffix(".gz.sha256").write_text(digest + "  " + artifact.name + "\n")
    print("Complete ASB bundle: " + artifact.name + " (SHA-256 " + digest + ")", flush=True)
    return artifact


if __name__ == "__main__":
    os.umask(0o077)
    if sys.argv[1] == "daemon":
        build_daemon()
    elif sys.argv[1] == "package":
        package_bundle(Path("resources"), Path("artifacts"), source_commit(), os.environ["SCHEMA_COMPATIBILITY"])
    else:
        raise ValueError("Expected daemon or package")
