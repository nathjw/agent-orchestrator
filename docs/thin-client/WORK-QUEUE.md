# Project work queue

## Archiving cancelled work (2026-11-26)

`a4786fe059` repairs the HTTP input fence for cancelled queue leads. Cancellation
correctly kept their input held, but the shared task-agent middleware also
rejected Archive with `TASK_AGENT_READ_ONLY`. The lead remained stopped and
visible instead of becoming archived.

Only exact `POST /sessions/{id}/kill` and `POST /sessions/{id}/exit-agent` bypass
that input fence. The existing lifecycle services still own shutdown, archive,
worktree protection and artifact retention. Sending, resuming, restoring,
switching interfaces and settings remain blocked; wrong methods and nested paths
gain no exception. The cancellation/hold is never cleared to permit archival.

Regression coverage includes locked tabs, archived tabs and cancelled queue
leads. The complete HTTP/spec/controller, session service, session-manager and
queue suites pass with race detection; complete Linux CLI E2E and new-code
pinned lint pass. Keep these non-execution exceptions when merging changes to
`TaskAgentMutationGuard`.

Queue-owned publishing guidance, sandbox-safe supervision tools and durable
incomplete-work notices are documented in
[Queue workflow follow-through](QUEUE-FOLLOW-THROUGH.md), implemented in
`bd45d7be00`. Keep its saved-workflow and Stop/cancel boundaries when merging.

Owner goal, 2026-11-26. A project queue has named parallel lanes; each lane runs
one work item at a time. A daemon service schedules work, and its project
orchestrator starts each new lead. Existing tasks/reviews remain the execution
surface. The thin desktop owns presentation only.

## Host templates and project defaults (2026-11-27)

The thin host menu has **Work item defaults**, separate from ordinary Project
and Session defaults. The full launch template is saved under the verified host
ID in this desktop's isolated preferences. Creating a project copies it into
`ProjectConfig.workQueueDefaults` through the existing authenticated API.

**Project settings → Work items** edits that daemon-owned copy. The page shares
the New work item dialog's lead, interface, named task-agent, reviewer and
review/merge controls. Explicit false choices and empty preset lists override
inherited settings. Host-template edits leave existing projects alone; project
edits leave saved items and open drafts alone. An explicit item override wins,
and an idempotent creation retry retains the item's original settings.

Projects without a saved work-item template retain the daemon's ordinary
worker/reviewer/General-agent/interface fallback. The dialog now honors the
returned defaults instead of forcing Automatic review and Auto merge on.
The host-template editor initially offers both on, matching the earlier new-item
UI. Saving a project template does not alter its ordinary agent role settings.
The CLI's mirrored project config preserves the field on unrelated edits.

`SettingsResponse.workQueueDefaultsSupported` gates editing and new-project
submission with a saved template. Deploy the updated daemon before using the
controls; an older daemon is refused instead of reporting a successful save for
an unknown field. No new route, migration, listener or desktop capability is
required.

## Workflow and invariants

- Queue starts stopped. Starting enables scheduling and resumes its paused work;
  stopping durably disables scheduling first, then stops queue-owned leads,
  task agents and reviewers without deleting worktrees or history. Show stopping
  failures and retry them; do not claim paused while a controller is still live.
  Waiting for an in-flight launch or initial input delivery remains **Stopping**,
  without a Needs attention error or repeated state writes. Receipt observation
  does not count as delivery.
  Explicit Chat shutdown records interrupted turns and cancels running activities,
  retaining partial output; unexpected controller loss still records a failure.
- Items contain a prompt, lane/order and frozen settings for the lead, General
  task-agent presets and automatic reviewer, initially copied from effective
  project defaults. Editing later project defaults cannot change queued work.
  Editing/reordering/moving/deleting is allowed only while pending, enforced
  transactionally in the daemon. Cancelled work retains its history.
- Public states are Pending, In progress and Completed. In-progress detail can
  be Starting, Working, Paused or Needs attention; completed outcomes distinguish
  success and cancellation. Errors never masquerade as success or free an active
  lane. A pending startup failure remains visible and requires a deliberate retry.
- Persist a lane reservation and one project-wide orchestrator startup slot
  before dispatch. Unique SQLite constraints enforce one active item/lane and
  one starting item/project, including crash recovery and concurrent clients.
  Other lanes can run while the orchestrator starts one new item.
- Send one bounded, idempotent startup request to the project's orchestrator.
  Codex Chat receives an exact `work_queue_launch` AO tool call; other controllers
  receive the pinned `ao work-queue launch` command. Neither requires discovering
  APIs, rewriting the brief, polling, sleeping or manually reporting completion.
  Both start the daemon-saved prompt/settings with a stable create ID;
  retries return the same lead. Persist the lead before releasing the startup
  slot. No uncorrelated text acknowledgement can mark an item started.
- Orchestrator startup errors/ended-without-launch are explicit and do not block
  unrelated lanes forever. Ambiguous provider delivery is retained as uncertain,
  never used to create duplicate work. Reconcile durable dispatch/create facts
  after restart; ordinary session unknown probes are not proof of completion.
