# Tagged GitHub releases

Release tooling builds committed source from an existing `vX.Y.Z` or
`vX.Y.Z-rc.1` tag. The tag's version must equal `frontend/package.json` in that
commit. Building never creates/pushes tags, publishes assets, or deploys a daemon.

The same `scripts/release.py` commands run locally and in
[Tagged releases](../.github/workflows/releases.yml). They preserve the thin-client
boundary and use the existing Forge packager and Linux daemon Docker builder.

## Build locally

Build prerequisites: Git, Python 3.12+, Docker with Buildx and a Linux container
engine. Native client builds additionally require Node.js 24 and npm. Windows
needs Docker Desktop configured for Linux containers. No ASB connection is needed.

Commit the intended source and matching package version, then create the version
tag yourself. When changing the package version, keep its entry in the root npm
lockfile synchronized. The following examples assume that `v0.15.0` already exists
and names a commit declaring version `0.15.0`; substitute your chosen version.

On Windows, build the Windows client natively and both Linux assets through Docker:

```powershell
py -3 scripts/release.py build --tag v0.15.0 --directory "$HOME/.ao/release-builds/v0.15.0"
```

On Linux, the default builds the Linux client and daemon through Docker:

```sh
python3 scripts/release.py build --tag v0.15.0 --directory "$HOME/.ao/release-builds/v0.15.0"
```

Select individual targets with repeated `--target` flags:

```sh
python3 scripts/release.py build --tag v0.15.0 --target daemon-linux-x64 --directory "$HOME/.ao/release-builds/v0.15.0"
```

Supported targets: `daemon-linux-x64`, `client-linux-x64`, `client-windows-x64`,
`client-macos-arm64`, `client-macos-x64`. Windows/macOS clients require their native
OS and architecture; a Linux host cannot build the Windows client through this
tool. macOS defaults to its native client plus the Linux client and daemon through
Docker. Docker builds on ARM hosts require Linux x64 emulation. To build the Linux
client natively instead, use `--linux-client-builder native` on Linux x64.

Each target produces an archive, adjacent `.sha256`, and `.manifest.json`. The
manifest records the version, full source commit, source date, target, schema
compatibility, size, and checksum. Daemon runtime provenance remains in
`resources/asb-bundle.json` and the runtime's own version records. Client builds
run typechecking, thin-client tests and the packaged capability audit.

Builds use fresh exported source, never local edits or existing `node_modules`.
An existing target's output is refused rather than overwritten; use another output
directory for a rebuild. Completed targets remain if a later target fails. You
can build the missing target separately into the same directory. Keep that directory
dedicated to release assets. Combine different builders' artifacts only when their
tags and commits match.

## Verify and publish locally

Run verification, then smoke the daemon bundle on Linux x64 with scratch state:

```sh
python3 scripts/release.py verify --tag v0.15.0 --directory "$HOME/.ao/release-builds/v0.15.0"
python3 scripts/asb-container/smoke.py "$HOME/.ao/release-builds/v0.15.0/ao-daemon-v0.15.0-linux-x64.tar.gz"
```

Smoke verification checks Node, patched ACP, tmux sessions and fresh daemon readiness.
On Windows, run this smoke check in the Linux guest/host where the daemon will run,
or use Actions. Verify native desktop launch separately on each target OS; packaging
alone does not establish launch compatibility. Never disable the Electron sandbox.

Authenticate `gh` with access to the destination repository and permission to write
releases. Push your chosen tag explicitly before uploading. Local tools compare
the local tag, remote tag and manifest commit, then upload to a **draft**:

```sh
python3 scripts/release.py upload --tag v0.15.0 --repo nathanw-io/agent-orchestrator --directory "$HOME/.ao/release-builds/v0.15.0"
```

After inspecting the draft, publish the exact target set you intend to distribute:

```sh
python3 scripts/release.py publish --tag v0.15.0 --repo nathanw-io/agent-orchestrator --directory "$HOME/.ao/release-builds/v0.15.0" \
  --target daemon-linux-x64 --target client-linux-x64 --target client-windows-x64
```

On Windows use `py -3` and put the command on one line. A Linux-only release can
declare only its two targets. Publication requires the local directory to contain
exactly the declared targets, and the draft to contain exactly those verified files.
When several builders contributed assets, gather them into one local directory
before finalizing. Existing matching assets are skipped; conflicting or published
assets are never replaced. A release asset without a GitHub SHA-256 digest cannot
be automatically accepted. Published releases are treated as immutable; use a new
tag for additions or corrections. No automatic deployment or update is performed.

## GitHub Actions

Tag pushes run the five-target matrix. By default they save Actions artifacts only,
so pushing a tag for local publication does not cause a competing release upload.
For automatic publication on tag push, explicitly set repository variable
`AO_RELEASE_PUBLISH=true`. Alternatively dispatch the workflow with an existing tag
and `publish=true`. Manual dispatch with `publish=false` builds only.

The publisher waits for all five builds and daemon smoke verification. Only that
job has `contents: write`. PR/test workflows retain read-only release behavior.
Do not run local publishing and Actions publishing concurrently for the same tag;
use one owner for the draft. A locally published subset is never expanded by a later
Actions run: choose a new version for the complete matrix.

## Installation and boundaries

See [release installation](release-install.md); that guide ships in every archive.
Private repository release assets require authenticated downloads, for example
`gh release download TAG --repo OWNER/REPO --pattern 'ao-daemon-TAG-linux-x64*'`.
Agent-sandbox can select the fixed asset name, verify the checksum, and pass the
archive to its existing bundle deployment path; no source build is required.

Initial distribution uses unsigned portable archives. No Windows/macOS daemon,
Linux ARM/Windows ARM asset, MSI/DMG/deb installer, package-manager repository,
container registry image, automatic update feed, or bundled provider CLI is added.
Windows/macOS may require OS trust approval for unsigned downloads. Linux daemon
bundles use the existing Bookworm/glibc 2.36 baseline; Alpine/musl is unsupported.
Desktop compatibility follows the pinned Electron version and native verification;
cross-packaging is not proof of runtime compatibility.
