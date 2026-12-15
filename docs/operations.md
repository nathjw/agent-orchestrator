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

## Release helper contract for Linux and ASB

The download consists of `ao-daemon.json`, the Linux x64 manifest, the original
`.tar.gz` and its adjacent `.tar.gz.sha256`, under their published names in
one private directory. The managed installer retains all four under
`current/download/`. The active `current/resources/local-install.json` receipt
records `managedBy` (`release` or `source`), commit, compatibility and digests.
Release receipts also record the tag. Missing ownership requires explicit
[adoption](release-install.md#linux-x64-daemon).

### Bare host update from the daemon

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

## Managing daemon updates

For the desktop, open **Settings → Client updates** even if no host is paired.
For daemons, open **Settings → Remote hosts** to see installed and available versions for
each host. **Manage** on a version notice opens the same controls. Dismissing
a notice leaves the host policy unchanged. The desktop update prompt controls
only the client.

- **Check for updates now** asks the selected machine to look for compatible
  stable releases, even immediately after a successful check or a failure.
  **Refresh status** only reads the paired daemon’s status. A check leaves the
  installation decision and idle policy unchanged. A previously enabled
  policy can still install a new offer when idle.
- The times shown are local to the desktop. A failed lookup leaves the last
  successful check unchanged. Check GitHub access on the machine performing
  the lookup. On a desktop using private downloads, unlock the OS keyring
  and run `gh auth login --hostname github.com`. For public downloads,
  verify network access to GitHub and check API rate limits.
- **Update now** requests the displayed release from that paired daemon. It
  waits for idle, as do automatic requests. You can keep using other hosts.
- **Force update** in a version notice or **Remote hosts** installs the
  offered version once without waiting for idle. Use it for an available
  release or a waiting manual or automatic request. Save work first. The
  restart can interrupt running agents, terminals and jobs and lose unsaved
  work. Confirm the host, address and version. **Cancel** sends no request.
  A pending automatic update becomes a manual installation of the same
  release. The saved idle policy stays unchanged. No timer forces an update.
- **Auto-update when idle** is off by default. Each daemon saves its own policy
  and can act while the desktop is closed. Turning it off cancels a pending
  automatic attempt before switching. Manual requests are independent.
- **ASB** checks and deployment depend on the scheduled task on the ASB host.
  A queued check waits for the next one-minute scheduler pass. Older hosts
  can ignore the request until their usual check. Upgrade ASB and the guest
  daemon for on-demand checks. If a request stays queued, verify that task
  and its deployment log. The client cannot check the scheduler directly.
- For a pinned build, change the installation on the host. For a missing or
  incompatible API, upgrade to compatible releases. If pairing is required,
  use **Edit** with a new pairing code for that host.

During a switch, the connection may drop. Keep the existing address available.
The desktop reconnects using the saved pairing and verifies the daemon's
reported result and running version. If identity changes, check the address
and restore the original host before reconnecting. After a lost response,
**Refresh status** reads status. For an unconfirmed policy change, open **Manage**
and retry with **Auto-update when idle**. For an unconfirmed ordinary request,
retry with **Update now**. Each retry reuses the original request ID. After
a rejection, check the refreshed version before deciding again.
For an unconfirmed force decision, refresh first. If the original offer or
waiting request is still shown, choose **Force update** and confirm again to
replay the same decision. A waiting ordinary request alone does not confirm
escalation. Once forced, follow the scheduler, staging and verification status.
For a stalled restart or failed rollback, check the host deployment log and
[recovery procedure](release-install.md#recovery) before retrying.

### When an update has waited 15 minutes

On the first fresh status at or after **15 minutes**, the desktop changes
the host's version notice to offer **Force update** or **Keep waiting**.
It uses the daemon's clock and the start of the accepted manual or automatic
request. Changing blockers, deferred retries, brief staging attempts and
daemon restarts do not restart the clock for that request. If the desktop
was closed, it checks on reconnect. A release offer alone has no wait time.
Older hosts without request timing or force support do not show this prompt.

Choose **Manage** to inspect the latest findings. A long wait measures how
long installation has been pending. It cannot establish that a reviewer,
job or receipt is stale. If decisions stop advancing, check the daemon
service journal or the ASB scheduled task and deployment log. Forcing an
update still needs a working scheduler.

- **Keep waiting** dismisses the notice for this request on this desktop,
  including after reconnect. Normal retries and policy continue unchanged.
  **Force update** remains available in **Settings → Remote hosts**. A new
  request for the same version gets its own clock and prompt.
- **Force update** opens the usual confirmation. Save work before confirming
  because the restart can interrupt running work. **Cancel** leaves the
  prompt open. The daemon rejects a confirmation for a completed or replaced
  request.

### Force update prerequisites

Use a desktop with **Force update** and a running, release-managed daemon
that returns `forceToken` for the displayed offer. The target release alone
cannot add this feature to an older running daemon. An older desktop can
still request ordinary updates. If the daemon lacks support, use its normal
idle update or the supported host installation procedure to upgrade it first.
An offline, unpaired or pinned installation cannot be forced from the desktop.

For an ASB guest, keep the host scheduler registered and running. A worker
with force support reports pickup and clears the five-minute activity delay
on its next pass, normally within one minute. Earlier workers using the same
poll and claim protocol can service the guest's reset `pending` transaction
but omit pickup and detailed failure reports. Check the task and host log
if progress stalls. Upgrade the ASB worker and register its schedule again
for full progress reporting. An expired publication (over 24 hours), changed
release or failed verification still needs a fresh check and manual decision.

Force skips busy, stale and inconclusive activity checks, including the one
after staging. It does not settle receipts, release holds, restore archived
tasks or mark agents stopped. At takeover the daemon blocks new dispatch,
allows up to two seconds for admitted operations to drain, then proceeds
even if work remains. The installer stops the service before backup. The
ordinary identity, deployment lock, backup, readiness, pairing and rollback
checks still apply. During a switch or recovery, wait for verification or
follow host recovery instructions. A second installation cannot start.

### Inspect a waiting update

Open **Settings → Remote hosts** or choose **Manage** in the version notice.
Manage brings that host to the top. Expand a finding to see record IDs, its
evaluation time and available session or queue links. Archived sessions open
on the same host. **Refresh status** checks current activity without sending
a Chat message, looking up releases, starting installation or changing policy.
A disconnected host shows its last snapshot with navigation disabled.

The request clock starts when the daemon accepts or schedules installation.
It continues across restarts and changes of reason. A request inherited from
an older daemon can only be timed from first observation. Times use the
desktop time zone. Release discovery can predate the request. The install
decision and the latest idle check can also differ. A session active at a
later inspection does not explain an earlier decision. A repeated deferral
advances the decision time even when the reason stays the same. Neither a
coordination record's update time nor the release timestamp measures work
duration.

- **Review or queue work** can outlive the owning session. Check the reviewer
  separately from its archived worker. A running coordination request can
  refer to a completed turn on a terminated owner and a cancelled item.
  Inspect those records before deciding whether any work needs to stop.
- **Chat providers** may report background work after a turn settles.
  A missing controller, pending operation, open side chat, inventory change,
  failed or unsupported check cannot establish idle. An idle reviewer with
  a saved conversation can still require a controller. DeepSeek Harness and
  OpenCode v2 currently lack native background inventory through ACP.
  Review live work and save anything needed before stopping a provider.
  A safely exited provider with ownership released needs no idle probe.
- **No blockers at this check** means the installer still needs to retry.
  systemd normally checks again after one minute. ASB polls every minute
  and can back off a deferred claim for five minutes. The guest cannot know
  the exact next claim. If the decision stays old, check the scheduled task
  and deployment log on the ASB host. Refreshing does not bypass backoff.

## Daemon update API

The packaged Linux x64 `ao-host.service` checks at startup when due and every
30 minutes even with no client connected. Failed checks retry after 15 minutes.
The daemon keeps these deadlines across restarts.
Fresh managed installs default to anonymous HTTPS with curl. Install with
`--gh` to use the service user's authenticated GitHub CLI instead. On older
services without a setting, updates use GitHub CLI. To switch an existing
service to anonymous downloads, run `systemctl --user edit ao-host.service`
and add the following override.

```ini
[Service]
Environment=AO_DAEMON_RELEASE_ACCESS=public
```

Restart the service when idle for the change to take effect.
Only compatible stable releases newer than the installed version are offered.
A source, unmanaged, foreground or development
installation stays pinned. AO checks that the user unit's main PID and
invocation ID match this process. Set `AO_DAEMON_UPDATE_MODE=pinned` to pin a release.
Explicit adoption remains a local installer operation.

Use the normal identity probe and paired device bearer on the authenticated
listener. Send `X-AO-Expected-Host-ID` and check the returned `hostId` before
updating that host's UI. Shared passwords and pairing codes cannot authorize
updates. The primary listener has no device access. The shutdown route stays
local. Poll `GET /api/v1/daemon-update` on connection, during updates and
after reconnect. The generated `DaemonUpdateStatus` includes

- `mode` (`systemd`, `asb` or `pinned`), `installedTag`, `offeredTag` (empty
  without an offer), `checkedAt` (last successful discovery) and optional
  `checkError`. On failure systemd retains the previous offer for revalidation
  and ASB withdraws it.
- `checkState` is `idle`, `checking` on systemd or `queued` for ASB. When
  present, `nextCheckAt` gives the next scheduled check or retry. A pinned
  installation has no schedule. If `checkState` is missing, the older daemon
  lacks on-demand checks and may include failures in `checkedAt`.
- `autoUpdateWhenIdle` (off by default), `requestId`, `automatic` and `phase`
  (`idle`, `pending`, `deferred`, `preparing` or `switching`). Display `reason`
  when deferred or switching. The old connection can disappear while switching.
- `waitingSince` and `decisionAt` persist per installation request. Use
  `hostTime` for elapsed time and `nextIdleRetryAt` for the expected systemd
  retry. These are independent of the discovery schedule.
- `GET /api/v1/daemon-update?inspect=1` refreshes the in-memory idle snapshot
  for a pending or deferred request. Overlapping inspections publish in probe
  order. An inspection that times out waiting for its turn leaves the previous
  snapshot and its timestamp intact. Plain GET reads the latest snapshot.
  `idleCheckedAt` dates that evaluation and each `blockers` record has an
  `evaluatedAt`. A missing snapshot after restart is unknown. An evaluated
  snapshot with no blockers means no blockers were found. Use `reason` alone
  for older daemons. Details are limited to 100 records per category with
  `omitted` counts for overflow. A probe timeout or incomplete inventory
  defers switching. Only paired device responses include diagnostics. The
  16 KiB ASB control reply stays compact.
- `lastTag`, `lastResult` and `finishedAt` for the last attempt. Times are
  Unix milliseconds, zero when unset. Only `ready` with the expected installed
  tag indicates success. Show rollback, rejection, interrupted or failed
  attempts and refer `recovery-required` to the host operator.

POST a `DaemonUpdateRequest` to the same route. Use a new request ID per
decision. Retry the same body after a lost response. A replay returns current
status without repeating the action. A changed request, stale offer or
concurrent switch returns 409. Refresh before another decision.

```json
{"hostId":"h_example","requestId":"3c1fa5ca-08b1-48a3-a4de-90e842e6c696","offeredTag":"v1.2.3","action":"apply"}
```

For an explicit force confirmation send `action` set to `force`, a new
`requestId`, the displayed `hostId` and `offeredTag`, and the exact
`forceToken` from that paired status. The token identifies the selection and
waiting transaction, including a replacement offer with the same tag.
It is consumed atomically with the request fingerprint. An escalation keeps
the transaction and original waiting time and takes the new request ID.
`forced` is true only during that attempt. A replay of the identical body
returns current status even after restart or completion. A changed decision
needs fresh confirmation. If present, `lastFailure` explains the last failure
and suggests a host check without exposing subprocess output.

For discovery only, send `action` set to `check` and an empty `offeredTag`.
Read status for completion. Concurrent checks share a lookup. A pinned host
or active installation rejects a check with 409. No release URL, installer
argument or credential is accepted.

Use `enable-auto` or `disable-auto` with the displayed offer (empty if none)
to change the host policy. For ordinary manual and automatic requests AO checks
turns, task agents, jobs, background sign-ins, reviews, terminal children and
provider inventories. Chat reviewers use the provider check, and TUI reviewers
use the terminal check.
Live terminals, open side chats and inconclusive probes defer the update.
After staging, AO waits for any running inspection with dispatch open, then
pauses dispatch for the final idle check. The first blocker reopens dispatch
immediately, even while AO collects the remaining diagnostics. The scheduler
retries a deferred update. A failed automatic attempt needs a manual retry or
a newer tag.

AO passes its own UUID via `--transaction` to the installed helper. The
transient unit is `ao-update-<uuid>.service`. Inspect its user journal and
`~/.ao/local-host/update-status.json` for deployment details and the backup
path. AO matches the transaction, tag, active build and receipt after the
worker exits. A lost submission reply, active worker or unknown unit state
keeps dispatch paused until AO can confirm the outcome. If the worker exits
during verification, the candidate stays in `switching` with a recovery
message. Follow the [recovery procedure](release-install.md#recovery).
Dispatch can resume on a verified candidate or after restoring the original
release and confirming recovery. Moving the status file aside while the
candidate is running cannot release the fence.

Before issuing a mobile identity, AO checks the data directory for a claimed
switch. During a switch, startup requires the saved host ID in
`mobile/identity.json` and the original update mode. If either is missing
or mismatched, restore the matching identity and service configuration before
restarting. AO keeps the transaction for the next startup.

## ASB host protocol

For a packaged release, preserve `resources/BUILD_INFO.json` next to the
`daemon/` directory and set `AO_DAEMON_UPDATE_MODE=asb` in the guest service.
Keep development bundles pinned. ASB owns release access, verification, the
deployment lock, version receipt, backup, restart and recovery. AO stores the
offer, policy, request and outcome. No release credentials, service helper or
network download are needed in the guest.

From the host's local guest integration, send JSON with no browser Origin to
`POST http://127.0.0.1:<primary-port>/internal/daemon-update`. Read the guest's
primary port from its run file. The route is blocked on the paired listener.
Include the expected `hostId` and an `action` on every call. Replies contain
the device status plus `transaction` and `sha256`.

1. Use `poll` before each scheduled check or recovery. The host scheduler
   wakes every minute and looks up releases every 30 minutes, retrying
   failures after 15 minutes. When idle with `checkState` set to `queued`,
   bypass both timers. A successful `publish` or a `check-failed` report
   clears the queue. A queued check never authorizes `apply`. With no pending work,
   use `publish` with `feed` set to the verified stable `ao-daemon.json` object,
   or null after a successful check with no offer. A pending request freezes
   its selection. Publishing a new one then returns 409.
2. For `pending` or `deferred`, hold the ASB deployment lock, verify and stage
   the exact `offeredTag` and `sha256`. Use `claim` immediately before switching,
   adding `tag` and the returned `transaction`. For a guest reporting
   `forced: true`, skip the deferral delay and acknowledge pickup with
   `staging`, `transaction` and `tag` before staging. This reports progress
   only. The host cannot set force. If the forced attempt fails before
   claim, report `result` set to `failed` with a fixed `failure` category
   (`selection`, `lookup`, `changed` or `stage`). Omit these extensions on
   older guests. AO gates dispatch on claim and checks idle synchronously
   unless the paired user already forced this transaction. Only a successful
   claim for this transaction authorizes one switch. On 409 poll again
   and honor the reason. Never repeat a switch based on a poll or a lost response.
3. AO restores a claimed fence across restart. Send `result` with the same
   `transaction` and `tag` plus `result` set to `ready`, `failed`, `rolled-back`,
   `interrupted` or `recovery-required`. Send `ready` after verifying readiness
   and pairings. AO also checks the running tag, commit and schema.
4. If verification fails after a claim, send `recovery-required`. AO stays in
   `switching` and keeps dispatch paused. Reconcile under the host lock using
   the same transaction and offered tag. Send `ready` after verifying the
   candidate, or `rolled-back`, `failed` or `interrupted` after confirming the
   original guest is running and activation can no longer proceed. AO rejects
   those abort results on a different build with HTTP 409. A lost result can
   be repeated safely. There is no timeout that releases the claim.

For an explicit ASB CLI update, send `apply` with the same verified stable
feed as `publish`. This creates one manual request without changing automatic
installation. Stage and claim it exactly as for a paired request. An existing
request takes precedence. A failed lookup can send `check-failed` while idle
to withdraw the offer and show a fixed diagnostic without forwarding host
errors or credentials. Successful publication clears the warning. After
eight hours without a successful check the status warns about the scheduler.