- Default completion is task ready to merge after any configured automatic
  review. Per-item **Auto merge** instead holds the lane until all tracked PRs
  are merged and owned work settles. PR/review/turn events drive these transitions;
  never infer success from an idle/exited process or require a remembered ping.
  Work without a tracked PR does not automatically free a lane. The queue-wide
  merged/requested-turn policy strings remain reserved storage vocabulary.
- Pause/cancel fences late startup commands and late child/reviewer creation.
  Resume preserves native sessions and supplies one idempotent continuation when
  interruption requires new input. An idle/completed turn is not replayed as the
  original prompt. Cancelling one item stops its descendants, releases its lane
  only after stopping is confirmed, and leaves unrelated project work alone.

## Implementation seams

1. Add domain queue/lane/item facts, a new migration and sqlc queries. All CDC
   comes from DB triggers. Keep settings typed and bounded; no secrets in rows.
2. Add a service with transactional claims, stable dispatch/launch identities,
   CDC wakeups and startup/reconnect reconciliation. A bounded safety tick can
   recover missed events; no agent or UI polling is part of scheduling.
3. Reuse Session service/manager spawn, continuation and scoped stop boundaries,
   existing per-session reviewer settings and named General presets. Snapshot
   task-agent presets are discovered in the lead/session scope through the CLI.
   Keep launch/model/effort/approval validation and private-profile fences.
4. Expose bounded, host-authenticated project queue APIs and a thin CLI launch/
   inspection surface. Generate OpenAPI and frontend types from source DTOs.
5. Add Work queue under the project, preserving Artifacts first and Orchestrator
   second. Use readable lane columns, compact cards, visible startup/pause/error
   states, task links, prompt editor and familiar harness/model/effort/approval
   controls. Keep project-role settings separate from per-item overrides.
6. Verify storage races, restart/duplicate-event recovery, both serialization
   constraints, stop/cancel/start races, failures and exact configuration. Run
   affected Go/UI suites, contracts/typecheck, actual isolated Electron review
   and isolated ASB/local-model workflow evaluations. Preserve production data
   and record exact test/platform gaps.
7. Commit/push cohesive stages, record implementation/merge references in the
   ledger, rebuild/audit client, build a complete compatible daemon bundle and
   safely roll out after idle checks and consistent backups.

## Security and scope

No new listener, auth exemption, desktop execution, Cloud, telemetry or update
path. Scheduling runs only on the connected host daemon. A normal daemon restart
recovers durable queue intent; user Stop remains authoritative. Lifecycle
shutdown does not turn paused/cancelled work back into new work. This is a small
explicit queue workflow, not a general automation language. Other harnesses keep
existing generic behavior; real harness validation targets Claude Code,
OpenCode 2 and dsh (local model where possible).

### Codex Auto and same-host queue startup (2026-11-26)

The first local `agent-orchestrator` item reached its Codex Chat orchestrator,
which ran the exact pinned CLI once. Its Auto shell returned a stale-run-file
error even though the daemon was healthy: a sandboxed shell cannot rely on the
host PID/network namespace. No lead was created; the item correctly stayed
pending with an error instead of duplicating work or completing the lane.

Codex Chat startup now uses the existing stdio AO MCP server, launched outside
the shell sandbox. Its new `work_queue_launch` tool accepts only bounded item ID
and attempt arguments. CLI and tool share the same HTTP launch helper, taking
caller identity only from `AO_SESSION_ID`. The daemon still enforces saved
settings, caller/attempt, queue Stop/cancel, and stable create-ID fences. No shell
execution, arbitrary URL/API forwarding, new listener, default Bypass permission
or general-purpose CLI bridge is added. Existing queued startup bytes remain
unchanged; explicit Retry creates the new dispatch. Terminal startup stays pinned
to its daemon executable. Restart an idle older Codex controller after updating
the daemon so its AO tool server uses the updated binary and tool list.

Implemented in `e12a3f799d`. The local host's daemon is updated, and its idle
orchestrator was stopped/resumed through the ordinary session API so the new
tool definition is loaded. AO conversation/message identities and Auto approvals
are unchanged. A real MCP call with an invalid attempt returns the daemon's
`WORK_QUEUE_LAUNCH_FENCED` envelope without admission. Full affected suites,
private-profile and race checks, vet and pinned new-code lint pass.

The owner subsequently approved retrying the original Auto merge item. One Retry
at `2026-11-26T08:51:55Z` created worker `agent-orchestrator-2` and reached Running
in about 12 seconds. The orchestrator called `ao/work_queue_launch` once (4.173 s),
then finished its startup turn; it used no launch shell, polling or replacement
spawn. The worker's first turn is active, with its saved prompt/settings, Auto
approval, automatic review and Auto merge unchanged. This verifies startup, not
completion or merging of the requested change. Private evidence:
`/tmp/ao-local-queue-{retry.log,e2e.json,retry-verified.json}`.

## Storage milestone and resume design notes

The first storage slice adds only queue tables/indices/triggers and generated
queries. The existing CDC vocabulary has a database CHECK constraint; widening
it would require rebuilding the shared event table. Automatic review rejected
that data-integrity risk. Queue facts instead use its existing project-scoped
`session_updated` envelope with `payload.workQueueChanged=true`. Subscribers must
recognize that marker explicitly, without interpreting it as a session-status
change. Existing event rows, sequence watermarks and shared triggers are untouched.

