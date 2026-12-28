# Release Desktop, daemon and Android

## Configure GitHub once

- Enable **Settings → General → Releases → Enable release immutability**. Check that the repository plan supports artifact attestations.
- Protect `main` and `v*` tags with active rulesets. Limit tag creation to trusted publishers, including the release workflow, and prevent updates and deletion. Restrict changes to release workflows.
- Create the `release` environment under **Settings → Environments**. Allow the `main` branch and `v*` tags as separate rules. Require a trusted reviewer for deployment. Check the commit before approving tag creation and publication.

Publish a new stable version with the installers before using the README commands or the new Sandbox integration. Existing mutable releases are ineligible. A preview alone will not update GitHub’s latest stable release.

### Android signing identity

Use a trusted offline machine. If you already distribute this app, recover
the original store and certificate. For a first-ever identity only, generate
one long-lived PKCS12 private key with JDK 17 in a private directory outside
any checkout. Use a strong unique password when prompted. The key and store
use the same password. Record the lowercase SHA-256 of the DER certificate
independently and make it available to installers over a trusted channel.

```bash
umask 077
keytool -genkeypair -storetype PKCS12 -keystore ao.p12 -alias ao -keyalg RSA -keysize 4096 -validity 36500 -dname "CN=Agent Orchestrator"
keytool -exportcert -keystore ao.p12 -alias ao -file ao.der
sha256sum ao.der
```

Keep encrypted offline backups in separate locations, store the password
separately and test recovery by exporting the same certificate from a restored
copy. On loss or compromise stop publication. Restore and compare the pin
before resuming. A replacement key cannot upgrade existing installs. Losing
the key can force uninstall, loss of local drafts and fresh pairing.

In **Settings → Environments → release**, configure these values only there.

| Kind | Name | Value |
| --- | --- | --- |
| Secret | `AO_ANDROID_KEYSTORE_BASE64` | Single-line base64 of the PKCS12 file with alias `ao` |
| Secret | `AO_ANDROID_STORE_PASSWORD` | Common store and private-key password |
| Variable | `AO_ANDROID_CERTIFICATE_SHA256` | Independently recorded 64 lowercase hex characters without colons |

Use a secure input channel. For example, on a trusted provisioning machine
with GitHub CLI and OpenSSL, pipe the encoding directly with tracing disabled.
Use the environment UI for the password and public pin.

```bash
openssl base64 -A -in ao.p12 | gh secret set AO_ANDROID_KEYSTORE_BASE64 --env release --repo nathjw/agent-orchestrator
```

Never put the store, encoding or password in source, logs, build caches,
workflow inputs or artifacts. Review the workflow on the selected commit
as well as the protected main signing code before granting environment access.

## From GitHub

### First release checklist

