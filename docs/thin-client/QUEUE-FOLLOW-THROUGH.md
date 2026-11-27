# Queue workflow follow-through

The queue MCP workaround described in the original rollout below is superseded
by [the scoped CLI transport](AGENT-CLI-TRANSPORT.md). The same queue services,
receipts and Stop/cancel fences remain; all four supported harnesses now use
normal `ao work-queue`, `ao artifact` and `ao session claim-pr` commands.

Owner-authorized repair, 2026-11-26. The local test-build worker committed its
change but stopped before pushing/opening a PR. Its completion subscription
worked; generic freeform publishing instructions, shell-only inspection and
missing stalled-work handling prevented the configured queue workflow finishing.

## Contract

Application failures now use [bounded daemon recovery](FAILURE-RECOVERY.md).
Exhausted review/runtime failures require manual intervention and never create
a diagnostic follow-up for the orchestrator or task lead.

- A saved queue item is an explicit project workflow: implement, verify, commit,
  push its task branch and open/claim a PR, address configured review/CI feedback,
  then reach Ready or let the daemon merge when Auto merge is saved. Supply this
  authoritative context to the lead and supervising orchestrator. Preserve direct
  human read-only/local-only/stop restrictions; report conflicts rather than
  overriding them. Extra task agents still follow only their individual brief.
- Give sandboxed agents narrow AO tools for inspecting this item's state/results,
  reading its registered artifacts and messaging its existing lead. All routes
  enforce project/session ownership, saved queue intent and normal lifecycle
  restrictions. No generic shell/CLI/API proxy, new listener or blanket Bypass.
- Every corrective message is a durable coordination request with completion
  notification. Stable caller-supplied request identity makes retry idempotent.
  Use steer for an active Chat correction; queue for work that should wait or
  for a Terminal lead.
- Detect a completed requested turn with settled children and no PR as Needs
  attention. Keep the lane reserved and deliver one durable, idempotent notice to
  the original orchestrator for that ended request boundary. Never use an unknown
  runtime probe as proof, wake an explicitly stopped/locked agent, replay work
  after Stop/cancel or repeatedly notify on unrelated CDC traffic.
- Active corrective work or an observed PR clears this specific attention state;
  ordinary Ready/review/merge guards still decide completion. Other merge/startup
  failures keep their existing explicit recovery behavior.

## Follow-ups after a successful merge

A person can steer the existing task lead with another change after its PR has
merged. The saved publishing, reviewer, task-agent and Auto merge settings still
apply. The lead branches from current `main` inside its session namespace, opens
a new PR and tracks it with `ao session claim-pr PR --no-takeover`. The same
orchestrator can also deliver a requested follow-up through the item's scoped
message endpoint, with the normal durable completion receipt.

The daemon discovers the new tracked open PR and atomically returns that
successfully completed Auto merge item to Running. It retains the item, lead,
original launch receipt and settings; it does not replay the opening prompt or
create a replacement lead. Each later PR must satisfy current-head review and
fresh provider checks before the daemon merges it. Confirmed merges complete
each cycle, and subsequent follow-ups can repeat the same flow after restarts.
The latest completion timestamp describes the latest finished cycle; retained
PRs and conversation history preserve earlier deliveries.

A message alone leaves the completed item closed until its next PR is tracked.
This avoids treating a conversation about delivered work as another delivery.
If the original lane is occupied, the follow-up waits for it to become free;
other active items are never displaced. Once a lane frees, waiting tracked
follow-ups are reconsidered before pending starts, so a backlog cannot starve
their supervision. Execution ownership is independent of lane admission: delivered
follow-ups, unsettled Chat turns and active task agents remain visible to Stop,
shutdown capture and recovery while the item stays completed. Stop interrupts the
lead and its agents; Start restores only captured owners and interrupted inputs.
Before another PR is admitted, Cancel ends the running follow-up while retaining
the prior successful outcome. Cancelling an already re-admitted PR cycle marks
that cycle cancelled.
For a follow-up on a completed item, confirmed cancellation stays in the
retained pause record and no longer owns reconciliation, even if exited agents
retain unsettled native checkpoints. The
checkpoint facts are not falsified. Replacement, later queue generations and late
restoration cannot revive or repeatedly stop checkpoint-only cancelled residue.
A later currently owned live controller/new child invalidates only the latest
shutdown proof before another Stop; known live ownership cannot be marked complete.
Stale generations and foreign/reassigned captured IDs cannot change that proof or
cause unrelated owners to stop. Confirmation is renewed after current shutdown.
Runtime failures stay local to that follow-up: failed Stop or restoration cannot
prevent other owners from stopping, completing or starting. Structured diagnostics
include the item and operation. Persistent failures are also stored in the item's
existing error field, visible in queue and saved-item responses and the existing
Needs attention presentation. Revision/lead fences preserve the completed outcome,
timestamp and saved settings. Persistent failures require manual intervention;
later sweeps stay quiet until explicit recovery intent. Cancellation can retry
cleanup while retaining the earlier manual reason and uncertain receipt history.
Recovery-pending waits without changing queue intent or rewriting completed delivery history. Restoration durably invalidates confirmed shutdown
before restarting any captured controller, retaining its owner set if restoration
only partially succeeds. A subsequent Stop therefore stops every restarted owner.
Stop fences delivery, reactivation and merging, and Start can resume eligible work. Pending input reserved around completion
also honours Stop; an older creation timestamp does not let delivery through.
Cancelled items, terminated/locked/archived
leads, archived projects and items without saved Auto merge cannot reactivate
through this path. Ordinary workflow writes still cannot reopen completed
items, and concurrent admissions accept only one new cycle.

