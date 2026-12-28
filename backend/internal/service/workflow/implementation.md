# Implementation execution and adapter checks

The compiled graph owns automatic Implementation execution. See [live execution](live.md)
for launch and recovery. The queue still admits work and reports that a lead
started. The graph requests actionable supervisor input and consumes the lane
receipt. Native review, SCM, merge and task lifecycle services enforce each
request's current preconditions. Their background reconciliation cannot start
a replacement automatic action.

## Repeatable checks

Run from `backend`. Tests own their temporary SQLite stores. The launcher,
specialist readers, provider, messenger and shutdown effects are controlled.
These commands do not start a daemon, review a real PR or submit a merge.

```sh
export AO_DATA_DIR="$(mktemp -d)"
go test -count=1 ./internal/workflow/... ./internal/service/workflow ./internal/taskworkflow ./internal/autoreview
go test -count=1 ./internal/{lifecycle,review,observe/scm,service/{review,pr,workqueue,coordination,session},session_manager} -run 'Implementation|WorkflowAutoBatch|Parity|HeadChangedBetweenReads|AutoTrigger|AutoMerge|ReviewBatch|Panel|Publication|Feedback|PRObservation|TerminalReconciliation|LifecycleAcknowledg|QueueStopDuringSpawn|ChatSpawnPersistsResolvedEffort|TaskCompletion|ClaimPR|ActionServiceMerge|GuardStack|MergeStack|Supervision|Ownership|Attention|Nudge'
go build ./... && go vet ./...
```

| Evidence | Comparison |
| --- | --- |
| [review.json](../../workflow/testdata/review.json), [reactions.json](../../workflow/testdata/reactions.json), [delivery.json](../../workflow/testdata/delivery.json) | Increment 01 decisions, including blocked and unknown states, 59/60 seconds, retries, current review TargetSHA and tracked feedback HeadSHA |
| [implementation.trace](../../workflow/testdata/implementation.trace) | Ordered replay for the built-in and renamed copy |
| [replacement.yaml](../../workflow/testdata/replacement.yaml), [panel.yaml](../../workflow/testdata/panel.yaml) | `TestImplementationPanel` runs the four readers out of order, checks clean and dissenting results, head replacement, roster and attempt changes, lost response and restart. `TestImplementationRejectsForgedApproval` checks the aggregate independently. |
| `TestImplementationNativeBatch`, `TestImplementationNativePanelWithoutNewTargets`, `TestImplementationDurableSCM` | Same PR number in two repositories, supporting reports before primary synthesis, simultaneous CI and conflict, rerun and terminal invalidation |
| `TestImplementationMergeConsent`, `TestImplementationSupervisorResumed` | Same-head consent changes for both owners and withdrawal of an obsolete attention notice |
| `TestImplementationOverlappingFeedback`, `TestImplementationNativePanelRecovery` | A deferred receipt followed by a larger batch, and recovery after synthesis with no new targets |
| `TestImplementationCompletionAdmission`, `TestImplementationCompletionAfterInput`, `TestImplementationDirectProjectMember` | Outstanding coordination work, admitted shutdown recovery, terminal input newer than idle and project child activity |
| `TestImplementationCIAfterDialog`, `TestImplementationReviewHeadAdvanced`, `TestImplementationSupervisorReceipt` | Dialogs after CI selection, a locked review read of a replacement head and restart after scheduling a queue notice |
| `TestRecoveryStaleCommitReleasesTask`, `TestImplementationReviewRefusal`, `TestImplementationCheckRead` | Terminal shutdown failures across restart, refusal before review creation, uncertain inserts, failed check, comment and signature reads, and uncertain message delivery |
| `TestImplementationMergeOne`, `TestImplementationQueueMergeOne`, `TestImplementationVerifiedOffer`, `TestImplementationSettlement` | Late revocation at the callback, one verified receipt, independent lifecycle shutdown |

## Adapter contract

1. Resolve the root owner, epoch, PR cycle, policy, queue generation and
   revision before admitting work. Use `workflow.ImplementationRegistry()`,
   `BindLead` with resolved settings and the authorised signal/type. Compile
   the exact catalogue and validate `Plan.ImplementationRoute()`. A copied
   definition uses the same compiler and receiver. Allow one route. Only
   enable panel agents when the host can provide the matching approved roster,
   shared task agents, authenticated result intake and an approved GitHub publisher.
   On restart reconcile the original assignment, agent session,
   turn, attempt and submitted result against the private reservation.
   Inspect a lost reservation acknowledgement against the original command
   and keyed pass even if a new head or closure already superseded it.
   With Auto Review off, the pinned GitHub account can still look up a
   prior publication, including a retired pass. This lookup cannot dispatch agents or post reviews.
   `Publish` must return a `PublicationReceipt` with a matching summary and
   one actionable thread per required change. Use file-level comments for
   unavailable line positions. Require manual recovery if unsupported.
2. Provision through the deferred-input branch of `Manager.Spawn` (direct) or
   `SessionRuntime.Launch` with a deferred coordination envelope (queue). Retain the composed brief and pinned
   attachments or the stable `WorkQueueLeadRequestID` envelope. Confirm
   provisioning before assignment. For an empty interactive start, attachment
   to existing work or a later cycle, set `assign=false`. Use
   `Implementation.Claims` for the baseline in `Coordinator.Start`, then
   refresh on ownership changes including while the lead is running.
