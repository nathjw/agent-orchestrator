# Project workflows and opt-in verification

See [Implementation acceptance](pilot.md) for the built-in Implementation scenario, isolated
daemon restart and provider checklist. The default switch remains deferred.

## Launch and inspect

Use a scratch daemon with its own data directory, run file, home, port and
disposable project. Check the host identity before submitting work. Use
[the composer or CLI](../../../../docs/workflows.md#try-the-implementation-workflow-engine).
The normal opt-out is to omit the reference on the next creation. The update removes incompatible workflow state before recovery.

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

### Operator requests

Read `GET /api/v1/sessions/{sessionId}/workflow/run` on the owning host. Send the identity from [the run view](../../../../docs/workflows.md#read-a-run-and-recover-a-receipt) to the same endpoint with POST. Include `"operation":"recheck"` for a receipt lookup and omit choice and notes. For a decision omit operation and send a listed choice and any required notes. The revision belongs to the command. The daemon rejects agent-scoped callers and records the control channel as the actor. Existing listener authentication applies.

A recheck records the request and advances the command generation atomically. The host inspects this command after restart through the existing expired checking claim. A successful POST acknowledges the lookup request only. Policy, account availability, holds and Stop can defer progress. A duplicate returns the current run. A new lookup needs fresh evidence. No request supplies an acceptance verdict, result or retry budget.

### Reading a run in the thin client

Cache the run by host and root session. Send `knownSnapshot` only when the
cache contains that digest’s topology. Reuse it only if the response still has
the same `snapshot` and `graphAvailable` is true. If the graph is unavailable,
keep displaying the journal. The current catalogue cannot reconstruct a run.

* Treat node IDs as opaque within the snapshot. Group children by `parent`
  and `arm` in declaration order. Each call site expands its own pinned
  workflow. A watch can have many occurrences. An absent command says
  nothing about whether a condition ran or a transform was skipped.
* Use `events` in revision order and preserve the change order within each
  revision. A revision can contain observations and no transitions, such
  as a CI failure waiting for a busy lead. Continuations can share an input
  sequence. Times are Unix milliseconds. Observations describe recorded
  inputs. A request, receipt and validated step result can be distinct events.
* Match `steps[].effectKey` to the change key. Use `location.node` for
  selection, `location.iterations` for repeats and `attempt` for retries.
  Match `location.group` to `groups[].id` for completed and outstanding
  branches, even when earlier commands fall outside the window. A retired
  handler can have no outstanding branches without joining. Look up a
  panel pass by review ID (`reviews[].id`) and a native batch by `batch`,
  PR and head. A matching comparison describes the saved commits only.
  Even an approved report cannot establish current merge eligibility.
* `signals[].revision` dates emission. A consumed signal has a delivery
  receipt. The legacy delivered row retains the emission revision. Only
  the run outcome describes final settlement.
* Use `control` and the original command identity for actions. Preserve the
  gate documents and note requirements. A recorded hold, unavailable gate,
  unconfirmed receipt and passive wait need different presentations.
* History windows keep up to 128 recent records per collection plus open
  commands, outstanding offers and the delivery receipt. `truncated` means
  earlier activity or supporting evidence may be absent.

The [renderer fixture](../../../../frontend/src/renderer/components/testdata/implementation-run.json)
is checked against the operator GET by `TestWorkflowRunReadContract`.
`TestWorkflowDesignPanel` captures three reports with Security outstanding
and a joined report with one required change. `TestImplementationPilotReview`
records a correction on head A, approval on B and both lane policies.
`TestRunEvidenceRetry` records two attempts in iteration one.
`TestWorkflowGateHistoryAndVersion` follows a revision with notes into
iteration two.

### Implementation merge recovery

Direct and queue owners use the same guarded action. A preflight veto or a token lookup failure before HTTP dispatch consumes no provider attempt. A definite head conflict or mergeability refusal ends that command. The watch waits at least 30 seconds after the first refusal and 60 seconds after the second. A newer SCM observation can restore eligibility. If an unchanged poll left the stored observation untouched, the daemon can refresh readiness read-only. It reuses the result for up to a minute while dispatch is deferred. Each new write repeats provider and owner checks. Three refusals for the same occurrence, or an access, validation or rate-limit rejection, pause automatic writes for that occurrence. Inspect **Run** or the queue inspection response for the next action.

A timeout, cancellation during submission, lost commit or legacy inspection without reliable evidence remains uncertain across restarts. The host checks the recorded PR for a confirmed merge on the original owner, URL and head. Duplicate negative lookups leave the receipt alone. An explicit recheck retains the original outcome and advances the lookup generation. The command continues to fence delivery until matching evidence arrives. There is no operator override for acceptance. Follow [receipt recovery](../../../../docs/workflows.md#read-a-run-and-recover-a-receipt) for safe manual resolution.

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
5. `Store.ResolveWorkflow` resolves published project revisions and pins
   agent settings. `workflow.Selection.Resolve` checks the task type and
   delivery signal against the expanded calls. The built-in and copies
   use the same compiler,
   reducer, journal, lifecycle and delivery services.
6. A finite Planning task wraps its root call and presents the exact
   required Artifact named by `deliverable`. A single eligible output is
   implicit. Other finite workflows can still be called without a selection.
   A nested call returns the entire named record. Only the host wrapper
   may invoke `ao.present`. Its receipt binds the sealed input pin to the
   versioned session artifact. Only the task lifecycle can provide the
   accepted fact. The queue also checks settled owned work. Interactive
   Planning keeps the lead's saved instructions and completion mechanism.

## Catalogue and decisions

Use the operator connection. The agent transport cannot publish or decide.
The catalogue is keyed by project in the selected daemon's SQLite database.
`GET /api/v1/projects/{projectId}/workflows` returns definitions, examples,
the replacement handler, published template contracts and typed input contracts.
POST to the same URL with `operation`, optional `base` and `definition`.
The definition carries `ref`, `source` and the last
saved numeric `revision` for compare-and-swap. Use zero for a new draft.
Publish validates all calls against published revisions. Preview describes
static structure, initial logical turns and reader availability on this host.
It can check the provider model catalogue but never starts a reader turn.
Retries and future event occurrences can add work.

From the repository root with a scratch host selected, for example,

```sh
ao workflows list --project demo
ao workflows template --project demo --ref ao.security-reviewer@1
ao workflows copy --project demo --base ao.implementation@1 --ref team.build@1
file=backend/internal/workflow/testdata/research.yaml
ao workflows validate --project demo --file "$file"
ao workflows draft --project demo --file "$file"
ao workflows preview --project demo --file "$file" --revision 1
ao workflows publish --project demo --file "$file" --revision 1
ao workflows run "$SESSION"
ao workflows decide "$SESSION" --file decision.json
```

Declare fresh agents in the source. Link an exact template or define the entire agent inline.
Preview with `--base team.build@1` to compare a new version. Replacing a
call requires editing its caller. Queue approval and launch store a digest
of the resolved graph. Publishing another template version leaves existing pins intact.

`GET /api/v1/sessions/{sessionId}/workflow/run` exposes ordered steps.
For an active gate, POST `run`, the step's `key`, `revision` and `evidence`,
a unique `requestId`, `choice` and optional `notes` to the same endpoint.
Reuse the exact payload for a lost acknowledgement. Changed evidence,
incompatible decisions and missing revision notes are rejected. The
recorded actor is the authenticated daemon control channel.

## Task agents and review permissions

Choose an available harness, model and effort as for **Add task agent**.
Check Host settings for installation, sign-in and supported models. Preview
resolves the project defaults. Queue approval and direct launch pin the
effective settings for the expanded graph, including nested calls.

Each fresh step has its own conversation in the lead's live task directory.
Ordinary access, memory, tools and spend limits apply. Treat an agent prompt
as instructions to a trusted collaborator. Only use trusted definitions.
Run shows the assigned session and turn. The coordination request suppresses
the normal completion message to the lead.

Set `assignment` to the exact `--assignment` value in this turn’s prompt.
This request ID selects one assignment. The host checks the authenticated
agent, workflow claim, parent task and running chat turn on each operation.
An earlier prompt or result cannot supply the current assignment. Repeating
an identical submission during the turn is safe.

`ao workflows inputs --assignment "$assignment"` returns the same JSON as the inline assignment.
The `inputs` object preserves the step's bound names, records and ordered
lists. Each `Artifact` has an immutable `ID`. The `files` object maps
each distinct ID to its `name`, `version` and `size` in bytes. A repeated
reference has one metadata entry. Names alone cannot identify a version.
Only files bound to this step appear, including citations inside records.
[Save selected files](#save-an-assigned-file) during the running turn.

Pipe a JSON object matching the output contract to
`ao workflows submit --file - --assignment "$assignment"`. Correct validation errors
in the same turn. Completion alone cannot satisfy a step. Recovery inspects
the reserved request and accepted result before advancing the join.
A lead checkpoint pause or interrupted Chat turn defers new delivery,
including after restart. AO can still recover an accepted turn. If a PR
closed before reservation, recovery retires the unsent step once its
claim expires, even if the PR never changes again.

The local-agent upgrade retires incompatible experimental documents and
their callers within each project. Retired versions cannot be reused.
Affected runs stop advancing. Inspect the recorded request, outstanding
deliveries and shared checkout before starting new work. A missing receipt
does not establish cancellation. The upgrade keeps approvals, journals,
evidence and compatible pinned graphs, including native Implementation.
Default and omitted selections continue to use the existing executor.

### Save an assigned file

During a fresh step, take the exact `ID` from an object with `Kind` set to
`Artifact` in the assignment or `ao workflows inputs --assignment "$assignment"`. With that value in
`id` and a new local path in `new_file`, run

```sh
ao workflows save --assignment "$assignment" --ref "$id" --output "$new_file"
```

Choose a writable directory that supports hard links. AO stages a private
file there, checks the complete SHA-256 digest and creates the new name
without replacing any existing file or symlink. The ID never supplies a
local filename. Success is silent. Use the original ID in citations.

The scoped CLI posts `{"assignment":"<request>","ref":"<assigned ID>","offset":0}` to
`/api/v1/sessions/{sessionId}/workflow/agent/artifact`. Each reply contains
up to 8 MiB of raw bytes. Advance the offset by the number received until
a short reply (possibly empty). Each request checks the authenticated
agent, running turn, live assignment and typed input bindings, including
references nested in records and lists. The daemon verifies the original
pin for that run before returning bytes. An expired assignment, revoked
access, missing pin or digest mismatch fails the read. Never substitute
a worktree copy or a newer version at the same path.

The reader supports binary pins up to the ordinary 50 MiB workflow file
limit. The harness determines which formats the agent can interpret.
Rendering queries pin metadata without loading file bodies. The lead
keeps the ordinary attachment instructions for the shared checkout.

### Inputs and review permissions

The 4 MiB assignment limit covers encoded structured inputs and file
metadata. File bytes stay in the pins. If the JSON would exceed the
100 KiB launch prompt budget, the agent gets instructions to run
`ao workflows inputs --assignment "$assignment"`. The instructions must still fit the prompt.
Typed submissions are limited to 256 KiB. The document decoder also
applies its own smaller limit. [Task agents](../../../../docs/workflow-agents.md#work-in-the-shared-checkout)
share the lead’s worktree with normal AO permissions. Assign dependent
edits in sequence. After an accepted custom writing turn with missing
output, inspect the changes before assigning more work. Recovery cannot
repeat the edit or advance on a turn ending alone.
Review resolves the registered repository and verifies the provider's
base and head commits before dispatch and publication.

For a custom automatic panel, enable Auto Review and match the enabled
primary and three supporting reviewers to the ordered panel agents.
The primary reviewer is a task agent. The **GitHub publisher** is the
account authenticated by the daemon’s existing GitHub connection.
Check the login in preview and choose **Use @login for GitHub review
comments** before launching or approving the queue item. Operator API
clients return the preview’s `workflowPublisher` (login and numeric ID)
with the launch or queue settings. The daemon checks it against a fresh
provider read before saving the immutable selection. Credentials stay on
the host. Drafts and Auto Review off grant no publication authority.

In **Run**, expand the workflow revision to see the approved account.
If the account changes, restore the original sign-in. To use a different
account, refresh the preview and explicitly select it before launching
a new task or saving a pending item. If a running task has no approved
publisher, leave Auto Review off and use manual review or start a newly
authorised task. Auto Merge is independent. The built-in Implementation
continues to use native review.

Every reviewer receives the PR record. Intent also gets the brief and files,
compliance gets the approved spec, and security inspects related source.
After all four reports validate, the caller submits one COMMENT review
on the current head. Required findings use provider threads. AO verifies
the account, head, roster, review and complete feedback before accepting
a receipt. Provider-required approvals remain separate.

Inline comments use the right side of the verified comparison. For an unavailable
line the publisher requests a file-level thread on the same path and keeps
the requested location in the text. A confirmed GitHub refusal such as
HTTP 403 or 422 fails the pass and releases its reservation. Check access,
rate limits and support for file-level comments before another pass.
If the acknowledgement is uncertain, AO searches review pages for the
original account, PR, commit and marked body without repeating the POST.
Restore the original account and use **Recheck receipt**. A matching
receipt can still settle with Auto Review off. A retired comparison
can only supply historical evidence.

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
npm --prefix frontend test -- src/renderer/components/{TaskComposer,TaskWorkflowFields,WorkflowRun}.test.tsx src/thin-client/renderer/{WorkQueue.model-selection.test.tsx,work-item-workflows.test.ts}
npm --prefix frontend run thin:package
AO_THIN_SMOKE_TASK_WORKFLOWS_ONLY=1 AO_THIN_SMOKE_CATALOGUE_ONLY=1 node frontend/scripts/smoke-thin-desktop.mjs
(cd backend && go test ./internal/{httpd/controllers,adapters/scm/github} -run Workflow -count=1)
npm run api
npm run sqlc
```

`TestLiveImplementationDirect` uses SQLite restart, a controlled messenger
and native launcher. It checks watch ordering, input bytes, mixed ownership,
CI, complete feedback, a new head and automatic review. The queue test
exercises real scheduling, coordination and lifecycle services with a
controlled spawner, session facts and merge provider. It checks separate
receipts, Stop, lane contracts, guarded mutation, observed settlement and
follow-up. `TestWorkflowCataloguePanelUpgrade` checks preview, approval and lane
admission. `TestWorkflowPublisherFreshCredentialAtWrite` changes the cached
CLI credential. `TestWorkflowDesignPanel` loses the response, restarts
with Auto Review off and verifies the original account and receipt.
The recovery and adapter suites cover stale proofs, pauses,
lost receipts and panel races. These tests make no provider or model calls.

For live verification use a disposable repository and authorised agents.
Create one preview and one ordinary task, restart while the preview is held,
compare the run IDs, release the hold and accept local work. In a running
test queue, compare the initial lead, coordination acceptance and lane
receipt. Check each PR head, native review, complete feedback, correction,
new head and provider confirmation before accepting delivery evidence.
For the composable panel, include a finding inside a hunk and one outside
it on the same file. Verify both threads on the single review and confirm
that each required finding enters the feedback barrier.
Keep simulated and provider-backed results separate.


## Remaining verification before any default change

The Electron journey uses a fixture server. The task agent tests use real
SQLite, controlled harnesses, disposable Git and controlled session
services. The GitHub request tests use a fake provider. These checks do not prove a
live provider or end-to-end desktop delivery.

Repeat the five examples on an isolated daemon with authorised task agents. Reconnect and restart at a decision, try a stale decision, exhaust
the third revision, replace a file and verify the original approved bytes.
Check contradictory documents on a project without Git. Compare direct
and queued Planning acceptance with nested design approval. Run the
alternate Design revision on a disposable PR. Inspect all four actual
requests, change the head mid-pass, interrupt publication, and check
one verified receipt, one corrective batch, no wake on a clean review,
independent CI and conflict notifications, exact-head QA and lane release.
Verify usage in the normal task ledger before changing defaults.
