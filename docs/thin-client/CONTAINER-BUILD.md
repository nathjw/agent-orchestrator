# Self-contained ASB bundle builds

## Plan

Replace the default runtime-reuse build with a Docker BuildKit build. A fresh
checkout must produce a complete private Linux x64 host bundle without contacting
ASB or relying on a previous Orchestrator installation. Keep the existing root
shell/PowerShell build and deploy entry points, and preserve the explicit legacy
runtime-reuse option for machines that need it.

Use the existing pinned ACP and tmux build scripts inside a Debian Bookworm
container, whose glibc is older than the Ubuntu ASB guest. Compile the Go daemon
with `CGO_ENABLED=0` and `ao_local`; reject the embedded Unreal dependency. Ship
only the daemon, ACP runtime (including Node and patched adapters), tmux and its
licenses, and the existing bundle provenance. Do not build or ship Electron,
Cloud tooling, browser tooling, or provider CLI executables.

Build a committed Git snapshot. Send only the required tracked source paths to
Docker, without `.git`, credentials, local state, build outputs or host runtime
files. Resolve source version and storage compatibility on the host; do not give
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

Implementation, commands and verification results will be recorded here and in
the change ledger with the implementing commit.
