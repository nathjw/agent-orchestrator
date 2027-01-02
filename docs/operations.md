# Manage a Linux host

For other hosts see the [Windows daemon guide](windows-daemon.md) or the [macOS daemon guide](macos-daemon.md).

[First install](../README.md) · [Manual updates and recovery](release-install.md) · [Security](security.md)

## Connect the client

Run these commands on the Linux host as the daemon user.

| Need | Command |
| --- | --- |
| Check the service | `~/.ao/local-host/ao status --json` |
| Check the address and port | `~/.ao/local-host/ao remote-host status` |
| Enable pairing on loopback | `~/.ao/local-host/ao remote-host enable --loopback-only` |
| Get a fresh one-time code | `~/.ao/local-host/ao remote-host pair` |
| Keep running after logout | `loginctl enable-linger "$USER"` |

Pairing codes expire after ten minutes. Keep them private.
If switching from a LAN listener, run `~/.ao/local-host/ao remote-host disable` before enabling loopback.

- **Same machine** — In **Settings → Remote hosts**, enter a name, the printed address and the code. Select **Add host**.
- **Another machine** — Keep the [SSH tunnel](../README.md#3-pair-and-start-a-task) open on the desktop. If the host prints a different port, change the last `3011` in the SSH command. Use `http://127.0.0.1:3011` in the app.
- **Android** — [Install the signed APK](android-release.md) and pair with a fresh code at a secondary address reachable from the phone. Desktop can stay closed.
- **GitHub access** — Run `gh auth login` on the host or set `AO_GITHUB_TOKEN` in the service environment. Private desktop downloads use the desktop’s own GitHub CLI login.

Forward only the authenticated port. Never expose the primary API.

## Profile daemon heap growth

Go heap profiling is off by default. Each capture forces garbage collection,
which can briefly slow the daemon.

### Capture five minutes with the CLI

Ask your project lead agent or orchestrator to run `ao heap-profile start`,
or run it from the local host CLI. No service restart is needed. The daemon
writes `baseline.pprof` immediately and then `heap-1.pprof` through
`heap-5.pprof` at one-minute intervals. It stops automatically after the
sixth snapshot. A new run replaces the files as it captures each sample.

Use `ao heap-profile status --json` to check the state, sample count and
latest filename. The initiating session or the local host CLI can run
`ao heap-profile stop` to cancel future samples and keep the files.
One capture can run at a time. Allow a minute after the last snapshot
before starting another run. Restarting the daemon ends a CLI capture.

### Configure continuous profiling

For longer investigations, run `systemctl --user edit ao-host.service`
and add this override.

```ini
[Service]
Environment=AO_HEAP_PROFILE_INTERVAL=5m
```

Restart the service when idle. Use a Go duration of at least one minute.
An invalid interval leaves automatic profiling off and logs a warning.
The CLI can check the configured schedule but cannot override or stop it.
To disable it, remove the override and restart when idle.

The first successful capture after one interval becomes `baseline.pprof`.
Later captures rotate through `heap-1.pprof` to `heap-5.pprof`.

### Compare snapshots

Both modes write to `$AO_DATA_DIR/heap-profiles`. These profiles can contain
internal paths and stack traces. Keep them private. The local control route
returns status only. It does not serve profile data or expose a pprof listener.

On a standard Linux installation, compare the first two captures with Go
installed. For a longer comparison, substitute a newer file from the same
daemon run. Use modification times to distinguish files left from earlier runs.

```sh
cd ~/.ao/local-host/data/heap-profiles
ls -lt *.pprof
go tool pprof -top -inuse_space -base baseline.pprof heap-1.pprof
```

Profiles remain on disk until replaced or removed.

## Outbound automation readers

The daemon can watch Actions completions, new issues, new pull requests and issue updates on
github.com, issue updates on gitlab.com and label additions in Linear
with both clients closed.
This is opt-in and independent of tracker intake. In the daemon data
directory, create `provider-readers.json` with the resources
operators may discover. For example, to watch one repository and one project,
use the corresponding numeric provider account IDs and local credential names.

```json
[
  {"provider":"github","account":42,"credential":"triage","resource":"example/repo"},
  {"provider":"gitlab","account":51,"credential":"team","resource":"group/subgroup/project"}
]
```

Create a private `provider-credentials` directory beside the file. Store one
read-only token per file, named `github-42-triage.token` and
`gitlab-51-team.token` for this example. Use mode 0700 on the directory
and 0600 on the files. Restrict access to the daemon user. As with other
host files, a process with full access as that same user can read them.
Use a dedicated token for each access scope. It must be able to read the
account identity and the configured resource. Never put it in the automation,
agent environment or a repository.

Restart the daemon to change the allowlist. Rotate a token for the same
account and access scope by atomically replacing its file. Use a new
credential name and reselect the source when changing scope. A different
host, account, credential name or resource has an independent stream.

- Discover resources and health with `GET /api/v1/automations/sources`.
  For GitHub and GitLab issue updates, copy the source ID and opaque scope
  into the event trigger. Use the ordinary scheduled Chat login. Issue
  events contain a number and an open flag, along with the event identity and update time.
- Send `source` and `scope` to `POST /api/v1/automations/sources/test` to
  check access. This consumes the shared host request budget without
  changing the cursor, saved health or run queue. A provider rate limit
  pauses reads for that endpoint across resources and daemon restarts.
- Enabled subscriptions share a scan approximately once a minute. The first
  complete scan after each subscription establishes its baseline. The
  daemon rechecks the previous GitHub or GitLab page before accepting a
  continuation. If rows moved, it retries from the original lower bound
  up to three times.
  GitHub and GitLab issue scans overlap by ten minutes. Each provider
  exposes current issue state, so intermediate edits between scans and
  updates delayed beyond the overlap can be missed.
- If `resyncRequired` is true, review the gap before sending `source`, `scope`
  and the displayed gap count as `expectedGaps` to
  `POST /api/v1/automations/sources/resync`. This starts a new baseline for
  **all subscribers** to that stream. It cannot recover missed events.
  Repeated page shifts, a cursor older than seven days, a scan exceeding
  200 pages or a full 10,000-event journal that still needs its oldest
  identities can require this action.

### Linear issue label additions

Use this trigger for a scheduled Chat that should start once per observed
addition of a particular label. The daemon only sends read queries to
[Linear GraphQL](https://linear.app/developers/graphql). It uses no webhook,
push subscription or agent login to read Linear.

1. In Linear, create a [personal API key](https://linear.app/docs/api-and-webhooks)
   with **Read** only. Restrict it to the intended teams. Filters control
   dispatch. The key controls which teams the host can read. Use the
   authenticated `query { viewer { id } organization { id } }` to find the
   user and workspace UUIDs. Keep the key off command lines and out of chat.
2. Add a binding to the host's `provider-readers.json` array. Replace
   `account` with the viewer ID and `resource` with the workspace ID.
   For this example the private key file is
   `provider-credentials/linear-00000001-0000-4000-8000-000000000000-triage.token`.
   Store just the key in that file with the permissions above and restart
   the daemon.

```json
{"provider":"linear","account":"00000001-0000-4000-8000-000000000000","credential":"triage","resource":"00000002-0000-4000-8000-000000000000"}
```

3. In the operator API under `/api/v1/automations`, find the
   `linear.issue.label.added` entry with `discoverLinear` in `GET /sources`.
   Send `{"scope":"<catalog scope>","kind":"workspace"}` to
   `POST /sources/linear` to confirm the workspace name and ID.
   If you only know the viewer ID, temporarily set `resource` to
   `"discover"` for this lookup. This permits only workspace discovery.
   Replace it with the returned `workspaceId`, restart and use the new scope.
4. Use that endpoint with `kind` set to `teams`, `statuses` or `labels`.
   Check `health.failure` before using `choices`. Pass `nextCursor` as
   `after` for the same kind and scope until it is absent. Each page has up
   to 50 choices. A team label or status has a `teamId`. Use the selected
   label's **scope** for `POST /sources/test` and the automation trigger.
5. Create an unattended Chat definition without timer fields. For example,
   to require the selected team, status and high priority, replace the
   sample IDs in this trigger with the discovered IDs. Omit any or all
   of the filters to broaden the match. The selected label always applies.

```json
{
  "kind":"event",
  "source":"linear.issue.label.added",
  "scope":"<label scope>",
  "permission":"automation.linear.read",
  "match":"all",
  "filters":[
    {"field":"teamId","operator":"equals","value":{"text":"00000004-0000-4000-8000-000000000000"}},
    {"field":"statusId","operator":"equals","value":{"text":"00000005-0000-4000-8000-000000000000"}},
    {"field":"priority","operator":"equals","value":{"integer":2}}
  ]
}
```

Priority is an integer from 0 to 4 (none, urgent, high, medium, low).
Team, status, priority and issue key reflect the issue **when read**.
A later status or priority edit alone cannot trigger a run. Checks and run
inputs contain the issue key, issue and label IDs, these observed facts
and the change identity and time. They exclude titles, descriptions, label
names, actors, credentials and raw responses.

#### What the reader observes

The first complete sweep for each subscriber establishes a baseline. An
already present label produces no run. The daemon scans accessible issues
updated since ten minutes before the last completed cutoff, including
archived issues and issues that have lost the label. It follows Linear's
[cursor pagination](https://linear.app/developers/pagination) on issues and
each issue's newest-first history. A pending history page and outer issue
position survive a restart. If the issue disappears or changes during
history pagination, the daemon retries the same sweep from its beginning
up to three times before requiring resync. Only a complete sweep advances
the cutoff.

The [Linear schema](https://github.com/linear/linear/blob/master/packages/sdk/src/schema.graphql)
exposes `Issue.history` with `IssueHistory.id`, `createdAt` and
`addedLabelIds`. The journal deduplicates the issue UUID and history UUID
within each label scope. Retaining or renaming a label cannot retrigger it.
A removal followed by a distinct recorded addition can trigger again, even
between polls. The reader stops at the latest team move to avoid treating
older additions as changes in the new team.

This is observed history. Linear can group edits or omit a separate addition
record, including for initial labels. Changes can be missed between polls,
after deletion, team moves or access loss, or when they arrive beyond the
overlap. The API supports no lossless, exactly-once or backfill option.
The seven-day cursor limit is a daemon policy, independent of Linear retention.

Check the subscribed label's health under `GET /sources`. The daemon verifies
viewer, workspace and label on each poll. Revocation, partial GraphQL errors
and credential changes during a read leave the page uncommitted. Replace a
revoked key for the same access scope as above. Use a fresh credential name
for a different account or team grant. All Linear reads share the host
budget and [provider cooldowns](https://linear.app/developers/rate-limiting).
The daemon honors `Retry-After` first. When falling back to quota resets,
it ignores windows that report remaining capacity.
For expired or stalled cursors, repeated changes during a history scan, or
a sweep over 200 pages, follow the resync procedure above.

### GitHub issue and pull request openings

Use the [GitHub connection below](#github-actions-completions) for the allowed
repository. Grant **Metadata read** and **Issues read** or **Pull requests read**
for the kinds you need. Actions access is only needed for workflow events.
These read-only triggers are independent of tracker intake.

In **Automations → Trigger**, select **GitHub · Issue opened** or
**GitHub · PR opened**, then choose the repository. **Test filters** uses
examples. **Checks** shows each decision with its original GitHub reference.
The first sweep establishes a baseline and skips existing items.

| Source | Read permission | Filters |
| --- | --- | --- |
| `github.issue.opened` | `automation.github-issues.read` | `label`, `authorType` |
| `github.pull_request.opened` | `automation.github-pulls.read` | `baseBranch`, `draft`, `authorType` |

Use the repository scope from `GET /api/v1/automations/sources`. Label equality
matches a whole name among the observed labels, with case preserved. The
normalized text contains one name per line. Ready means `draft=false`.
Author category is the GitHub account type when available. Missing or
unsafe metadata cannot satisfy a filter, including a negative comparison.

The host reads all states in creation order, including items closed between
polls. Filters see the metadata at **first observation**, which may differ
from the instant of creation. Edits, label changes, reopening, draft changes
and merges never produce another opening. Deduplication uses the resource ID
within each repository and kind. Deleted items and openings first visible
outside the ten-minute overlap can be missed. Titles and bodies are excluded.

### GitHub Actions completions

For a read-only connection, add an entry like this to the array in
`provider-readers.json` and restart the daemon.

```json
{"provider":"github-actions","account":42,"credential":"ci","resource":"example/repo"}
```

Use the numeric ID of the GitHub user who owns the token. Store a dedicated
fine-grained personal access token in `provider-credentials/github-actions-42-ci.token`
with mode 0600 in the private directory. Select only the intended repositories and grant
**Actions read** and **Metadata read** only. The daemon checks `GET /user` against
the configured ID. It never falls back to a CLI login or an agent credential.
Add one entry per allowed repository. Only github.com is supported. For a
repository transfer or rename, update the host entry and select the new scope.

Both clients can use the operator API under `/api/v1/automations`.

1. In `GET /sources`, find `github.workflow.completed` entries with
   `discoverWorkflows`. Use one repository scope from the connection in
   `POST /sources/workflows` with `{"kind":"repositories","scope":"…","page":1}`.
   This lists repositories returned by GitHub for that account and credential
   that the host also allows. Follow `nextPage` even on an empty filtered page.
2. Send `{"kind":"workflows","scope":"…","page":1}` to the same endpoint using
   the chosen repository scope. This also works directly from the catalog.
   Check `health.failure` before using the results. The daemon verifies the
   repository and returns workflow IDs, names, paths and scopes. Discovery
   uses up to 100 rows per page and supports pages 1 through 200.
3. Copy the **workflow** scope into the scheduled Chat definition. The
   numeric workflow ID survives a display name or file path change when
   GitHub retains that ID. A replacement workflow with a new ID needs a new
   selection. For example, to match failures on pushes to main, use this
   `trigger` with the usual unattended Chat settings and no timer fields.

```json
{
  "kind":"event",
  "source":"github.workflow.completed",
  "scope":"<workflow scope>",
  "permission":"automation.github-actions.read",
  "match":"all",
  "filters":[
    {"field":"conclusion","operator":"equals","value":{"text":"failure"}},
    {"field":"branch","operator":"equals","value":{"text":"main"}},
    {"field":"event","operator":"equals","value":{"text":"push"}}
  ]
}
```

Use `POST /sources/test` with the workflow scope to probe access. For
`POST /events/preview`, use the catalog examples as samples. Before saving,
replace the repository examples’ `fields.workflowId.text` with the selected
ID. Subscribed scopes have their own examples and durable health in
`GET /sources`, including gaps while GitHub is unavailable.

Only completed attempts produce events. Each run ID and attempt pair is
distinct within the workflow. IDs are decimal strings, and the attempt is
an integer. Branch means GitHub’s `head_branch` when present, including for
pull requests. The event is the initiating event. Checks and runs include
a link to the attempt, head SHA and UTC creation, optional start and update
times. The update time supplies `occurredAt` as a completion estimate.
Names, paths and branches are bounded and scrubbed. Branch filters still
compare the original name exactly. When the display value changes, the
daemon keeps a private digest for matching. The reader makes only GET
requests and never fetches job logs or artifacts.

The first sweep establishes a baseline. Subsequent sweeps revisit the
[30-day rerun window](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/re-run-workflows-and-jobs)
plus ten minutes and keep the oldest observed unfinished run in range.
The reader splits creation intervals at GitHub’s
[1,000-result search limit](https://docs.github.com/en/rest/actions/workflow-runs#list-workflow-runs-for-a-workflow).
The daemon records attempts returned by a split search and by page
rechecks. Completions newer than a sweep’s cutoff stay in the journal
until a later sweep covers them, even if a rerun replaces the attempt.
The journal records the subscription revision when it first sees the
attempt. Editing an active subscription before release produces an
`edited` decision and no run. New subscribers get their own baseline.
A saturated second requires resync. Scans share the GitHub host budget of
60 requests per minute and can take multiple ticks. A busy workflow can
exceed the journal limit above. The provider lists the latest attempt of
each run. An attempt superseded between reads, deleted runs and older builds
outside the initial scan can be missed. The reader does no historical
backfill. The scheduler records a `queue_limit` decision if a matching
event would exceed 100 pending event runs for an automation.

## Managing daemon updates

On Android, [check or force a daemon update](android-release.md#update-the-daemon-from-android)
from **Settings → Connections → Daemon updates** or the selected host in **Paired hosts**.

On Desktop, open **Settings → Remote hosts** or select **Manage** on a version notice.

| Action | Effect |
| --- | --- |
| **Check for updates now** | Look for a compatible stable release. Check GitHub access on the host if this fails. |
| **Update when idle** | Download this version and wait for work to finish. |
| **Cancel update** | Discard a waiting download. Future policy stays unchanged. |
| **Auto-update when idle** | Apply future releases even with the desktop closed. Off by default per host. |
| **Update now** | Skip activity checks once. **Save first. Restarting can interrupt work and lose unsaved changes.** |

### Inspect a waiting update

1. Choose **Refresh status** and expand a blocker. Check agents, reviewers, jobs, terminals and side chats. Unknown activity can delay an update.
2. After 15 minutes, **Keep waiting** dismisses the reminder. No timer forces a restart.
3. To override the wait, confirm the host, address and version in **Update now**. You need a paired, online, release-managed host. A forced update cannot be cancelled.

Keep the host address available during restart. After reconnecting, check the running version.
If the request went unanswered, refresh before retrying the same action.
If the identity changed, verify the address and restore the original host.
For a stalled restart or failed rollback, follow [recovery](release-install.md#recovery).

---

For source deployments and integrations, see [build](#build-a-daemon-bundle), [deploy](#deploy-explicitly), [release helper](#release-helper-contract-for-linux-and-asb), [update API](#daemon-update-api) and [publishing](releases.md).

## Build a daemon bundle

The bundle includes the daemon and its ACP/Node/tmux runtime. It does not include Electron or provider CLI installations. Git, Python 3.12+, Docker with Buildx, and working Docker access are required for a fresh container build.

```sh
./build-asb-daemon.sh
./build-asb-daemon.sh --ref HEAD
```

The builder defaults to the host architecture. To target a different Linux guest,
specify `--arch arm64` or `--arch x64`. The Docker builder needs native or emulated
execution for that architecture. To check a guest, use `asb exec -- uname -m`
(`aarch64` selects ARM64 and `x86_64` selects x64).

The default snapshots eligible working-directory source; `--ref HEAD` builds committed source. PowerShell entry points use the same basename with `.ps1`. Version pins and packaging inputs live in `scripts/asb-container`, `runtime/acp`, and `scripts/runtime/build-acp-runtime*`; do not duplicate them in documentation.

## Deploy explicitly

Deployment changes a running service and is separate from build validation. Back up retained state and review schema compatibility before activating a cleanup build.

```sh
./deploy-asb-daemon.sh <sandbox-name> --bundle /path/to/bundle.tar.gz
./deploy-local-daemon.sh --bundle /path/to/bundle.tar.gz
```

Use ASB deployment for pinned development sandboxes only. It cannot replace an Orchestrator-managed installation. The local updater supports an **existing** Linux x64 or ARM64 installation under `~/.ao/local-host`, with its service unit and runtime layout already configured; it is not a fresh-install wizard. Its default build can reuse matching runtime inputs or use Docker. A supplied bundle needs its adjacent checksum file.

The local updater validates the archive and runtime before stopping the daemon, backs up SQLite/settings/pairing state, activates an immutable release, and checks the executable and authenticated endpoint. Automatic rollback is permitted only when schema compatibility matches. A schema-changing failure leaves the service stopped and prints the matching backup path; do not run an older executable against a newer schema.

For that existing installation:

```sh
~/.ao/local-host/ao status --json
~/.ao/local-host/ao remote-host pair
systemctl --user restart ao-host.service
```

Provider processes and the desktop have separate lifecycles. Changed provider runtime components take effect when those providers restart.

## Release helper contract for Linux and ASB

Use `ao-daemon.json` for x64 or `ao-daemon-linux-arm64.json` for ARM64.
The download consists of this feed, the matching Linux manifest, the original
`.tar.gz` and its adjacent `.tar.gz.sha256`, under their published names in
one private directory. The managed installer retains all four under
`current/download/`. The active `current/resources/local-install.json` receipt
records `managedBy` (`release` or `source`), commit, compatibility and digests.
Release receipts also record the tag. Missing ownership requires explicit
[adoption](release-install.md#linux-daemon).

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

### Persistent sandbox installation

The Linux guest runs the same `ao-host.service` and update helper. Its installation
root is `/data/.config/harness/orchestrator`. The launcher retains the original
`data/` and `~/.ao/running.json` locations. The authenticated endpoint remains
available through the existing tunnel. Release discovery and downloads use the
guest's GitHub CLI. If the guest lacks repository access, the check fails.

Upgrade to the matching harness and sandbox CLI after a compatible stable release
and installer are available. Finish any outstanding host-managed switch with
the previous CLI first. When idle, open the harness once. It removes the old
scheduled task, stops the old system service and provisions the user service.
The installer backs up existing state and verifies pairing. Future launches
reuse the guest's current release, including after VM recreation with the
workspace disk retained. Keep local builds pinned in separate sandboxes.

If initial startup fails, the installer checks that the new service is stopped
and unlinked. Before a start attempt, or with a matching database schema, it
restores the original pairing and removes the failed installation. The harness
can then restart a previously active system service. The backup stays in
`data/private-update-backups`. If the installer cannot confirm a safe rollback,
check `update-status.json` and the [recovery procedure](release-install.md#recovery)
before restarting either service.

## Daemon update API

The packaged Linux `ao-host.service`, [Mac LaunchAgent](macos-daemon.md#update-from-the-desktop)
and [Windows x64 daemon](windows-daemon.md#update-from-the-desktop)
check at startup when due and every 30 minutes even with no client connected. Failed checks retry after 15 minutes.
The daemon keeps these deadlines across restarts.
On Linux, fresh managed installs default to anonymous HTTPS with curl. Install with
`--gh` to use the service user's authenticated GitHub CLI instead. To switch an existing
Linux service to anonymous downloads, run `systemctl --user edit ao-host.service`
and add the following override.

```ini
[Service]
Environment=AO_DAEMON_RELEASE_ACCESS=public
```

Restart the service when idle for the change to take effect.
Only compatible stable releases newer than the installed version are offered.
A source, unmanaged, foreground or development
installation stays pinned. On Linux, AO checks that the user unit's main PID and
invocation ID match this process. On macOS, AO checks the LaunchAgent PID,
program and plist path against the managed release. On Linux, set
`AO_DAEMON_UPDATE_MODE=pinned` to pin a release.
Explicit adoption remains a local installer operation.

Use the normal identity probe and paired device bearer on the authenticated
listener. Send `X-AO-Expected-Host-ID` and check the returned `hostId` before
updating that host's UI. Shared passwords and pairing codes cannot authorize
updates. The primary listener has no device access. The shutdown route stays
local. Poll `GET /api/v1/daemon-update` on connection, during updates and
after reconnect. The generated `DaemonUpdateStatus` includes

- `mode` (`systemd`, `launchd`, `windows` or `pinned`), `installedTag`, `offeredTag` (empty
  without an offer), `checkedAt` (last successful discovery) and optional
  `checkError`. A failed check retains the previous offer for revalidation.
- `checkState` is `idle` or `checking`. When
  present, `nextCheckAt` gives the next scheduled check or retry. A pinned
  installation has no schedule.
- `autoUpdateWhenIdle` (off by default), `requestId`, `automatic` and `phase`
  (`idle`, `pending`, `deferred`, `preparing` or `switching`). Display `reason`
  when deferred or switching. The old connection can disappear while switching.
- `waitingSince` and `decisionAt` persist per installation request. Use
  `hostTime` for elapsed time and `nextIdleRetryAt` for the expected idle
  retry. These are independent of the discovery schedule.
- `GET /api/v1/daemon-update?inspect=1` refreshes the in-memory idle snapshot
  for a pending or deferred request. Overlapping inspections publish in probe
  order. An inspection that times out waiting for its turn leaves the previous
  snapshot and its timestamp intact. Plain GET reads the latest snapshot.
  `idleCheckedAt` dates that evaluation and each `blockers` record has an
  `evaluatedAt`. A missing snapshot after restart is unknown. An evaluated
  snapshot with no blockers means no blockers were found. Details are limited to 100 records per category with
  `omitted` counts for overflow. A probe timeout or incomplete inventory
  defers switching. Only paired device responses include diagnostics.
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

When `canCancel` is true, send `cancel` with the current `forceToken`,
`offeredTag`, `hostId` and a new `requestId`. A forced installation or a switch
already in progress cannot be cancelled.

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

On Windows, the installed PowerShell helper receives the transaction UUID
and selected build identity. It holds `.deploy.lock` across the restart.
See [Windows recovery](windows-daemon.md#recover-a-failed-managed-update).

On Linux and macOS, AO passes its own UUID via `--transaction` to the installed helper. On macOS
the one-shot job is `io.nathanw.ao-update-<uuid>` in the user's GUI domain.
See [Mac recovery](macos-daemon.md#recovery) for logs and rollback.
On Linux the transient unit is `ao-update-<uuid>.service`. Inspect its user journal and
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
