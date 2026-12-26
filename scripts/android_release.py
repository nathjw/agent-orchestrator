#!/usr/bin/env python3
"""Build from Git, sign separately, and verify Android publisher inputs offline."""
import argparse
import base64
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile
import zipfile

from release import ROOT, digest, output, run, source_info, write_json
from release_feed import TAG

APP = "io.aoagents.android"
PASSWORD = "AO_ANDROID_STORE_PASSWORD"
STORE = "AO_ANDROID_KEYSTORE"
ENCODED_STORE = "AO_ANDROID_KEYSTORE_BASE64"
PIN = "AO_ANDROID_CERTIFICATE_SHA256"
TEST_DN = "CN=AO Disposable Candidate"


def version_code(tag, previous):
    if not TAG.fullmatch(tag):
        raise ValueError("Invalid release tag")
    core, _, preview = tag[1:].partition("-")
    major, minor, patch = map(int, core.split("."))
    if major > 20 or minor > 999 or patch > 999:
        raise ValueError("Android version out of range")
    slot = 100
    if preview:
        match = re.fullmatch(r"(alpha|beta|rc)\.([1-9]|[12][0-9]|30)", preview)
        if not match:
            raise ValueError("Unsupported Android prerelease")
        slot = {"alpha": 0, "beta": 30, "rc": 60}[match[1]] + int(match[2])
    code = ((major * 1000 + minor) * 1000 + patch) * 100 + slot
    if not 0 <= previous < code <= 2_100_000_000:
        raise ValueError("Android versionCode must exceed the highest published code")
    return code


def certificate_pin():
    pin = os.environ.get(PIN, "")
    if not re.fullmatch("[a-f0-9]{64}", pin):
        raise ValueError(f"Set {PIN} to the lowercase SHA-256 of the release certificate")
    return pin


def identity(tag, previous, test):
    commit = (output(["git", "-C", ROOT, "rev-parse", "HEAD"]) if test
              else source_info(tag)["sourceCommit"])
    info = production_identity(tag, previous, commit)
    if test:
        info.update(applicationId=APP + ".candidate", testOnly=True)
    return info


def production_identity(tag, previous, commit):
    return dict(formatVersion=1, tag=tag, version=tag[1:], sourceCommit=commit,
                versionCode=version_code(tag, previous), applicationId=APP, testOnly=False)


def sdk(tool):
    return Path(os.environ["ANDROID_HOME"]) / "build-tools/35.0.0" / tool


def check_manifest(info, badging, tree):
    expected = (f"package: name='{info['applicationId']}' versionCode='{info['versionCode']}' "
                f"versionName='{info['version']}' ")
    label = "AO Candidate" if info["testOnly"] else "Agent Orchestrator"
    if (not badging.startswith(expected) or "sdkVersion:'28'" not in badging
            or "targetSdkVersion:'36'" not in badging
            or f"launchable-activity: name='{APP}.MainActivity'" not in badging
            or f"application: label='{label}' icon='res/" not in badging):
        raise ValueError("Unexpected Android package, version, SDK or launcher")
    if (not re.search(r"android:allowBackup\(.*?\)=\(type 0x12\)0x0$", tree, re.M)
            or re.search(r"A: (?:android:)?(?:debuggable|testOnly|isSplitRequired|split|versionCodeMajor)\b"
                         r"|E: (?:instrumentation|uses-split|profileable)\b", tree)):
        raise ValueError("Unsafe release flags or split APK")


def check_assets(apk, info):
    names = set(apk.namelist())
    if len(names) != len(apk.namelist()) or any(n.startswith("lib/") or n.endswith(".so") for n in names):
        raise ValueError("Duplicate APK entries or unverified native libraries")
    html = apk.read("assets/index.html").decode()
    for key, value in (("version", info["version"]), ("commit", info["sourceCommit"])):
        if re.findall(f'<meta name="ao-{key}" content="([^"]*)">', html) != [value]:
            raise ValueError(f"Incorrect bundled {key}")
    scripts = re.findall(r'<script type="module" crossorigin src="/(assets/index-[\w-]+\.js)">', html)
    styles = re.findall(r'<link rel="stylesheet" crossorigin href="/(assets/index-[\w-]+\.css)">', html)
    logos = [n for n in names if re.fullmatch(r"assets/assets/ao-logo-[\w-]+\.svg", n)]
    if len(scripts) != 1 or len(styles) != 1 or len(logos) != 1 or html.count("<script") != 1:
        raise ValueError("Missing or unexpected bundled React entry")
    web = {"assets/index.html", "assets/" + scripts[0], "assets/" + styles[0], logos[0]}
    profiles = {"assets/dexopt/baseline.prof", "assets/dexopt/baseline.profm"}
    if {n for n in names if n.startswith("assets/")} - profiles != web or not all(apk.getinfo(n).file_size for n in web):
        raise ValueError("Unexpected or missing packaged assets")
    js = apk.read("assets/" + scripts[0])
    if (not all(s in js for s in (b"aoBootstrap", b"Pair a host", b"ao-commit", logos[0][6:].encode()))
            or any(s in js for s in (b"Compare tile providers", b"fixture-row", b"@vite/client", b"react-refresh"))):
        raise ValueError("Expected production React bundle")


