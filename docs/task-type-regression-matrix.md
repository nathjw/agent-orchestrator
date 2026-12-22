# Task-type regression matrix

These checks follow the workflow from creation to retained results. Run the
backend suites against scratch SQLite stores, frontend Vitest against fakes, and
the real thin Electron client against the disposable HTTP fixture. The Electron
fixture verifies presentation and host-qualified transport; it does not pretend
to execute a real harness, publish a provider review or merge a real PR.

| Journey | Expected durable behavior | Automated coverage |
| --- | --- | --- |
| PR Review disabled (default) | Catalogue lists Implementation and Planning. Creation and new passes are unavailable. The scheduler skips pending PR Review items without blocking eligible work. Pending review requests are cancelled, running reviews can submit and saved history stays readable. | `TestPRReviewWorkflowAvailability`, `TestDisabledPRReviewCancelsPendingAndRejectsNewPass`, `TestSchedulerSkipsDisabledPRReviewAtLaneHead`, `TaskWorkflowFields.test.tsx`, `TaskReviewTarget.test.tsx` |
| Re-enable PR Review | Set `domain.PRReviewWorkflowEnabled` to true and rebuild. Confirm the catalogue includes PR Review and a new request dispatches. Restore false after testing. | `TestWorkflowCreationCatalogueAndPayloads`, `TestInitialReviewWaitsForCommittedWorkspace` |
| Direct Implementation, Planning, PR Review creation | Saved type and initial review identity; default implementation unchanged | `TaskComposer.test.tsx` saved workflow creation; store `TestInitialReviewCreationIsAtomicAndRetryKeepsHead`, `TestTaskTypePersistenceInheritanceAndMutationGuards` |
| Queued creation of all types | Admission retains saved type and reviewer/output settings; queue owns execution | `WorkQueue.test.tsx`, `work-item-workflows.test.ts`; store `TestTaskTypeQueuePersistence`; workqueue `review_creation_test.go` |
| Daemon/store restart | Type, initial request, delivery and review evidence survive | Store `TestTaskTypeSurvivesStoreRestart`, `TestPlanningArtifactDeliveryRestartAndNewCycle`, `TestReviewObservationHealthSurvivesRestartWithoutChangingAssignment`; session `TestReviewTrackingRetriesSavedMergeAfterRestart` |
| Planning result delivery | Only explicit valid artifact/response/proposal evidence sets output-ready; saved artifact IDs survive rename/path reuse and missing identities stay unavailable | Store `planning_results_test.go`; controllers `planning_delivery_retry_test.go`; `PlanningResults.test.tsx` |
| Planning acceptance and authorised reopening | Accepted result releases lane without a PR; later cycle preserves earlier links without declaring new output ready | Workqueue `TestPlanningAcceptedDeliveryReleasesQueueWithoutPR`; store `TestPlanningArtifactDeliveryRestartAndNewCycle`; `task-presentation.test.ts`, `PlanningResults.test.tsx` |
| Review completes with changes requested | Task stays open; result is completed independently of verdict; settled assignment releases lane | Workqueue `TestReviewDeliveryReleasesQueueWhileTaskStaysOpen`, `TestReviewReadyRequiresResultAndSettledWork`; `TaskReviewTarget.test.tsx` |
| Same PR in implementation and review-only tasks | Distinct ownership labels; failing CI is evidence for reviewer, never a fixing assignment | `task-presentation-fixture.mjs` board/inspector comparison; `TaskReviewTarget.test.tsx` |
| New commits after review | Coverage notice; original request/SHA preserved; no rereview, lifecycle mutation or fixing | Store `TestReviewObservationHealthSurvivesRestartWithoutChangingAssignment`; workqueue `TestReviewDeliveryReleasesQueueWhileTaskStaysOpen`; Electron fixture asserts no review/lifecycle POSTs |
| Failed/unavailable provider refresh | Last confirmed state stays; no inferred merge; durable unavailable notice | Session `TestReviewTrackingOnlyPersistsConfirmedProviderFacts`, `TestReviewTrackingPersistsExpiredFetchWithSQLite` (expired provider deadline through real SQLite); store observation-health restart test; `TaskReviewTarget.test.tsx`; Electron unavailable state |
| Confirmed merge and auto-archive | Preference and execution guards rechecked; no merge action; history retained | Session-manager `TestReviewArchiveRequiresMergePreferenceAndSettledWork`; store `review_tracking_test.go`; Electron merged/deferred/archived states |
| Closed without merge | Does not imply merged or auto-archive; retains result; no automatic review | Session tracking tests; `TaskReviewTarget.test.tsx`; Electron closed state |
| Manual lifecycle and attention | Existing complete/archive/restore/reopen, stop/lock/pause/cost guards remain authoritative | Store `task_workflow_test.go`, `planning_results_test.go`, `review_tracking_test.go`; taskworkflow `engine_test.go`; `task-presentation.test.ts` |
| Host-qualified accessible navigation | Type filter resets by scope; artifact, conversation and proposal links retain host and owner; named controls | `SessionsBoard.remote.test.tsx`, `PlanningResults.test.tsx`, `Sidebar.test.tsx`; Electron filter and publication link checks |

