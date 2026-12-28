# Implementation cutover · 07 (Revision 7)

One release follows 08. The candidate uses the compiled workflow for every
eligible Implementation root. No intermediate deployment or pilot is needed.
The installed daemon running the development task is outside this evidence.

## Ownership and recovery

* Resolve project, saved and per-launch settings first. Use
  `ResolveRootWorkflow` before reserving input for a new worker root.
  A blank Implementation choice resolves to `ao.implementation@1`.
  Explicit revisions go through the same compiler and validation. Keep
  approved snapshots on continuation, including archived families.
* Quiesce legacy admissions before inventory and keep them stopped.
  `ImplementationInventory` reads task owners, epochs and queue cycles in
  one snapshot. Preserve pinned runs, drafts and valid approvals. Leave
  closed history dormant. Inventory again on authorised reopen or follow-up.
* Call `AdoptImplementation` once per ready root. It resolves outside the
  writer and rechecks lifecycle, assignment, review, PR, policy and lane
  evidence under the task guard. A single commit binds the graph, item
  and owner. Repeat inventory after interruption or revision conflict.
  Attachment preserves the existing conversation with `assign=false`.
  Holds remain in force. The first observation uses the stored review
  heads and feedback receipts. A released lane retains its original cycle.
* Apply review candidates to retain unbound approvals in place with a
  dispatch error. A person must review and save a pinned selection.
  Keep blocked roots out of dispatch. Inspect the reported obligation,
  finish shutdown, settle accepted work and callbacks, or recover the
  original request if proven unsent. An open legacy PR with Auto Merge
  lacks per-write proof. Check the original operation and refresh settlement
  or explicitly revoke consent before retrying. Re-inventory affected work
  independently. Never submit another write to resolve uncertainty.

## Evidence and release checks

**Controlled on 07.** The scratch daemon test starts with an idle unbound
control and a provisioned task, attaches the former before controller
recovery, and verifies owner continuity through hold and restart. It uses a
disposable current schema. The direct default policy test and queued native
review test exercise the four review and merge combinations. Queue delivery
tests check the waiting second item before and after verified release.
The correction scenario compares omitted selection with a published copy and
a copy requiring a human decision. The Design first test exercises an explicit
replacement panel. Empty Chat openings reserve no turn. Tests also cover
draft promotion, retry with the approved snapshot, and the dispatch and
wake fences for pre-upgrade requests. These tests use controlled external
effects. Browser captures compare the task fields with controlled data at
820, 360 and 768 CSS pixels. They do not verify device pairing.

**Observed across earlier installed builds.** The owner reported 84 successful
queued runs and three successful direct runs. One additional accepted item
had no readable current run. All 84 scoped merge commands showed
`superseded`. Their individual receipts were unavailable for this change.
Their attribution remains unverified.

**Controlled on the 06A tree based on `259e22df80`.** Direct and queue
fixtures using the built-in and a recording provider each made one
authorised write through `MergeOne` and settled once in both event orders.
An observation before receipt commit superseded the command while retaining
acceptance. Receipt first yielded a settled command. Both readers now
show the response and exact-head confirmation independently. Recovery
after lost acknowledgement can prove delivery while leaving attribution
unknown. SQLite rollback, restart and repeated adoption preserved the
original assignment. Run `scripts/workflow-acceptance.sh journeys` and
the focused `TestImplementationAdoption` tests to reproduce.

**Pending for the combined candidate.** Verify a matched build and state
backup and isolated restore, a direct upgrade from the pre-series release
with two restarts, and a fresh install. Check Desktop with a remote daemon,
paired Android and CLI, old-client omission, holds, approvals and follow-up.
Under separate authority verify direct and queued default launches with
real provider acceptance, exact-head settlement and one write. Hold release
for missing critical evidence, competing dispatchers, broken defaults or
any risk of lost or replayed work. Before rollback stop admissions and
reconcile external effects since backup.

---

The following Revision 6 notes and trial criteria are historical. The
Revision 7 sequence above supersedes their rollout decisions.