Storage checks pass: complete SQLite/domain suites and race-enabled queue tests
for concurrent claims, strict lane head order, immutable admitted items, replay
conflicts, atomic moves, stale writers and a stopped queue's close/reopen recovery.
The new migration is `20261125221305777_project_work_queue.sql`.

Resume must preserve requested-work relationships, not merely reopen a CLI.
Stopping a controller normally ends its turn as interrupted; while the queue is
paused, defer reconciliation/callbacks for its owned coordination requests. On
resume, register a durable continuation for each interrupted leaf request with a
stable generation-specific ID, suppress its extra callback, and forward its exact
result/binding into the original request. Original joins/callers then receive one
correct result after resumed work really ends. Continuation links form a bounded,
acyclic chain across repeated pauses; completed work is never replayed. Failed or
ambiguous deliveries remain explicit, not silently converted to success.

Use an internal, callback-suppressed tracked input for the orchestrator startup
turn (not public self-send), so both Chat and Terminal have an exact startup-end
receipt. Queue lead spawns should defer their initial prompt until the session is
ready, including Terminal mode: a stop during workspace preparation must not let
an argv prompt begin later. A stable lead create ID still prevents duplicates.

Queue-owned session hold is derived from queue/item facts at the daemon boundary;
do not store another copy of session display status. Preserve existing lock,
archive and stop behavior. New task-agent/reviewer creation and callbacks honor
the hold. Release an item's lane only on its configured durable completion
milestone or after confirmed cancellation. PR policies must not mistake a
not-yet-observed PR for a no-PR response; generic response work uses the explicit
requested-turn policy. Native unresolved input/checkpoint evidence must block
completion rather than guessing an agent is finished from idle.


## Implementation and upstream merge seams

- Storage: `20261125221305777_project_work_queue.sql` (committed in
  `426661a768`) adds queues, lanes, frozen item settings and unique admission
  constraints. The new continuation migration adds request replacement links
  and first-write-wins pre-stop controller snapshots. No shared event table or
  existing migration is rebuilt.
- `service/workqueue` owns CRUD, bounded summaries, intent generations, lane
  admission and reconciliation. The daemon subscribes to coalesced CDC events;
  a 30-second safety sweep recovers missed notifications. Per-project runners
  retain a dirty flag so an event arriving during reconciliation is not lost.
  A slow project does not block other projects.
- `SessionRuntime` delegates to existing Session, Coordination and Review
  services. `ao work-queue launch ITEM --attempt TOKEN` accepts only the saved
  orchestrator and current running attempt. Stable `queue-lead-ITEM` work IDs
  and ordinary session create IDs prevent duplicate leads. The startup slot is
  released only after the prompt has a durable acceptance receipt.
- Lead approval/model/effort and reviewer configuration are seeded before any
  controller starts. Queue-owned reviewer selection uses its saved configuration
  directly. `ao agent-preset` reads item-owned named task-agent profiles when
  invoked inside the queue's project, including its task-agent tabs; global
  lookups remain explicit. These profiles are available choices, not an automatic
  instruction to create that many agents.
- Stop saves intent before process shutdown. Existing input fences derive a
  queue hold from the item and queue; there is no persisted session display
  status. Stops capture only live controllers, plus whether work/review was
  active. Already stopped, locked and archived agents are not resurrected.
  Start reopens captured controllers and records idempotent continuation inputs
  for interrupted requested work. Replacement receipts forward exact results
  into the original request, preserving joins and one caller notification.
- Cancellation retains item/session/worktree history and releases its lane only
  after scoped task shutdown, including its reviewer, is confirmed. Startup still
  provisioning stays Stopping until settled. An ended orchestrator turn that did
  not launch anything leaves a visible pending error; Retry is explicit and the
  failing head is not skipped. Ambiguous native delivery is never blindly replayed.
- Ready requires an actual Ready task/PR read model, settled owned requests,
  inactive/settled native and Chat work, and approval from the selected reviewer
  against each current open PR head when automatic review is enabled. A merged
  task also finishes. Ordinary requested-turn callbacks retain their existing
  narrower meaning and do not by themselves advance a lane.
- API shapes live in `controllers/dto.go`; routes are in `controllers/work_queue.go`
  and registered in `specgen/build.go`. The ordinary work-request DTO deliberately
  excludes queue-only execution flags. The CLI is HTTP-only and contains no
  scheduler or runtime code.
- Thin UI: `renderer/WorkQueue.tsx` and the host/project `/queue` route. Navigation
  stays Artifacts, Orchestrator, Work queue, then tasks. Item editors stay inside
  the main area and use the Appearance width and shared agent controls. Item
  creation uses a stable retry ID. Mutations use revisions; stale Stop remains
  authoritative. Completed/cancelled history is collapsed, and old daemons get
  an explicit upgrade message. Queue CDC markers invalidate queue queries only;
  reconnect and disconnected-stream fallback refresh them as well.

### Validation in progress

