# Private daemon in ASB

Status: implementation in progress, authorized 2026-11-22. This extends the
original desktop-only scope: the desktop remains remote-only, while ASB may run
our narrowly patched backend. Existing host data and authentication stay intact.

## Quick commands

From this repository on the desktop, build the latest committed private main:

```bash
./build-asb-daemon.sh --sandbox agent-sandbox
```

The last output line is the absolute bundle path under
`~/.ao/fork-builds/artifacts`. Build requires Python 3.12+, Git, Go (the version
in `backend/go.mod` can be downloaded automatically), the updated ASB CLI and
SSH access to that sandbox. It reuses that host's compatible ACP/tmux resources;
it does not build Electron. It builds committed source, excluding uncommitted
changes. Add `--ref HEAD` to build your current local commit instead of fetching
private `origin/main`.

Deploy a bundle already built locally:

```bash
./deploy-asb-daemon.sh --sandbox agent-sandbox --bundle /absolute/path/to/bundle.tar.gz
```

Or build and deploy private main in one command:

```bash
./deploy-asb-daemon.sh --sandbox agent-sandbox
```

Add `--no-tunnel` when keeping an existing SSH forward. Deployment restarts the
AO service, checks readiness and its actual executable, and preserves its data
directory, identity and pairings. The printed pairing code is a credential.
Ordinary `asb harness orchestrator agent-sandbox` reuses the installed private
bundle; it does not build or fetch a new daemon. The equivalent direct upload is
`asb harness orchestrator agent-sandbox --bundle /absolute/path/to/bundle.tar.gz`.

`asb harness orchestrator agent-sandbox --rollback` selects the retained previous
release only when the recorded storage compatibility markers match. It does
not undo database migrations. Before a future schema-changing update, take a
consistent backup and plan its restore separately.

## Ownership and workflow

- This repository owns daemon changes, tests, a host-bundle builder and a deploy
  wrapper. Resolve the private branch to a full commit before building. Use an
  isolated checkout; never pull over unrelated working-tree changes.
- `agent-sandbox` owns generic local-bundle transfer, checksum verification,
  staged installation, activation, health verification and rollback through
  `asb harness`. It must not contain private GitHub credentials or AO build logic.
- `agent-sandbox-config/harnesses/orchestrator/harness.json` declares the existing
  service and a bundle installation root. Keep `orchestrator`, its systemd unit,
  data directory, host identity, primary port 3001 and authenticated port 3011.
- A deployment explicitly builds/pushes a selected commit. Ordinary harness
  invocations reuse the installed build; they do not fetch/build moving main.
  Current ASB restarts the service on invocation; do not claim reconnects are
  restart-free without a separate tested lifecycle change.

Additional explicit-ref and direct-ASB forms:

```bash
./deploy-asb-daemon.sh --sandbox agent-sandbox --ref origin/main
asb harness orchestrator agent-sandbox
asb harness orchestrator agent-sandbox --bundle /absolute/path/ao-host.tar.gz
asb harness orchestrator agent-sandbox --rollback
```

## Build and package

Use upstream's headless `resources/{daemon,acp-runtime,tmux}` bundle format, with
commit/toolchain/runtime provenance. Do not build Electron. Stamp the daemon's
version/commit and compute the complete artifact SHA-256 after packaging.

The current desktop host is Ubuntu 26.10, newer than the Ubuntu ASB guest, and
has no container builder available. Build a static Linux Go daemon, verify its
runtime compatibility, and initially reuse the trusted installed upstream
runtime resources only when their source commit's runtime inputs exactly match
the selected fork commit. Verify the copied runtime marker, versions and file
hashes. Cache those resources by their inputs; reject incompatible reuse. A
compatible prebuilt host bundle can supply runtimes when bootstrapping another
machine. Changes to native runtime inputs require a compatible Linux builder;
never silently ship tmux linked against a newer desktop glibc.

Private repository access stays on the desktop. Transfer only the built bundle
through ASB's existing SSH connection; no private Git credential enters the VM.

## ASB deployment transaction

Add optional bundle settings to a harness manifest and `--bundle`/`--rollback`
to the existing command. Existing harnesses without bundle settings keep their
current behavior. Preserve the legacy VM stamp; track bundle identity separately.

1. Validate options and the host artifact before changing the running service.
2. Transfer to a private staging path without logging binary contents; compare
   SHA-256 on both ends. Validate archive paths, links and entry types.
3. Extract into a new immutable release, run its declared verification command
   and record provenance. Keep the current and previous releases.
4. Capture the previous target, then atomically replace `current` using a
   temporary symlink and rename. Preserve `KillMode=process`.
5. Restart through the existing ASB service, verify readiness and the executable
   actually running, then commit the deployment receipt and print pairing details
   through the existing credential-redacted path.
6. Restore the previous target on a storage-compatible failed activation. Keep
   failures reviewable. A binary rollback does not undo SQLite migrations: the
   first effort patch must keep schema unchanged, and later schema-changing
   upgrades need a consistent database backup and explicit restore policy.

Plain invocations must not silently replace a recorded private build with the
upstream download. Recreated VMs need a cached/pinned bundle or a clear instruction
to deploy one. Do not create a competing upstream user service, enable Cloud
linking, change listener authentication, or expand VM egress for private builds.

## Effort discovery

The current OpenCode discovery runs `opencode models` and retains IDs only.
Discover actual runtime variants/options instead and return each model's effort
choices and default through the existing API. Preserve values published by the
deployed stack; do not impose official-provider tiers or invent capabilities.
Confirm a selected value is accepted by OpenCode and reaches the local LiteLLM
route. Preserve fallback model discovery for older supported harness versions.

## Validation and sequence

1. Commit this plan before implementation. Fix discovery with model-specific
   fixtures, no network calls in unit tests, and the relevant backend suites.
2. Implement artifact building and ASB transaction tests: first install, update,
   same-bundle reuse, checksum/archive rejection, failed health rollback,
   cancellation, legacy manifests and VM recreation. Run ASB's required Go build,
   tests, vet and cross-build checks.
3. Push each repository without force; fetch/rebase onto current ASB origin/main
   before pushing so concurrent work from the other host is preserved.
4. Deploy to the real ASB host, verify fork commit, identity and retained projects,
   then test effort discovery/selection with a disposable local-model session.
   Record cleanup, results and exact limitations in the change ledger.
5. Only after that works, add thinking display to the existing chat UI and verify
   the full path from harness events through persistence/API to rendering. Keep
   original upstream presentation where available and avoid a parallel transcript.
6. After those features work, audit and ablate unnecessary daemon capabilities
   in the private build: embedded Unreal Agent, telemetry/error reporting,
   upstream update checks, Cloud/account integrations and other phone-home paths.
   Preserve remote authentication/pairing, upstream API boundaries, agent execution
   on ASB and the configured local inference/provider connections. Prefer a small,
   explicit private build profile and centralized registration/startup seams to
   deleting upstream implementations. Verify actual outbound behavior and record
   remaining authority and exclusions.

Do not claim binary rollback guarantees, session survival or inference behavior
until verified. Record implementation commit references and merge notes here and
in the ledger as work lands.