[Evidence and remaining work](#recorded-evidence) · [Dispatch inventory](implementation.md) ·
[Task matrix](../../../../docs/task-type-regression-matrix.md)

## Pilot 01 baseline

Use `ao.implementation@1` with one Chat lead, one native primary and the
usual SCM feedback service. No custom workflow is needed.
In the pilot build, **Default** and omitted selections used the legacy executor.

## Reproduce without credentials

From the repository root in a separate Linux checkout, use Bash, cached
Go modules, Git, and loopback access. The controlled suite clears the online
trial switch, uses temporary state and includes the binary restart test.
Run the renderer and sandboxed desktop fixture separately after `npm ci`.
Packaging may need to fetch Electron dependencies. A display is required.

```sh
scripts/workflow-acceptance.sh controlled
scripts/workflow-acceptance.sh renderer
scripts/workflow-acceptance.sh journeys
scripts/workflow-acceptance.sh desktop
```

The `journeys` check runs the deterministic service tests and feeds their
operator inspection JSON to the Run component through the typed client stub.
The panel, native review, gate and recovery cases use separate fixture runs.
The script removes its temporary data on exit. These checks establish fixture
behaviour only. They do not establish adoption or provider readiness.

For the narrower pilot checks from `backend` with Go dependencies cached, use a scratch
build. The first command group works offline without a daemon. The last
test explicitly starts two short-lived processes on loopback.

```sh
export AO_DATA_DIR="$(mktemp -d)"
go test -count=1 ./internal/service/workflow ./internal/service/workqueue \
  -run 'ImplementationPilotReview|ImplementationPilotAllMerged|ImplementationPilotNoPR|LiveImplementation(Direct|Queue)|Implementation(NativeBatch|MergeOne|QueueMergeOne)|CancelledQueueTaskRequiresExplicitReopen'
go build -o "$AO_DATA_DIR/ao" ./cmd/ao
AO_IMPLEMENTATION_PILOT_BINARY="$AO_DATA_DIR/ao" go test -count=1 -v \
  ./internal/service/workflow -run '^TestImplementationPilotDaemon$'
```

The daemon test seeds a control and one accepted direct assignment with
exited agents. It supplies isolated homes, state, run file and empty tool
path, checks host identity on both connections and stops its own processes.
The tests remove their temporary directories. Delete the scratch build
directory after use and unset the override.

## Provider trial · separate opt-in

Use a disposable Linux host and OS account with a fresh home. Obtain
explicit permission for the test agents, spend, disposable GitHub repository,
branch pushes, PRs, reviews, thread replies and CI. Require separate merge
permission for the Auto Merge case. Skip any unapproved case. Use only
trial credentials. Leave the shared host and delivery PR alone.

1. Install the candidate desktop under a disposable user. Record the
   client version, daemon build SHA and host platform. Build `ao` as above
   in a fresh data directory on the isolated test host.
   Set `AO_RUN_FILE="$AO_DATA_DIR/run.json"` and
   `AO_PORT` to an unused loopback port, export both and run
   `"$AO_DATA_DIR/ao" daemon` in the foreground. Use the same environment
   in a second operator shell. Compare `GET /api/v1/identity` on
   `http://127.0.0.1:$AO_PORT` with `$AO_DATA_DIR/mobile/identity.json`.
   [Pair the desktop](../../../../README.md#3-pair-and-start-a-task) only
   to this host. Use the scratch binary for all operator CLI commands.
   Register the disposable clone. Configure the authorised worker,
   orchestrator and native primary, automatic review, review feedback,
   CI delivery and a spend cap. Leave auto-archive off.
2. On the test default branch put the contract “eligible for integer ages
   **18 and above**” in README. Configure a PR check running
   `python3 -m unittest` with a test for 17 and 19. For the first head,
   have the lead add `def eligible(age): return age > 18` in `age.py`
   verbatim as a review fixture. The check should import it from there.
   Use a fresh base for each trial. Keep this code confined to the fixture.
   Save this as `test_age.py` on the base.

   ```python
   import unittest
   from age import eligible

   class Boundary(unittest.TestCase):
       def test_examples(self):
           self.assertFalse(eligible(17))
           self.assertTrue(eligible(19))
   ```

3. Start an ordinary Implementation task with **Default**, then a direct
   one with **Workflow → ao.implementation@1**. Ask each to report the
   boundary locally without edits or PRs. Inspect
   `GET /api/v1/sessions/{id}/workflow` for `task.executor` (`legacy`,
   then `engine`). Record the direct `task.workflowRun` and epoch.
   After the opening turn, **On hold**, confirm stops, interrupt only
   the foreground daemon, restart with the same paths and reconnect.
   Check identity, run and epoch, **Move to active**, resume and confirm
   one opening in Chat and one settled `task.lead` in **Run**. Explicitly
   accept local completion. Expect success and zero lane receipts.
4. Use separate tasks with the same effective settings for Default, omitted
   (CLI without `--workflow`), explicit built-in and the two copies below.
   Record the saved settings before launch and the actual owner from the
   task API after launch. For a direct PR run, use the brief below with
   Auto Merge off. For queued manual delivery, stop the empty test queue.
   Save and approve an Implementation item with **Auto Merge off**. Record
   `item.settings.workflowSnapshot` for explicit engine runs from
   `GET /api/v1/projects/{project}/work-queue/items/{item}`. The brief
   should request the exact first head above, verification, publication,
   `ao session claim-pr URL --no-takeover` and turn end. Include instructions to
   fix the boundary and add a test for 18 on receipt of review feedback. Start the
   queue. Confirm one lead assignment. Check the unchanged snapshot after
   admission. Use `ao workflows run SESSION` or **Run** for the timeline.
5. Record head A and the end of the lead turn. Confirm at least one minute
   idle before automatic review. Check the published finding, complete
   thread snapshot and one feedback turn to that lead. Check the push to
   B, addressed thread resolution, fresh automatic review, clean verdict
   and passing CI on B. A clean verdict sends no correction. If the
   reviewer misses the issue or CI fails, record the deviation. Do not
   force a pass. Expect no lane receipt on direct runs. On manual queued
   engine runs expect one `ready · delivered` and continued monitoring
   of the open PR. Run the verifier before adding any later feedback.
6. Only with merge authority, repeat step 4 on a fresh fixture with **Auto
   Merge on**. For engine runs check `ao.merge` targets B. Confirm provider merge and
   settled work before `merged · delivered`. Check task success separately.

### Compare copies

From the host’s **…** menu choose **Workflows**, select the test project and copy `ao.implementation@1` as `team.same@1`.
Preview and publish unchanged. Copy the built-in again as `team.check@1`.
Before the existing merge action under `ao.mergeEligible`, insert this step
and publish. The single choice gives permission to proceed to the usual
guards. It cannot grant Auto Merge consent or authorise a trial merge.

```yaml
- id: permission
  human: Allow merge of this head?
  with: {target: $event}
  choices: [approve]
```

Compare the ordered accepted actions by PR and relative head A or B,
ignoring generated identities and targetless reconciliation. Check the
same effective lead, permissions, primary and supporting reviewers, idle
interval, switches and feedback policy. Manual delivery must match on
all three. In the authorised automatic case, verify the copy waits on B
with no merge, delivery or completion. Reconnect before answering. Submit
the same approval twice with one request ID. Require one decision and
the same downstream effects. In separate controlled runs change the
head, then revoke consent at the last guard. Neither may authorise a write.

### Check a single primary through the operator API

For the explicit engine trials, export `AO_PILOT_HOST` (verified host ID),
`AO_PILOT_PORT` (primary port), `AO_PILOT_PROJECT`, `AO_PILOT_CONTROL`
and `AO_PILOT_DIRECT` (session IDs), `AO_PILOT_DIRECT_RUN` (before hold),
`AO_PILOT_ITEM` and `AO_PILOT_SNAPSHOT` (before queue start). From `backend`
run the read-only API check once for each case. Use `direct` with
`AO_PILOT_PR_DIRECT` set to the PR session instead of the queue item and
snapshot, `manual` before any late finding, or `auto` after confirmed
settlement. Set `AO_PILOT_REF` to the selected copy or omit for the built-in.
The control and accepted no-PR direct task from step 3 remain the same.
For legacy PR trials inspect reviewer history, lead turns and queue state
directly. Legacy has no engine journal.

```sh
AO_IMPLEMENTATION_PILOT_CASE=manual go test -count=1 -v \
  ./internal/service/workflow -run '^TestImplementationPilotProvider$'
```

Check provider reviews, check runs, merge state, lead transcript and
usage independently. The verifier reads daemon observations and receipts.
It cannot attest to the provider or rule out an extra turn outside the
journal. Keep raw logs, IDs and screenshots in authorised private evidence.
Record only the build, settings without identities, counts, verdicts,
sanitised evidence references and discrepancies in this record. Stop the
trial queue and agents, confirm shutdown, close remaining test PRs under
the trial permission, stop the scratch daemon and retire the disposable
repository, account credentials and state.

## Recorded evidence

**06 decision on 24 December 2026 · Blocked.** Tested the tree at
`c58b0c2e45` based on main after 05B (`e3b183b34e`). Production code and defaults
are identical to 05B. Linux x64, Go 1.27.4, Node 24.23.0, desktop package
0.14.8, Electron 45.4.1. No installed trial host version or live provider
evidence is available. All rows below are **controlled** on this build.
Test names are reproducible references in the acceptance script. The
daemon and Electron ran separately. Harness callbacks, time, SCM or
provider responses were controlled even in tests named `Live`.

### Ordinary Implementation

| Case and settings | Expected | Observed and evidence |
| --- | --- | --- |
| Direct claimed head, Chat inherited Claude Code primary or Terminal Codex override, one additional Codex, Auto Review on | Same native pass on legacy (omitted), engine `ao.implementation@1` and engine `team.same@1` | All six cases had zero launches at 59 s, one primary draft and one supporting launch at 60 s, one synthesis parent, no repeat after reopen. Engine refused legacy dispatch and skipped assignment on attachment. `TestImplementationPilotDirectOwnership` |
| Engine queue, built-in, Chat Codex lead, Auto Review × Auto Merge | Four independent settings survive restart, manual review remains available | Run matched all four. Automatic launches were 0 or 1 according to Auto Review. With it off, explicit review started once under each merge setting. `TestQueuedImplementationNativeReview` |
| Same queue settings, Claude Code primary, Auto Review and feedback on, built-in vs published `team.same@1` vs `team.check@1` | Same decisions except an exact-head check before merge | All six traces retained one lead through hold and SQLite reopen, one pass per head, no feedback on a partial read, one two-finding correction on A and none on B. Stale A refused. Only the automatic checked copy waited on B. Stale evidence failed, duplicate approval caused one mutation. `TestImplementationPilotReview` |
| Manual vs automatic lane in those six engine runs | Separate lane receipt and task outcome | Manual released ready once, remained open and delivered a later finding. Automatic issued one guarded B call, withheld release until observation, then one merged receipt and one completion. A closed sibling or pending work prevented aggregate success in `TestImplementationPilotAllMerged`. |
| Legacy vs engine selection boundaries, multi-PR and stack, CI and conflict | Current evidence only, independent reactions, fresh consent at mutation | Recorded review, reaction and delivery decisions matched the [fixtures](../../workflow/testdata). Repeated reads suppressed, rerun distinguished, parent merge left child guarded, withdrawal refused. `TestImplementationDurableSCM`, `TestImplementationStackOrderAndPartialMerge`, `TestImplementationMergeConsent`, `TestImplementationQueueMergeOne`, `TestImplementationMergeRefusalOrLostResponse` |
| Engine queue Stop, interrupted acceptance, cancellation and follow-up | Preserve one owner and suppress duplicate opening or release | Accepted request recovered once, cancellation required explicit reopen, manual follow-up retained release and automatic follow-up reacquired the lane with assignment disabled. `TestLiveImplementationQueueReceiptRecovery`, `TestCancelledQueueTaskRequiresExplicitReopen`, `TestLiveImplementationQueue` |
| Local direct legacy control and built-in engine on two scratch daemon processes | Same host, run and epoch after hold, explicit acceptance only | CLI copied, validated, previewed and published `team.same@1`. HTTP returned the published revision after restart. CLI and API agreed on one settled lead. Local acceptance succeeded without lane delivery. Opening pre-seeded with exited agents. `TestImplementationPilotDaemon`, `TestImplementationPilotNoPR` |
| Desktop and transport | Select and inspect the intended task and revision | Sandboxed Electron workflow fixture passed catalogue publication, panel substitution, Design caller and queue selection against fixture HTTP. Seven renderer files passed 181 tests including Run and task settings. CLI, controllers, standalone launch and Chat/Terminal recovery checked separately. `task-workflow-fixture.mjs`, `TestSpawnClaimPRWiring`, `TestWorkflowCatalogueControl`, `TestWorkflowChatInterfaceRoundTrip`, `TestWorkflowTerminalWaitsForCurrentBridge` |

### Composition and update

| Case and settings | Expected | Observed and evidence |
| --- | --- | --- |
| Engine `team.design-first@2` → `team.implementation@1` → `team.review-panel@1`, Auto Review on | Four ordinary PR assignments after approval, no competing native route | Seven distinct agents in the shared workspace. General Claude Code, intent Codex, compliance DeepSeek Harness and security OpenCode with fixture defaults. Same four PR fields, extra brief and file for intent, approved spec for compliance. One clean COMMENT to the fixture, zero native launches or corrective inputs. `TestWorkflowDesignPanel` |
| Panel permutations and interrupted effects | Ordered valid reports only, one publication and complete feedback | 384 combinations passed. Separate Git and adapter tests checked a dirty multi-repo checkout, binary deletion, large files, exact commits, new base/head, wrong reservation or pass, inline and file findings, interrupted publication and feedback barriers. `TestPanelPermutations`, `TestSharedWorkspaceReview`, `TestSharedWorkspacePublication`, `TestImplementationPanel`, `TestDesignFirst`. Provider approval remains separate. |
| Engine `team.design-first@1` and `team.specification@1` | Revise with notes, approve exact version once, no fourth draft | Two analyses, previous file and notes reached the second writer. Restart at the decision and after approval gave the lead only approved bytes once. Separate replay covered rename and retention pressure, duplicate and stale replies, rejection, exhaustion, forwarded readiness before settlement. `TestWorkflowNestedDesign`, `TestRecoveryDesign`, `TestWorkflowGateHistoryAndVersion`, `TestRefinement` |
| Planning engine `team.research@1` and mixed copy `team.mixed@1`, scratch project | No synthesis without evidence, keep conflicting citations | Eight reducer cases passed. Controlled DeepSeek reader retried an invented ID, Codex challenge retained, OpenCode writer received both sources in order and ran once. Explicit human acceptance completed the task. `TestResearch`, `TestWorkflowResearchReaders` |
| Fresh session accounting and recovery | One turn attribution, no agent completion wake to lead | Separate session and turn IDs, shared path and suppressed wakes. Wrong caller and cancelled submission rejected. Repeated synthetic usage sample charged once. Changed approved account held admission. `TestWorkflowAgentTurnRecovery`, `TestWorkflowAgentQueueSettings`, `TestSharedWorkspaceReview` |
| Fresh install and disposable older SQLite schemas, ordinary and engine owners together | Fence before dispatch, no resurrection, false dependency success or spend loss | Interrupted stop and transactional rollback covered. Two disk reopens removed old active, held and settled owners, child, callers, draft and saved selections. Late completion stayed cancelled. Ordinary owner, current claim and usage survived. Separate startup checks required confirmed shutdown. `TestForkBaselineFreshHarnessesAndDefaults`, `TestWorkflowAgentCutover`, `TestWorkflowComparisonCutover`, `TestWiringObsoleteOwnerBeforeReviewerRecovery` |

Source inspection found no workflow-only inference clients, profile package,
credential or endpoint settings, source packager or editor source selector.
That build still required a configured publication login. Historical migrations and the removal
classifier still recognise retired state. `TestFreshAgentContracts` and
`TestPanelComparisonRecord` reject old fields and bindings.

No product discrepancy reproduced. The verifier now distinguishes gate
details from failures, checks an actual passing check with a run URL in
the provider trial and compares copied runs after normalising the two
permitted final receipt orders. The controlled suite passed on rerun.
The provider verifier itself remains unverified against a live host.

### Controlled verifier retest at `0f30dd0566`

Two false positives reproduced on the earlier checks. Returning `ErrStale`
after the panel POST still passed. The strengthened `TestWorkflowDesignPanel`
failed that injection with the submission under inspection. With verification
restored it passed with one settled submission and one stored approval
for the exact base and head, fixture provider ID 42.

A manual queue lead with green CI and no receipt matched the four direct
steps. `TestImplementationPilotReview` now confirms that this case fails
the ownership check. Direct evidence requires the matching task ID and
`owner: task` from `GET /sessions/{id}/auto-merge`. The rebuilt daemon
passed that check before and after restart. Both changes affect test
evidence only. The live trial remains outstanding.

### Outstanding proof

All cases here are **unverified**. There is no authorised disposable
project, trial account and spend allocation, or permission for provider
writes and trial merges in this run. No billable trial, provider operation
or test merge was attempted. The earlier trial required recording
the following on the same installed candidate and repeat after any fix.

1. Run the direct, manual queue and separately authorised Auto Merge trials
   above with real leads, reviewers, CI and provider confirmation. Capture
   local acceptance, restart, actual correction turns, task settlement and
   lane receipts independently. Compare legacy and engine under matching
   settings. Include Default and omitted entry, project and standalone,
   desktop, CLI and API, Chat and Terminal. Check the manual Terminal
   feedback path. Repeat both reviewer configurations and all four switches.
2. Compare **Add task agent** and workflow choices on the test host. Record
   every offered harness, model, effort and account alias, including
   inherited values. No authenticated combination has been verified yet.
   Run the [five examples](../../../../docs/workflows.md#create-and-use-a-project-workflow)
   and mixed panel within authority. Inspect each conversation, normal tool
   access, file bindings, provider threads, charges and absence of extra
   lead turns. Check Stop, resume, wait and intervention after reconnect.
3. Retain the controlled fault cases for dangerous races. Check the
   [dispatch inventory](implementation.md#dispatch-points-to-fence-by-root-and-epoch)
   against the live timelines. Record deviations, including skipped cases.
   A service-level comparison or a passing engineering PR cannot establish
   installed parity.

For each trial append one row with client and daemon build, host platform,
entry, saved and effective settings, actual executor and revision, expected
and observed counts, live/controlled/unverified classification, sanitised
AO evidence reference, gap, fix and retest. The separate pilot approval described in Revision 6 has been superseded.

## Earlier pilot 01 evidence

The Run timeline shows the delivered signal at its emission revision.
An offer alone has no delivery row. Count native review launches by their
pinned PR heads. A settled `ao.requestNativeReview` without a target
reconciles a running review and adds no pass.

| Run on ao.implementation@1 | Result |
| --- | --- |
| Local boundary fixture | Python tests for 17 and 19 passed at A, where 18 returned false. B passed with 18 included and returned true. |
| Controlled SQLite and service tests | Manual and Auto Merge each kept one assignment across hold and reopen of SQLite. Synthetic A → B, two controlled launches through native review (zero at 59 seconds, one per eligible head at 60), one complete feedback batch on A, zero corrections from B. One manual receipt, then a separate late finding without another release. One guarded Auto Merge call on B, one merged receipt after observation. A second tracked PR and pending work each blocked release in the aggregate check. |
| Isolated Linux daemon with controlled opening | Legacy control, engine direct. Same run after restart, one settled lead receipt, explicit acceptance, success and no lane delivery. |
| Live lead, native agent, GitHub PR, CI and merges | **Unverified.** No disposable provider project with authorised test accounts, billable agent budget, write or merge permissions supplied. No provider heads or receipts recorded. |
