# Android APK candidates

Install the single universal APK with Android's package installer. Open a later
verified APK on the same device and choose **Update**. Keep the app installed
to preserve the Android Keystore pairing and scoped settings. Check **More →
Settings → About** for the version and source commit. A fresh install opens
pairing. Use a separate code and the [authenticated secondary address](security.md#android-connections).
Desktop can be closed. Android 9+ (API 28) and System WebView 115+ are required.

## Identity and order

The release ID is `io.aoagents.android`. Every preview and stable update must
use the same long-lived signing key and certificate. Before first publication,
back up the protected PKCS12 store with alias `ao` and record the lowercase
64-hex SHA-256 of its DER certificate in independent protected configuration.
Keep that pin across releases. A different key cannot update these installs.
Stop if the key is missing or the pin differs. Never generate a replacement
during a release. Debug, fixture and disposable candidate installs use the
separate suffixes `.debug`, `.fixture` and `.candidate`.

The exact Git tag supplies versionName without its leading `v`. Android
accepts `vM.m.p` with an optional `-alpha.N`, `-beta.N` or `-rc.N`.
Use canonical decimal integers, M from 0 to 20, m and p from 0 to 999,
N from 1 to 30. Other SemVer tags remain available to Desktop and daemon.
No aliases, truncation or hashing.

```text
versionCode = ((M * 1000 + m) * 1000 + p) * 100 + slot
slot = N (alpha), 30 + N (beta), 60 + N (rc), 100 (stable)
```

The inclusive range is 1 to 2,100,000,000. For example `v1.2.3-rc.1`
maps to 100200361 and `v1.2.3` to 100200400. See
[Android versioning](https://developer.android.com/studio/publish/versioning).

Pass the highest **published** Android versionCode across both channels as
`--previous-code`, zero only for the first release. A retry before publication
keeps its code. All three commands reject collisions and descending codes.
The publisher must serialize Android publication, refresh this value from
trusted published manifests under that lock and verify again immediately
before upload. Skip late builds overtaken by another release. Ship changed
bytes under a new higher tag. Never move a tag or replace a published APK.

## Local dry run

On Linux x64 use Git, Bash, Python 3.12+, Node 24, JDK 17 with keytool,
SHA-256 coreutils and the [Android SDK setup](development.md#android-debug-client).
Use platform 36, Build Tools 35.0.0, JAVA_HOME and ANDROID_HOME. Build from
the repository root. A clean Git export uses committed files only.

```bash
scratch=$(mktemp -d)
export AO_ANDROID_CANDIDATES="$scratch/candidates"
bash android/candidates.sh "$AO_ANDROID_CANDIDATES"
python3 -m unittest discover -s scripts -p test_android_release.py
```

This supplies `--test-only` to build, sign and verify two simulated tags from
HEAD. It repeats the preview build and compares the unsigned bytes.
It creates short-lived keys outside the output tree and deletes them on
exit. The `old` and `new` directories share a signer. The `wrong` directory
uses a second key. Use these only on disposable devices with scratch hosts.
They cannot update production or a different dry run. No tag is created.

With KVM and the [debug and fixture APKs](development.md#android-debug-client)
built, keep the variable exported and run the same offline emulator checks as CI.

```bash
sdkmanager emulator "system-images;android-35;google_apis;x86_64"
bash android/emulator-smoke.sh
```

The cold WebView pairs once with the loopback fixture. Android must reject
the foreign signer, then accept an in-place upgrade and reuse the credential,
project filter and compact spacing. The required Android PR job uploads nothing.

## Publisher interface

Run the following steps on separate clean workers with the same trusted script
and exact protected tag available locally. Verify the tag's commit against the
release event. Supply `TAG` and `PREVIOUS` as above, and `PIN` from protected
configuration. Use a new empty directory for each output. Keep signing material
absent from build and verification workers, including their caches.

```bash
# Build worker
python3 scripts/android_release.py build --tag "$TAG" --previous-code "$PREVIOUS" \
  --directory unsigned
```

The builder exports the tag, runs locked npm installation, the release JVM
test and Gradle assembly, inspects the package and writes `unsigned/unsigned.apk`.
Transfer this file privately and pass its printed digest as `UNSIGNED_SHA256`
through a trusted job output independent of the downloaded bytes.

```bash
# Isolated protected signing step
python3 scripts/android_release.py sign --tag "$TAG" --previous-code "$PREVIOUS" \
  --unsigned unsigned/unsigned.apk --unsigned-sha256 "$UNSIGNED_SHA256" \
  --certificate "$PIN" --directory signed

# Independent verification worker, with the refreshed published code
python3 scripts/android_release.py verify --tag "$TAG" --previous-code "$PREVIOUS" \
  --certificate "$PIN" --directory signed
```

For **sign** only, provision a private temporary file outside checkout, caches
and artifacts. Inject its path as `AO_ANDROID_KEYSTORE` and the common store
and key password as `AO_ANDROID_STORE_PASSWORD` via the protected environment.
Disable shell tracing, remove the store on exit and discard the worker. Use no
Gradle signing configuration. The script aligns before signing, checks the
pinned certificate and uses [apksigner](https://developer.android.com/tools/apksigner)
environment password inputs. Verification requires a valid v3 signature, one
pinned signer, alignment, release flags, AO launcher, exact package and build
identity, disabled WebView inspection and the local React entry. The APK has
no native libraries or split dependencies. Adding native libraries requires
ABI and 16 KiB page compatibility verification before lifting the rejection.

Only pass the verified `signed` directory to the publisher. It contains exactly
`ao-android-<tag>-universal.apk`, its `.apk.sha256` (lowercase SHA-256, two
spaces, filename and newline) and `.apk.json`. The formatVersion 1 manifest
has `tag`, `version`, `versionCode`, `sourceCommit`, `applicationId`, `testOnly`
(false), `file`, `size` in bytes, `sha256` of the final signed file and
`certificateSha256`. Disposable filenames begin with `ao-android-candidate-`.
None of these commands creates tags or publishes releases.