Real migrated SQLite tests cover concurrent admission, close/reopen recovery,
strict lane order, pending-only edits/deletion, stale writers, exact continuation
forwarding and derived lead/child input holds. Scheduler tests cover stopped
queues, one orchestrator startup, parallel lanes, launch-token fencing, replayed
launches, failed shutdown, retained native identity, cancellation while startup
settles, frozen presets and default-independent create retries. Coordination tests
cover internal self-input leases/callback suppression and one final caller receipt
following a resumed child turn. UI tests cover lane ordering, state labels,
start/stop confirmation, retained links/history, stable prompt retry IDs and
old-daemon messaging. Full affected suites, lint and native/ASB evaluation results
will be recorded below before rollout.


## Native and ASB evaluation

The first native run found eager remote-client construction during reload;
client creation now occurs only when a connected query/mutation runs. The actual
sandboxed Electron check passes queue navigation, lane creation, saved prompt
creation, model/effort controls, Start/Stop, reload and main-area editor bounds.
No model input is sent by that fixture. Screenshots are retained locally under
`/var/tmp/ao-queue-lab-tmp/ao-thin-smoke-evidence-YuOo0h`.

The first ASB run found that the asynchronous orchestrator row preceded its Chat
controller. Dispatch now waits for durable provisioning and treats unpublished
controllers as input backpressure. Regression tests cover both boundaries.
The corrected real OpenCode/local-DeepSeek evaluation passed in 65.2 seconds:
three saved items across two lanes; at most one orchestrator startup; two leads
running in parallel; the second item in the first lane remained pending; stale
revision Stop paused both tasks; Start retained both leads and registered a
continuation for the interrupted exact request; cancellation confirmed shutdown
before the next lead started. All three test items were then cancelled and the
queue stopped. Production stayed on PID `154313` throughout. The separate
`work-queue-eval` project used `/data/workspace/default` and the default project's
role settings; metadata verified DeepSeek Max and bypass approvals. Private
traces/scripts/data stay in `/data/.config/harness/orchestrator/work-queue-eval-20261126`
and `/tmp/ao-work-queue-eval`, never in Git.

Queue readiness is independently exercised with the actual runtime adapter:
no PR, building status, missing/wrong/changes-requested reviews, unfinished child
requests, undelivered callbacks, unresolved native checkpoints, active task
agents and queued Chat input all prevent advancement. Approved current-head
review and settled work allow it; a merged task still waits for its active child
work. This evaluation did not create or publish a real PR.

Shutdown checkpoints advance a queue epoch and save its live controller snapshot
before Chat detaches, retaining desired intent. On boot, running items are fenced
while controller recovery finishes, then ordinary session services adopt or
resume them. Snapshot consumption follows successful restoration. Interrupted
startup attempts remain explicit/retryable. User Stop survives every restart.

Ordinary complete affected backend suites pass, as do focused private-profile
queue/security checks, race suites, pinned new-code lint, generated contract
drift/typecheck and 211 affected UI tests. The complete preserved upstream
`ao_local` suites still expect capabilities this fork excludes (Cloud/link/mobile
restore, telemetry, Unreal and local browser automation); their broad private run
fails for those expectations. They were retained, not skipped or represented as
passing. Native coverage for this feature is the explicit queue fixture; the
pre-existing complete smoke's unrelated task-agent interface-switch stall is not
claimed fixed. Native macOS/Windows runners and hosted private CI are unavailable;
private repository Actions remains disabled. Final production verification is
recorded separately below.


## Final rollout and validation (2026-11-26)

Implementation commits: `426661a768` (storage), `a38b68ed42` (scheduler/API/UI),
`617f3e77a3` (startup/reconnect/recovery), `2cd2c8147a` (native adoption without
replay), `098c78eff8` (explicit retries and uncertain-input fences), `b71d2f7bd7`
(current CLI pin for preserved pre-upgrade orchestrators).

A second real ASB evaluation used the complete `2cd2c8147a` bundle and DSH's local
DeepSeek model in Terminal mode at Max effort/bypass permissions. The daemon
restarted with its requested native turn in flight. The same lead and native
identity were adopted, the exact original request completed, and there were zero
unnecessary continuation inputs. Its no-PR response correctly did not advance a
Ready-to-merge lane. Cancellation then confirmed shutdown. The check finished in
63.667 seconds. All evaluation agents and the isolated daemon are now
stopped; their private histories and evidence are retained outside production.

Final production daemon: `b71d2f7bd74a83ca11bc53b3a15a744125f398f6`, PID `271559`.
The later retry guard refuses uncertain deliveries before reopening any controller;
shutdown retries keep the queue stopped, and explicit task retries use distinct
receipts. A launch that failed before creating a lead requires cancellation and a
new item; it does not reset an immutable coordination receipt.

- Complete bundle SHA-256:
  `739e7e24ee8515b13e37ebeb5c583b76d4e1c96876b739634c854084cc7c877b`.
- Running executable SHA-256:
  `4e7e717d9971de03ab97a54fefa8bbeaa749e7e904556c86ae9ae804f2570b44`.
- Runtime signature remains
  `d166f236179284359462b0dbc7666465d269b607136023f6cd0450df7f0ff383`;
  ACP/Node/tmux resources are reused only after matching their build inputs.
