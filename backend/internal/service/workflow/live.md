# Implementation preview and increment 06 handoff

## Launch and inspect

Use a scratch daemon with its own data directory, run file, home, port and
disposable project. Check the host identity before submitting work. Use
[the composer or CLI](../../../../docs/workflows.md#try-the-implementation-workflow-engine).
The normal opt-out is to omit the reference on the next creation. Keep a
daemon capable of serving existing snapshots while they finish. The migration
guards against dropping live ownership during a downgrade.

* Read `GET /api/v1/task-types` on the selected host. The Implementation
  entry advertises `workflowRefs`. Send `workflowRef: "ao.implementation@1"`
  alongside the task type on `POST /api/v1/sessions` or
  `POST /api/v1/orchestrators/delegate`. The task type can still be omitted.
  Keep the same client request ID only for an exact replay.
* Queue creation uses `settings.workflowRef` on
  `POST /api/v1/projects/{id}/work-queue/items`. The store resolves the
  snapshot from the saved settings on create and edit, including approval.
  The server discards submitted digests. Check the saved reference before
  starting the queue. Manual delivery requires a ready proof. Auto Merge
  requires the merged proof after all tracked PRs and owned work settle.
* To attach when switching an eligible Planning root, send the reference and
  `expectedRevision` to `POST /api/v1/sessions/{sessionId}/workflow/implement`.
  This starts a new epoch with no assignment. The ordinary switch without
  the reference retains the default. Active Implementation owners cannot
  be switched in place.
* Inspect `task.executor`, `task.workflowRef`, `task.workflowRun`,
  `task.waitReason` and `task.nextAction` on
  `GET /api/v1/sessions/{sessionId}/workflow`. Compare the root, epoch,
  item, PR cycle and graph digest when debugging. Use `Coordinator.View`
  for pending commands and signal receipts and `Coordinator.Replay` for
  journal verification. Keep prompts, attachments and raw snapshots private.
  An inspection receipt requires matching evidence before further dispatch.

## Execution boundaries

1. `workflow.ResolveImplementation` compiles the registered source using
   `ImplementationRegistry` and the resolved lead. The saved queue settings,
   coordination envelope and session retain runtime choices and authority.
   `workflow.Recompile` reads the pinned catalogue and registry.
   `PinnedImplementation` checks the reference and route and verifies the
   lane contract before provisioning. A failed check never falls back to
   the legacy selector.
2. `selectWorkflow` commits the root owner and input bytes with creation or
   prepared task promotion. `Manager.spawn` defers the composed input.
   `Store.ProvisionWorkflow` commits the brief and trusted assignment choice
   in the same transaction that makes the launch replayable.
   Chat validates the composed prompt and reserves the first queue and
   transcript positions. Inserting the keyed turn consumes the reservation
   atomically. Inspect the original claim epoch even after restore. A
   surviving reservation proves non-admission. Only a live owner can retry.
   For tracked Chat, inspection returns a matching unadmitted dispatch to
   pending in a single guarded update. Direct input retains human origin
   for Retry and usage-limit recovery. Tracked input retains the caller
   and coordination request ID. Interface switches wait for admission.
   A missing controller or a bridge awaiting its launch protocol defers
   the command before writing.
   Stopped direct sessions keep the opening unclaimed until explicit
   resume. Hibernated Chat can still wake on input. After a stop interrupts
   tracked Chat dispatch, a provider input receipt matching the delivery
   key, sender and target settles the claim without changing the interrupted
   request. Otherwise the receipt transaction marks an intact reservation
   withdrawn by request and claim epoch. That marker lets an idle or
   restarted controller drain queued corrections. With neither proof,
   the command stays under inspection.
   A tracked cancellation or hold before dispatch withdraws the opening.
   The host wakes Chat to drain waiting corrections when the child can run.
   If the tracked Terminal protocol times out before dispatch, inspect
   the failed request, relaunch and send the brief manually. The engine
   never replays that request. Queue provisioning
   binds the original `WorkQueueLeadRequestID`. Coordination keeps the saved
   brief and the separate acceptance time. Only the selected lead command
   may dispatch it. Recovery inspects the original acceptance even after a
   queue revision change. An undispatched cancelled spawn settles without
   sending the brief. A held, undispatched request or a lead parked during
   a group budget stop resumes monitoring without replaying the assignment.
   Terminal composer and decision refusals permit a fresh attempt. An
   uncertain Terminal write stays under inspection.
3. `Host.Start` connects durable SCM capture and scans eligible owners at
   startup and every two seconds, with up to eight roots in flight.
   `Coordinator.Start` binds the run and pins, installs watches and records
   the baseline before any command dispatch. `Host.advance` collects
   `Claims`, `SCMFacts` and `Candidates`. The reducer selects commands.
   `Implementation.Admit`, `Execute` and `Inspect` use the same service
   adapters as the [parity tests](implementation.md). Manual controls,
   observation and technical recovery remain with their original services.
   Reaction receipts bind the owner, original head and fact key so recovery
   can inspect delivery after a newer head replaces the current PR facts.
   Manual blocks record their command key in `workflow_queue_blocks` before
   Retry can clear the diagnostic. After restore, the host inspects prior
   claims before allowing dispatch in the new epoch.
4. `Implementation.Deliver` verifies the offered occurrence again.
   `Store.DeliverLiveOffer` consumes the signal and changes the item together.
   Intervening change-log writes, even unrelated ones, conservatively force
   a fresh read. Reopening a released manual task checks its existing receipt
   and starts monitoring without a new delivery contract. A new Auto Merge
   cycle requires lane reacquisition. Both keep the lead and inputs and
   suppress the initial assignment. Cancellation blocks local acceptance
   until queue shutdown and outstanding receipts settle. The configured
   archive action follows confirmed PR completion and lane release. While
   a callback is pending, a completed task still collects delivery evidence.
   Deleting an archived root removes its journal and pins in the session
   deletion transaction.
5. For increment 06, extend catalogue resolution and host authorisation
   before compilation. Preserve the graph's callable node contract. At
   `Host.receiver` bind the matching approved `Panel` for the callable
   review route. Supply immutable `Materials`, scoped readers, original
   attempt lookup and a `Publisher` with verified per-thread receipts.
   The preview exposes only the built-in native route. Use the replacement
   and panel fixtures with the same reducer and journal.

## Reproduce the controlled checks

Run from the repository root with Bash.

```sh
export AO_DATA_DIR="$(mktemp -d)"
(
  cd backend
  go test -count=1 ./internal/workflow/... ./internal/service/workflow
  go test -count=1 ./internal/{cli,session_manager,service/{sessionfork,workqueue,coordination},storage/sqlite,storage/sqlite/store} -run 'Workflow|Implementation|RootForkPreservesTaskType|SpawnClaimPRWiring|QueueStop|Followup'
)
npm --prefix frontend run typecheck
npm --prefix frontend test -- src/renderer/components/TaskComposer.test.tsx src/thin-client/renderer/WorkQueue.model-selection.test.tsx
```

`TestLiveImplementationDirect` uses SQLite restart, a controlled messenger
and native launcher. It checks watch ordering, input bytes, mixed ownership,
CI, complete feedback, a new head and automatic review. The queue test
exercises real scheduling, coordination and lifecycle services with a
controlled spawner, session facts and merge provider. It checks separate
receipts, Stop, lane contracts, guarded mutation, observed settlement and
follow-up. The recovery and adapter suites cover stale proofs, pauses,
lost receipts and panel races. These tests make no provider or model calls.

For live verification use a disposable repository and authorised agents.
Create one preview and one ordinary task, restart while the preview is held,
compare the run IDs, release the hold and accept local work. In a running
test queue, compare the initial lead, coordination acceptance and lane
receipt. Check each PR head, native review, complete feedback, correction,
new head and provider confirmation before accepting delivery evidence.
Keep simulated and provider-backed results separate.
