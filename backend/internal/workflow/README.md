# Workflow simulation

The pure interpreter runs in memory. See the [SQLite recovery harness](../service/workflow/README.md) for durable simulation. Live tasks still use the existing
selectors. The embedded `Implementation` source and the examples under
`testdata` use the same compiler. `catalogue` in `simulation_test.go` replaces
the review handler with `replacement.yaml` and makes the plan required in a
copy. The fragment alone is not a workflow.

## Workflow agents and templates

Open the [ten included documents](templates/) or the [authoring guide](../../../docs/workflow-agents.md).
Each fresh step references an agent declared in its own workflow. The host
binds `task.lead`. Links always name an exact published template revision.

[Impact analyst v2](testdata/guide-1.yaml) is a standalone document.
[Check change](testdata/guide-2.yaml) links it and defines a second agent
inline. The saved workflow keeps the exact link and the assignment separately.

```yaml
agents:
  impact: {template: team.impact@2}
```

In the preview, join `readers`, `readerContracts` and `assignments` by workflow
revision and local name (`role` on readers, `agent` on assignments). The path
distinguishes call sites. For example, the first assignment is shown below.

| Workflow | Path | Step | Agent | Template | Assignment | Returns |
| --- | --- | --- | --- | --- | --- | --- |
| team.check-change@1 | $/0 | assess | impact | team.impact@2 | Check the upload boundary first. | Artifact |

The operator endpoint is `POST /api/v1/projects/{projectId}/workflows/templates`.
Use the generated `WorkflowTemplateRequest` and `WorkflowTemplateResponse`.
`list` omits archived families by default. `get` and `uses` take an exact ref.
`validate` checks the document and `preview` also probes effective settings.
`independent` takes a template ref and workflow source and returns the inline
definition, its types and predicates, and names to add, reuse or resolve.
`extract` takes workflow source, agent and a new template ref. It saves a
self-contained draft. `duplicate` takes a published base and a new ref.
Neither changes a workflow. Use the returned revision for draft and publish
writes, and both generation and revision for lifecycle actions.

The SQLite catalogue uses a private `template:` prefix outside the public ID
grammar. This keeps revision checks, change notifications, archive state and
draft floors in the existing transaction. Included templates come from
`IncludedTemplates`. The project broker exposes active published summaries
and `ao workflows template --project demo --ref team.impact@2` to authorised
authors. It cannot manage the library.

Graph sources retain the step prompt and bindings. Registry.Templates holds
canonical pinned documents and Registry.Roles holds resolved definitions
and approved settings. Use `EffectRole` for a delivery and `PanelRole` for
a roster slot. Only the review handler's actual panel invocation can vote.
Inspection takes owner, template and settings from that graph. Recovery never
queries the project library. Keep [the earlier queued graph](testdata/pre-agents.json)
and its independent approved digest test when replacing the shipped examples.

## Replay contract for persistence and recovery

1. Use `Compile(root, catalogue, registry)`. Supply pinned IDs and immutable
   YAML sources. `Import` returns a document with canonical JSON and field
   diagnostics. Save `Plan.Snapshot()` and `Plan.Digest()`. Rebuild with
   `Recompile(graph, approvedDigest)`. It verifies both the stored envelope and
   the compiled plan, retaining unused registry entries in older approvals.
2. Call `Start(plan, run, inputs, context, timeout)` once. Allocate a unique
   run namespace per root epoch and cycle. Context contains the daemon's
   `assign` flag. Values are immutable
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
   `Retryable` requires proof of non-acceptance or a completed read-only
   reserved panel turn missing its result. A fresh branch gets at most
   one additional attempt. A general agent may have edited the checkout
   before returning an invalid result, so block that branch. A refused
   watch action drops its reservation and requires a fresh ready observation
   before another attempt. Uncertain outcomes require receipt inspection.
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

An opened watch or wait binds to the tracked head. Decisions, cached
approvals and pending assignments follow that dependency. Closing the PR
retires its pending gate and lets a wait select an open sibling. The host
retires unsent work under the same SQLite write lock as the reduction.
Agents that may have started still drain their receipts. A timeout or
exhausted retry stays with its request key across later decisions.

## Adapter boundary

See [Implementation adapters and comparisons](../service/workflow/implementation.md)
for the controlled service bindings and the legacy dispatch inventory.

`SimulationRegistry()` supplies a simulated lead, capabilities and evidence contracts. Fresh agents resolve from the same documents as live runs.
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
