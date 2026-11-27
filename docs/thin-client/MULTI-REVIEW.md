# Adversarial review panels

Implementation plan: preserve existing manual and automatic review triggers and
the main reviewer selection. Add an optional, separately configured roster of
adversarial reviewers to project and work-item settings.

The daemon snapshots each roster with the PR heads and launch settings. Supporting
reviewers independently inspect the same heads and submit internal reports. They
do not publish provider reviews or decide readiness. After every supporting run
succeeds, the main reviewer receives all reports, independently checks their
claims against the code, and publishes the single final review through the
existing workflow. A failed, cancelled or stale member cannot silently count as
an approval. Cancellation and restart recovery use persisted run relationships;
no agent waits or polls for another agent.

Implementation order:

1. Add independent reviewer slots and durable panel/run facts in an additive
   migration; preserve existing reviewer identities and history.
2. Add report-only prompts, completion barriers and recovery in the daemon.
3. Add host-scoped roster controls to thin project and queue settings.
4. Verify lifecycle, submission isolation, readiness, contracts and native UI;
   record exact validation gaps and upstream merge seams in the change ledger.

The desktop remains a remote supervisor. It gains no execution, filesystem,
credential, listener or preload capability. A compatible private daemon is
required for panel reviews.

## Configuration and behavior

In project settings, open **Agents → Additional adversarial reviewers**. Add up
to eight reviewers, each with its own harness, model, effort and approval choice.
New-project defaults offer the same controls. A work queue item can keep or edit
that roster under **Automatic review**; its saved settings remain frozen after
admission. Shared-checkout child agents use the same saved work-item roster as
their lead. A roster of zero retains the existing single-reviewer workflow.

The API setting is `additionalReviewers` on `ProjectConfig` and
`WorkQueueSettings`, using the same `{harness, agentConfig}` shape as the existing
main reviewer. The main selection and trigger rules remain unchanged. A running
panel must be cancelled before changing its main reviewer or interface. While a
panel is active, additional triggers reuse that attempt without adding PRs to
it. A targeted manual trigger for another PR can start after the current main
review finishes.

Supporting agents receive report-only instructions and submit through the
existing review submission API. Their `parentRunId` links reports to the main
attempt. Supporting verdicts never drive planning, retry budgets, readiness,
worker notifications or automatic merge. Their provider review IDs are refused.
They keep the existing harness approval policies; this does not add a stronger
OS or provider sandbox than the chosen reviewer settings.

The daemon records the complete roster before launching it. It waits for every
supporting report across the entire PR queue before starting the main reviewer.
The main prompt includes all reports as untrusted evidence and requires it to
independently inspect the diff, verify each finding, reject false positives and
combine duplicates before publishing one final review per PR. Failed, cancelled,
stale or missing reports fail the main attempt; they are never silently omitted.
The existing explicit rerun and bounded automatic retry rules apply.

The main launch settings and exact heads are snapshotted. A durable dispatch
claim and per-worker serialization prevent duplicate main launches. Recovery
resumes supporting Chat controllers by reviewer ID and their own saved settings;
ambiguous launches without a surviving runtime fail for an explicit rerun.
Supporting runtimes are retired after synthesis starts or a completed attempt stops,
while their reports and native conversations remain saved.
The regular daemon review sweep advances panels even when automatic triggering
is disabled. Agents never sleep or poll for another reviewer.

## Merge seams and rollout

Preserve reviewer `slot` identity, per-reviewer prompt/runtime paths,
`parent_run_id`, the main snapshot/dispatch claim, and all main-only SQL/planner
filters. The additive migration rebuilds the reviewer table while preserving IDs
and conversation references; the legacy shape-repair check recognizes its new
unique key. CLI project configuration mirrors the new setting so unrelated CLI
edits preserve it. Supporting reviewers use the same authenticated CLI ownership
checks as existing reviewers.

A compatible host daemon is required. No live daemon was deployed for this
change. The desktop remains remote-only, with unchanged authentication, IPC,
listener and local execution boundaries. Native screenshots and exact validation
results are registered session artifacts; hosted workflows are disabled on the
private fork, so no hosted CI or non-Linux validation is claimed.
