import base64
import hashlib
import io
import json
import os
import re
from pathlib import Path
import secrets
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch
from types import SimpleNamespace
import zipfile

import android_release as apk
import release
from release_feed import version_key


class AndroidReleaseTest(unittest.TestCase):
    def test_numeric_order_and_bounds(self):
        tags = ["v0.0.0-alpha.1", "v0.0.0-alpha.9", "v0.0.0-alpha.10", "v0.0.0-alpha.30",
                "v0.0.0-beta.1", "v0.0.0-beta.30", "v0.0.0-rc.1", "v0.0.0-rc.30",
                "v0.0.0", "v0.0.1-alpha.1", "v0.0.9", "v0.0.10", "v0.9.999", "v0.10.0",
                "v0.999.999", "v1.0.0-alpha.1", "v1.2.3-rc.1", "v1.2.3", "v20.999.999"]
        self.assertEqual(tags, sorted(tags, key=version_key))
        codes = [apk.version_code(t, 0) for t in tags]
        self.assertEqual(codes, sorted(set(codes)))
        self.assertEqual((codes[0], codes[-1]), (1, 2_100_000_000))
        self.assertEqual(apk.version_code("v1.2.3", 100200361), 100200400)

    def test_rerun_before_publication_and_collision_after(self):
        tag = "v1.2.3-rc.1"
        self.assertEqual(apk.version_code(tag, 10), apk.version_code(tag, 11))
        for high_water in (-1, 100200361, 100200400, 2100000001):
            with self.assertRaisesRegex(ValueError, "published"):
                apk.version_code(tag, high_water)

    def test_rejects_aliases_overflow_and_unsupported_qualifiers(self):
        for tag in ("v21.0.0", "v1.1000.0", "v1.2.1000", "v1.2.3-rc.31", "v1.2.3-alpha.0",
                    "v1.2.3-rc.01", "v1.2.03", "1.2.3", "v1.2.3+foo", "v1.2.3-beta", "v1.2.3-ci.5.1"):
            with self.subTest(tag=tag), self.assertRaises(ValueError):
                apk.version_code(tag, 0)
        self.assertLess(version_key("v1.2.3-ci.5.1"), version_key("v1.2.3"))

    def test_production_uses_exact_tag_and_requires_signing_inputs(self):
        with patch.object(apk, "source_info", return_value={"sourceCommit": "a"*40}) as resolve:
            info = apk.identity("v1.2.3", 0, False)
            resolve.assert_called_once_with("v1.2.3")
            self.assertEqual(info["applicationId"], "io.aoagents.android")
            self.assertEqual(info["sourceCommit"], "a"*40)
            with self.assertRaisesRegex(ValueError, "required"):
                apk.sign(None, info, None, None)

    def test_signing_failure_cleans_private_store_and_redacts_errors(self):
        with tempfile.TemporaryDirectory() as tmp:
            unsigned = Path(tmp) / "candidate"
            unsigned.write_bytes(b"fixture")
            info = apk.production_identity("v1.2.3", 0, "a" * 40)
            args = SimpleNamespace(unsigned=unsigned, unsigned_sha256=apk.digest(unsigned),
                                   certificate="b" * 64)
            stores = []
            def listing(command, **kwargs):
                store = command[command.index("-keystore") + 1]
                stores.append(store)
                self.assertEqual(store.read_bytes(), b"fixture")
                if os.name == "posix":
                    self.assertEqual(store.stat().st_mode & 0o777, 0o600)
                self.assertNotIn("private-password", str(command))
                self.assertNotIn(apk.ENCODED_STORE, kwargs["env"])
                raise subprocess.CalledProcessError(1, command, stderr=b"private-password")
            with patch.object(apk, "check_unsigned"), patch.object(apk, "sdk", return_value="zipalign"), \
                    patch.object(apk, "run") as tools, patch.object(apk, "output", side_effect=listing):
                for encoded in ("malformed!", base64.b64encode(b"fixture").decode()):
                    with self.assertRaises(ValueError) as failure:
                        apk.sign(args, info, None, "private-password", encoded)
                    self.assertNotIn("private-password", str(failure.exception))
                self.assertEqual(len(stores), 1)
                self.assertFalse(stores[0].parent.exists())
                self.assertTrue(all(call.args[0][0] == "zipalign" for call in tools.call_args_list))

    def test_debug_test_multiple_and_unpinned_signers_fail(self):
        pin = "a" * 64
        report = ("Verified using v3 scheme (APK Signature Scheme v3): true\n"
                  f"Signer #1 certificate DN: CN=Release\nSigner #1 certificate SHA-256 digest: {pin}")
        apk.check_signer(report, pin, False)
        for invalid in ("", report.replace(pin, "b"*64), report.replace("Release", "Android Debug"),
                        report.replace("CN=Release", apk.TEST_DN), report + "\n" + report.replace("#1", "#2")):
            with self.assertRaises(ValueError):
                apk.check_signer(invalid, pin, False)
        with self.assertRaises(ValueError):
            apk.check_signer(report, pin, True)

    def test_rejects_debuggable_test_and_split_manifests(self):
        info = apk.identity("v1.2.3", 0, True)
        badge = ("package: name='io.aoagents.android.candidate' versionCode='100200400' versionName='1.2.3' "
                 "\nsdkVersion:'28'\ntargetSdkVersion:'36'\napplication: label='AO Candidate' icon='res/icon.png'"
                 "\nlaunchable-activity: name='io.aoagents.android.MainActivity'")
        tree = "A: android:allowBackup(0x01010280)=(type 0x12)0x0\n"
        apk.check_manifest(info, badge, tree)
        for extra in ("A: android:debuggable", "A: android:testOnly", "E: instrumentation", "A: split"):
            with self.assertRaises(ValueError):
                apk.check_manifest(info, badge, tree + extra)
        for value in (".candidate", "100200400", "1.2.3", "MainActivity"):
            with self.assertRaises(ValueError):
                apk.check_manifest(info, badge.replace(value, "other"), tree)

    def test_rejects_debug_bridges_and_invalid_apk(self):
        call = "invoke-static {v3}, Landroid/webkit/WebView;.setWebContentsDebuggingEnabled:(Z)V"
        dex = "const/4 v3, #int 0 // #0\n" + call
        apk.check_webview(dex)
        enable = "const/4 v3, #int 1 // #1\n" + call.replace("invoke-static", "invoke-static/range")
        for invalid in (dex.replace("#int 0", "#int 1"), dex.replace("{v3}", "{v4}"),
                        dex + "\n" + enable, dex + "\n" + call, dex + ";.addJavascriptInterface:", ""):
            with self.subTest(dex=invalid), self.assertRaises(ValueError):
                apk.check_webview(invalid)
        with self.assertRaises(zipfile.BadZipFile):
            apk.inspect(io.BytesIO(b"invalid"), {})


