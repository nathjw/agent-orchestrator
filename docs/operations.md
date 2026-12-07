# Operations

## Connect the client

Run the daemon as a service on the agent host. Configure its authenticated secondary endpoint, then add that address in the thin client's Remote hosts settings and pair it. Host identity and contract checks must pass. An offline host must never fall back to another daemon or the desktop's localhost.

For a daemon on the same machine, `ao remote-host enable --loopback-only` binds the authenticated endpoint to loopback. Use that endpoint, not the unauthenticated primary API. Disable an existing LAN-bound secondary listener before changing its bind mode. Use `ao remote-host pair` to obtain a pairing code. Consult `ao remote-host --help` for current options and ports.

For a host reached over SSH, forward the authenticated endpoint through the existing SSH connection. The client does not own the daemon or tunnel lifecycle. Keep pairing codes and credentials out of logs, screenshots, and commits.

GitHub access uses `AO_GITHUB_TOKEN` in the daemon environment or `gh auth login` on the daemon host. The thin client has no separate GitHub login or token store.

## Build a daemon bundle

The bundle includes the daemon and its ACP/Node/tmux runtime. It does not include Electron or provider CLI installations. Git, Python 3.12+, Docker with Buildx, and working Docker access are required for a fresh container build.

```sh
./build-asb-daemon.sh
./build-asb-daemon.sh --ref HEAD
```

The default snapshots eligible working-directory source; `--ref HEAD` builds committed source. PowerShell entry points use the same basename with `.ps1`. Version pins and packaging inputs live in `scripts/asb-container`, `runtime/acp`, and `scripts/runtime/build-acp-runtime*`; do not duplicate them in documentation.

## Deploy explicitly

Deployment changes a running service and is separate from build validation. Back up retained state and review schema compatibility before activating a cleanup build.

```sh
./deploy-asb-daemon.sh <sandbox-name> --bundle /path/to/bundle.tar.gz
./deploy-local-daemon.sh --bundle /path/to/bundle.tar.gz
```

ASB deployment requires the configured ASB CLI. The local updater supports an **existing** Linux x64 installation under `~/.ao/local-host`, with its service unit and runtime layout already configured; it is not a fresh-install wizard. Its default build can reuse matching runtime inputs or use Docker. A supplied bundle needs its adjacent checksum file.

The local updater validates the archive and runtime before stopping the daemon, backs up SQLite/settings/pairing state, activates an immutable release, and checks the executable and authenticated endpoint. Automatic rollback is permitted only when schema compatibility matches. A schema-changing failure leaves the service stopped and prints the matching backup path; do not run an older executable against a newer schema.

For that existing installation:

```sh
~/.ao/local-host/ao status --json
~/.ao/local-host/ao remote-host pair
systemctl --user restart ao-host.service
```

Provider processes and the desktop have separate lifecycles. Changed provider runtime components take effect when those providers restart.

## Desktop test artifacts

For tag-based GitHub Releases, local publishing and the Actions release matrix,
see [releases](releases.md). Downloaded assets can be installed without a source
checkout using the [release installation guide](release-install.md).

The `private-test-builds.yml` workflow produces test artifacts; `private-asb-bundle.yml` builds daemon bundles. Workflow files define triggers and platform coverage. Repository-level enabled/disabled settings are external to Git and must be checked in GitHub; this guide does not assert their current state.

Verify downloaded archives against their accompanying SHA-256 files, extract the complete directory, and use `run-thin-client.sh` or `run-thin-client.ps1`. On macOS extract app zips with Archive Utility or `ditto -x -k`. These are test builds, not an automatic update or production deployment channel.

## Retired browser files

Existing hosts may delete `/opt/ao-remote-browser` and `<dataDir>/remote-browser/` by hand after updating. The daemon does not delete these directories automatically.