def check_webview(dex):
    # Count the target independently of opcode and register syntax, including
    # adjacent calls and invoke-static/range. D8 emits a literal false for AO.
    target = "Landroid/webkit/WebView;.setWebContentsDebuggingEnabled:"
    disabled = r"const/4 (v\d+), #int 0 [^\n]*\n[^\n]*invoke-static \{\1\}, " + re.escape(target)
    if (dex.count(target) != 1 or not re.search(disabled, dex)
            or ";.addJavascriptInterface:" in dex or "Landroidx/test/" in dex):
        raise ValueError("Expected production WebView with debugging disabled")


def inspect(path, info):
    with zipfile.ZipFile(path) as apk:
        check_assets(apk, info)
    check_webview(output([sdk("dexdump"), "-d", path], errors="replace"))
    check_manifest(info, output([sdk("aapt"), "dump", "badging", path]),
                   output([sdk("aapt"), "dump", "xmltree", path, "AndroidManifest.xml"]))


def check_unsigned(path, info):
    if b"APK Sig Block 42" in path.read_bytes():
        raise ValueError("Expected unsigned APK")
    with zipfile.ZipFile(path) as apk:
        if any(re.fullmatch(r"META-INF/[^/]+\.(SF|RSA|DSA|EC)", name, re.I) for name in apk.namelist()):
            raise ValueError("Unexpected JAR signature")
    inspect(path, info)


def build(directory, info):
    with tempfile.TemporaryDirectory(prefix="ao-android-") as tmp:
        source = Path(tmp) / "source"
        archive = Path(tmp) / "source.tar"
        run(["git", "-C", ROOT, "archive", "--output", archive, info["sourceCommit"]])
        with tarfile.open(archive) as packed:
            packed.extractall(source, filter="data")
        run(["npm", "ci", "--ignore-scripts", "--prefer-offline", "--no-audit"], cwd=source)
        run(["android/gradlew", "-p", "android", "-PaoVersion=" + info["version"],
             "-PaoCode=" + str(info["versionCode"]), "-PaoCommit=" + info["sourceCommit"],
             "-PaoDisposable=" + str(info["testOnly"]).lower(),
             ":app:testReleaseUnitTest", "--tests", "*ReleaseIdentityTest", ":app:assembleRelease"], cwd=source)
        folder = source / "android/app/build/outputs/apk/release"
        unsigned = folder / "app-release-unsigned.apk"
        if list(folder.rglob("*.apk")) != [unsigned]:
            raise ValueError("Expected exactly one universal unsigned APK")
        check_unsigned(unsigned, info)
        shutil.copyfile(unsigned, directory / "unsigned.apk")
        print("Unsigned SHA-256", digest(unsigned))


def check_signer(report, certificate, test):
    fingerprints = re.findall(r"^Signer #\d+ certificate SHA-256 digest: (\w+)$", report, re.M)
    subjects = re.findall(r"^Signer #\d+ certificate DN: (.+)$", report, re.M)
    if "Verified using v3 scheme (APK Signature Scheme v3): true" not in report:
        raise ValueError("Expected APK Signature Scheme v3")
    if fingerprints != [certificate] or len(subjects) != 1:
        raise ValueError("Expected one pinned signing certificate")
    check_subject(subjects[0], test)


def check_subject(subject, test):
    if "debug" in subject.lower() or (subject == TEST_DN) != test:
        raise ValueError("Debug or wrong signing identity")


def metadata(path, info, certificate):
    report = output([sdk("apksigner"), "verify", "--verbose", "--print-certs", path])
    check_signer(report, certificate, info["testOnly"])
    run([sdk("zipalign"), "-c", "-P", "16", "4", path])
    inspect(path, info)
    return dict(**info, file=path.name, sha256=digest(path), size=path.stat().st_size,
                certificateSha256=certificate)


def filename(info):
    component = "android-candidate" if info["testOnly"] else "android"
    return f"ao-{component}-{info['tag']}-universal.apk"


def verify(directory, info, certificate):
    name = filename(info)
    files = list(directory.iterdir())
    if ({f.name for f in files} != {name, name + ".sha256", name + ".json"}
            or any(f.is_symlink() or not f.is_file() for f in files)):
        raise ValueError("Expected only the APK, checksum and manifest")
    data = verify_files(directory, info, certificate)
    print("Verified", name, data["sha256"])


def verify_files(directory, info, certificate):
    name = filename(info)
    data = metadata(directory / name, info, certificate)
    if (directory / (name + ".sha256")).read_bytes() != f"{data['sha256']}  {name}\n".encode():
        raise ValueError("Incorrect signed APK checksum")
    if (directory / (name + ".json")).read_bytes() != (json.dumps(data, indent=2) + "\n").encode():
        raise ValueError("Incorrect signed APK manifest")
    return data