- Compatibility is now `ao-sqlite-3bec32b56c1dcc885663d989b33e00add8c33f87`.
  Two additive migrations create the queue, continuation and pause tables. A
  rollback must restore the pre-migration database/state with the previous
  executable; replacing the binary alone does not roll back the schema.
- Idle-checked consistent backup:
  `/data/.config/harness/orchestrator/data/private-update-backups/work-queue-20261125T235049Z`.
  Verification confirms all 101 sessions, eight projects, 53 artifact files,
  three paired devices, exact settings/project configuration and native identities
  are preserved. SQLite integrity is `ok`; the authenticated secondary listener
  still refuses missing credentials. The default queue is stopped, with one lane
  and no items; deployment starts no model work.
- Final native queue fixture passes on the committed UI: navigation, lanes,
  frozen prompt/settings, Start/Stop, reload, main-area bounds, real OS sandbox
  and no renderer errors. Evidence:
  `/var/tmp/ao-queue-lab-tmp/ao-thin-smoke-evidence-5JqX5D`.
  Root and isolated app archives match SHA-256
  `ce5d25d9d9145b9ec807e76685180b918f108c43fb0284e18af346259595c58e`.
  Thin archive audit passes (649 entries, unchanged 88,133-byte Electron main;
  no local daemon, excluded SDK/runtime or Cloud execution restored).
- Frontend typecheck and 211 affected tests pass. Complete affected ordinary
  SQLite/domain/session-manager/coordination/review/HTTP/CLI/daemon suites pass;
  queue/coordination race suites, private-profile services and focused security/API
  checks, private vet and pinned new-code lint pass. The final queue race pass
  also covers the explicit retry guards.

### Complete-suite gaps, reproduced on the pre-queue revision

The complete ordinary `go test ./...` run was attempted. This shell's inherited
`umask 0002` creates group-writable `testing.T.TempDir` directories; the credential
filesystem guards correctly reject those. With CI's `umask 0022`, the complete
agent and integration packages pass without changing any guard or test.

Four other failure groups reproduce on unchanged pre-queue `f57ab26452` in an
independent worktree: OpenCode 2's invalid native-session fixture in agent registry;
Cursor WAL/sidecar import expectations; interactive Bash cue readiness (and missing
zsh in the broader run); and account-scoped keychain fallback expectations. Logs
are retained in `/tmp/ao-queue-go-all.log`, `/tmp/ao-queue-ci-umask.log` and
`/tmp/ao-queue-baseline-failures.log`. These untouched failures are not labelled
passing or silently skipped. The broader private-profile exclusions described
above also remain. No unrelated account/security, Cursor or shell behavior was
changed to make this feature appear green.

## Using the queue

Open **Project → Work queue**. Add lanes and work items, review the saved lead,
task-agent profile and optional reviewer settings, then choose **Start queue**.
New items default **Automatic review** and **Auto merge** on. Switch either off
before adding the item when needed; Auto merge stays unavailable on hosts without
support. Saved items retain their choices. With Auto merge off, items complete at
Ready to merge. With it on, guarded squash merging keeps the lane occupied until
all of an opted-in item's PRs are merged. Use an item's menu to
edit/reorder/move/delete pending work, or cancel admitted work. **Stop queue**
prevents admission immediately and stops its owned work;
**Start queue** resumes it. Completed/cancelled history stays collapsed below its
lane. An ordinary no-PR response alone does not complete a queue item.

Close and reopen the rebuilt desktop with `./run-thin-client.sh` to load the UI.
To build/deploy another revision, use the root scripts documented in DAEMON.md;
Docker remains the portable default. Deployment to this already paired host can
use `./deploy-asb-daemon.sh agent-sandbox --bundle /path/to/bundle.tar.gz --no-tunnel`
to retain its existing SSH forward. This rollout's temporary extra tunnel was
closed; the production daemon keeps running.


### Preserved orchestrators and CLI upgrades

A final production-only compatibility probe found that `default-63`'s preserved
provider processes still resolved their older pinned `ao` executable, which lacked
`work-queue`. No model prompt was sent to discover this. `b71d2f7bd7` supplies the
current daemon executable explicitly in each new startup command, safely quoting
its path, so an existing orchestrator does not have to restart or repair PATH.
Already saved startup receipts retain their original bytes across replacement;
new dispatches get the new executable. Tests exercise real POSIX argument parsing
with spaces, quotes and literal `$`, plus immutable dispatch replay across upgrades.
The current CLI was also successfully checked inside the preserved orchestrator's
actual old environment without sending model input.

The follow-up deployment is idle-checked and verified at PID `271559`; its fresh
same-schema backup is
`/data/.config/harness/orchestrator/data/private-update-backups/work-queue-cli-pin-20261126T000351Z`.
`work-queue-cli-pin-deploy-verification.json` confirms the running binary and all
protected state. Keep the original pre-migration backup above for rollback to a
pre-queue daemon. The desktop artifact is unchanged by this daemon-only pin.


### Work-item model picker correction (2026-11-26)

`ee12c4b7b0` fixes lead/reviewer model selections reverting and Add to queue
becoming unavailable after a harness change. The shared picker sends multiple
callbacks for one selection (model, mode clearing, sometimes effort); the queue
form previously rebuilt each role from the same render snapshot, so later updates
overwrote earlier ones. Each callback now merges into the current role through a
functional state update, including harness resets. Approval intent is retained.
Keep this update boundary when merging shared picker changes from upstream.

