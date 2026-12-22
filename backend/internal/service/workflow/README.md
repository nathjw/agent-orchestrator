# Durable workflow execution

Increment 03 runs the typed reducer against an isolated SQLite store. Production
task creation and queue admission retain the legacy executor. See the [Implementation adapters](implementation.md) for increment 04 comparisons,
controlled service tests and the increment 05 dispatch inventory.

## Replay and recovery

Run from `backend` with a scratch data directory. The harness opens a new
store under each test's temporary directory and closes and reopens that same
database at recovery points.

```sh
export AO_DATA_DIR="$(mktemp -d)"
go test -count=1 ./internal/workflow ./internal/service/workflow ./internal/taskworkflow
go test -count=1 ./internal/storage/sqlite ./internal/storage/sqlite/store -run 'WorkflowExecution|MigrationVersions|CDCTriggers|TaskCompletion|TaskOperation|WorkQueueClaims'
```

Use `go test -count=1 -v ./internal/service/workflow -run TestRecoveryDesign`
for the nested approval, pins, queue delivery and passive return. Substitute
`TestRecoveryReviewPanel` for the four readers, or `TestRecoveryClaimRace`
for an unconfirmed external write. `TestRecoveryServe` exercises startup and
change-log notifications. The pure golden trace remains in
[`workflow/testdata`](../../workflow/testdata/implementation.trace).

## Journal integration

* Compile the exact catalogue with the trusted registry. Use `Coordinator.Start`
  on the scratch store with a unique `Run`, task epoch, policy revision, inputs,
  context, timeout and initial observation. Supply a stable shared checkout
  identity for writers. For queue simulations include the current item revision,
  cycle and queue generation. The required signal and type come from the
  authorised contract. Binding changes the item revision. Re-read before delivery.
* Read `Coordinator.View` for the run version and pending commands. Submit
  observations with that version, a stable source identity and increasing
  subject revisions. Supply the complete current hold on each observation.
  Change the subject revision when authority or evidence for a target changes.
  A successful `Observe` commits the evidence before the source can acknowledge
  it. On `ErrStale`, refresh the facts and version. Never acknowledge the real
  source from a shadow run.
* After a hold or queue restart, revalidate the same owner, item and cycle.
  Pass the current generation and item revision in `Observation.RefreshQueue`.
  The coordinator checks the task, queue and pinned contract in the same
  transaction that invalidates prior offers. Supply fresh settlement facts
  with the refresh or in a later observation. The same rule applies to
  `NextPolicy`. See `TestRecoveryQueueRefresh` and `TestRecoveryPolicyWithFreshProof`.
* Use `Coordinator.Replay` for comparison without a receiver. Compare the
  ordered decisions, waits, effects and signals with legacy decisions for the
  same inputs. Use `Sweep(ctx, nil)` to advance due timers and yielded slices
  without dispatch. `Serve` subscribes to the daemon CDC broadcaster and runs
  startup recovery and a minute sweep. Use controlled receivers in tests.
* `Adapter.Admit` runs under the task mutation lock. It must be a pure veto.
  `Execute` and `Inspect` run outside the lock. Check the target, policy and
  subject again at the specialist's final write boundary. Use the effect key
  as the receiver request ID. Only proven pre-acceptance failures can set
  `NotAccepted`. Return `Unknown` for uncertain acceptance. Expiry allows
  inspection only. Use `Reconcile` with new evidence after unresolved inspection.
* `Coordinator.Human` must resolve a trusted control identity. `Decide` uses
  the gate command's creation revision and evidence digest. `Pin` binds
  registered artifact versions to verified bytes. `Artifact` reads the sealed
  copy even after normal capture history expires.
* A root offer carries a signal key and original occurrence. Only after fresh
  queue readiness checks may the queue call `Store.DeliverWorkflowOffer`
  with the updated item and that key. A current offer can be consumed before
  the final claim or after confirmed completion. An unresolved claim blocks
  delivery. If the queue generation changes after successful completion,
  submit `RefreshQueue` with one fresh check of the original emitted fact
  under a new source ID. This updates only delivery evidence and the queue
  binding. The completed run cannot start steps or accept a different proof.
  A temporary outage also requires a fresh check before an unconsumed offer
  is available again. See `TestRecoveryConcurrentDeliveryAndCompletion` and
  `TestRecoveryOfferAvailability`.
  Lifecycle requests use the claimed final
  effect key as `taskworkflow.Request.RequestID`. An already admitted
  operation can resume during inspection of that key. Inspection alone
  cannot start completion. See `TestRecoveryInspectBeforeLifecycleResume`.
  Keep these calls on the
  scratch store during shadow comparison.

The checkpoint and input journal are private, trusted Go data. The snapshot
pins reachable canonical documents and role and action contracts. Recovery
recompiles with a reducer version and digest check. Retain all simulation
history and sealed copies for the store lifetime. History compaction, production
session isolation, authenticated result intake, live admission adapters and
follow-up cycle provisioning remain outside this harness.
