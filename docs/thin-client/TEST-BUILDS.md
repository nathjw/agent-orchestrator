# Private test builds

The **Private test builds** GitHub Actions workflow builds this fork's remote-only
desktop and complete private remote daemon on relevant pull requests and manual
runs. Both components run for ready pull requests to `main` that change desktop,
backend, runtime or build sources; draft pull requests are skipped. Opening,
updating, reopening or marking a pull request ready starts the build.
Manual runs default to both components; either checkbox can be cleared to build
only one. The workflow uses read-only repository permissions and needs no signing,
Cloud or ASB credentials. It creates downloadable test artifacts, with no release
publication, automatic update or deployment.

## Enabled workflows (2026-11-26)

At the owner's request, repository-wide GitHub Actions is enabled and only
**Private test builds** and **Private ASB bundle** are active. The other 21
registered workflows remain individually `disabled_manually`. All workflow
definitions remain in `.github/workflows` for future use.

The repository's action dependency policy is `allowed_actions: all`, explicitly
approved by the owner so the enabled builds can load GitHub's checkout, setup
and artifact actions. The private workflow definitions still pin every action
to its exact commit SHA.

GitHub stores these enabled/disabled settings outside Git. Pushing a commit does
not enable them. This branch records the selected enablement; opening its ready
PR to `main` triggers the combined test build because this guide is a watched path.

## Start a build

GitHub Actions must be enabled for the repository before either trigger can run.
For a manual run, once `.github/workflows/private-test-builds.yml` is on the default
branch, open **Actions → Private test builds → Run workflow**, choose the branch
to test and start the run. The command-line equivalent is:

```bash
gh workflow run private-test-builds.yml --ref main
```

Use `-f desktop=false` for only the daemon or `-f daemon=false` for only the
desktop. The existing **Private ASB bundle** workflow also remains independently
dispatchable. These commands do not change repository Actions settings.

The build checks out the run's exact commit. Pull request builds record GitHub's
tested merge commit. Desktop downloads include that SHA
in their names and `BUILD_INFO.json`; daemon provenance is in
`resources/asb-bundle.json`. The desktop retains its source package version, so
use the commit to distinguish test builds. Artifacts expire after **seven days**.

## Download and run the desktop

Open the completed run and download the artifact for your machine:

| Artifact prefix | Machine | Inner archive |
| --- | --- | --- |
| `ao-remote-test-linux-x64` | Linux x64 | `.tar.gz` |
| `ao-remote-test-win32-x64` | Windows x64 | `.zip` |
| `ao-remote-test-darwin-arm64` | Apple Silicon Mac | `.zip` |
| `ao-remote-test-darwin-x64` | Intel Mac | `.zip` |

GitHub wraps each artifact in a download zip. Extract that first, then extract
the inner app archive beside its `.sha256` file. On Linux verify the inner archive
with `sha256sum -c <archive>.sha256`; on macOS use
`shasum -a 256 -c <archive>.sha256`; on Windows compare
`Get-FileHash -Algorithm SHA256 <archive>` with the `.sha256` contents.

Linux: extract the inner archive with `tar -xzf <archive>.tar.gz`. macOS: use
Archive Utility or `ditto -x -k <archive>.zip <destination>` to preserve the app
bundle. Windows: use Extract All on the inner zip.

Keep the extracted directory together. From its root, launch:

```bash
./run-thin-client.sh
```

On Windows, use PowerShell 7.4+:

```powershell
.\run-thin-client.ps1
```

No source checkout, Node, Go or local daemon is needed to run the desktop.
The launchers retain the isolated `~/.ao/thin-client` profile; set the absolute
`AO_THIN_DATA_DIR` override to use a disposable test profile. Linux retains its
normal Chromium sandbox requirements and reuses a configured system helper
where available. No sandbox is disabled by the build or launcher.

These are unsigned test packages. macOS Gatekeeper or Windows SmartScreen may
require the user's explicit approval to run a downloaded app. Signing and
notarization are outside this workflow. Pair a remote host through **Remote
hosts** as usual; the desktop never starts or installs the bundled daemon.

Every desktop target runs the complete thin-client unit suite, frontend
typecheck, thin packaging and the excluded-capability audit before upload.
This workflow does not perform an interactive Electron smoke test.

## Download the remote daemon

Download `ao-local-linux-x64-<commit>` from the same run. It contains the complete
`ao_local` Linux x64 daemon bundle and checksum, including ACP/Node, tmux and
the pinned remote browser payload. Its existing job runs packaging-boundary
tests, builds in Docker, and verifies all components with a fresh-data scratch
daemon before upload. It never contacts a real ASB host or installs a service.

To install a downloaded bundle into ASB, use the separate deployment command
from an existing checkout:

```bash
./deploy-asb-daemon.sh agent-sandbox --bundle /path/to/bundle.tar.gz
```

See the [daemon guide](https://github.com/nathanw-io/agent-orchestrator/blob/main/docs/thin-client/DAEMON.md)
and [container build guide](https://github.com/nathanw-io/agent-orchestrator/blob/main/docs/thin-client/CONTAINER-BUILD.md)
for host requirements, separate same-host service setup, deployment and rollback.
These source links also work from this guide's copy inside a downloaded archive.