Merge seams: the candidate and guarded-update queries in `work_queue.sql`,
queue reconciliation and completed-item message admission, inspection workflow
context and the shared lead instructions. The SQL bindings are regenerated;
the additive `20261127165608289_work_queue_followup_ownership.sql` migration
adds internal PR-cycle/failure-notice identities, views over durable ownership and
pause-snapshot change triggers. Later cycles retain the original failed or
interrupted receipt without treating it as a new failure or replaying the opening
assignment. No public API shape, listener or desktop execution capability changes.
The owning daemon needs updating to apply this repair; deployment is separate.

## Implementation and validation

1. Queue-owned standing instructions plus per-item startup/follow-up context;
   freeform sessions keep their existing publishing scope.
2. Typed service/API inspection and messaging boundaries, bounded artifact reads
   through the existing preview-file boundary, narrow MCP/CLI operations.
3. Event-driven attention reconciliation using durable request IDs and the
   existing coordination outbox; preserve Stop/cancel and wakeup fences.
4. Regressions for queue provenance, scope, invalid arguments, error envelopes,
   follow-up subscriptions/idempotency, stalled/active/unknown states and races.
   Regenerate SQL/API artifacts as needed; run complete affected suites, private
   checks, races, vet and pinned lint. Existing Needs attention presentation
   should suffice without desktop execution changes.
5. Commit/push cohesive changes, document merge seams and tested limits. Back up
   and update the local daemon safely while preserving active providers. Refresh
   only idle controllers that need new tool definitions, and validate the existing
   worker's authorized workflow without duplicate leads or blind retries. ASB
   deployment is separate unless needed for the authorized validation.

## Implementation

`domain.WorkQueueWorkflowInstructions` is the shared saved-workflow context.
Fresh queue launches and corrective messages include it; `ao_local` standing
instructions add it only to the actual queue-owned lead. Freeform tasks and
extra agents do not inherit publishing authority. Existing accepted launch
payloads remain byte-identical across upgrades. Direct human restrictions and
normal harness approvals remain authoritative.

The existing AO stdio server exposes `work_queue_inspect`,
`work_queue_read_artifact`, `work_queue_message` and `work_queue_claim_pr`.
Inspection and messaging use attributed, project-scoped daemon routes. Only the
original orchestrator can send corrections, only to the saved lead, while its
queue is running. Every correction requires a stable request ID and receives
an automatic completion callback. Exact retries reuse their receipt; changing
the message or delivery under that ID fails. Inputs cannot set another caller,
target, notification policy or approval mode.

Artifact reads require a registered lead/owned-agent artifact and use the
existing confined preview-file reader. Inspection bounds result excerpts and
recent receipts. PR tracking targets the saved lead and uses the existing SCM
repository/ownership checks with takeover disabled; it neither publishes nor
merges. This matters when an agent creates a branch different from the initial
task branch. Terminal orchestrators receive a pinned executable for
`ao work-queue inspect/message`; `ao artifact read` and
`ao session claim-pr PR --no-takeover` remain their existing equivalents.

The scheduler reconciles durable request, turn, PR and current-head review facts.
An idle lead with settled owned work and no PR, or a known actionable PR/review
blocker, holds its lane as Needs attention. Active, interrupted, recovering,
blocked-on-input and uncertain states do not prove a missing publication step.
Pending CI/review retries are allowed to proceed. A hash of exact turn/request
and PR/review boundaries names a single durable notice to the original
orchestrator. Stop/cancel owns that notice through the existing coordination
hold fence; attention records are excluded from child-settlement accounting.
Actual follow-up work clears this particular attention diagnostic; unrelated
startup/merge failures retain their existing explicit Retry behavior.

Merge seams: queue runtime/scheduler, coordination ownership SQL, session-manager
prompt assembly, scoped controller/CLI/MCP helpers and generated API artifacts.
No migration, generic shell/HTTP proxy, new listener or desktop execution is
introduced. CLI command classification is updated for completeness; private
telemetry remains disabled. Upstream source and tests remain available.

## Validation and local rollout