Five regressions use the actual model field/combobox and verify both roles,
returning to a catalog default, immediate submission after a harness change,
selected effort and approval preservation. Frontend typecheck, all 159 thin tests
and 53 shared model-control/preset tests pass. The real sandboxed Electron queue
fixture also changes both harnesses, changes models, explicitly selects reviewer
effort, checks the submitted settings, starts/stops the fixture queue and reloads
without renderer errors. It starts no agent and uses only scratch data. Evidence:
`/var/tmp/ao-queue-model-lab-tmp/ao-thin-smoke-evidence-F7xX8C`.

The rebuilt local package matches the verified native lab archive (SHA-256
`43a974e3b642e8c154f5a4caef01d553ce1259d6ed9cc1cff93455de267089d2`),
and the thin artifact audit passes. Close and reopen the desktop using
`./run-thin-client.sh`. This form correction needs no daemon deployment.


### Codex reviewer blocked by its inner sandbox (2026-11-26)

The default project's lane-2 item 3 saved Codex / gpt-6.2-sol / Bypass correctly,
but the daemon wrapper replaced its approval choice with Auto and the Chat service
forced read-only. The reviewer could not even read task.md: Codex's inner bwrap
sandbox failed to create its UID map inside ASB. One requested pass and the three
bounded automatic retries failed without a submitted result. The queue correctly
retained the lane instead of treating those replies as successful reviews.

`91e93324f3` honors explicitly configured Codex reviewer approvals in both Chat
and fresh/restored Terminal launches, retaining a restricted absent/default
policy. An explicit launch also corrects the stale approval stored by older
controllers. `52c3dbe7e4` fixes startup recovery dropping the matching selected
reviewer's role approvals; it preserves the review's own native identity, model
and effort. Another selected harness does not retarget a historical reviewer,
and worker Bypass does not implicitly authorize reviewer Bypass. OpenCode's
existing recovery behavior for an absent approval override stays intact.

These are daemon changes, without a schema or runtime-input change. Preserve
these seams during upstream merges: Codex reviewer launch/restore flags, the
review Chat daemon wrapper, review-owner policy selection in Chat, and the
review engine's persisted-controller recovery. Never respond to a sandbox failure
by changing host UID policy, disabling ASB isolation, or automatically enabling
Bypass. Only the user's explicit reviewer approval selection grants it.


The complete affected ordinary reviewer-adapter, Chat, review core/service,
daemon, Codex app-server and queue suites pass. Focused private-profile security
and recovery checks, launch/recovery race suites, vet and pinned new-code lint
also pass. The live final rollout runs `52c3dbe7e4` at PID `349067`, preserving
106 sessions, eight projects, 65 artifact files, three paired devices, existing
native identities, settings, queue Running intent and all three frozen work items.
SQLite integrity and authenticated-listener refusal checks pass. ACP/tmux inputs
and the storage compatibility ID are unchanged.

The preserved Codex reviewer conversation now restores Bypass. Retrying only the
blocked review read the task, ran git/gh inspection and submitted an approved
result in 22 seconds (04:03:08–04:03:30 UTC). Run
`e1428a36-98ef-459c-a1b5-36122b780216` recorded GitHub review `6068391210`;
queue item `wq-c7d699d5-8502-4e20-9d6c-4454852a89cd` then completed, freeing
its lane. The original failed runs and conversation were retained. No desktop
rebuild/restart or host sandbox-policy change is needed for this daemon fix.


## Per-item automatic merge plan (2026-11-26)

Add an opt-in Auto merge choice to saved work-item settings (off for existing
and new items). Pending items may edit it; admitted settings stay frozen. An
item without it retains Ready-to-merge completion. An item with it holds its
lane until every tracked PR is provider-confirmed merged and owned work settles.

The daemon, not an agent prompt or desktop timer, will request squash merges
through the existing guarded PR action service only after ordinary queue readiness
and the selected current-head automatic review. Reuse fresh SCM checks, review,
thread/conflict/stack rules and the atomic expected-head SHA guard. Retain all checks guards; a confirmed absence of checks uses the existing
two-minute settling rule. Recheck queue intent, item cancellation, ownership and
review/work readiness immediately before the remote mutation. Stop/cancel prevents
new merge requests; a provider mutation already accepted cannot be recalled.

Store the choice in the existing settings JSON, omit false to preserve old
create fingerprints, regenerate API types, and expose feature support so an older
daemon cannot silently accept the option. Show Auto merge on cards and Merged
on completed opted-in items. Unexpected merge errors hold the lane with an
explicit Retry; changed heads/readiness wait for fresh events. Restart recovery
uses provider facts instead of replaying a completed merge. No migration, local
execution, agent permission change or Cloud capability is required.

Validate saved/edit/retry behavior; ordinary and automatic completion milestones;
current-head review and provider guards; Stop/cancel during fresh-state reads;
partial/multi-PR progress, errors and restart recovery. Run affected backend and
UI suites/contracts, private/race checks, and a sandboxed native desktop fixture.
Build the local client and a compatible ASB bundle, preserve live state/pairings
on deployment, and record implementation refs and evidence in the ledger.


