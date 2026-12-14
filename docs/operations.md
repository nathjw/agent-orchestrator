# Operations

## Connect the client

Run the daemon as a service on the agent host. Configure its authenticated secondary endpoint, then add that address in the thin client's Remote hosts settings and pair it. Host identity and contract checks must pass. An offline host must never fall back to another daemon or the desktop's localhost.

For a daemon on the same machine, `ao remote-host enable --loopback-only` binds the authenticated endpoint to loopback. Use that endpoint, not the unauthenticated primary API. Disable an existing LAN-bound secondary listener before changing its bind mode. Use `ao remote-host pair` to obtain a pairing code. Consult `ao remote-host --help` for current options and ports.

For a host reached over SSH, forward the authenticated endpoint through the existing SSH connection. The client does not own the daemon or tunnel lifecycle. Keep pairing codes and credentials out of logs, screenshots, and commits.

GitHub access uses `AO_GITHUB_TOKEN` in the daemon environment or `gh auth login` on the daemon host. Managed desktop updates use the desktop machine’s own GitHub CLI keyring for private downloads. The thin client keeps no GitHub token store.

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

## Packaged downloads

See the [quick start](../README.md) for installation and pairing,
[manual installs](release-install.md) for specific versions and
[releases](releases.md) for publishing from a branch or tag.

## Retired browser files

Existing hosts may delete `/opt/ao-remote-browser` and `<dataDir>/remote-browser/` by hand after updating. The daemon does not delete these directories automatically.

## Release helper contract for 05 and ASB

The download consists of `ao-daemon.json`, the Linux x64 manifest, the original
`.tar.gz` and its adjacent `.tar.gz.sha256`, under their published names in
one private directory. The managed installer retains all four under
`current/download/`. The active `current/resources/local-install.json` receipt
records `managedBy` (`release` or `source`), commit, compatibility and digests.
Release receipts also record the tag. Missing ownership requires explicit
[adoption](release-install.md#linux-x64-daemon).

### Bare host update from the daemon (05)

The caller authorizes the request, selects and verifies the download, pauses
dispatch and rechecks idle state. Pass the selected tag and archive digest
independently of the staged files. Run the **installed** helper as the service
user with Python 3.12+ and keep the download until completion.

```sh
python3 -I ~/.ao/local-host/current/resources/install/update-daemon.py \
  --detach --bundle "$archive" --tag "$tag" --sha256 "$sha256"
```

`--detach` submits a transient user unit with its own journal and lifetime.
Exit zero acknowledges submission only. Capture the job name from systemd-run
for launch errors. Without that flag, the helper runs synchronously and returns
zero on success or an identical installed release. It accepts no service, root,
source, build, adoption or network options. The service manager supplies the
worker environment. It needs no GitHub credentials.

The worker shares `.deploy.lock` with source and manual updates, verifies the
private copy, stops the service, snapshots state, replaces the `current` symlink,
starts the service and verifies executable, PID, paths and paired endpoint.
Read `update-status.json` under the installation root. Match the requested
`tag` and active receipt before reporting success. A rejected download can
report `rejected`. Phases `stopping`, `backing-up`, `switching`, `starting` and
`rolling-back` record progress. `ready` and `rolled-back` describe completed
switches. `recovery-required` or an interrupted phase needs
[manual recovery](release-install.md#recovery). Lock conflicts, preflight
refusals and no-ops can leave the prior status intact. A missing worker or
lost connection alone cannot establish success.

### ASB

Keep GitHub access and the authoritative deployment receipt on the ASB host.
Use the Python functions below from trusted tooling. They do not install units.

- `scripts/release_feed.py` exposes `verify_daemon_download(bundle, tag, sha256, installed=None)`.
  Pass a `Path`, the selected tag and digest and optionally the current tag for
  downgrade checks. It returns the verified embedded build identity or raises.
  Forward the same archive and checksum through the existing ASB bundle path.
- In the guest, `resources/install/local-daemon.py` exposes
  `backup_data(data, previous, planned)` for a stopped daemon. Supply absolute
  data and previous release paths plus a JSON-safe plan without credentials.
  It returns the integrity-checked backup directory. After ASB starts and
  checks readiness, call `verify_pairings(data, saved)` with that directory.
  It raises if the host identity, listener configuration or device credentials
  changed. ASB owns locking, activation and recovery.
