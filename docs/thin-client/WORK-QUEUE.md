# Project work queue

Owner goal, 2026-11-26. A project queue has named parallel lanes; each lane runs
one work item at a time. A daemon service schedules work, and its project
orchestrator starts each new lead. Existing tasks/reviews remain the execution
surface. The thin desktop owns presentation only.

## Workflow and invariants

- Queue starts stopped. Starting enables scheduling and resumes its paused work;
  stopping durably disables scheduling first, then stops queue-owned leads,
  task agents and reviewers without deleting worktrees or history. Show stopping
  failures and retry them; do not claim paused while a controller is still live.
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
  It receives the exact `ao work-queue launch` command, not instructions to
  discover APIs, rewrite the brief, poll, sleep or manually report completion.
  That command starts the daemon-saved prompt/settings with a stable create ID;
  retries return the same lead. Persist the lead before releasing the startup
  slot. No uncorrelated text acknowledgement can mark an item started.
- Orchestrator startup errors/ended-without-launch are explicit and do not block
  unrelated lanes forever. Ambiguous provider delivery is retained as uncertain,
  never used to create duplicate work. Reconcile durable dispatch/create facts
  after restart; ordinary session unknown probes are not proof of completion.
- Completion policy is owner-confirmed: task ready to merge after any configured
  automatic review. PR/review/turn events drive this transition; never infer
  success from an idle/exited process or require a remembered ping. Work without
  a tracked PR does not automatically free a lane in this first version. Merge
  and requested-turn policies are reserved storage vocabulary, not exposed choices.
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