The existing ASB documentation task reports unknown CI because no checks are
configured. Automatic merging opts into the existing guarded no-checks path:
the provider must confirm zero started checks/statuses and a known age of at
least two minutes. Pending, failed, cancelled or unreadable checks remain
blocked, as do drafts, conflicts and incomplete/negative review facts. This is
not a force/admin merge or a change to the CLI's normal strict merge policy.

Merge-readiness retries are rate-limited per item for 30 seconds after an actual
eligible attempt, so unrelated chat/tool CDC events do not hammer the provider.
Working agents do not arm that backoff. Confirmed merged facts are always read
without waiting for it; explicit Retry clears it. The cache is process-local and
safe to discard on restart because the guarded service rechecks provider facts.


### Automatic merge rollout and verification

Implemented in `816ebbd9b2` and `a19a700497`. The latter handles the real ASB
repository's confirmed-empty checks and bounds eligible merge-readiness retries.
The complete affected domain, queue, PR, daemon, SQLite/store, HTTP/spec/controller,
CLI and SCM adapter suites pass. Private queue/PR services and daemon security
checks, queue/PR race suites, final Auto merge race checks, vet, pinned new-code
lint, frontend typecheck and all 163 thin tests pass. Raw provider mutations use
in-process SCM fixtures with the real guarded ActionService and existing adapter
fixtures; no production PR was merged as a validation step.

The actual sandboxed Electron fixture verifies default-off opt-in, saved settings,
opening an item again, model/harness/effort controls, lane controls, reload and the
Merged completion label, without starting an agent. Evidence:
`/var/tmp/ao-queue-automerge-lab-tmp/ao-thin-smoke-evidence-ZewR4l`.
Root and isolated desktop archives match SHA-256
`f91900d9ff3c18eeef4c3c760fc0994e26a70cb53401b4a0c06605e8f4edbb55`;
the thin artifact audit passes (649 entries, unchanged 88,133-byte main process).
Close/reopen the desktop with `./run-thin-client.sh` to use the new control.

ASB runs `a19a7004974b2a9b9499a0c65f2744ee7ba2519c` at PID `375227`. Idle-checked backup:
`/data/.config/harness/orchestrator/data/private-update-backups/work-queue-auto-merge-20261126T044320Z`.
Verification preserves 108 sessions, 8 projects,
70 artifact files, 3 pairings,
settings/native identities, queue intent and all 3 frozen
items. SQLite integrity/authentication checks and the existing SSH forward pass.
The new capability is available; existing items remain opted out. Runtime inputs
and storage compatibility remain unchanged. Stop queues before downgrading to a
pre-feature daemon: schema compatibility does not imply support for saved Auto
merge intent. No archived history or excluded upstream implementation is removed.

## Item titles (2026-11-27)

The New work item and pending-item editors accept an optional single-line title
of up to 120 characters. Cards show the saved title above the prompt preview.
The daemon uses that same title as the new lead session's explicit display name;
the complete prompt remains the lead's brief. Pending titles can be edited or
cleared. Once admitted, the title stays frozen with the saved launch settings.
Untitled and existing items retain their prompt preview and prompt-based lead
name, and already accepted launches are never renamed or replayed.

Implemented in `61329f2e60`. A new additive SQLite migration stores titles with an
empty default for existing rows. Title fields are optional in the API, and empty
titles are omitted from create fingerprints to preserve legacy request retries.
Regenerated SQL bindings and OpenAPI/frontend types are committed together.
Use the matching private daemon bundle to save titles; older hosts continue to
support untitled requests. This adds no listener, desktop execution or IPC
capability. Deployment is separate from this implementation PR.

## Draft items (2026-11-27)

Pending items can be saved as **Draft**, including when first created. Drafts
remain editable, movable, reorderable and deletable, and survive daemon/client
restarts. They never reserve a lane or the project's startup slot while the
queue runs; the next non-draft pending item in that lane can proceed. **Mark as
pending** releases a draft back into the lane's saved order. The editor's Draft
checkbox and pending-card menu both change this choice. Once an item is admitted,
it cannot become Draft, even while paused or blocked.

The daemon owns the flag in an additive `work_queue_items.draft` migration,
with a pending-only constraint and revision-fenced edits. Both the scheduler's
candidate and lane-head queries exclude drafts. API summaries and full items
include the flag; omitting it in an edit preserves saved Draft intent. Existing
rows default to non-draft. Create request fingerprints retain absent-field
compatibility and distinguish Draft intent. The `draftSupported` capability
keeps Draft unavailable on older hosts instead of silently submitting runnable
work. A matching private daemon is required; this implementation does not deploy
or restart any live host. Stop queues before downgrading to a pre-Draft daemon.

The saved Draft flag is separate from the editor's unsent, in-memory form draft.
The form keeps that choice across navigation and locks it during submission.
No listener, authentication, local execution or desktop IPC capability changes.

## Work item attachments (2026-11-27)

The thin client's work item editor accepts the same user-selected files as Chat:
pick multiple files, paste images/files into the prompt, or drop them onto the
prompt area. Chips show original names, sizes and new-image thumbnails; each
file can be removed. The Chat limits apply: eight files, 50 MiB per file and
100 MiB total, with SVG rejected. Saving waits until file reads finish. Unsent
new-item files survive navigation in renderer memory alongside the prompt.