def check_candidate(path, sha256, info):
    if path.is_symlink() or not path.is_file():
        raise ValueError("Expected a regular unsigned APK file")
    if digest(path) != sha256:
        raise ValueError("Unsigned SHA-256 mismatch")
    check_unsigned(path, info)


def sign(args, info, store, password, encoded=None):
    if bool(store) == bool(encoded) or not password:
        raise ValueError(f"Exactly one of {STORE} or {ENCODED_STORE} and {PASSWORD} required")
    with tempfile.TemporaryDirectory() as tmp:
        unsigned = Path(tmp) / "unsigned.apk"
        shutil.copyfile(args.unsigned, unsigned)
        check_candidate(unsigned, args.unsigned_sha256, info)
        aligned = Path(tmp) / "aligned.apk"
        run([sdk("zipalign"), "-P", "16", "4", unsigned, aligned])
        name = filename(info)
        signed = Path(tmp) / name
        signing_env = {**os.environ, PASSWORD: password}
        if encoded:
            store = Path(tmp) / "ao.p12"
            store.touch(mode=0o600)
            try:
                store.write_bytes(base64.b64decode(encoded, validate=True))
            except ValueError:
                raise ValueError(f"Invalid {ENCODED_STORE}, expected single-line base64") from None
        try:
            # Reject a pinned debug key before it signs anything. Never log
            # keytool output, passwords, or material supplied by the store.
            listing = output(["keytool", "-J-Duser.language=en", "-list", "-v", "-storetype", "PKCS12",
                              "-keystore", store, "-alias", "ao", "-storepass:env", PASSWORD],
                             env=signing_env, stdin=subprocess.DEVNULL)
            owner = re.search(r"^Owner: (.+)$", listing, re.M)
            fingerprint = re.search(r"^\s*SHA256: ([A-F0-9:]+)$", listing, re.M)
            if (not owner or not fingerprint or "Entry type: PrivateKeyEntry" not in listing
                    or fingerprint[1].replace(":", "").lower() != args.certificate):
                raise ValueError("Keystore does not match the expected certificate or private key")
            check_subject(owner[1], info["testOnly"])
            run([sdk("apksigner"), "sign", "--ks", store, "--ks-key-alias", "ao",
                 "--ks-pass", "env:" + PASSWORD, "--key-pass", "env:" + PASSWORD,
                 "--v1-signing-enabled", "false", "--v4-signing-enabled", "false", "--out", signed, aligned],
                env=signing_env, stdin=subprocess.DEVNULL, capture_output=True)
        except subprocess.CalledProcessError:
            raise ValueError("Signing failed. Check PKCS12 alias ao, store/key password and Build Tools") from None
        finally:
            if encoded:
                store.unlink(missing_ok=True)
        data = metadata(signed, info, args.certificate)
        shutil.copyfile(signed, args.directory / name)
        (args.directory / (name + ".sha256")).write_bytes(f"{data['sha256']}  {name}\n".encode())
        write_json(args.directory / (name + ".json"), data)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(required=True, dest="command")
    for op in ("build", "check", "sign", "verify"):
        cmd = commands.add_parser(op)
        cmd.add_argument("--tag", required=True)
        cmd.add_argument("--previous-code", required=True, type=int)
        if op != "check":
            cmd.add_argument("--directory", required=True, type=Path)
        cmd.add_argument("--test-only", action="store_true", help="Use HEAD and the isolated candidate ID")
        if op in ("sign", "verify"):
            cmd.add_argument("--certificate", required=True, help="Pinned lowercase SHA-256 of signing certificate DER")
        if op in ("check", "sign"):
            cmd.add_argument("--unsigned", required=True, type=Path)
            cmd.add_argument("--unsigned-sha256", required=True)
    args = parser.parse_args()
    store, password = os.environ.pop(STORE, None), os.environ.pop(PASSWORD, None)
    encoded = os.environ.pop(ENCODED_STORE, None)
    if args.command != "sign" and (store or password or encoded):
        parser.error("Signing material is only permitted for sign")
    if args.command in ("sign", "verify") and not re.fullmatch("[a-f0-9]{64}", args.certificate):
        parser.error("Invalid signing certificate SHA-256")
    info = identity(args.tag, args.previous_code, args.test_only)
    if args.command == "check":
        check_candidate(args.unsigned, args.unsigned_sha256, info)
        return
    if args.command == "verify":
        verify(args.directory, info, args.certificate)
        return
    args.directory.mkdir(parents=True, exist_ok=True)
    if any(args.directory.iterdir()):
        parser.error("Output directory must be empty")
    if args.command == "build":
        build(args.directory, info)
    else:
        sign(args, info, store, password, encoded)


if __name__ == "__main__":
    try:
        main()
    except subprocess.CalledProcessError as error:
        raise SystemExit(f"{Path(error.cmd[0]).name} failed ({error.returncode})") from None
    except (KeyError, ValueError, OSError, zipfile.BadZipFile, tarfile.TarError) as error:
        raise SystemExit(str(error)) from None
