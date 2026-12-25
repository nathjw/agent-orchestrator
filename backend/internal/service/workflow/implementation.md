# Implementation adapters and the opt-in boundary

See [live execution](live.md) for the opt-in launch and recovery path. The
legacy selection sites from increment 04 pass recorded values to
[`workflow/shadow`](../../workflow/shadow/shadow.go). Each comparison starts
a fresh reducer at one selection boundary. This checks subscriptions, waits,
keys, reasons, assignment, review timing and target sets, merge decisions,
offers and settlement without scheduling competing candidates against each
other. It cannot test scheduling across wakes. The SQLite scenarios below
exercise that separately.

The shadow imports the pure workflow package and standard library only.
It has no clock, provider, prompt, store, messenger, command lease, queue
writer or acknowledgement handle. `shadow.Counts()` returns process-local
comparison and mismatch counts. A mismatch has no effect on the caller.
Inspect a single case with `go test -v -count=1 -run TestName/case` in its
package. The fixture expectations are independent of row IDs and clocks.
The negative comparison test deliberately changes a reason, a head set
and the idle boundary.

## Repeatable comparisons

Run from `backend`. Tests own their temporary SQLite stores. The launcher,
specialist readers, provider, messenger and shutdown effects are controlled.
These commands do not start a daemon, review a real PR or submit a merge.

```sh
export AO_DATA_DIR="$(mktemp -d)"
go test -count=1 ./internal/workflow/... ./internal/service/workflow ./internal/taskworkflow ./internal/autoreview
go test -count=1 ./internal/{lifecycle,review,observe/scm,service/{review,pr,workqueue,coordination,session},session_manager} -run 'Implementation|WorkflowAutoBatch|Parity|HeadChangedBetweenReads|AutoTrigger|AutoMerge|ReviewBatch|Panel|Publication|Feedback|PRObservation|TerminalReconciliation|LifecycleAcknowledg|QueueStopDuringSpawn|ChatSpawnPersistsResolvedEffort|CompleteSettledTasks|ClaimPR|ActionServiceMerge|GuardStack|MergeStack|Supervision|Ownership|Attention|Nudge'
go build ./... && go vet ./...
```

| Evidence | Comparison |
| --- | --- |
| [review.json](../../workflow/testdata/review.json), [reactions.json](../../workflow/testdata/reactions.json), [delivery.json](../../workflow/testdata/delivery.json) | Increment 01 decisions, including blocked and unknown states, 59/60 seconds, retries, current review TargetSHA and tracked feedback HeadSHA |
| [implementation.trace](../../workflow/testdata/implementation.trace) | Ordered replay for the built-in and renamed copy |
| [replacement.yaml](../../workflow/testdata/replacement.yaml), [panel.yaml](../../workflow/testdata/panel.yaml) | `TestImplementationPanel` runs the four readers out of order, checks clean and dissenting results, head replacement, roster and attempt changes, lost response and restart. `TestImplementationRejectsForgedApproval` checks the aggregate independently. |
| `TestImplementationShadowNoEffects`, `TestParityDetectsDifferences` | Unchanged task and journal, no receiver, mismatches detected and generated IDs ignored |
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
2. Provision through the deferred-input branch of `Manager.spawn` (direct) or
   `SessionRuntime.Launch` with a deferred coordination envelope (queue). Retain the composed brief and pinned
   attachments or the stable `WorkQueueLeadRequestID` envelope. Confirm
   provisioning before assignment. For an empty interactive start, attachment
   to existing work or a later cycle, set `assign=false`. Use
   `Implementation.Claims` for the baseline in `Coordinator.Start`, then
   refresh on ownership changes including while the lead is running.
3. Bind `Implementation` per run to the pinned plan, coordinator, session
   manager, autoreview coordinator, review and lifecycle services, task merge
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

## Dispatch points to fence by root and epoch

Install all ownership checks together before enabling an opt-in root. Include
task agents under their root. Leave manual controls, provider observation,
cancellation, account gates, recovery and unrelated task types available.

| Entry and re-entry | Fence and retained responsibility |
| --- | --- |
| Direct project, standalone, CLI, fork and prepared launches through `session_manager.Manager.Spawn` | Split before Chat `initialChatPrompt`, `beginAsyncChatSpawn`, `completeAsyncChatSpawn`, `launchChatController` and queued input drain. Cover Terminal argv/runtime creation, `deliverAfterStartPrompt`, `deliverStartedInput`, restore and relaunch. Retain workspace, attachments, controller startup and resume. |
| `service/workqueue.Service.Launch`, `Reconcile`, `reconcileItem`, `SessionRuntime.Launch`, `NotifyStarted` | Preserve claim, group and start notice. Separate bound target from the accepted turn. Check recovery via `Recover`, `Resume`, `Retry`, `captureFollowups` and `reconcileFollowup` before restoring or reacquiring a lane. |
| `service/coordination.Submit`, synchronous `Process`, `RunOnce`, `dispatch`, `ContinueQueueWork` | Fence pending and dispatching spawn redelivery. Only `AssignProvisioned` can send the deferred assignment. Keep observation, completion callbacks, authorised follow-up input and `deliverWake` correlated to their original request. |
| `service/session.ClaimPR`, SCM discovery and ownership transfer | Refresh both owners and invalidate removed heads. Never wait for a completed lead turn to record claims. |
| `autoreview.Coordinator.Start/Sweep/EvaluateSession`, `service/review.TriggerAuto`, `review.Engine.TriggerWithOptions` | Fence automatic starts. Use `Collect`, `ReviewEvidence` and `TriggerBatch`. Preserve manual evidence and native `ReconcileReviewPanels` from sweeps and `SubmitMany`. Keep supporting launches, synthesis and recovery inside the review service. Exclude callable reservations from native launches and ordinary submissions. |
| `observe/scm.Observer.Poll` including `reconcileTerminalGitHubPRs`, `service/pr.Manager.ApplyObservation`, `ActionService.recordMerge`, `recordStackLayer`, `notifyStateChange` | Route durable evidence before the final observation hash write. Preserve the open-event timeout, terminal delivery without that timeout, refresh failures, provider cursors and notifications. |
| `lifecycle.Manager.ApplySCMObservation` and direct `ApplyPRObservation` | Fence `sendOnce`, conflict rearming and `terminateCompletedSession`. Keep output reconciliation, notifications, Chat steering restrictions, Terminal and permission-dialog guards and durable delivery deduplication. |
| `workqueue.Service.reconcileItem`, `reconcileBlocked`, `reconcileAttention`, `observeFailedInputs`, `SessionRuntime.NotifyAttention`, `coordination.TrackQueueInput` | Preserve one supervisor notice per settled boundary, human-only failures and hold/stop semantics. Replace the running item's `Ready` to `save` release with verified offer consumption. |
| Direct `TaskMergeService.Start/Reconcile/reconcileTask` and queued `Service.merge` / `SessionRuntime.Merge` | Replace automatic loops with one `MergeOne` per selected target. Preserve PR service readiness, strict stack checks, final `BeforeMerge`, SHA pinning and observed partial success. |
| Daemon `CompleteSettledTasks` sweep, `ArchiveCompletedDelivery` and `archiveTask` from terminal lifecycle | Fence fresh automatic completion requests. Preserve explicit acceptance, confirmation of stopped generations, archival settings and `taskworkflow.Engine.Resume` for existing operations. Only the claimed final request may use the closure exemption. |