Desktop command, after independent `npm ci` and `thin:package` in a separate
checkout with scratch state:

```sh
AO_THIN_SMOKE_TASK_PRESENTATION_ONLY=1 npm --prefix frontend run thin:smoke
```

For the same fixture on the base revision, also set
`AO_THIN_SMOKE_TASK_PRESENTATION_BASELINE=1`. The runner prints its capture
directory, checks the real window and sandbox, and uses disposable pairing data.
The creation flow remains covered by `AO_THIN_SMOKE_TASK_WORKFLOWS_ONLY=1`.
Record actual commands, results and any native-platform/provider gaps in the PR;
this matrix describes coverage, not a claim that every runner was executed.

## Implementation decision fixtures

Run the comparisons from `backend` with disposable AO state.

```sh
export AO_DATA_DIR="$(mktemp -d)"
go test -count=1 ./internal/{workflow,autoreview,lifecycle,service/workqueue} -run 'Parity|HeadChangedBetweenReads'
go test -count=1 ./internal/{service/workqueue,autoreview,lifecycle,review,service/review,taskworkflow}
go test -count=1 ./internal/{service/pr,storage/sqlite/store,session_manager} -run 'Test.*(Stack|ActionServiceMerge|TaskCompletion|PRCompletion|TaskLifecycle|TaskOperation|TaskAutoMerge|CompletionAfterManagerRestart|CurrentHeadReview|TaskType)'
```

The JSON arrays under `backend/internal/workflow/testdata` contain hand-authored
expectations. For replay, feed each input to the decision functions and compare
the complete ordered output, including absent actions. For shadow comparisons,
use the same recorded evidence and clock as the caller. Keep dispatch disabled.

| Fixture | Inputs and expected results |
| --- | --- |
| `delivery.json` | `facts` and `policy` map to `workflow.EvaluateDelivery`. Compare aggregate readiness and assignment as `state/reason`, and each target as `URL@SHA state/reason [approval ID]`. Feedback entries follow PR order. Reviews retain the stored `TargetSHA`. Feedback retains the tracked `HeadSHA`. Both must match the session head before they can clear a guard. Direct reviewer resolution can inherit project settings. Queue Auto Merge with Auto Review uses the saved primary. |
| `review.json` | Idle seconds relative to the fixed clock in `TestReviewParity`, optional prior run and second PR. Compare `SessionGate`, `PlanReview`, ordered heads and trigger call count. A running panel can require reconciliation with zero new targets. |
| `reactions.json` | Variations on a failing check and one comment in `TestReactionParity`. Compare the ordered CI, feedback and conflict candidates, signatures, urgency, repeated poll suppression, clear and terminal flags. Live Chat and Terminal guards still decide whether delivery succeeds. |

`TestSupervisionParity` pins progress and the durable notice boundary.
`TestPermissionParity` covers stale authority, activity and receipt outcomes.
`TestCompletionParity` records the separate PR evidence test used by SQLite.
For example, one merged PR and a closed unmerged sibling can qualify for task
completion while Auto Merge lane release still waits. The queue owns release,
the PR service rechecks each candidate and stack, and task lifecycle rechecks
obligations, acceptance and shutdown. A positive decision alone authorises
none of those writes.
