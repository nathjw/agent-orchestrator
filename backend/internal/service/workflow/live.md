# Project workflows and opt-in verification

See [Pilot 01](pilot.md) for the built-in Implementation scenario, isolated
daemon restart and provider checklist. The default switch remains deferred.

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

### Operator requests

Read `GET /api/v1/sessions/{sessionId}/workflow/run` on the owning host. Send the identity from [the run view](../../../../docs/workflows.md#read-a-run-and-recover-a-receipt) to the same endpoint with POST. Include `"operation":"recheck"` for a receipt lookup and omit choice and notes. For a decision omit operation and send a listed choice and any required notes. The revision belongs to the command. The daemon rejects agent-scoped callers and records the control channel as the actor. Existing listener authentication applies.

A recheck records the request and advances the command generation atomically. The host inspects this command after restart through the existing expired checking claim. A successful POST acknowledges the lookup request only. Policy, account availability, holds and Stop can defer progress. A duplicate returns the current run. A new lookup needs fresh evidence. No request supplies an acceptance verdict, result or retry budget.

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
   role profiles. `workflow.Selection.Resolve` checks the task type and
   delivery signal against the expanded calls. `Host.receiver` restores
   the snapshot and rechecks host profiles. The built-in native path
   retains the existing snapshot format. Copies use the same compiler,
   reducer, journal, lifecycle and delivery services.
6. A standalone document workflow runs inside a Planning caller that
   presents the first required Artifact output in sorted port order.
   A nested call returns its outputs to its caller. Only the task lifecycle
   can provide the accepted fact. The queue also checks settled owned work.
   The lead's saved Planning prompt controls the requested output choice.

## Catalogue and decisions

Use the operator connection. The agent transport cannot publish or decide.
The catalogue is keyed by project in the selected daemon's SQLite database.
`GET /api/v1/projects/{projectId}/workflows` returns definitions, examples,
the replacement handler, editable presets and typed input contracts.
POST to the same URL with `operation`, optional `base` and `definition`.
The definition carries `ref`, `source`, optional `presets` and the last
saved numeric `revision` for compare-and-swap. Use zero for a new draft.
Publish validates all calls against published revisions. Preview describes
static structure, initial logical turns and reader availability on this host.
It can check the provider model catalogue but never starts a reader turn.
Retries and future event occurrences can add work.

From the repository root with a scratch host selected, for example,

```sh
ao workflows list --project demo
ao workflows copy --project demo --base ao.implementation@1 --ref team.build@1
file=backend/internal/workflow/testdata/research.yaml
ao workflows validate --project demo --file "$file"
ao workflows draft --project demo --file "$file"
ao workflows preview --project demo --file "$file" --revision 1
ao workflows publish --project demo --file "$file" --revision 1
ao workflows run "$SESSION"
ao workflows decide "$SESSION" --file decision.json
```

Supply the same `--presets` JSON array on edits when overriding a reader.
Each element has `role`, `harness`, `model`, `effort` and `instructions`.
Preview with `--base team.build@1` to compare a new version. Replacing a
call requires editing its caller. Queue approval and launch store a digest
of the resolved graph. Changes to a profile cannot silently rebind it.

`GET /api/v1/sessions/{sessionId}/workflow/run` exposes ordered steps.
For an active gate, POST `run`, the step's `key`, `revision` and `evidence`,
a unique `requestId`, `choice` and optional `notes` to the same endpoint.
Reuse the exact payload for a lost acknowledgement. Changed evidence,
incompatible decisions and missing revision notes are rejected. The
recorded actor is the authenticated daemon control channel.

## Reader profiles and review permissions

### Pilot 02 · Claude Code on Linux

Fresh roles are opt-in through published workflows. The Implementation
lead, built-in review batch, Auto Merge and default executor are unchanged.
Use a disposable Linux host without managed Claude settings. Managed
hooks can run even in bare mode, so AO refuses hosts with
`/etc/claude-code`. Install a trusted native Claude Code executable
(version 2.1.332 or later) where the daemon's Claude adapter finds it.

1. On the test daemon set `AO_WORKFLOW_CLAUDE_CODE_NATIVE=1`. Leave
   `AO_WORKFLOW_CLAUDE_CODE_PORT` unset. Use an authorised first-party
   `ANTHROPIC_API_KEY` inherited at daemon startup. The native reader ignores
   keys AO exports for model discovery. Keep the key out of
   presets, files, prompts and command arguments. The account resolver
   rejects higher-priority OAuth, gateways and cloud routes. Bare mode
   cannot reuse interactive logins, settings helpers or a keychain.
2. Copy the research example. For **each** of `evidence-reader`,
   `critical-reader` and `research-writer`, select `claude-code`,
   a full provider model ID from the account catalogue and a supported
   effort or `default`. Keep the role instructions. The example's
   `deepseek-harness` and `default` model do not select Claude.
3. Choose **Validate and preview** or use `ao workflows preview` with
   the same presets. Check each binding for availability and the
   permission ceiling. Publish a new revision. Launch as Planning with
   disposable UTF-8 notes. For a panel, match all four reviewer presets
   and follow the additional permissions below.
4. Expand each attempt in **Run**. The workflow run API exposes
   `steps[].usage` with harness, model and optional `inputTokens`,
   `outputTokens` and `costUSD`. An omitted cost is unavailable.
   A reported zero is a reading. The harness supplies these readings.
   Reported USD from enabled harnesses counts toward task and group
   limits even for rejected answers and corrections. Already running
   calls and late reports can exceed a limit.

The snapshot binds the binary path and version, account fingerprint,
first-party route, model, effort and tool-free policy. AO rechecks the
profile before dispatch. Restore the pinned environment for existing
owners or explicitly select a new revision for new work. No fallback
to a different model, route or harness occurs on a failed check.

Each turn gets a new UUID, empty temporary home and working directory,
a minimal environment and one JSON input on stdin. Bare and safe modes,
empty tools and settings sources, strict MCP configuration, disabled
slash commands and no session persistence exclude checkout tools, hooks,
memories, prior transcripts and task control. The daemon alone resolves
declared references. The trusted local executable receives the API key.
The isolation boundary is Claude Code's tool-free interface on a trusted
host. It does not sandbox a malicious replacement executable. AO checks
the result envelope's session and model and validates one bounded JSON
payload against the pinned role contract. See [custom roles](../../../../docs/workflow-roles.md) for typed inputs, results and panel rosters.

### Existing loopback bindings

Leave the original port and service in place until pinned work finishes.
Do not enable both Claude profiles. Switching profiles requires new work.
Other harnesses still require a trusted stateless endpoint for fresh roles.
Only the legacy endpoint can map a preset's `default` model to a real ID.

| Preset | Loopback port variable |
| --- | --- |
| deepseek-harness | AO_WORKFLOW_DEEPSEEK_HARNESS_PORT |
| codex | AO_WORKFLOW_CODEX_PORT |
| claude-code | AO_WORKFLOW_CLAUDE_CODE_PORT |
| opencode-v2 | AO_WORKFLOW_OPENCODE_V2_PORT |

These bindings select an inference endpoint. Only enable a port on a trusted host where other
users and task processes cannot replace the service. The port is pinned,
but plain loopback HTTP cannot authenticate a replacement on that port.
The endpoint must implement POST `/v1/chat/completions`, accept JSON object
response format and any selected reasoning effort, and return one stopped
choice. A request includes the fixed instructions and labelled selected
inputs, with the effect key as its idempotency key. The service must
provide isolation, enforce model and spending limits, and disable tools,
memory and transcript retrieval. AO sends no credentials, follows no
redirects and provides no filesystem access. Optional numeric
`usage.prompt_tokens`, `usage.completion_tokens` and `usage.cost_usd`
come from the trusted response envelope. Send token counts as nonnegative
integers and the cost as a nonnegative number. Omit unavailable values.
AO validates these fields independently. A malformed token count leaves
a valid charge in effect for both task and group limits.

### Acceptance and recovery

AO reserves a unique reader exchange before sending. A second transaction
saves the validated reply or diagnostic and reported usage before workflow
settlement. Recovery checks the original run, snapshot, full invocation
path, role, attempt, effect, subjects and review pass against that record.
A restart after this save can recover without the account or endpoint.
The reducer may request one correction for an invalid answer. Settled
siblings remain available. Reported costs can fence the correction.
If a new PR head retires a claim before reservation, AO settles the
unsent reader. If only the Auto Merge policy changed, AO can admit the
unsent reader again under the updated policy. Once reserved, the exchange
still requires evidence of its outcome even if the target or policy changes.

Closing a watched PR retires unsent drafts. AO checks the tracked PR again
before reserving the exchange. A reader that already started can still
report its result and cost after closure or restart. At a refreshed gate,
choosing **Revise** with different instructions can start a new paid turn.
Matching instructions and inputs can reuse a verified draft. A timeout or
exhausted retry for an earlier request stays attached to that request.

The exchange timeout is five minutes or an earlier workflow deadline.
Cancellation stops local work. It cannot undo provider acceptance.
Without a complete trusted receipt, including a crash before the save,
AO cannot query an external ledger or infer spend. Inspect the original
command and provider records. An unknown result stays under inspection
without redispatch or a clean vote. No independent provider billing
poller or model-authored usage channel is enabled.

### Inputs and review permissions

Allow up to 4 MiB for the encoded reader input including supplied file
bytes and source, and 1 MiB for the HTTP response. The document decoder
also applies its own smaller limit. [Select committed source](../../../../docs/workflow-roles.md#select-committed-source)
with literal paths on the root workflow. Workspace design inputs require
a registered repository name. Review resolves the PR through the registry
and session worktrees. The daemon verifies the Git object database, pins
selected blobs, and requires local base and head commits with one merge
base for the full review diff. Pending readers use the saved evidence,
even after local edits or restart. A deterministic selection failure
blocks that review occurrence. Unchanged scans stay quiet. A new head or
a change to the recorded base commit allows a fresh comparison, even if
the previous selection failed before reservation. Provider or Git I/O
failures can recover on a new observation.

For runs saved before source selection, keep the original design commit
available in the registered session root. The first pending read recovers
the original bounded archive and pins its text files for corrections and
later cycles. For older review passes, keep the PR commits available in
the registered PR repository. Before a pending reader runs or a receipt
is reconciled, AO reproduces the saved diff byte for byte. Readers with
source access use the bounded archive at the original PR head. If the
daemon cannot verify the comparison, keep an uncertain publication under
inspection to avoid a duplicate review.

Set `AO_WORKFLOW_GITHUB_PRIMARY` to the GitHub login of the
authorised provider account. Enable automatic review and match the enabled
primary and three supporting reviewers to the ordered panel presets.
The general reviewer sees head and diff. Intent also gets brief and files,
compliance gets the approved spec, and security gets the committed source.
After all four reports validate, the caller submits one COMMENT review
on the current head. Required findings use provider threads. AO verifies
the account, head, roster, review and complete feedback before accepting
a receipt. Provider-required approvals remain separate.

Inline comments use the right side of the pinned diff. For an unavailable
line the publisher requests a file-level thread on the same path and keeps
the requested location in the text. A confirmed GitHub refusal such as
HTTP 403 or 422 fails the pass and releases its reservation. Check access,
rate limits and support for file-level comments before another pass.
If the acknowledgement is uncertain, AO searches review pages for the
original account, commit and marked body without repeating the POST.

## Reproduce the controlled checks

For the native boundary check, use a disposable Linux host with the
supported Claude Code binary. From `backend` run

```sh
AO_DATA_DIR="$(mktemp -d)" AO_TEST_FRESH_CLAUDE=1 go test -count=1 -v \
  ./internal/adapters/agent/claudecode -run '^TestFresh'
go test -count=1 ./internal/workflowprofile ./internal/service/workflow \
  -run 'Reader|ImplementationPanel'
```

The CLI test uses a fake key and local Messages API double. It checks
distinct inputs, denied file inclusion, an unsolicited write, JSON output
and usage. It makes no billable request. A provider trial separately
requires an authorised disposable account, explicit spend permission,
a reachable first-party endpoint and a model listed for that account.
Compare the **Run** entries with account usage and repeat across restart.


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
follow-up. The recovery and adapter suites cover stale proofs, pauses,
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

The Electron journey uses a fixture server. The reader tests use real
SQLite, a local HTTP double, disposable Git and controlled session
services. The GitHub request tests use a fake provider. These checks do not prove a
live provider or end-to-end desktop delivery.

Repeat the five examples on an isolated daemon with authorised readers. Reconnect and restart at a decision, try a stale decision, exhaust
the third revision, replace a file and verify the original approved bytes.
Check contradictory documents on a project without Git. Compare direct
and queued Planning acceptance with nested design approval. Run the
alternate Design revision on a disposable PR. Inspect all four actual
requests, change the head mid-pass, interrupt publication, and check
one verified receipt, one corrective batch, no wake on a clean review,
independent CI and conflict notifications, exact-head QA and lane release.
Verify endpoint isolation and billing before enabling reader profiles on
a shared host. Keep the default unchanged until these checks pass.
