# Install Agent Orchestrator on Android

Use Android 9+ (API 28) and Android System WebView 115 or newer. The phone
runs the client. Your existing host keeps the daemon, Git, agents and queue.

## Download and verify

Open the same [GitHub release](https://github.com/nathjw/agent-orchestrator/releases)
as Desktop and the daemon. Choose a stable release unless you intend to test
a preview. Under **Assets**, download `ao-android-<tag>-universal.apk`,
`.apk.sha256` and `.apk.json` for that tag. Older releases may have no APK.
Only the APK goes on the phone.

Check the signed bytes against the release digest and sidecar. On Windows
use `Get-FileHash .\ao-android-v1.2.3-universal.apk -Algorithm SHA256` in
PowerShell. With Bash, GitHub CLI and Android SDK Build Tools on PATH, run
these commands in the download directory, substituting the selected tag.

```bash
tag=v1.2.3
apk="ao-android-$tag-universal.apk"
repo=nathjw/agent-orchestrator
sha256sum -c "$apk.sha256"
gh release verify-asset "$tag" "$apk" -R "$repo"
gh attestation verify "$apk" -R "$repo" --signer-workflow "$repo/.github/workflows/releases.yml"
apksigner verify --verbose --print-certs "$apk"
```

Require successful verification with v3 and one signer. Compare **Signer #1
certificate SHA-256 digest** to the publisher's independently recorded pin.
Check the manifest's `certificateSha256`, `sha256`, tag, source commit and
`applicationId` (`io.aoagents.android`). Stop on any discrepancy.

## Install, pair and update

1. Open the verified APK in Files or your browser. If prompted, allow that
   app to install unknown apps, tap **Install**, then revoke the permission.
   You can transfer a verified download from your computer by USB.
2. On Linux run `~/.ao/local-host/ao remote-host status` and
   `~/.ao/local-host/ao remote-host pair`. Keep the authenticated secondary
   listener reachable from the phone via a trusted private route or HTTPS.
   A Windows loopback tunnel only serves Windows. Keep the primary local.
3. Open **Pair a host**, enter a label and the reachable secondary origin,
   confirm it and enter the fresh eight-character code within ten minutes.
   Use a separate code for each device. See [connection security](security.md#android-connections)
   before trusting HTTP. Check **Verified** and `ao remote-host devices`.
   Close Desktop and reopen AO on the phone with the daemon and route running.
4. For upgrades open a verified higher-version APK with the same signer and
   tap **Update**. Leave app data intact to retain the encrypted pairing and
   drafts. Check **More → Settings → About** for version and source commit.

Debug and candidate installs have separate IDs. Install the release alongside
them and pair it independently. If an older local build used the production
ID with another key, verify the conflict before saving drafts elsewhere,
revoking its device on the host and uninstalling it. Uninstalling destroys
local credentials and drafts. For a downgrade, including a return from preview,
wait for a higher release. Never bypass signer or downgrade checks.

## Update the daemon from Android

Open **Settings → Connections → Daemon updates**. The host is the one named
in **Manage hosts**. You can also open **Daemon updates** under the selected
host in **Paired hosts**. To update another host, select it first. The gear
edits the saved connection. Desktop can stay closed.

- Opening the sheet reads the running version. **Check for updates** asks
  the host to look for a compatible release. A failed check may show a
  last known offer. A pinned installation must be updated on the host.
  The host's existing automatic update policy still applies.
- If an update is waiting for idle, expand **Active work** to refresh the
  activity details. **Keep waiting** just closes the sheet.
- **Update now** opens a review. Check the saved name, full address and
  version change. Save your work first. The red **Update now** skips the
  idle check once. Running agents, terminals and jobs may stop. You can't
  cancel a forced update or change its target after confirming. Future
  auto-update settings stay the same.

You can close the sheet during restart. Leave the route to the host available.
**Update verified** means the paired host confirmed a new successful result
and the requested running version. If a reply was lost, check status before
reviewing a retry. If the host rolled back or needs recovery, check its
[update logs and recovery steps](release-install.md#recovery).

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
N from 1 to 30. The combined workflow rejects other tag forms before manual tag creation.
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
keeps its code. All four commands reject collisions and descending codes.
The [release workflow](releases.md) serializes publication across tags and
checks the newest immutable Android manifest before upload and again before
publication. Late builds overtaken by another release fail. Ship changed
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

With KVM available, keep the variable exported and run the offline upgrade
suite used in PR CI. It installs the candidates directly on a fresh AVD.

```bash
sdkmanager emulator "system-images;android-35;google_apis;x86_64"
bash android/emulator-smoke.sh upgrade
```

The cold WebView pairs once with the loopback fixture. Android must reject
the foreign signer, then accept an in-place upgrade and reuse the credential,
unsent brief and explicitly selected regular spacing. Cold launch clears task filters. The Android PR jobs
retain only synthetic journey reports and images.
The Python suite also builds the production package ID with a short-lived test
key and verifies the complete signed directory, then discards it.

### Physical upgrade rehearsal

For the [Find N6 handoff](development.md#find-n6-handoff-check), use only the
disposable candidates from one run and a scratch pairing. Keep Windows Desktop
closed. Clean-install the old APK, pair once, change spacing and a project
filter, then leave a selected unsent brief. Verify the wrong signer is refused
and the old app still opens. Install the higher-version APK over the old one
without uninstalling or clearing storage. Confirm the same pairing reconnects,
the filter, spacing, text and selection return and no send or approval occurred.
Revoke the disposable device and remove the test app. Record versions and
pass/fail only. A passing AVD upgrade leaves this physical check outstanding.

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

The workflow supplies a single-line base64 PKCS12 store as described in
[owner setup](releases.md#configure-github-once). For offline **sign** only,
you can instead provision a private temporary file outside checkout, caches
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
