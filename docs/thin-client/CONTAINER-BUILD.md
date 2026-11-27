# Self-contained ASB bundle builds

The same bundle can update an existing Linux x64 local host with
`./deploy-local-daemon.sh --bundle /path/to/bundle.tar.gz`. Without `--bundle`,
that command builds the working directory, reusing matching installed runtimes
or selecting Docker automatically. See [local deployment](DAEMON.md#daemon-on-the-desktops-host).

To build from an installed local runtime without installing anything, use
`./build-asb-daemon.sh --builder reuse --local-runtime "$HOME/.ao/local-host/current/resources"`.
The shared builder still compares every ACP/tmux source input before reusing it.

The complete bundle also carries a checksum-pinned remote browser package and
Ubuntu ASB installer (`scripts/asb-browser`). Nothing executes or installs that
browser on the build/desktop OS. ASB config prepares it before bundle activation
with its bounded verification timeout; see DAEMON.md for required ASB/config
commits. Update the browser manifest during security refreshes. Runtime-reuse
builds may reuse ACP/tmux while staging the browser pin from the selected source.

## Plan

Replace the default runtime-reuse build with a Docker BuildKit build. A fresh
checkout must produce a complete private Linux x64 host bundle without contacting
ASB or relying on a previous Orchestrator installation. Keep the existing root
shell/PowerShell build and deploy entry points, and preserve the explicit legacy
runtime-reuse option for machines that need it.

Use the existing pinned ACP and tmux build scripts inside a Debian Bookworm
container, whose glibc is older than the Ubuntu ASB guest. Compile the Go daemon
with `CGO_ENABLED=0` and `ao_local`; reject the embedded Unreal dependency. Ship
the daemon, ACP runtime (including Node and patched adapters), tmux and its
licenses, the pinned remote ASB Chrome payload/installer, and bundle provenance.
Do not build or ship Electron, Cloud tooling, desktop browser execution, or
provider CLI executables.

Build a snapshot of the current working directory by default, including modified
tracked files and new source files. Send only the required source paths to
Docker, without `.git`, credentials, local state, build outputs or host runtime
files. Ignored files, untracked environment/key/credential files and untracked
non-source binaries are excluded. A temporary Git index creates a deterministic
local snapshot object; the user's branch, commits and index stay unchanged. An
explicit `--ref` selects committed source instead. Resolve source version and storage compatibility on the host; do not give
the builder private Git credentials or access to the ASB service/data directory.
Export a checksummed tarball through BuildKit's local exporter. Cache independent
Go, ACP and native builds so ordinary daemon changes do not rebuild everything.

Deployment remains the existing `asb harness orchestrator --bundle` transaction:
validate, upload, stage, activate, verify, and retain compatible rollback. Build
and deploy should be one root command, while a build alone must need no sandbox.
Validate command routing and failure handling with isolated fakes, then perform
a real container build and execute the resulting components against scratch
data. Preserve the running production daemon during build verification.

## Maintenance seams

- Root build/deploy scripts and `scripts/asb-daemon.py` own host orchestration.
- `scripts/asb-container/` owns the container recipe and bundle packaging.
- `frontend/scripts/build-acp-runtime*.mjs`, `frontend/acp-runtime/`, and the tmux
  scripts remain the runtime source of truth; do not duplicate their pins/patches.
- `backend/go.mod` remains the Go version source of truth. A version bump must
  update the container image pin too; validation must reject mismatched versions.
- ASB owns installation and lifecycle. This workflow changes neither listener
  authentication nor the private security profile nor the desktop artifact.

## Commands

Install Git, Python 3.11+, and Docker Desktop with Linux containers (or Engine
with Buildx). Deployment also needs the configured, updated ASB CLI.

With Ubuntu's `docker.io` package, install `docker-buildx` as well. The invoking
user must be able to run both `docker buildx version` and `docker info`. If an
administrator adds the user to the `docker` group, log out and back in before
retrying. The script reports Buildx and engine-access failures together and
does not change host packages, groups or permissions. `--bundle` avoids Docker
entirely when installing an already built archive.

```bash
./deploy-asb-daemon.sh agent-sandbox   # Build this working directory, install
./build-asb-daemon.sh                 # Build only; no sandbox/ASB CLI needed
./deploy-asb-daemon.sh agent-sandbox --bundle /path/to/bundle.tar.gz
```

PowerShell 7.4+: use the same names with `.\` and `.ps1`. `--ref HEAD` selects
only the current commit (excluding uncommitted work), `--no-tunnel` keeps an existing forward, and
`--rebuild` re-exports using Docker's existing build caches. The final build
output is an absolute artifact path. See [DAEMON.md](DAEMON.md) for cache paths,
rollback behavior and the explicitly selected legacy `--builder reuse` option.

Behind a network proxy, use Docker's standard client `proxies` configuration
(`~/.docker/config.json` or your selected `DOCKER_CONFIG`). Docker supplies its
predefined proxy build arguments; Node's build-time downloader honors them.
Do not put proxy credentials in this Dockerfile or persist them with `ENV`.
The builder neither relaxes ASB egress nor creates an external listener.
The normal build location is your desktop/CI builder: ASB's existing allowlist
does not admit every dependency download host used by this build. Building on
the desktop and uploading the tarball needs no ASB egress change. Linux arm64
Docker Engine requires an amd64-capable Buildx builder; Docker Desktop supplies
the emulation for Apple Silicon.

## Implementation

- Plan: `ce21fb7fcc`.
- Complete Docker builder, packaging, host routing and quickstart: `caafae632b`.
- Proxy-aware Node downloads: `8969706fa9`.
- Manual clean-runner build, private artifact and scratch smoke: `dbeb833200`.
- Verification results and follow-up commits are recorded in the change ledger.

## Checks

```bash
python3 -m unittest discover -s scripts -p 'test_*daemon.py'
bash -n build-asb-daemon.sh deploy-asb-daemon.sh
```

These exercise complete/reproducible packaging, executable and symlink modes,
rejection of escaping links and incompatible/missing runtime files, a real Git
snapshot with uncommitted/secret-file exclusion, comma/space-containing export
paths, checksum cache validation, sandbox-free Docker routing, and direct deploy
without Docker/Git. Actual container execution is a separate verification step.

## Optional clean-runner builds

The combined **Private test builds** workflow builds this bundle alongside the
remote-only desktop. See [TEST-BUILDS.md](TEST-BUILDS.md) for branch selection,
artifact downloads and building just one component.

`.github/workflows/private-asb-bundle.yml` can be dispatched manually or called
by the combined private test-build workflow. With Actions enabled for this
private fork, select **Actions → Private ASB bundle → Run workflow**, or run:

```bash
gh workflow run private-asb-bundle.yml
```

It builds the committed ref in Docker, runs the packaging tests, executes Node,
checks the patched adapter, creates/controls a bundled tmux session, and boots
the bundled daemon against empty scratch data on Ubuntu 24.04. It verifies
readiness and the actual executable, then shuts down its own daemon. It uploads
the tarball and checksum as a private artifact retained for seven days. There is
no release publication or deployment and no ASB credential is supplied. Download
that artifact and install its tarball with the usual `--bundle` command.

This is optional; local Docker builds need no GitHub Actions/account beyond
access to your private source checkout. The fork's Actions setting is restored
to disabled after this change's one-off verification.

## Verified build (2026-11-24)

[Run 45386322226](https://github.com/nathanw-io/agent-orchestrator/actions/runs/45386322226)
passed in 4m53s from committed source `dbeb8332002a12579db72ac91122721a457b6524`.
The fresh Docker build needed no prebuilt AO runtime or sandbox connection.
It produced a 68,942,391-byte, 9,027-entry bundle with SHA-256
`1bba80e7359bd0e3f2b99bb20cc30ddcfd3f1bef0343244346a4a72c9ccf2d6b`.
Both daemon and runtime provenance identify that source commit and `ao_local`;
storage compatibility remains
`ao-sqlite-b74046e4bb8d719fcdc5d6f7d69d0035ab88bfaf`.

The complete smoke passed on the Ubuntu 24.04 clean runner and again inside the
existing ASB VM: Node 22.23.5, patched Claude adapter syntax, tmux 3.8 session
creation/control, and a fresh-data daemon's readiness, executable identity and
project API. The daemon has no glibc imports; tmux's maximum is glibc 2.36.
The production service PID stayed `411488`; no installed release, pairing,
production data or service settings were changed. Owned scratch files were
removed afterward. Actions is disabled again, matching its original setting.

Final local checks: six Python build/packaging tests, all 27 existing CI-script
tests, shell syntax and diff whitespace. The manual job ran the five Python
tests present at its source commit; the added sixth test verifies that build
failure cannot activate ASB. Windows/macOS Docker Desktop invocation and Linux
arm64 emulation were not run natively here. The private artifact is downloadable
for seven days; normal local build/deploy commands do not depend on it.