Files upload when the item is saved. The daemon retains canonical bytes under
`<data>/work-queue/attachments/<item-id>`, using its confined attachment store.
The separate, symlink-fenced namespace cannot overlap ordinary session history. A new
`attachments_json` column stores only descriptors, never base64. Pending edits
retain omitted attachments, accept references only from that item's saved list,
and allow explicit removal with an empty list. Admitted/completed items are
read-only. Large saves use Chat's upload timeout marker. The optional
`attachmentsSupported` capability disables uploads on older hosts.

Lead preparation resolves the durable queue create identity and verifies the
project, orchestrator and active/noncancelled item before reading any bytes.
The ordinary spawn attachment flow copies them into the lead's canonical store
and Git-excluded `.ao/attachments` workspace directory. Both Chat and Terminal
receive those paths in the durable deferred assignment. Staging must not create
an attachment-only kickoff turn; preserve that fence on upstream spawn merges.
Files remain available through ordinary session attachment restoration after
worktree removal. Saved item chips retain names/sizes; reopening does not load
file bytes or offer a new desktop filesystem capability.

Deploy a matching daemon before using the controls. No listener, authentication,
Cloud, telemetry, local process or preload authority changes are required.

Queue creates and pending edits carrying `X-AO-Attachment-Upload: 1` use the
existing ten-minute attachment deadline for their exact POST/PUT routes. Other
queue operations and unmarked requests retain the ordinary REST budget.

File-owning create/edit/delete calls serialize by item. After the database
mutation (including a failed or cancelled write), bounded uncancelled cleanup
rereads the committed reference list and removes unowned bytes. Claims remain
transactionally revision-fenced, so an edit losing to a claim cannot delete its
retained files. A deleted row removes its queue owner directory. Unavailable
ownership reads report an error and retain bytes; idempotent creation and stale
edit retries also reconcile cleanup when reads recover.

## Item categories (2026-11-27)

The new-item and pending-item editors provide a fixed **Category** selector:
**Feature**, **Bug**, **Chore** or **Other**. Cards show a category badge alongside
the queue phase, including drafts, active work and completed history. New and
existing uncategorized items default to Other. Saved categories remain visible
when viewing admitted items, whose brief and category are frozen together.

The daemon stores the category in an additive, constrained SQLite column and
returns it in full items and board summaries. Omitted create categories preserve
legacy retry fingerprints; omitted edit categories retain the saved value.
Unknown and empty explicit categories are rejected. The `categorySupported`
capability disables selection on older hosts without adding unsupported fields
to their requests. Unsent categories remain in the host/project-scoped form draft
across navigation and retries; losing host support blocks silent category loss.
Use the matching private daemon to save categories. This adds no listener, local
execution, IPC or scheduling authority.

## Startup failure notifications (2026-11-27)

When a saved work item fails to start, the host records an unread **Work item
failed to start** notification with its title (or prompt preview) and the failure
reason. This includes an orchestrator ending without launching the item, a failed
lead launch, and startup preparation errors. The thin client receives the existing
authenticated notification stream even while another page is open. Clicking the
notification opens that host's project Work queue, including when no lead session
was created.

Notifications are historical failure facts, separate from the item's existing
Needs attention/Retry behavior. Each startup attempt has its own durable dedupe
key: repeated reconciliation, acknowledgement, dismissal and daemon restarts
do not re-raise the same fact. A new failed retry may notify again. Persisted
startup failures retry notification delivery after a temporary write failure.
Normal recovery checks, revision conflicts, successful starts and explicitly
stopped/cancelled work do not produce startup failure alerts.

A matching private daemon and rebuilt thin desktop are required. An additive
notification-table migration preserves history and source dedupe keys while
allowing a project-owned failure without a session. Existing session/PR
notification requirements remain enforced. No new listener, desktop IPC, OS
notification permission, local execution or Cloud capability is added.

## Agent-raised proposals

Project agents may propose work with `ao work-queue raise --request-id UNIQUE_ID
--title "Fix reconnect" --description "Preserve the selected host" --category bug`.
Use `--description-file FILE` for a longer brief, repeat `--attach FILE` for up to
8 files totaling 10 MiB, and select `--lane LANE_ID` from `ao work-queue list`.
Omitting the lane uses the project's first lane. Reuse a request ID only for an
exact retry. The scoped transport attributes the request to its project agent;
standalone, stopped, locked, archived and foreign-project agents cannot submit.

The dedicated strict API accepts only the title, description, attachments,
category, lane and retry identity. It copies daemon-owned project defaults and
always saves a draft. Agents cannot choose execution settings or promote items
through their transport. A person reviews and edits the draft before marking it
pending. Drafts never reserve a lane or launch work, even in a running queue.

Both queue cards and item details show **Raised by agent**, the submitting name
and a link to that agent's transcript. Attribution is immutable across edits,
promotion, moves and workflow updates. It keeps the original session ID and name
without a foreign key, so removing a session does not erase its recorded origin;
the link can open its transcript only while that session is retained.
