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

## Commands

Install Git, Python 3.11+, and Docker Desktop with Linux containers (or Engine
with Buildx). Deployment also needs the configured, updated ASB CLI.

```bash
./deploy-asb-daemon.sh agent-sandbox   # Fetch private main, build everything, install
./build-asb-daemon.sh                 # Build only; no sandbox/ASB CLI needed
./deploy-asb-daemon.sh agent-sandbox --bundle /path/to/bundle.tar.gz
```

PowerShell 7.4+: use the same names with `.\\` and `.ps1`. `--ref HEAD` selects
the current committed checkout, `--no-tunnel` keeps an existing forward, and
`--rebuild` re-exports using Docker's existing build caches. The final build
output is an absolute artifact path. See [DAEMON.md](DAEMON.md) for cache paths,
rollback behavior and the explicitly selected legacy `--builder reuse` option.

Behind a network proxy, use Docker's standard client `proxies` configuration
(`~/.docker/config.json` or your selected `DOCKER_CONFIG`). Docker supplies its
predefined proxy build arguments; Node's build-time downloader honors them.
Do not put proxy credentials in this Dockerfile or persist them with `ENV`.
The builder neither relaxes ASB egress nor creates an external listener.

## Implementation

- Plan: `ce21fb7fcc`.
- Complete Docker builder, packaging, host routing and quickstart: `caafae632b`.
- Verification results and follow-up commits are recorded in the change ledger.

## Checks

```bash
python3 -m unittest discover -s scripts -p test_asb_daemon.py
bash -n build-asb-daemon.sh deploy-asb-daemon.sh
```

These exercise complete/reproducible packaging, executable and symlink modes,
rejection of escaping links and incompatible/missing runtime files, a real Git
snapshot with uncommitted/secret-file exclusion, comma/space-containing export
paths, checksum cache validation, sandbox-free Docker routing, and direct deploy
without Docker/Git. Actual container execution is a separate verification step.
