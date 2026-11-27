# Adversarial review panels

Implementation plan: preserve existing manual and automatic review triggers and
the main reviewer selection. Add an optional, separately configured roster of
adversarial reviewers to project and work-item settings.

The daemon snapshots each roster with the PR heads and launch settings. Supporting
reviewers independently inspect the same heads and submit internal reports. They
do not publish provider reviews or decide readiness. The primary and supporting reviewers start concurrently. The primary first
submits an independent internal draft, then receives all reports in a second
turn of the same Chat conversation. It checks their claims against the code and
publishes the single final review through the existing workflow. A failed, cancelled or stale member cannot silently count as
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

The daemon records the complete roster and primary draft runs before starting
all reviewers concurrently. Their internal reports cannot publish or change
readiness. The primary explains in Chat that its independent draft is complete
and that it is waiting for the additional reports; it finishes that turn without
polling. After every report across the entire PR queue succeeds, the daemon
continues the primary conversation with its own draft and all supporting reports.
The synthesis prompt identifies the primary, requires acknowledgement of the
received reports, comparison with its draft, verification of every finding,
rejection of false positives and deduplication before one final review per PR.
The visible Chat explanation covers accepted, rejected and combined findings. Failed, cancelled,
stale or missing reports fail the main attempt; they are never silently omitted.
The existing explicit rerun and bounded automatic retry rules apply.

The main launch settings and exact heads are snapshotted. A durable dispatch
claim and per-worker serialization prevent duplicate main launches. Recovery
resumes supporting Chat controllers by reviewer ID and their own saved settings;
ambiguous launches without a surviving runtime fail for an explicit rerun.
Supporting Chat runtimes are retired after the attempt stops, preserving their
closing responses. The latest panel’s saved Chat conversations remain available
as separate reviewer tabs, including same-harness reviewers, while the primary
reviewer remains unarchived. Explicitly archiving the reviewer hides the entire
panel, including retained secondary tabs, across recovery without deleting its
saved reports or conversations. Terminal reviewers
retain their panes until the next panel or session teardown. A new panel retires
previous supporting identities while keeping their durable history. Reusable
Terminals receive synthesis in place; launch-only adapters restart with their
draft and all reports. Chat retains the same primary conversation.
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

Retained supporting chats match reports to the snapshot's canonical main run
ID. A multi-PR panel has a root run per PR with tied timestamps and the same
snapshot; query ordering must not decide which supporting tabs stay visible.
The parent reviewer must remain unarchived.

A compatible host daemon is required. No live daemon was deployed for this
change. The desktop remains remote-only, with unchanged authentication, IPC,
listener and local execution boundaries. Native screenshots and exact validation
results are registered session artifacts; hosted workflows are disabled on the
private fork, so no hosted CI or non-Linux validation is claimed.

## Parallel workflow and Chat tabs follow-up

The task strip now shows the primary reviewer plus each supporting reviewer with
a stable identity and harness label. Selection survives refreshed reviewer lists;
multiple reviewer conversations can share a split layout. Reviewer Chat uses the
shared transcript and composer and now forwards worker file/artifact navigation,
host-scoped Browser links, and its saved approval choice. Session-only provider
switching, skills and inspection endpoints are not exposed through reviewer IDs.

The panel snapshot versions the parallel workflow without a schema migration.
Previously saved sequential panels finish with their original behavior. Draft
and final batches have distinct message identities. A durable dispatch receipt
and Chat message acceptance check distinguish sent synthesis from an interrupted
claim; ambiguous Terminal dispatches fail for an explicit rerun rather than
replaying a possibly published review. A failed primary draft is treated like a
failed supporting report, and cancelled or stale heads cannot unlock publication.

Validation and native screenshot evidence are recorded in the implementing
change ledger entry. This changes neither thin desktop capabilities nor listener,
authentication, sandbox or deployment boundaries. Installing a compatible daemon
and rebuilding the desktop are separate rollout actions.

## Cold reviewer recovery

A cold Chat restore fails abandoned turns and their unsubmitted review batches
in the same generation-fenced transaction before the replacement controller
claims ownership. A lost primary draft therefore fails the panel for a rerun,
even when every supporting report has arrived and the restored controller is
idle and alive. Completed reports and unrelated reviewers/batches are retained.

Reattachment to a surviving provider host keeps its recoverable in-flight draft.
Ordinary stop/archive cleanup retains the caller's explicit cancellation path;
it does not apply the cold-restore batch failure transition.
