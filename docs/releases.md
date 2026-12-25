# Release the client and daemon

## Configure GitHub once

- Enable **Settings → General → Releases → Enable release immutability**. Check that the repository plan supports artifact attestations.
- Protect `main` and `v*` tags with active rulesets. Limit tag creation to trusted publishers, including the release workflow, and prevent updates and deletion. Restrict changes to release workflows.
- Create the `release` environment under **Settings → Environments**. Allow the `main` branch and `v*` tags as separate rules. Require a trusted reviewer for deployment. Check the commit before approving tag creation and publication.

Publish a new stable version with the installers before using the README commands or the new Sandbox integration. Existing mutable releases are ineligible. A preview alone will not update GitHub’s latest stable release.

## From GitHub

1. Open [Tag and release client and daemon](https://github.com/nathjw/agent-orchestrator/actions/workflows/releases.yml) and click **Run workflow**.
2. Select protected `main` and enter an unused version tag.
   Use `v1.0.0` for a stable release or `v1.0.0-rc.1` for a preview.
3. To release Windows and Linux without waiting for Apple Silicon runners,
   check **Skip macOS ARM64 client and daemon builds**. Leave it unchecked to build all platforms.
4. Click **Run workflow**. It creates the tag at the selected commit and continues
   automatically to **Build and test** for each selected platform, then **Publish GitHub release**.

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
Linux ARM64 daemons are also available. Both Linux architectures support bare hosts and ASB. The tag sets the version in the build export.
Pull requests build temporary [Windows](windows-daemon.md) and Linux daemon installers. macOS builds run only for releases.

## What gets published

Platform builds run in parallel. The Windows client runs two Vitest shards on
its native runner against the same versioned export. Both must pass before packaging.
Each read-only build passes its tested files to the publisher via a one-day Actions artifact.
Once all selected builds pass, the publisher verifies the archives against the tag and adds
the installer feeds and the tagged client and daemon scripts for Bash and PowerShell.
The publisher uploads up to four missing assets at a time. Only this job can attest
the complete set. It then verifies up to four files at a time against the workflow,
ref and source commit. Any failure blocks publication. The publisher rechecks the
draft asset list and digests before publishing the
[release](https://github.com/nathjw/agent-orchestrator/releases).

Both components ship with the license and upstream acknowledgements. Desktop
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
For changed code or conflicting assets, use a new tag. Never move an existing tag.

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