1. Open [Tag and release Desktop, daemon and Android](https://github.com/nathjw/agent-orchestrator/actions/workflows/releases.yml) and click **Run workflow**.
2. Select protected `main` and enter an unused version tag.
   Use `v1.0.0` for a stable release or `v1.0.0-rc.1` for a preview.
   Check [Android tag limits and order](android-release.md#identity-and-order).
   Both channels share a monotonically increasing versionCode.
3. To release Android, Windows and Linux without waiting for Apple Silicon runners,
   check **Skip macOS ARM64 client and daemon builds**. Leave it unchecked to build all platforms.
4. Click **Run workflow** once. Check the selected commit before approving
   preparation, signing and publication. Preparation checks for both secrets,
   pin format and version conflicts before creating the tag and draft. A wrong
   password, alias, debug key or pin mismatch at signing leaves a draft.
5. Wait for **Verify published release** to pass. Check the single release
   contains `ao-android-<tag>-universal.apk`, its `.apk.sha256` and `.apk.json`
   alongside the installers. [Verify, install and pair](android-release.md)
   on a phone. On the next release check **Update** preserves pairing.

Skipping macOS omits both Mac archives, the Mac entry in `ao-client.json` and
`ao-daemon-macos.json`. Mac users can still install the latest compatible release.
Use a new tag to ship macOS later. Direct tag pushes always build all platforms.

## From Git

Alternatively, push a protected tag for a commit on `main`. The workflow checks ancestry before preparing the draft.

```sh
git tag v1.0.0 HEAD
git push origin refs/tags/v1.0.0
```

A `v*` tag push starts the same workflow. It validates the version and builds
clients and daemons for Windows x64, Linux x64 and macOS on Apple Silicon.
It includes the universal Android APK and the Linux ARM64 daemon. Both Linux architectures support bare hosts and ASB. The tag sets the version in the build export.
Pull requests build temporary [Windows](windows-daemon.md) and Linux daemon installers. macOS builds run only for releases.

## What gets published

Platform builds run in parallel from shallow checkouts of the selected tag.
Each builder checks the commit before exporting source. Windows and Linux clients
use a shared queue of thin-client tests with four workers per native runner.
macOS uses two workers. The full native test command must pass before packaging.
Each read-only build passes its tested files to the publisher via a one-day Actions artifact.
The Android build exports the tagged commit and runs the release test with
Node 24, Temurin 17, SDK 36 and Build Tools 35.0.0. A separate read-only
`release` job uses protected main to validate the source and the unsigned
APK against the build job digest. Signing can start while other platforms
are still building. If a later platform fails, a signed APK may already exist
as a one-day workflow artifact. Publication still requires all selected platforms
and signing to succeed. Only the signing step receives the key material. It
decodes the store into private temporary storage and removes it on exit. No Gradle or tagged scripts run on the signer. The publisher checks
the signed APK independently. Android stays out of installer feeds.

Once all selected builds pass, the publisher verifies the archives against the tag and adds
the installer feeds and the tagged client and daemon scripts for Bash and PowerShell.
The publisher uploads up to four missing assets at a time. Only this job can attest
the complete set. The publisher fetches Sigstore trusted roots once with
`gh attestation trusted-root` and shares that file across up to four parallel
verifiers. Each checks the bundle against the file, workflow, ref and source
commit. Any failure blocks publication. The publisher rechecks the
draft asset list and digests before publishing the
[release](https://github.com/nathjw/agent-orchestrator/releases).

Desktop and daemon ship with the license and upstream acknowledgements. Desktop
archives include notices for bundled JavaScript, fonts and agent artwork
under `licenses/`.
Each archive has a SHA-256 file and build manifest. `ao-client.json`, `ao-daemon.json` (Linux x64),
`ao-daemon-linux-arm64.json` (Linux ARM64), `ao-daemon-windows.json` (Windows) and
`ao-daemon-macos.json` (Mac) list the exact files, sizes, hashes and compatibility for updaters.
Public installs and managed updates rely on GitHub’s HTTPS release API. They require immutable releases and check feed and archive digests before installation. They do not perform local Sigstore verification. The private bootstrap commands also verify the signed release attestation.

The read-only **Verify published release** job retries for about two minutes if
GitHub hasn't made the release attestation available yet. Other errors fail
immediately. If the attestation is still pending, use **Re-run failed jobs**
on the original run to repeat verification without publishing again.
If upload stops partway, rerun failed jobs with the same artifacts. Existing
assets must have identical GitHub digests. If configuration was missing before
tag creation, fix it and retry. For changed code, expired artifacts or
conflicting assets, use a new higher tag. Never move an existing tag.

## Verify a public release

With a current GitHub CLI, substitute the actual tag and downloaded filename to verify both the GitHub release and the build workflow.

```sh
gh release verify-asset v1.2.3 install-client.sh -R nathjw/agent-orchestrator
gh attestation verify install-client.sh -R nathjw/agent-orchestrator --signer-workflow nathjw/agent-orchestrator/.github/workflows/releases.yml
```

On a clean machine without GitHub CLI credentials, follow the README to install
both components. Check the app name and icon, pair a test host, start a task
and reconnect. Check a subsequent release with the desktop and the daemon
updaters separately. Verify that the quick start selects the latest compatible
stable release on each platform and skips previews unless explicitly requested.

## Local build only

With Git, Python 3.12+, Docker Buildx and an existing tag, build the Linux
daemon without publishing. For a native client install Node 24 and npm too.

```sh
python3 scripts/release.py build --tag v1.0.0 --target daemon-linux-x64 --directory ./out
python3 scripts/release.py verify --tag v1.0.0 --target daemon-linux-x64 --directory ./out
```

Use `--target daemon-linux-arm64` to build and verify the ARM64 variant.

On Windows x64 with Git for Windows, Go from `backend/go.mod`, Node 24, npm
and Python 3.12+, run in PowerShell 7+ with an empty output directory.
The published Windows installer needs only PowerShell 7+, Git and Windows tar.

```powershell
python scripts/release.py build --tag v1.0.0 --target daemon-windows-x64 --directory ./out
python scripts/releases/smoke-native.py ./out/ao-daemon-v1.0.0-windows-x64.tar.gz
```

On an Apple Silicon Mac with Go from `backend/go.mod`, Node 24, npm, Python 3.12+
and Xcode Command Line Tools, use an empty output directory.

```sh
python3 scripts/release.py build --tag v1.0.0 --target daemon-macos-arm64 --directory ./out
python3 scripts/releases/smoke-native.py ./out/ao-daemon-v1.0.0-macos-arm64.tar.gz
```
