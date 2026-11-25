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
- Completion policy is explicit. Initial default: task ready to merge after any
  configured automatic review. Also support waiting for merge and requested-turn
  completion where appropriate. PR/review/turn events drive these transitions;
  never infer success from an idle/exited process or require a remembered ping.
  Work without a PR can finish through the exact tracked assignment result,
  provided declared child work and required review are settled. The owner's
  completion-policy clarification is pending at planning time.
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