3. Bind `Implementation` per run to the pinned plan, coordinator, session
   manager, review fact collector, review and lifecycle services, task merge
   service and a host `Authorize` callback that rechecks current capability
   and policy. Route by run when using the shared `Serve` loop. Pass
   `Candidates` to `Observe` using the matching view version, current hold
   and a unique source observation ID. Retain independent facts on partial
   collection failure. Re-read on stale version. Refresh guarded facts after
   receipts and after policy, generation or hold changes. Include current
   delivery evidence with consent changes even when all heads are unchanged.
   Refresh progress after a supervisor notice is declined. Direct delivery
   must read members from the root session's project. Schedule the
   sampled review due time and reconcile on startup and missed wakes.
4. Use `CaptureSCM` after persisting the observation. It owns no SCM hash.
   Keep publication verification (`ReviewFeedbackReady`) in the specialist
   reconciliation path. `RecordedFeedbackReady` reads the durable proof and
   requires a later complete snapshot. Advance CI and feedback revisions
   independently on the same head. Keep pending work unavailable during
   partial reads. After an overlapping feedback receipt settles, capture the
   complete snapshot again to evaluate any remaining findings. Preserve retries for pending panels, incomplete snapshots
   and failed recording. An acknowledged terminal
   event needs a durable wake for settlement even if the lead is busy.
5. Use `DispatchOne` for execution, `Inspect` for expired claims and
   `Reconcile` for unresolved receipts. Preserve unknown outcomes for
   inspection when no matching receipt can be established. A merge can be
   confirmed against the original URL and SHA after its head has retired.
   Native launches use `review.WorkflowBatchID` with the original effect key.
   Require primary runs for the exact set of repository URLs and heads.
   A reconciliation with no new targets pins the existing panel batch in
   `Effect.SourceEvidence`. Verify the primary's recorded synthesis or
   completion. The dispatch claim alone cannot confirm delivery.
   For a supervisor notice, inspect the pinned boundary, queue item and
   recipient using `SessionRuntime.AttentionScheduled`. Scheduling does
   not prove receipt by the orchestrator. For task shutdown, look up the
   request and resume only a matching nonterminal operation by ID. Record
   terminal failures and refresh eligibility after a stale closure.
   For proven pre-dispatch refusals, refresh the fact before retrying.
   After a terminal input fence refuses shutdown with no operation, wait
   for fresh idle evidence. Native review and `ReserveWorkflowPass` report
   `TriggerResult.NotAccepted` when no run insert or panel launch began.
   Refresh SCM after `ErrReactionDeferred`. Inspect uncertain inserts and
   messenger writes even if the same error can occur during admission.
   Observe again when the caller input gate opens. Only a pending queue
   brief may retry on its bound request. Inspect dispatching Chat work by
   delivery ID and never resend uncertain input.
   Never replay a provider post on uncertainty. Retire superseded custom reservations with
   `RetireWorkflowPass` after head invalidation. Only the complete SCM batch
   can request corrective input. Re-read each target after mutation.
6. Call `Implementation.Deliver` with the offered key after current
   settlement. Keep monitoring after a manual release. Use a fresh linked
   cycle for authorised lane reacquisition. Completion requires the durable
   task result from `Candidates`. See the [journal contract](README.md) for
   queue refresh, recovery, closure exemptions and retained receipts.

## Automatic dispatch inventory

| Entry | Owner and retained responsibilities |
| --- | --- |
| Boot and restart | Before queue recovery the daemon calls `ReconcileImplementationOwners`. The workflow host revisits pending roots and recovers journal claims. See [cutover](cutover.md) for blockers. |
| Direct, delegated, automated and queued launch | `ResolveRootWorkflow` pins the graph. `Manager.Spawn`, coordination and queue admission prepare the workspace, request and input. The workflow delivers a keyed brief once. Child agents belong to the existing root. |
| Poll, claim, transfer and follow-up | SCM persists provider facts. Lifecycle reconciles output, captures workflow evidence and maintains notifications. A new owner, head or PR cycle invalidates stale evidence. Claiming a PR grants no merge consent. |
| Review | `autoreview.Collector` reads facts. A workflow batch carries the effect key, reviewer and heads. The review service executes primary and supporting passes, reconciles existing panels and checks publication. Manual and requested reviews keep their own admission. |
| Feedback, CI and conflict | The workflow observes complete feedback and conflict episodes. Lifecycle checks the current recipient, delivery guard and durable receipt. Tracker messages remain separate. |
| Queue callbacks and resume | The queue owns admission, dependencies, cancellation and interrupted input. The workflow schedules one supervisor notice per boundary and consumes a verified lane offer. Ordinary queue readiness and attention remain for other task types. |
| Merge | Direct task status reflects persisted PR facts. Each direct or queued automatic write reaches `MergeOne` with current consent, stack, owner and head guards. Inspection reconciles the original receipt. Human merge retains its explicit action. |
| Completion, shutdown and archive | The workflow checks settlement for its root and requests a keyed `taskworkflow.Engine` operation. The task manager owns admission, member shutdown, Chat hibernation, recovery and optional archive of completed tasks. Explicit task commands still use the same lifecycle engine. |

The database label `legacy` denotes an unbound owner. Creation triggers also
cover Planning, simulation and historical tasks. Only a validated, provisioned
engine owner can start a live run. Empty references in drafts, historical
rows and non-workflow tasks do not select a second Implementation executor.
The public Planning transition remains limited to eligible Planning roots.