Implemented in `bd45d7be008c30fe174161319a302a9523c7b1ab`, after the plan in
`4def26875e`. Concurrent private-main workflow/docs changes were rebased in
without altering them. The complete affected domain, queue, CLI, HTTP/spec,
session-manager, skill-assets, SQLite and command-classification suites pass.
Queue/CLI races, private-profile queue/tool/prompt checks, vet, pinned new-code
lint and frontend typecheck pass. Tests cover scope rejection, mandatory callbacks,
idempotency, legacy accepted payloads, terminal commands, artifact confinement,
blocked PR/review states, new user-turn boundaries and Stop during reconciliation.

The separate local `ao-host.service` runs this source at PID `876057`, from
`~/.ao/local-host/releases/20261126101330-bd45d7be008c`. Executable SHA-256:
`869882ee89da72aca64fb414682754c5f49f4e90a247329280dff436889b956c`.
The existing private ACP/Node/tmux resources are reused. The desktop artifact
does not need rebuilding. ASB deployment is unchanged by this rollout.

Online SQLite backup, settings/pairings, conversation snapshots and artifact
hashes were captured under
`~/.ao/local-host/data/private-update-backups/queue-followthrough-20261126T101316Z`;
integrity is `ok`. All three conversation identities/settings/history survive,
including Auto approvals. Only idle controllers were stopped for tool refresh;
the active test-build worker was preserved. The refreshed orchestrator was
already handling its durable notice when a redundant resume correctly returned
`AGENT_NOT_EXITED`. Authenticated access remains loopback-only on port 3011;
identity returns 200, unauthenticated projects 401 and authenticated projects 200.
All seven AO tools are available. Invalid delivery and unrelated artifact probes
fail without sending work.

The actual navigation item `wq-40cd050d-4574-4ab1-a62a-42e05d78de17` changed to
Needs attention while its lane remained reserved. Its notice was accepted about
351 ms after creation. The orchestrator inspected the saved item and sent a
durable `queue-followup-…` request to the existing `agent-orchestrator-3`; that
input was accepted about 96 ms after reservation with its completion callback
pending. The follow-up completed and its callback was accepted about 23 ms later.
The resulting new turn boundary produced one more attention notice; after
inspection the orchestrator reported the permanent historical blocker without
sending another retry. No replacement lead or queue Retry was needed.

This historical item was already published directly to main under later human
instructions, without a PR. The orchestrator correctly requested read-only
ancestry/PR verification and an artifact documenting that mismatch. It explicitly
forbade an empty PR, undoing delivered code or re-enabling owner-disabled Actions.
The saved queue milestone remains PR-based: this repair does not fabricate a PR,
retroactively mark direct pushes merged or remove existing SCM/review safeguards.
This is a workflow restriction to report, not evidence that a completed turn
should release the lane. No production PR was merged as a validation step.

Public Resume and ordinary lead/task-agent input remain held after Start while
the retained pause still confirms shutdown. Queue restoration first invalidates
that confirmation using the captured generation, then permits controller starts.
A Stop arriving before restoration therefore cannot inherit stale proof for a
publicly restarted controller. Successful completion history remains unchanged.

Completing a delivery consumes its retained restoration snapshots in the same
revision-guarded transaction. This includes Ready completion from Blocked after
a failed Resume. A later follow-up must acquire fresh execution ownership; an
old capture cannot restart completed controllers or create a follow-up error.
The feature upgrade removes pre-feature captures for already completed items
while preserving active pauses, successful/cancelled history and later captures.

With PR54, an in-progress PR cycle retains the daemon's bounded retries, backoff
and human-recovery budget across Stop/Start and daemon recovery. A completed
follow-up retains the existing manual-cancel recovery path; it has no new Retry
workflow. A manual reason blocks automatic restoration, queued agent callbacks
and PR re-admission. Explicit cancellation can retry cleanup while preserving
the original completed outcome, uncertain receipts and earlier manual reason.
Only successful admission of a genuinely new PR cycle resets that cycle's budget.


Completed cards with current follow-up ownership expose **Cancel follow-up**.
The confirmation explains that the previous successful outcome and history stay
intact. The same action retries failed stopping after a new human confirmation;
it never adds Retry for completed items. The daemon derives the optional
`canCancelFollowup` list capability from current ownership and project availability,
so confirmed cancellation removes the action even when historical checkpoints and
manual diagnostics remain. Older hosts omit the capability and retain their
existing controls. Lifecycle diagnostics name Work queue → Completed → Cancel
follow-up. Cancellation still uses the existing revision-guarded API.


A completed follow-up's manual failure also writes the existing human
`work_queue_failed` inbox notice. Its persisted failure revision and PR cycle
identify the same fact across later intent changes, acknowledgements and daemon
reconstruction, while later failures get a new identity. Notification delivery
can recover even after confirmed cancellation removes runtime ownership. It
never creates an agent diagnosis prompt.

Failed or uncertain internal Resume receipts remain discoverable after
coordination's callback-free work finishes. The shared failed-input view feeds
completed ownership, active/completed failure observation and guarded admission.
Observation fences the item before restoration or a new PR cycle; successful,
interrupted and already-retired history keep their existing handling. If a
revision race prevents saving the fence, the callback stays held and observable
until fresh state is fenced. Receipt outcomes are never rewritten as success.
