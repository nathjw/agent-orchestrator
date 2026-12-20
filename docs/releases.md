# Release the client and daemon

## From GitHub

1. Open [Tag and release client and daemon](https://github.com/nathjw/agent-orchestrator/actions/workflows/releases.yml) and click **Run workflow**.
2. Select `main` or a branch containing this workflow. Enter an unused version tag.
   Use `v1.0.0` for a stable release or `v1.0.0-rc.1` to test a branch without updating stable users.
   **The tag determines the channel, even on a branch.**
3. Click **Run workflow**. It creates the tag at the selected commit and continues
   automatically to **Build and test** for each platform, then **Publish GitHub release**.

## From Git

Alternatively, tag the commit you want to ship and push only that tag.

```sh
git tag v1.0.0 HEAD
git push origin refs/tags/v1.0.0
```

A `v*` tag push starts the same workflow. It validates the version and builds
clients and daemons for Windows x64, Linux x64, macOS Intel and Apple Silicon.
Linux ARM64 daemons are also available. Both Linux architectures support bare hosts and ASB. The tag sets the version in the build export.
Pull requests build temporary [Windows](windows-daemon.md) and [Mac](macos-daemon.md) daemon installers without publishing a release.

## What gets published

Each platform uploads its tested files directly to a draft, avoiding duplicate
storage in Actions. Once all nine platform jobs pass, the publisher verifies the archives
against the tag, adds the installer feeds, checks GitHub asset digests and publishes the
[release](https://github.com/nathjw/agent-orchestrator/releases).
Both components ship with the license and upstream acknowledgements. Desktop
archives include notices for bundled JavaScript, fonts and agent artwork
under `licenses/`.
Each archive has a SHA-256 file and build manifest. `ao-client.json`, `ao-daemon.json` (Linux x64),
`ao-daemon-linux-arm64.json` (Linux ARM64), `ao-daemon-windows.json` (Windows) and
`ao-daemon-macos.json` (Mac) list the exact files, sizes, hashes and compatibility for updaters.
Downloads rely on GitHub repository access and HTTPS. Checksums detect corruption.

For a transient failure use **Re-run failed jobs** on the original run.
For changed code or conflicting assets, use a new tag. Never move an existing tag.

## Verify a public release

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

On a Mac with Go from `backend/go.mod`, Node 24, npm, Python 3.12+ and
Xcode Command Line Tools, use the native target. For Intel substitute
`daemon-macos-x64`. Use an empty output directory.

```sh
python3 scripts/release.py build --tag v1.0.0 --target daemon-macos-arm64 --directory ./out
python3 scripts/releases/smoke-native.py ./out/ao-daemon-v1.0.0-macos-arm64.tar.gz
```
