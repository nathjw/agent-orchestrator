# Workflow simulation

The pure interpreter runs in memory. See the [SQLite recovery harness](../service/workflow/README.md) for durable simulation. Live tasks still use the existing
selectors. The embedded `Implementation` source and the four documents under
`testdata` use the same compiler. `catalogue` in `simulation_test.go` replaces
the review handler with `replacement.yaml` and makes the plan required in a
copy. The fragment alone is not a workflow.

## Replay contract for persistence and recovery

1. Use `Compile(root, catalogue, registry)`. Supply pinned IDs and immutable
   YAML sources. `Import` returns a document with canonical JSON and field
   diagnostics. Save `Plan.Snapshot()` and `Plan.Digest()`. To rebuild, decode
   the snapshot into `Snapshot`, check `Version == ReducerVersion`, compile
   its root, sources and registry, and verify the digest. Refuse drift.
2. Call `Start(plan, run, inputs, context, timeout)` once. Allocate a unique
   run namespace per root epoch and cycle. Context contains the daemon's
   `assign` flag and the sealed `source` snapshot when used. Values are immutable
   Go strings, ints, bools, `Record`, `[]any`, nil for absence, and `Ref` for
   trusted identities. A storage codec must restore these types explicitly.
   Never decode model JSON into trusted references. Validate provenance and
   pin bytes outside this package.
3. Call `Decide(plan, state, RecordedInput)` with a positive increasing sequence,
   recorded monotonic time and ordered evidence deltas. Use the same clock
   units for time, receipt timestamps and timeout. Zero timeout disables it.
   On `Yield`, continue with the returned state and same input. The reducer
   reconstructs bindings from settled paths, including branch and round numbers.
   Do not enqueue a wake just because `Waits` is nonempty.
4. Commit state, ordered transitions, signals and new effects atomically after
   checking ownership and revision. Keep a receipt history and route `Late`
   to reconciliation. A pending effect is already reserved. Never replay it
   as a new request. A response needs the exact effect key. For a new artifact,
   the output service supplies `Issued`. Human evidence is a Decision reference
   with the gate key as ID and choice, notes, actor and evidence digest as fields.
   `Retryable` requires proof of non-acceptance. A fresh agent branch gets
   one additional attempt. A refused watch action drops its reservation and
   requires a fresh ready observation before another attempt. Uncertain
   outcomes require receipt inspection.
5. Persist current subjects, observations and the observation baseline before
   exposing the first effect. Supply canonical subject scopes, increasing
   provider revisions and stable semantic occurrence IDs. Include every
   subject that can invalidate the event. Use a new revision to retire evidence,
   gates and reservations. An omitted fact is unchanged. Refresh guarded facts
   after activity and give stack parents lower order. Use `Hold` on every
   held snapshot and `Stop` for terminal fences. The coordinator must recheck
   admission immediately before dispatch and reconcile prior accepted work.

## Handler and wait boundaries

A watch can call a workflow with steps, including waits and human decisions.
The compiler rejects lead assignments and nested subscriptions anywhere in
that call tree. Each would multiply work across unbounded event occurrences.
A child returning a non-success records a failure at the handler path. It
blocks successful completion while other subscriptions stay live.

Persist the last ready value for each occurrence even while its check is
unavailable. An unavailable check prevents new effects while existing
reservations can still settle or time out. A different payload requires a new
occurrence or subject revision. Persist `RunState.WaitSubjects` alongside
results and attempts. A changed subject invalidates the wait, cached dependent
steps and pending gates before any response can advance the continuation.

The host records `PinOpenedHeads`, `BindOpenedDecisions`,
`BindOpenedReaders` and `ReaderVersion` on new journal inputs. Replay uses
each entry's recorded behavior, including the original v1 cycle-only keys.
Checkpoints keep the opened wait's binding separate
from other PR dependencies. A watch rechecks cached approvals against its
own head until the handler finishes. Old votes remain in the journal.
After upgrade, an idle host refreshes a pending unpinned
gate through a recorded observation. Decisions and waits use the current
tracked head. Closing that PR retires its pending gate and lets a wait
select an open sibling. Cycle signals retain their original identity.

For an opened watch or wait, the coordinator records which readers were
still unsent under the same SQLite write lock as the reduction. A retired
branch drops those reservations. Readers that may have started still drain
their receipts, even when a new decision skips the branch. A v1 wait can
recover a draft only when its original request key matches the newly
evaluated inputs, original dependencies and attempt. The reducer validates
the receipt again. A changed request goes through normal dispatch. A timeout
or exhausted retry stays with its request key across later decisions.

## Adapter boundary

See [Implementation adapters and comparisons](../service/workflow/implementation.md)
for the controlled service bindings and the legacy dispatch inventory.

`SimulationRegistry()` supplies fake roles, capabilities and evidence contracts.
It grants no live permissions. `EvaluateImplementation` adapts increment 01
checks without merging the queue assignment and lifecycle decisions. The
autoreview and lifecycle parity tests map their own ordered candidates into
facts. Preserve those package boundaries when adding real collectors.
Admission, session and turn authentication, reviewer and publication policy,
offer consumption, lifecycle shutdown, durable leases, history compaction and
restart recovery all remain outside this interpreter.

From `backend`, run the deterministic scenarios and the adapter comparisons
with disposable state.

```sh
export AO_DATA_DIR="$(mktemp -d)"
go test -count=1 ./internal/workflow
go test -count=1 ./internal/{workflow,autoreview,lifecycle,service/workqueue} -run 'Parity|HeadChangedBetweenReads'
```

`testdata/implementation.trace` records the expected path, reason and key of
each transition in `TestImplementationReplay`. The test also checks the effect
list at each wake, including empty lists, and replays the renamed copy.
