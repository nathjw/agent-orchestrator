# Pilot 01 · Implementation

Use `ao.implementation@1` with one Chat lead, one native primary and the
usual SCM feedback service. No reader port or custom workflow is needed.
**Default** and omitted selections still use the legacy executor.

## Reproduce without credentials

In Bash on Linux, from `backend` with Go dependencies cached, use a scratch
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

1. Build `ao` as above. Set `AO_RUN_FILE="$AO_DATA_DIR/run.json"` and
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
4. In a stopped, empty queue save and approve an Implementation item with
   the same explicit workflow and **Auto Merge off**. Record
   `item.settings.workflowSnapshot` from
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
   force a pass. Expect one `ready · delivered` and continued monitoring
   of the open PR. Run the verifier before adding any later feedback.
6. Only with merge authority, repeat step 4 on a fresh fixture with **Auto
   Merge on**. Check `ao.merge` targets B. Confirm provider merge and
   settled work before `merged · delivered`. Check task success separately.

For either single-PR trial, export `AO_PILOT_HOST` (verified host ID),
`AO_PILOT_PORT` (primary port), `AO_PILOT_PROJECT`, `AO_PILOT_CONTROL`
and `AO_PILOT_DIRECT` (session IDs), `AO_PILOT_DIRECT_RUN` (before hold),
`AO_PILOT_ITEM` and `AO_PILOT_SNAPSHOT` (before queue start). From `backend`
run the read-only API check once, substituting `auto` for an authorised
merged trial.

```sh
AO_IMPLEMENTATION_PILOT_CASE=manual go test -count=1 -v \
  ./internal/service/workflow -run '^TestImplementationPilotProvider$'
```

Keep only the revision, shortened heads, counts and verdicts. Stop the
trial queue and agents, confirm shutdown, close remaining test PRs under
the trial permission, stop the scratch daemon and retire the disposable
repository, account credentials and state.

## Recorded evidence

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