@unittest.skipUnless(os.environ.get("AO_ANDROID_CANDIDATES"), "requires disposable signed APKs")
class SignedAPKTest(unittest.TestCase):
    def setUp(self):
        self.root = Path(os.environ["AO_ANDROID_CANDIDATES"])
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.folder = shutil.copytree(self.root / "new", Path(self.temp.name) / "signed")
        self.path, = self.folder.glob("*.apk")
        self.info = apk.identity("v1.2.3", 100200361, True)
        self.cert = json.loads(self.path.with_suffix(".apk.json").read_bytes())["certificateSha256"]

    def test_packaged_launcher(self):
        def dump(kind, *args):
            return apk.output([apk.sdk("aapt"), "dump", kind, self.path, *args])

        # Follow the merged manifest into the compiled resources. Both launcher
        # choices must resolve to the same adaptive XML, even on round devices.
        manifest = dump("xmltree", "AndroidManifest.xml")
        normal, = re.findall(r"android:icon\(.*?\)=@(0x\w+)", manifest)
        self.assertEqual(re.findall(r"android:roundIcon\(.*?\)=@(0x\w+)", manifest), [normal])
        resources = dump("resources")
        self.assertIn(f"resource {normal} {self.info['applicationId']}:mipmap/ic_launcher:", resources)
        self.assertNotIn(":drawable/icon:", resources)
        # Release optimization shortens paths, so use the packaged icon path.
        path, = re.findall(r"application: label='[^']+' icon='([^']+)'", dump("badging"))
        icon = dump("xmltree", path)
        self.assertEqual(re.findall(r"E: ([\w-]+)", icon), ["adaptive-icon", "background", "foreground", "monochrome"])
        layers = re.findall(r"android:drawable\(.*?\)=@(0x\w+)", icon)
        self.assertEqual(len(layers), 3)
        names = ("color/launcher_background", "drawable/launcher_keys", "drawable/launcher_monochrome")
        for ref, name in zip(layers, names):
            self.assertIn(f"resource {ref} {self.info['applicationId']}:{name}:", resources)
        self.assertRegex(resources, r":color/launcher_background: .*d=0xff212039 ")

    def test_production_package_with_disposable_signing_identity(self):
        # Exercise the real production ID, launcher and publisher verifier without
        # creating a Git ref or uploading a production-shaped test APK.
        root = Path(self.temp.name)
        info = apk.production_identity("v1.2.3", 100200361, self.info["sourceCommit"])
        apk.build(root, info)
        signed = root / "output"
        signed.mkdir()
        store = root / "temporary.p12"
        password = secrets.token_hex(24)
        env = dict(os.environ, AO_ANDROID_STORE_PASSWORD=password)
        apk.run(["keytool", "-genkeypair", "-alias", "ao", "-keyalg", "RSA", "-keysize", "2048",
                 "-validity", "2", "-dname", "CN=Ephemeral APK Test", "-keystore", store,
                 "-storetype", "PKCS12", "-storepass:env", apk.PASSWORD], env=env)
        der = apk.run(["keytool", "-exportcert", "-keystore", store, "-alias", "ao",
                       "-storepass:env", apk.PASSWORD], capture_output=True, env=env).stdout
        pin = hashlib.sha256(der).hexdigest()
        encoded = base64.b64encode(store.read_bytes()).decode()
        unsigned = root / "unsigned.apk"
        args = SimpleNamespace(unsigned=unsigned, unsigned_sha256=apk.digest(unsigned),
                               directory=signed, certificate="0" * 64)
        with self.assertRaisesRegex(ValueError, "expected certificate"):
            apk.sign(args, info, None, password, encoded)
        self.assertFalse(list(signed.iterdir()))
        args.certificate = pin
        apk.sign(args, info, None, password, encoded)
        source = dict(info, sourceDate="fixture", schemaCompatibility="ao-sqlite-" + "b"*40)
        with patch.object(release, "source_info", return_value=source), patch.dict(os.environ, {apk.PIN: pin}):
            manifest, = release.verify(signed, info["tag"], ["android"])
        self.assertEqual(manifest["file"], "ao-android-v1.2.3-universal.apk")
        self.assertEqual(manifest["applicationId"], "io.aoagents.android")
        self.assertFalse(manifest["testOnly"])

    def test_checksum_manifest_extra_file_and_changed_source(self):
        for suffix in (".apk.sha256", ".apk.json"):
            sidecar = self.path.with_suffix(suffix)
            saved = sidecar.read_bytes()
            sidecar.write_bytes(b"invalid")
            with self.assertRaisesRegex(ValueError, "checksum|manifest"):
                apk.verify(self.folder, self.info, self.cert)
            sidecar.write_bytes(saved)
        with self.assertRaisesRegex(ValueError, "commit"):
            apk.verify(self.folder, dict(self.info, sourceCommit="0"*40), self.cert)
        (self.folder / "extra").touch()
        with self.assertRaisesRegex(ValueError, "only"):
            apk.verify(self.folder, self.info, self.cert)

    def test_sign_rejects_modified_unsigned_input_and_resigning(self):
        args = SimpleNamespace(unsigned=self.root / "stable/unsigned.apk", unsigned_sha256="0" * 64)
        with self.assertRaisesRegex(ValueError, "SHA-256 mismatch"):
            apk.sign(args, self.info, "unused", "unused")
        with self.assertRaisesRegex(ValueError, "unsigned"):
            apk.check_unsigned(self.path, self.info)

    def test_invalid_signatures_even_with_recomputed_sidecars(self):
        for contents in ((self.root / "stable/unsigned.apk").read_bytes(), self.path.read_bytes() + b"modified"):
            self.path.write_bytes(contents)
            data = dict(**self.info, file=self.path.name, sha256=apk.digest(self.path), size=len(contents),
                        certificateSha256=self.cert)
            apk.write_json(self.path.with_suffix(".apk.json"), data)
            self.path.with_suffix(".apk.sha256").write_text(f"{data['sha256']}  {self.path.name}\n")
            with self.assertRaises(subprocess.CalledProcessError):
                apk.verify(self.folder, self.info, self.cert)

    def test_missing_entry_native_code_and_fixture_files(self):
        with zipfile.ZipFile(self.path) as source:
            for extra in ("lib/x86/libtest.so", "assets/demo.html", None):
                with zipfile.ZipFile(io.BytesIO(), "w") as broken:
                    for name in source.namelist():
                        if name.startswith("assets/") and (extra or not name.endswith(".js")):
                            broken.writestr(name, source.read(name))
                    if extra:
                        broken.writestr(extra, b"unexpected")
                    with self.assertRaises(ValueError):
                        apk.check_assets(broken, self.info)
