# Development

Use Go 1.27.4 (see `backend/go.mod`), Node.js 24, npm, and Git. Install the frontend, mobile and product-UI workspaces together from the repository root; do not symlink `node_modules` between checkouts. The daemon ACP runtime in `runtime/acp` has its own deployment lockfile.

```sh
npm ci
npm --prefix frontend run thin:dev
```

The thin client needs a separately running, paired daemon. It never starts one. Its state defaults to `~/.ao/thin-client`; use a scratch `AO_DATA_DIR` for testing. Do not use production daemon data for tests.

On Linux the thin launcher prepares Electron's sandbox helper. Keep sandboxing enabled. Use a separate checkout and scratch state for real desktop verification; install that checkout's dependencies independently.

## Local verification

Test the changed behavior and directly affected components while editing. On the
final diff, run any relevant checks that the latest edits still need. For documentation
changes, check the diff, links and examples.

Aim for about five minutes of final pre-push checks, excluding time spent fixing
defects. Use this as a point to reassess scope. Investigate failures and timeouts
before retrying. Narrow the test selection or change the execution method instead
of repeating an expensive run unchanged. Report results, unavailable checks and
checks left to CI separately.

[PR CI](../.github/workflows/pr.yml) runs the full suites, Go race detection and
platform packaging. Run those locally only when explicitly requested or needed
to investigate a specific failure. Start with the smallest reproducer and use it
to verify the fix.

### Frontend checks

From the repository root, select the affected test files and typecheck the
changed workspace. A work queue component change might use these commands.

```sh
npm --prefix frontend test -- src/thin-client/renderer/WorkQueue.test.tsx
npm --prefix frontend run typecheck
```

### Backend validation

Run Go commands from `backend`. Select the affected packages and test names.
This example starts at the repository root and checks outgoing messages.

```sh
cd backend
go test -count=1 ./internal/storage/sqlite/store -run '^TestOutgoing'
```

From `backend`, finish backend code changes with `gofmt -l .` (expect no output),
`go build ./...` and `go vet ./...`. For storage or API changes, regenerate the relevant contracts
as described below, review and commit the generated diff, then regenerate again
to check for drift. From the repository root, check storage output with
`git diff --exit-code -- backend/internal/storage/sqlite/gen` and
`git ls-files --others --exclude-standard -- backend/internal/storage/sqlite/gen`
(expect no untracked files); check API output with
`git diff --exit-code -- backend/internal/httpd/apispec/openapi.yaml frontend/src/api/schema.ts`.

## CI dependency caches

[Warm build caches](../.github/workflows/warm-caches.yml) runs on dependency
changes on main and twice a week to replenish evicted entries. It prepares
Gradle dependencies and the Linux tmux BuildKit stage on x64 and ARM64.
The tmux cache key covers the Dockerfile, runtime scripts and runner architecture.
Only the warming job saves these layers. PRs and releases can build on a cache
miss. The tagged daemon, APKs and smoke tests still run from source.

## Reproducing CI locally

Use these commands on request or to investigate a specific failure.

### Frontend and packaging

Run the relevant commands from the repository root on the target OS. The full
frontend suite includes shared views and transport tests. `thin:test` alone
covers only the thin-client directory.

```sh
npm --prefix frontend run thin:build
npm --prefix frontend test
npm --prefix frontend run thin:package
npm --prefix frontend run thin:audit
npm --prefix packages/product-ui run typecheck
npm --prefix packages/product-ui test
```

PR CI runs three Vitest shards in parallel with the build and audit. To reproduce
one shard from the repository root, run `RUNNER_TEMP=$(mktemp -d) node .github/scripts/frontend-tests.mjs 1/3`
on Linux. Each runner checks the partition against Vitest discovery and compares
its JSON report with the expected files. The separate
`scripts/workflow-acceptance.sh journeys` job generates the Go inspection fixtures
for the renderer tests that skip without them. The required `Frontend` check
depends on the build, test matrix, journeys and Android jobs. A skipped, cancelled or failed job fails the aggregate.

For direct APK installation, signing and upgrade checks, see [Android APKs](android-release.md).

### Android debug client

The Android app opens **Pair a host** offline. Use Android 9 (API 28) or later with an up-to-date Android System
WebView (Chromium 115 minimum for the bundled JS and CSS). Kotlin checks for
the origin-scoped message listener at launch. If startup fails, update the
system provider and tap **Try again**.

Use Node 24, JDK 17 (CI uses Temurin 17.0.16+8), Android SDK command-line tools
and a writable SDK. Set `JAVA_HOME` and `ANDROID_HOME`, and put
`$ANDROID_HOME/cmdline-tools/latest/bin` and `$ANDROID_HOME/platform-tools` on PATH.
Use the Gradle 8.13 wrapper with Android Gradle Plugin 8.11.1 and Kotlin 2.2.21.
The app compiles and targets API 36 with Build Tools 35.0.0. From a clean
repository root, run the Android checks locally with the following commands.

```sh
npm ci --ignore-scripts
npm --prefix mobile run typecheck
npm --prefix mobile test
export AO_ANDROID_FIXTURE="$(mktemp -d)/android-secondary"
(cd backend && go test -c -o "$AO_ANDROID_FIXTURE" ./internal/httpd)
sdkmanager "platforms;android-36" "build-tools;35.0.0" platform-tools
android/gradlew -p android lintDebug testDebugUnitTest assembleDebug assembleFixture
npx playwright install --with-deps --only-shell chromium
export AO_CAPTURE="$(mktemp -d)"
timeout 45 python3 android/pairing-smoke.py --contracts
timeout 60 node mobile/discovery.mjs --budget
node mobile/discovery.mjs --screens
node mobile/discovery.mjs --refresh
node mobile/discovery.mjs --busy
node mobile/adaptive.mjs
node mobile/discovery.mjs --navigation
node mobile/discovery.mjs --automations
node mobile/discovery.mjs --updates
node mobile/discovery.mjs --task-rows
node mobile/discovery.mjs --menus
node mobile/discovery.mjs
node mobile/discovery.mjs --files
node mobile/discovery.mjs --html
node mobile/discovery.mjs --html-routes
node mobile/discovery.mjs --saved
node mobile/discovery.mjs --chat
node mobile/discovery.mjs --times
node mobile/discovery.mjs --steps
node mobile/discovery.mjs --feedback
node mobile/discovery.mjs --queued
node mobile/discovery.mjs --changes
node mobile/discovery.mjs --team
node mobile/discovery.mjs --task-settings
node mobile/discovery.mjs --switch
node mobile/discovery.mjs --launch
node mobile/discovery.mjs --general
node mobile/discovery.mjs --memories
node mobile/discovery.mjs --queue
node mobile/discovery.mjs --queue-controls
node mobile/discovery.mjs --editor
node mobile/discovery.mjs --drafts
node mobile/discovery.mjs --management
node mobile/discovery.mjs --results
export AO_WORKFLOW_TEST_INSPECTIONS="$(mktemp -d)"
(cd backend && go test -count=1 ./internal/httpd ./internal/service/workflow ./internal/storage/sqlite -run '^Test(AndroidInbox|InboxIndexesUpgrade|InboxBlockersAndActivity|InboxActivityVersions|InboxPRs|AndroidWorkflowDecisionRace|AndroidHeldDecision|WorkflowGateHistoryAndVersion|WorkflowDecisionAfterRestart|WorkflowRecheckLostReply|WorkflowNestedDesign|RunEvidenceFinalDesign|RunEvidenceDraftLimit|RunEvidenceRetargetedDraft|RunEvidenceEndings)$')
timeout 90 node mobile/workday.mjs
android/gradlew -p android assembleFixtureAndroidTest
node mobile/discovery.mjs --run
node mobile/discovery.mjs --inbox
(cd backend && go test ./internal/service/chat ./internal/service/session ./internal/adapters/chatdriver/codexappserver ./internal/adapters/chatdriver/acp ./internal/session_manager -run '^Test(Android(ReviewedInteraction|InteractionStateOnDetailAndRoster|CommandScope|ACPParkedInteraction|ResumeRequiresOpenRevision|TaskReceipt|StandaloneReceipt|TaskLaunchDefaultsChanged|PlanningReaderBindingsAtLaunch)|ApprovalIsParkedUntilResolved|UserInputProtocolRoundTrip)$')
(cd backend && go test ./internal/httpd -run '^TestAndroid(StandaloneLaunch|StandaloneReceiptAfterSwitch|LaunchControl|LaunchMemories|TaskMemoryChoice|ChatTwoClients|GuardedResume|QueueLifecycle|QueueLaneUpdate|QueueAttachment|QueueEditor|QueueManagement|QueueReaderBindings)$')
(cd backend && go test ./internal/service/workqueue ./internal/storage/sqlite/store -run '^Test(QueueAttachmentsPersistEditReplayAndScope|QueueAttachmentSnapshot|AgentDraftDependenciesReplayAndRevisionedEdits|AndroidQueuePausedLaneRestart|GuardedLaneWake|GuardedLaneUpdate|AndroidQueueApprovalAndShutdown|RaisedDraftKeepsDefaultsProvenanceAndHumanPromotion|PlanningAcceptedDeliveryReleasesQueueWithoutPR|PlanningDeliveryAndAcceptanceRespectHolds|PlanningArtifactDeliveryRestartAndNewCycle|WorkQueuePendingEditsReplaysOrderingAndScope|PauseWaitsForStartupWithoutAttentionOrRepeatedWrites|QueueStopHoldStartReleaseDiscardsInterruptedSnapshot|LanePauseAllowsActiveWorkAndOtherLanesToAdvance|DependenciesCreateEditSummaryAndAdmission|SchedulerRunsParallelItemsUpToLaneConcurrency|WorkQueueDependenciesCancelledDoesNotComplete)$')
```

Use `android\gradlew.bat` on Windows. For Desktop development use the ordinary
root `npm ci` so Electron installation scripts also run. The Gradle pre-build
runs `npm --prefix mobile run build` every time and syncs a clean production
bundle into generated assets. No product-ui prebuild or development server is
required. To install on a selected test device, run
`adb -s SERIAL install -r android/app/build/outputs/apk/debug/app-debug.apk`.
**AO Debug** (`io.aoagents.android.debug`) uses the SDK's local debug key and
can coexist with the reserved `io.aoagents.android` app ID. These APKs are for
testing only. An APK built with a different debug key requires a fresh install.

For the PR launch test, use Linux x86_64 with access to KVM and a free emulator
port 5554. The script creates a temporary Pixel 6 emulator, disables radios,
cold-starts the APK, checks the WebView accessibility tree and removes the AVD.
Python 3 serves a loopback-only fixture over adb reverse. It verifies Android
registration and one-time exchange, fails the first health check and expects
a verified reconnect after process restart. It also checks a visible project
change delivered by one foreground stream, opens a task on the paired host
and uses Android Back to return to the list. Use only disposable AVDs.

```sh
sdkmanager emulator "system-images;android-35;google_apis;x86_64"
export AO_ANDROID_CANDIDATES="$(mktemp -d)/candidates"
bash android/candidates.sh "$AO_ANDROID_CANDIDATES"
python3 -m unittest discover -s scripts -p 'test_android_release.py'
bash android/emulator-smoke.sh
```

PR CI runs four jobs in parallel. The browser job builds both web entries
directly with npm. Each of the other jobs builds its own APKs and boots a
fresh AVD in parallel. The emulator runner accepts an optional build command
after the suite name. It runs from the caller's directory and must succeed
before device checks start. The runner still waits for boot and broadcast idle,
forces offline mode and cleans up the AVD on exit.
To repeat just one device suite, pass its name to
`bash android/emulator-smoke.sh` after preparing its inputs.

| Suite | Required inputs |
| --- | --- |
| `pairing` | Debug APK and `AO_ANDROID_FIXTURE` for the authenticated secondary |
| `downloads` | Fixture APK and instrumentation APK, real Save picker and Downloads readback |
| `adaptive` | Fixture APK and instrumentation APK built after the workday check |
| `upgrade` | `AO_ANDROID_CANDIDATES` from the disposable release build |

Without arguments the script runs all suites on one AVD, omitting upgrade
when `AO_ANDROID_CANDIDATES` is unset.

The separate `io.aoagents.android.fixture` APK uses the same shell with a test
entry. Its independent disposable pairing opens sample tasks and queue items
after restart. Never use it with a real host. The fixture instrumentation APK
keeps AndroidX UI Automator attached across window and font changes. The Python
test stops the fixture process between editing and recovery, then verifies that
the draft and cursor return and Android Back works with a hardware keyboard.
The Pixel AVD uses injected separating bounds. Check physical posture changes
and TalkBack on hardware too. For a browser-only run, build the same entry with
`npm --prefix mobile run build -- --mode fixture --outDir .cache/fixture`
before running the Playwright commands above.

#### Android workday coverage

Use the same shell for the commands above. The Go tests write synthetic
versioned inspections to `AO_WORKFLOW_TEST_INSPECTIONS`. The workday script
copies the production bundle into `mobile/.cache/workday`, adds offline
ports there and drives both sizes before the test APK packages that copy.
Keep this directory out of the application APKs.

| Layer | Checks | Boundary |
| --- | --- | --- |
| Native API 35 | Fresh pairing, Keystore restart, wrong signer refusal, upgrade with the same credential and spacing, cold task filter reset, document URI, real IME, rotation, Activity recreation, Back, font scale, selection and pane bounds | Pixel AVD, simulated size and hinge changes |
| Production WebView with authenticated Linux secondary | Pair over adb reverse, background while a separately registered client decides, resume to zero requests, start and stop the queue at two widths, verify state and exactly three writes | Scratch SQLite and Go HTTP router with local providers, second client uses the API |
| Offline Android WebView and Chromium | Switch projects, launch a published task, attach a file, recover a lost send receipt, answer, compare versions and decide, quote a pinned diff, move and approve a draft, pause a lane, stop, switch hosts with repeated IDs | Test-only ports and synthetic sessions, same journey and command assertions at both widths |
| Focused Chromium and Go tests | Lane and item CRUD, dependencies across lanes, approval and Planning release, stale revisions, competing answers, unsupported hosts, reconnect, reading anchors, reduced motion and keyboard focus | Browser interactions and service transitions are checked separately |

The API-only `--contracts` variant cuts the connection after the queue
commits a start. Both consumers must see the new state on readback without
another write. The emulator variant uses the normal acknowledgement.

The required Frontend aggregate checks all four Android jobs. Run
`npm --prefix frontend test -- android-workflow.test.ts` to exercise failed, skipped and
cancelled results against its shell checks. The seven-day `android-*-journeys`
artifacts contain synthetic PNGs and numeric JSON reports only. A failing
installed-client check reports fixed markers. Never upload logcat, pairing
screens, accessibility dumps, device data or candidate keys.

#### Screen space and recovery

`android-browser` runs `node mobile/discovery.mjs --screens` against the
production bundle with synthetic bridge replies. Run it after the production
build above. Set `AO_CAPTURE` to an empty scratch directory for the numeric
`after-screens.json` report and paired cover and unfolded PNGs. For the
v0.5.1 comparison, build ab6f442ee3 separately with its own dependencies
outside the mobile test tree, copy its `mobile/dist` to `mobile/.cache/base`
and repeat the command with `--baseline`. That mode records the old layout
without enforcing current thresholds. Keep the PR command in enforcing mode.

The CSS viewport already excludes system insets and the keyboard. After fonts
and two frames settle, measure one live reader inside all clipping ancestors.
Reject occluding controls and check the text, field and action hit regions.
At default type and spacing, both 351 × 758 and 692 × 716 require one
48–56 px bar, no destination footer and these limits.

| Surface | Gate |
| --- | --- |
| Chat | Busy ≥80%, completed ≥90%, reconnecting cover ≥75%, busy 692 × 457 with IME ≥70% |
| Inbox and Tasks | First actionable row y ≤96 px |
| Queue | First item y ≤120 px, stack full-width groups at both sizes, allow two columns when the pane fits two 26rem lanes and an 18 px gutter, one populated group fills the list |
| Short-title item and editor | First prose line y ≤165 px, editable brief ≥40% with one saved attachment |

The same run checks the reply at 390 × 810 and 920 × 780, then exercises
typing, table scrolling, light and dark, reduced motion, 320 × 275 at 140%
and both simulated hinge directions. It disconnects with pinned evidence,
recreates the page offline, sends once after reconnect and returns to the
source task. Keep `--drafts`, `--saved`, `--queue`, `--results`, the generated
run and Inbox inspections, workday and the two-credential Go checks alongside
it. Those cover independent recovery records, revision conflicts, acceptance
and host isolation that a browser fixture alone cannot establish.

**Repeatable scroll check.** One Linux headless Chromium run against the
base and updated bundles gave the following observations. For a comparison,
build the base mobile bundle into `mobile/.cache/base` and run
`node mobile/discovery.mjs --budget --baseline` with the current test scripts,
then repeat without `--baseline` for the current bundle.

| Observation | Base | Updated |
| --- | ---: | ---: |
| Startup to project picker (ms) | 961 | 882 |
| Chat row rectangle reads over 24 scroll steps (180 entries) | 2,069 | 207 |
| Queue reads over the same steps (150 of 961 entries plus search) | 1,834 | 208 |
| Chat / queue scroll duration (ms) | 415 / 406 | 423 / 416 |
| Chat / queue JS heap after GC (MB) | 7.56 / 8.13 | 7.50 / 8.11 |
| Bridge reads while scrolling / after 100 events | 0 / 3 | 0 / 3 |
| Bottom of Queue message in 275 px of usable height at 140% (px) | 326 | 263 |

Time and heap vary with V8, frame rate and host load. Gate row counts,
logarithmic rectangle reads per step, DOM growth, initial subscriptions and
refresh fan-out instead. The burst must trigger one catalog, one Inbox and
one queue read. Inspect the recorded JSON for time and heap trends. These
measurements describe the browser fixture only.

#### Mobile requests and foreground recovery

Run the Go fixture build above, then
`android/gradlew -p android testDebugUnitTest --tests '*AndroidTransportTest' --rerun-tasks`.
Without `AO_ANDROID_FIXTURE` this one JVM test skips. The Android PR job sets
it. The test runs the real router and authenticated secondary on ephemeral
loopback with a temporary device registry, pairing code, catalog and event
source. It follows a project through groups, a session page, a selected task,
its agents and a missing session. Its private control pipe advances the catalog during streaming and
while disconnected, checks unsubscribe and revokes the test phone. No SDK
device, Desktop or existing daemon is needed for this check.

For JSON read regressions run `SessionTransferTest`, `ConversationSizeTest`
and `OperationTest` with the same Gradle task. They cover gzip, slow and
chunked HTTP, expansion during JSON encoding, compressed errors including
revocation, cancellation and rebinding. The mobile `projects.test.tsx`
fixtures check that a malformed snapshot keeps the last good data and
waits for **Reconnect** instead of starting another download.
The debug pairing journey uses a synthetic older host with 1,380 artifact
entries. It opens both Tasks and General Chat, including the chat behind a
project page. The transport uses [bounded bridge messages](security.md#foreground-android-data)
and a final count for large results. Keep the same request ID and cursor
throughout a transfer.

1. Start with the generated operation in `frontend/src/api/schema.ts`. Add
   the narrow arguments in `mobile/src/client.ts`. Keep the operation name
   identical where possible. Use a distinct name for a limited subset such
   as `createDraft`. Follow [contract generation](#generated-contracts) for
   any new daemon operation.
2. Map it in Android's `Operations.kt` with an exact field set, validated
   path segments, fixed verb and bounded body. Keep the credential, route
   and headers native. Add a positive and a rejection case in
   `OperationTest.kt`. Extend `android_test.go` with a disposable service
   dependency for new HTTP fixture data, then drive it in
   `AndroidTransportTest.kt`. Never print messages, codes or headers.
3. Use `useHosts().client` for reads, e.g. `client.read("listProjects", {}, signal)`.
   Use `client.key("projects")` for cache identity. Subscribe once per
   mounted consumer with `client.subscribe(callback)` and return its cleanup.
   An absent change means invalidate the whole scope. Replace subscriptions
   with the client. The shared foreground feed opens at the current cursor,
   coalesces changes, refreshes on gaps and checks for quiet changes every
   90 seconds. If a periodic check overlaps the project catalogue or
   another live query, that reader waits a full interval after the read
   settles. Explicit refreshes and live changes still take priority.
   No delivery is promised while backgrounded.
4. Gate submission on `useHosts().writable` and current feature eligibility.
   Keep one `WriteAttempt` per reviewed intent and call `submit(client)`
   only from a user action. Generate a creation ID once with
   `crypto.randomUUID()`. On uncertain delivery use `reconcile(client)` to
   inspect current state. Only a separate explicit retry of the same
   draft can use `submit(client, true)` after a missing receipt. Inspect
   recorded or conflicting items before preparing any new intent. Keep
   only editable fields in the encrypted workspace. Add duplicate tap,
   conflict and interrupted response cases to `client.test.ts`.

#### Scheduled agents on desktop and Android

From **Automations**, use **New automation**. Choose a signed-in Chat
agent, account, model and effort. Select a policy that can run without a
human response. For Codex, explicitly confirm **Full access**. That choice
does not grant Work Item permissions. **Use memories** controls access to
the configured AO folder. Check its source separately from any memory
the provider supports. Each run starts in a new scratch folder or project checkout.
Conversation continuation and file retention are separate API opt-ins.

To verify locally, run `go test ./internal/daemon ./internal/storage/sqlite
-run 'Automation|OrdinaryChatAndTask'` in `backend`. These tests use disposable
databases, Git repositories and test agents. For a live comparison, use only
an authorized test host with a disposable data directory and test login.
Launch Chat and a standalone timer with the same settings. Close both clients
for two ticks. Compare the recorded account, model, policy and memory source,
check the distinct sessions and turns, then opt out of memories and repeat.
In a disposable project, advance main between runs and ask the agent to read
the changed file and register a copy as an artifact. Check the conversation
and file in run history. Pause the test schedule when finished.

#### Scheduled draft proposals

In schedule settings, open **Work items** and switch **Create work items**
from **Off** to **Drafts only**. This control requires the operator capability
`draftGrantHostId`. Selecting a lane snapshots the current agent, resolved model
and effort for a Planning task with the agent’s default approval policy. Review
these settings and the editable limits (initially one draft per run and a
30-day expiry). Changing the workspace clears the selection. A paused lane can
receive drafts. Work normally waits for human approval and an active lane.

Hosts advertising `markPending` also offer **Move own drafts to Pending**.
This is off by default and independent of the agent’s tool approval policy.
Review the agent, account, destination, Planning settings and expiry, then
choose **Allow and save**. Changes require fresh approval. Turn the switch
off and save to revoke just that permission. **Run now** can override it
in either direction for one run. A lost save reply still requires explicit
confirmation before retrying with the original request ID.

Open the originating run to compare each receipt with the current queue item.
Back returns to the run. A deleted item retains its receipt. To exercise this
flow after building the phone client, run
`node mobile/discovery.mjs --automations --proposals`.

A signed-in agent starts with queue access off, including with Full access.
An operator can add a `draftGrant` to a scheduled Chat preview, creation or
revision-checked update. Choose the destination and an existing lane explicitly.
For Project, use the workspace project. For No repository, keep the top-level
`projectId` absent. The destination supplies no checkout, environment, secrets
or memory source. For example, this grant pins a lead for the proposed Planning
tasks. Substitute the host, project, lane, model and expiry before use.

```json
{
  "draftGrant": {
    "hostId": "host-id",
    "projectId": "project-id",
    "laneId": "lane-id",
    "expiresAt": "2027-06-01T00:00:00Z",
    "maxDrafts": 2,
    "lead": {
      "agent": "codex",
      "agentConfig": { "model": "reviewed-model", "permissions": "default" }
    }
  }
}
```

The active worker can use `ao work-queue raise` with the given project
and lane, a stable request ID, title, description and optional category.
By default, the operator reviews each proposal before pickup. Drafts start with publishing,
Auto Review and Auto Merge off. Run details retain `drafts` receipts with
host-relative item links even when the worker fails. Repeating a proposal
during a retry returns the original receipt, including after deletion. The
limit of 1–10 covers the occurrence and its retries. Each automation may
create up to 50 drafts in a rolling 24 hours.

To let the worker mark its own unchanged drafts pending, include
`"markPending": true` in the reviewed `draftGrant`. When editing a schedule,
resubmit the grant to renew that permission. For a single **Run now** or
**Retry**, include `"markPendingOverride": true` or `false` alongside
`expectedRevision` and `requestId` in the operator request. Omission inherits
the saved choice. An override requires a saved draft grant and applies only
to the newly queued run. Held work released against a new revision and events
originating from automation cannot use this permission.

Use the creation receipt's `itemId`, `projectId` and `itemRevision` with
`ao work-queue mark-pending ITEM_ID --project PROJECT_ID --revision ITEM_REVISION`.
The lane must be unpaused. A stopped queue stays stopped, with approved
work waiting in Pending. A running queue may pick it up immediately.
Only the creating session's active turn can promote a draft. Repeating that
request returns the approval receipt. Run details retain `markedPendingAt`
even if the worker fails or someone subsequently edits or removes the item.
A refusal after an edit records `changedDraftRefusedAt` on the run receipt.
Later changes alone do not imply that the worker attempted approval.

PATCH with `revokeDraftGrant: true`, `expectedRevision` and a fresh `requestId`
to revoke. A new revision invalidates the previous run's grant immediately.
Changing workspaces clears the grant unless the operator selects one again.

#### Conversation checkpoint API

For No repository (`standalone`) and Project (`worktree`) schedules, check
`agents[].continueConversation` in `GET /api/v1/automations/capabilities`.
Absent means unsupported. See `continuationUnavailable` for the reason.
Pass `continueConversation: true` to preview and save. The first run starts
empty. Later runs fork through the last successfully committed turn. Only
signed-in Codex currently verifies a native fork after checkout removal.
It uses the ordinary Chat login and unattended policy. Provider context
limits still apply. Preview, save and launch check the selected or default
login even before the first run. Codex continuation requires a signed-in
ChatGPT account. An API key alone still works for fresh runs. Before forking,
Codex verifies every retained prompt and full final answer in order against
the cumulative digest of the committed exchanges.

Full continuation is the default when continuation is on. Missing or
incomplete history, an unsolicited provider compaction or a rerouted turn
cannot replace the last good checkpoint.

To opt in to compaction, check `agents[].compactAfterSuccess`. If unavailable,
see `compactionUnavailable` and check `continueConversation` independently.
Pass `"compactAfterSuccess": true` with continuation enabled on preview and
save. The same Chat agent and login compact the new candidate after a successful
answer. Compaction may lose earlier details. It leaves AO memory files, Use
memories and approval settings alone. PATCH with `"compactAfterSuccess": false`
to keep the selected checkpoint and skip compaction on future runs. This cannot
restore details already removed. Turning off continuation also clears the option.

Inspect the run's `checkpoint.compaction` for the operation ID and status.
While `compacting`, a start reply alone cannot advance the conversation or file.
AO waits for the provider turn to complete and verifies its compaction marker.
After a restart, AO checks durable evidence or reads the same surviving Codex
host without sending another request to compact. If completion remains unknown
after five minutes, AO fails the step and retains the previous checkpoint.
Stopping a run or receiving a request for human input also blocks publication.
A `compacted` receipt still requires successful file validation and a single
commit of both pointers. For `checkpoint-finalize` failures, use
`retry-finalization` to commit the result without repeating work or compaction.

The definition's `checkpoint.conversationInput` and the run's
`checkpoint.conversationInput` and `conversationOutput` identify the source
and result. Only a saved output becomes the next input. Failed and cancelled
attempts leave the previous head intact. Keep the source session and native
thread available. A reset or confirmed workspace change clears both conversation and file. Turning off
continuation keeps a separately selected file. Changing agent, account or
model requires one of these decisions. Confirm the generation on edits to
the prompt, permissions or memory choice as well. Disabling AO memories
stops new injection. It cannot erase information in retained turns.

Run `go test ./internal/daemon ./internal/adapters/chatdriver/codexappserver
-run 'AutomationConversation|AutomationCompaction|ConversationCheckpoint'` in `backend`
for the isolated scheduler and recorded protocol checks.

#### Named checkpoint API

Scheduled Chat definitions can opt in with `checkpointName`, for example
`cursor.json`. Omit it to start with file retention off. Use one portable basename
ending in `.txt`, `.md`, `.json`, `.jsonl`, `.csv`, `.yaml` or `.yml`. Content
must be nonempty UTF-8 text up to 256 KiB. AO memories and the agent's
ordinary permissions remain independent.

The first run starts empty. The next claim selects the last successful
version and supplies a read-only copy at `.ao-checkpoint/cursor.json` in
the new workspace. The worker writes the replacement to its own artifact
directory and runs `ao artifact add cursor.json` once. Registration pins
those bytes. Other reports stay in the turn's artifact list. Omission or
identical bytes retain the prior version. A failed turn or an unregistered
output cannot replace it. A missing selected version blocks launch.

Desktop and Android show this setting under **Run context**. The agent login,
workspace and **Use memories** choice never enable file handoff. Clearing run
context removes the retained conversation and file for future launches,
including protection against older runs publishing a replacement. It leaves
shared AO memories and earlier reports intact. Preview the current selection
through the automation even after its original session is deleted. Both
clients verify the returned generation and file reference before displaying
the text. Inspect a run's frozen input and output through the original
session's versioned artifact reader. If the agent finishes but saving fails,
**Retry save only** repeats finalization without launching the worker again.

Under `/api/v1/automations/{automationId}`, the operator can use these routes.

| Operation | Behavior |
| --- | --- |
| `GET /checkpoint/{name}` | Preview the selected file as untrusted text and inspect the generation. |
| `PATCH` on the definition | Include `confirmCheckpointGeneration` when changing the policy, prompt, agent, account, model or approval mode with state enabled. Use zero for an absent generation. Renaming or disabling the file clears its selection. |
| `POST /reset-checkpoint` | Pass `expectedGeneration` to start empty and prevent an older run from restoring the selection. Historical receipts and pinned files remain. |
| `POST /runs/{runId}/retry-finalization` | For a failed `checkpoint-finalize` stage, pass `expectedAttempt` and `expectedGeneration` to commit the captured result without another turn. A newer success or reset invalidates the retry. |

All three writes also require `expectedRevision` and a unique `requestId`
per decision. Run details distinguish `checkpoint.inputs` and
`checkpoint.outputs` from reports. Only `saved` selects a replacement.
Run `go test ./internal/daemon ./internal/cli ./internal/httpd/controllers
./internal/storage/sqlite -run 'AutomationCheckpoint|AutomationSignedArtifactCommands'`
from `backend` for the isolated scheduler, CLI, HTTP and migration checks.

#### Android automations

Open **Automations → Library** to find a schedule or event trigger. Use the
project and state filters to narrow the list. Hosts with run controls offer
**Archived** under State and a host-wide **Runs** tab. **Sources** shows
connection health, affected automations and recovery actions.

**Overview** shows the next start or listening state, work in progress and
the latest finished result. **Activity** filters loaded runs by outcome or
origin. For event triggers, **Checks** shows matched and skipped events with
their recorded rules. **Setup** opens individual settings, **Run context**
and **Version history**. More holds Pause, Resume and Archive. Review held
runs before resuming and release or skip each one on hosts with run controls.

Choose **New automation → Trigger** to configure a schedule or event.
**Test filters** evaluates sample events without starting work. **Done**
returns to the draft. **Review** shows future run settings and the option
to start a new automation paused. Pause or resume an existing automation
separately. The host rechecks settings before saving.

The encrypted draft retains the original revision and, during an uncertain
save, the request ID and previewed rule. Check the list before using **Retry
save**. Only this explicit action can repeat that request. A rule left alone
is omitted on PATCH so the daemon retains its anchor, including on zone edits.

A completed session alone leaves the outcome unknown. Turn receipts can
identify cancellation even when the run status says failed. Open a run to
read its frozen brief, timeline, diagnostics and saved answer. Artifacts
link to the original session by file ID. The receipt has no content version,
so the file reader shows saved versions and pins the selected bytes.
Version history compares saved revisions independently of editing support.

Run `node mobile/discovery.mjs --automations` after building the mobile bundle.
For the paired WebView, set `AO_ANDROID_FIXTURE` as above and run
`bash android/emulator-smoke.sh automations android/gradlew -p android assembleDebug`.
The disposable emulator checks the keyboard, settings, review, cold start,
Android Back, version history, run inspection, explicit policy confirmation
and creation through the authenticated secondary.

#### Android daemon updates

Run `npm --prefix mobile test -- src/DaemonUpdates.test.tsx` for selected-host
consent, conflicts and lost replies. After a production build,
`node mobile/discovery.mjs --updates` covers Settings, Paired hosts, review,
folding and verification. Use `AO_CAPTURE` and `--baseline` with a base build
in `mobile/.cache/base` to compare the same entry screens.

With the disposable Go fixture above, run `OperationTest` and
`AndroidTransportTest`. To run just the update journey on a fresh AVD, use
`bash android/emulator-smoke.sh updates android/gradlew -p android assembleDebug`.
The pairing job also exercises it. The test pipe advances an in-process fake
installer, disconnects the device and reopens the stored update on the same
listener. No real service or release download is involved.

#### Android task discovery

Open **Menu** and tap the current project and host to open **Projects & hosts**.
Search by name or ID, or use **Manage hosts** to check the last sync,
switch hosts or pair another one. Back cancels the chooser. **Menu → Settings**
shows the current appearance, Compact spacing, host management and app version.
The drawer also opens the project orchestrator, General Chat and published
workflows where available. **Menu** stays beside **Back** during chat image previews.
Tap the title for status, type and group filters and the count of matching
tasks. **Search** replaces the header. Close it to keep the query, or clear
the filters to see the full list. Duplicate titles show their IDs together
with the state. Pull down at the top of the list to refresh.
Ordinary live Chat tasks open in Chat. Requests for workflow decisions and
Planning results open their review views. Opening a row never starts or
resumes an agent. The local unread dot uses the session update time since the
first task list visit on this pairing or the last explicit row selection.

The phone requests 40 workers per page by project and termination state.
`compact=true` skips artifact discovery, provisioning details and branch
state. The list uses the persisted output type and keeps status and PR cues.
Opening a row fetches the full session and checks its project and creation
time. General Chat adds `standaloneChat=true` to select projectless Chat
workers before paging and archive counts. Older hosts ignore these parameters.
The phone validates full rows, releases file inventories and follows distinct
cursors past unrelated workers. Chat counts remain partial while a cursor
exists. Title, ID, type, group and lifecycle filters run on loaded pages.
Empty filtered results search ahead up to five pages at a time.
Use **Load more** to continue. The production browser check uses an
isolated native port fixture with 60 projects, 163 tasks, live reordering,
an archived PR and a cold reload. The default
and `--inbox` journeys measure the first row and visible buttons at 351 × 758
and 692 × 716, then scroll at 160% text scale without additional host reads.
Use `AO_CAPTURE` for screenshots and `--baseline` with a base bundle in
`mobile/.cache/base` to compare the same fixtures.

Run `node mobile/discovery.mjs --refresh` to exercise live changes while
Send, Queue message, Review and Mark pending are on screen. The fixture
holds bridge replies with `holdNext`, advances the stream with `ordered`
and counts clicks and writes from coordinate taps. Use `--baseline` with
the earlier bundle to capture the dropped taps.

Run `node mobile/discovery.mjs --busy` to hold a live conversation poll while
paging, then follow one draft through Chat, Queue review and back. The same
check covers task and Inbox paging and a list update between touch down and
release. With `--baseline` it captures the original dropped history tap.

#### Android task views

Use the task title on a phone and the narrow left rail on an unfolded
display. The title picker returns when a list, companion or hinge divides
the display. The menu at top left still opens the workspace. Available
views depend on the task and agent. **Overview** brings together the
outcome, tracked PR, recent activity and links to the lead and usage.
Use **More → Task details** to inspect costs, limits and technical details.
A completed task with a merged PR opens on Overview. Pending decisions and
deliveries keep their direct routes.

Initial reads within the task share one delayed header indicator. Fast
responses skip it. Refresh keeps the last content visible. Assignment and
check rows use static status icons so each list can show many active rows.
Use the **Team** and **Changes** browser journeys to hold concurrent reads,
check the header and exercise fold and Back behavior.

For an Implementation task, open **More → Task settings** or **Task details → Task controls → Task settings**.
Open the lead to change Auto Review. Additional agents can still access Auto Merge PRs, which covers the lead’s
current and future tracked PRs. A queue-owned policy links to its work item
when available. After a conflict or lost reply, check the refreshed settings
before choosing again. Run `node mobile/discovery.mjs --task-settings` to test
these controls on both screen sizes, including a change of host during a save.

On a settled project lead choose **More → Mark complete** to accept the work and keep reading it in
**Completed**. For Planning, use **Results → More → Review acceptance** to review the delivery and
any queue consequences. Use **View queue item** to manage active queue work.
**More → Archive task** checks completed tasks without stopping reopened work. For unfinished work,
**Stop and archive** stops agents without accepting the task. Find history, artifacts and unsent phone
replies under **Tasks → Archived**. After an interrupted request, check the current state before retrying.

#### Android Queue

Open **Queue** inside a project. Populated lanes follow host order with
occupied slots first. Tap a lane name to focus it. Back returns to all lanes.
The header title opens **All work**, **Needs you**, **History** and individual
lanes. History includes completed and cancelled items. Search covers the
selected view in the loaded snapshot of up to 1,000 items, including title,
ID and the brief preview. **Needs you** in Tasks also lists failed items and
cancelled prerequisites for the selected project.

The header shows the host queue state. Use **More** to add a lane or review
a queue start or stop. Pull down to refresh. Expand **empty lanes** below
the populated lanes to show their controls. When all lanes are empty they
are already visible. A partial list identifies lanes without listed work.

The header plus creates a work item. Each lane’s options offer **New draft**
in that lane and **Edit lane** for its name, concurrency and pause state.
For an existing lane Android sends one `updateWorkQueueLane`
request with the reviewed project, lane ID, creation time, name, concurrency
and pause state. SQLite compares those values inside the write transaction.
Name and concurrency commit together. Pause or resume uses the same guard
as a separate action. A pause blocks new starts and lowering the limit
leaves active work running. Neither stops the queue or cancels work.

A changed, replaced or deleted lane returns HTTP 409
(`WORK_QUEUE_LANE_CHANGED`). The phone reads the queue again and shows both
copies. **Reload host** discards the phone edits. **Review again** retains
edited fields and adopts current values for untouched fields. Saving or
changing admission still takes a separate tap. For a deleted lane, copy
the input before closing. An uncertain reply triggers a read, never an
automatic retry. Matching values alone do not prove who wrote them.

This is a current-value comparison. It cannot detect a change that has
already been reversed. Legacy Desktop routes still write individual fields
without a guard, so a later legacy write can overwrite a field. Android
detects intervening legacy edits but cannot attribute them to a particular
client. Older hosts remain browsable. Android requires the new route for
edits and pause changes and never falls back to the legacy writes. Creation
and confirmed deletion remain separate operations with their existing host
checks, including keeping the final lane and refusing nonempty lanes.

Run `node mobile/discovery.mjs --queue` after the production build for both
layouts, selection recovery, keyboard and Back navigation, and the lane and
queue actions. Run `node mobile/discovery.mjs --queue-controls` for the
header, inline lanes, lane limit and delete confirmation across folds.
The Go route test uses two disposable device credentials and
an isolated SQLite store. The JVM fixture also exercises the Kotlin bridge.

Use **Work item** or a lane’s **New draft** to capture work privately. An
orchestrator message can seed the brief. Back keeps phone edits in the
pairing’s encrypted workspace. **Save draft** never approves work. Changes
to an already pending item require a fresh review and can run immediately.
A host revision change, deletion or admission blocks the edit. Compare both
copies before reloading or preparing a separate draft. Files already on the
host belong to their original item and must be selected again for a copy.

The title and Brief stay mounted while **Expand brief** and **Done** change
the available writing area. **Settings** opens the same controls as the
summaries beside the brief. Tap a setting error to focus its field.
**More → Discard** removes the phone copy after confirmation. For an existing
pending item, choose **Review pending**, then **Save pending**.

`mobile/src/BriefEditor.tsx` owns the adaptive sheet, focus mode and settings
navigation. Supply the heading, scoped `DraftField`, attachments, live
`SettingSection` summaries and controls, notices, menu and actions. The caller
owns the draft keys, validation, previews, review identity, consent and writes.
`WorkTitle`, `TaskFields` and `AgentFields` in `WorkFields.tsx` are shared with
direct launch. Its optional title, accounts and launch confirmation remain
specific to New task.

Run `node mobile/discovery.mjs --editor` on the production build for the
phone and unfolded layouts, dependencies, file preview, interruptions and
publisher changes. It measures the visible Brief with one file at 351 × 758
and 692 × 716 and exercises a 70 KiB brief with eight files. Compare the
same draft using `--editor --baseline` with the main bundle in
`mobile/.cache/base` and `AO_CAPTURE` set to a synthetic capture directory.
The Android QueueEditor route test uses the authenticated
secondary and temporary SQLite with separate phone and Desktop credentials.

Run `node mobile/discovery.mjs --drafts` for the two 70,760-byte phone drafts,
project switching, selection, one explicit unapproved create and local recovery
after a failed write. The browser simulates the native port outside the page.
`DraftsTest` exercises encrypted files and registry migration, including failed
commits, restart, stale sessions and independent pairings. The emulator upgrade
journey also checks an unsent New task brief.

Choose **Review** on a proposal or in the editor, then **Mark pending**
to approve the reviewed version. **Return to draft** removes execution eligibility
while the item is still pending. Approval is never restored from device storage.
A missing receipt for a pending create allows an explicit identical retry or a
separate unapproved draft.

**Move down** sends the passed neighbour as `afterId` on the existing move route.
The host checks that it still immediately precedes the insertion point in the
same transaction. Older hosts reject that field. The phone never retries without
the guard. Desktop requests that omit it keep their existing behaviour.
**Cancel work** leaves the team in its slot until the daemon confirms shutdown.
**Delete work item** permanently removes the reviewed revision and its files.
A confirmed delete returns to the project queue. If the item disappeared
on the host, open any saved phone copy to recover unsent edits.
Run `node mobile/discovery.mjs --management` to exercise these actions with
isolated data at both widths.

#### Android Inbox

A cold start opens **Tasks** with all filters cleared in the last active project
on the selected host, or the first active project when that project is gone.
General Chat keeps a return project when opened from a project. Inbox counts
load independently. Choose **Menu → Inbox** to see **Needs you**.
A warm return keeps the current view. While the host reconnects the header
shows **Reconnecting · Drafts only**. If the connection fails, the last sync
time and **Reconnect** appear together above the cached content.
The Inbox shows the project count separately from links to other projects on
that host. Tap the Inbox title for other projects and **Activity**. The
current project’s requests appear before links to other projects. **Activity**
tracks recent updates for the current project. Open an update or tap its
blue dot to mark that version read on this phone. The double check marks the
verified project snapshot read, including unloaded pages. Later arrivals and
revisions remain unread, even at the same timestamp. General Chat has its own
snapshot. A host without Activity versions still supports single updates.
Older projects’ read marks
can expire to make room for drafts and decision receipts. AO keeps the active
window in memory and gives it priority when saving. Only the host can resolve
an outstanding request. Manual review feedback remains actionable on draft
PRs, while merge readiness requires an open, non-draft PR.

The paired client reads `GET /api/v1/inbox` on connection and refreshes on
coalesced changes and foreground reconciliation. Each page covers up to 60
candidates per source. Load more explicitly to extend the window. Refresh
reads at most three pages per view, independent of task count. A plus marks
a partial count and a question mark means the count is unconfirmed. An older
daemon without the endpoint needs an update for Inbox discovery.

#### Android workflow runs

Open **Inbox → Needs you** to check the selected project for
current decisions and receipt checks. **Overview** follows the host inspection.
Choose **Activity → View all** for the full journal or **Team → Workflow
assignments** for recorded turns. **Follow current work** returns to the live
controls. Expand **Workflow** on Overview for events, decisions and files. Tap the pinned file or draft comparison to read it on a narrow
display. On a wide display the comparison opens beside the decision.
Use the evidence selector for changes, the current file or the previous
file. Expand either side, or choose **More → Beside chat**.

Only the live inspection can offer a decision. Confirmation checks the task
and command again. A receipt check uses the original command identity with
`operation: recheck` and no answer. After a missing reply, check the recorded
decision before explicitly retrying. An identical retry keeps its request ID.
The host identifies an operator without identifying their device.

The Android checks above generate disposable inspections with the Go tests.
Use a fresh empty directory each time. The browser journey reads those files
through a local fixture. The two-device HTTP test uses temporary SQLite and
two independent secondary credentials. Neither test needs a running daemon.

#### Android Planning results

In **Inbox → Needs you**, check open Planning leads for
explicit deliveries. Open **Results** to inspect the current cycle and earlier
output. The latest recommendation comes first. Queue proposals open
the linked brief and require separate approval in Queue. **Request changes**
appends an unsent draft to the lead conversation. For unversioned files,
missing evidence or responses outside the bounded history, review on Desktop.

**Review acceptance** shows all current deliveries together because the
host completes a task revision. Confirming checks the evidence, queue, holds
and revision again. The device saves the request ID for an explicit retry of
that revision after refresh. Only the host advances the queue. Run
`node mobile/discovery.mjs --results` with the production bundle to test
both layouts, stale evidence, lost replies, draft restoration and Back.

On an open Planning lead, choose **More → Switch to Implementation** or use the
same action in **Results**. Confirming changes the existing task permanently,
even without a delivery. Stop and resume running agents to reload instructions.
Earlier deliveries stay in **Results** as read-only plan history. The phone opens
**Task settings** so you can check both automatic actions. Neither is enabled by
the switch. Run `node mobile/discovery.mjs --switch` for confirmation, conflicts,
lost replies, plan history and automation on both screen sizes.

#### Android New task

Choose **New task** in Tasks or select an exact version under **Menu → Published
workflows**. Each published entry and research follow-up keeps its own phone
draft. A withdrawn version stays pinned until you choose another workflow.
Use **Expand brief** for full-width writing. **Settings** opens the task type,
workflow, inputs and group. Check the lead, account and budget under **Agent**.
For Implementation, **Review** starts with the project Auto Review default and
Auto Merge PRs off. Switch either for this task or choose **Use project default**
to resume review inheritance. Switching to Planning turns off PR automation.
Returning to Implementation requires opting into merge again. An older host can
still launch with inherited review and manual merge. Update the host or reset
unsupported choices before starting.

**Review & start** checks the project, lead, files
and ordered reviewers. Only **Start task** submits the reviewed request. A changed
publisher requires fresh consent. The host rechecks project defaults and workflow
reader bindings after upload. A device API-key login uses the reviewed host
default. Explicit account choices still require a subscription. Before sending,
Android confirms that it saved the request ID and comparison hashes with the
draft in the encrypted registry. Opening an interrupted
draft looks up its receipt without sending anything. Retry an unchanged launch
with the same ID. For requests saved before the memory switch was introduced,
Android can only check the receipt. Those requests omitted `useMemories`, and
sending explicit Off would change the request. Inspect Tasks on the host
before choosing **Prepare separate
draft** for a missing receipt or **Set aside launch** for an incomplete one.
This keeps the brief and files and resets PR choices for the separate task. The original request may still complete.

In **Settings**, expand the lead agent to change **Use memories** for this
launch. The unfolded pane has the same switch. A fresh eligible lead starts
with memories on. Older drafts and unknown capabilities start off. A saved
opt-in that becomes unavailable blocks launch until corrected. The draft
stores the choice, while a fresh scoped preview supplies the key for review
and upload. Queue, reviewer and child preferences stay separate.

Run `node mobile/discovery.mjs --memories` for the cover and unfolded controls,
folding with the keyboard open, project changes, recreation and invalidation.
Use `--memories --baseline` with the base bundle for matched captures.

Run `node mobile/discovery.mjs --launch` after building the mobile app to exercise
the four PR settings combinations, task controls, research modes, withdrawn versions, reviewer and publisher changes,
lost replies and the visible Brief height with one file. Use the same base
bundle and `--baseline` procedure as the Queue editor to compare sizes.

#### Android General Chat

Open **General Chat** in the drawer or **Projects & hosts**, including on a host
with no projects. Choose **New chat** and type a first message. **Chat settings**
lists installed Chat agents, account and model choices, effort and host memories.
The first ready agent in the host list is selected initially. Back saves the
draft without starting a worker.

The phone saves the exact request and local file references under the pairing
and creation ID before uploading. The native `spawnStandalone` operation maps
only to a standalone Chat worker on `POST /sessions`. The initial message goes
in that request. Recovery checks the standalone receipt and session, even if
the file descriptors have expired. A missing receipt permits a deliberate
identical retry. If the original may still start, **Prepare separate draft**
keeps the text and requires selecting the files again. Edits made during a
successful upload remain available in the next **New chat**.

Run `node mobile/discovery.mjs --general` with the production build for a
project-free launch, attachment upload, offline recovery and follow-up. Add
`--baseline` with the base bundle for matching empty-list captures.

#### Paired launch contract for New task and General Chat

Use the authenticated operator connection and verify the selected host on
every request. Paths below are relative to `/api/v1`. Scoped agents receive
403 `TASK_LAUNCH_CONTROL` on the launch reads. Keep previews, uploads and
pending requests separate by host and project or standalone scope.

| Operation | Request | Result |
| --- | --- | --- |
| `getTaskLaunch` | `GET /projects/{projectId}/task-launch?worker=codex` | `defaults.worker` resolves the selected or project worker. Read `defaults.memories` alongside the existing `defaults.key`. |
| `getStandaloneLaunch` | `GET /standalone/launch` then `GET /standalone/launch?worker=codex` | `chatHarnesses`, selected `worker` and host-only `memories`. An omitted worker has no default and reports `unsupported`. |
| `spawnSession` | `POST /sessions` | Send the reviewed launch once, including the prompt and any inline attachments. |
| `getTaskReceipt` | `GET /projects/{projectId}/task-receipts/{clientRequestId}` | Project worker receipt. |
| `getStandaloneReceipt` | `GET /standalone/receipts/{clientRequestId}` | Receipt for a standalone top-level worker originally launched in Chat, even after an interface switch. Returns `projectId: ""`. No query parameters. |

Both previews list Chat drivers. Intersect `chatHarnesses` with
`getAgentReadiness`, use `getAgentModels` and `listAgentAccounts` where
supported, and recheck `ensureAgentReadiness` before launch. A missing project
returns 404 and an archived project returns 409 on preview. Neither falls back
to standalone. A missing memory field or an unimplemented route (404 or 501)
means the capability is unknown. Keep the draft and never infer consent.

##### Approval policy for one launch

Choose **Approval policy** under **Settings → Agent** in New task or under
**Chat settings** before the first General Chat message. **Project default**
uses the reviewed worker permissions. **Agent default** uses the standalone
Chat default. Desktop's local preferences stay on Desktop.

Read `listChatPermissionModes` at `GET /agents/chat/permission-modes?agents=codex`
for the selected harness. An omitted entry can mean readiness is pending.
The editor checks up to ten times, three seconds apart. A missing route on an
older host still allows the unchanged inherited request.

An override sends `approvalMode` on the original upload. Inheritance omits it.
A native-only harness needs explicit `default`. Codex Full access and a
bypass-only offer require an explicit choice. When the catalog advertises
`launchApprovalCheck`, include `expectedApprovalMode` to check the effective
policy after upload. The phone can receive the task receipt while project
Setup and provider startup run in the background. The queued opening stays
blocked if the provider cannot apply the reviewed policy at startup or first
dispatch. The session keeps this check across Retry start and reconnect until
the first successful dispatch. A confirmed replacement policy can unblock a
refused opening without sending it. No choice changes project defaults.

Run `--launch`, `--drafts`, `--general` and the workday journey. The paired
`TestAndroidLaunchPolicy` checks the first driver send and receipt replay.
`TestAndroidLaunchModelPolicy` checks a provider dropping Auto at startup.
`TestAndroidLaunchACP` covers an acknowledged mode change and withdrawal before
dispatch. `TestAndroidLaunchProviderSwitch` and `TestAndroidLaunchSlowSetup`
cover later Desktop switches and Setup outliving the phone connection.
`TestAndroidLaunchRetry` and `TestAndroidLaunchReconnect` exercise recovery
with a pending opening in SQLite, including a failed provider switch.
`TestACPDriverResumeStartsFreshOnlyForMissingSessionWhenAllowed` verifies
that a missing transcript can be replaced without allowing an unconfirmed
fallback on the new provider session.

##### Direct Implementation review and merge

On the paired device connection, `getTaskLaunch` advertises support with
`automation`, an array of choices for the selected worker. Keep
`defaults.autoReview` as the project value. Match one entry by both fields.

| Choice | `autoReview` | `autoMerge` |
| --- | --- | --- |
| Inherit review | Omit | `false` initially, `true` only with explicit consent |
| Override for this task | `true` or `false`, even when equal to the default | Same independent opt-in |

For a direct project Implementation root, preview the selected published
workflow (default `ao.implementation@1`) with `review.worker` and the effective
`review.autoReview`. Send the merge choice in `launch.autoMerge`, with
`queued: false`, `draft: false`, the task type, file count and prompt presence.
Use the project reviewers for this worker. Check readiness for active reviewers
and the worker. For an active panel confirm the reviewed roster and GitHub
publisher. Discard consent and preview again if the selection changes.

Send the entry's `key` as `expectedLaunchKey` on `POST /sessions`, along with
the same choices, project, worker harness, workflow ref and preview
`workflowReaderKey`. Only an active panel takes `workflowPanelKey` and
`workflowPublisher`, both required together. Keep these fields and the creation
ID through attachment upload. The daemon checks the project defaults even for
overrides and persists both policies before starting the worker. After a lost
reply reconcile the receipt first. Read `session.autoReviewEnabled` and
`GET /sessions/{sessionId}/auto-merge` to confirm. Never issue follow-up writes.

If `automation` or the matching key is missing, keep an explicit override in
the draft and require a host update. Never substitute `defaults.key` for an
override. That legacy key remains valid for existing inherited launches.
Choice keys also protect against a downgrade after preview because hosts
that only understand the defaults key reject them. Refresh and review again
on `TASK_CHANGED` or `WORKFLOW_PANEL_CHANGED`. The session `review` object
belongs to PR Review tasks. Leave Planning, General Chat, child, delegated
and queue launches on their existing contracts.

##### Memory and receipt checks

The memory status is `available`, `unconfigured` (no folder), `unavailable`
(settings, folder or index could not be read or validated) or `unsupported`
(including Claude Code). A configured project override takes precedence even
when inaccessible. Otherwise the host folder applies. Only `available` gives
a review key and an eligible fresh draft can default on. Display `source`
(`project` or `host`) when present. Send explicit `useMemories` and, when
true, copy `memories.key` to `expectedMemoryKey`. This optional guard covers
the daemon instance, scope, worker and resolved folder. Index contents are
read at launch. The separate project `expectedLaunchKey` still covers worker
and reviewer defaults. Refresh and review on 409 `MEMORIES_CHANGED`,
`MEMORIES_UNAVAILABLE` or `TASK_CHANGED`. A 400 `MEMORIES_UNSUPPORTED`,
`MEMORY_DIRECTORY_REQUIRED`, `MEMORY_INDEX_INVALID`, `MEMORY_PROMPT_TRANSPORT`
or `INVALID_MEMORY_CHOICE` requires correcting the choice or host setup.
Omission retains the existing spawn defaults, including task-agent inheritance.
Queue dispatch, forks and CLI preset launches ignore saved opt-ins for Claude
Code, which uses its own memories. Both `ao spawn` and `ao task-agent create`
apply `--use-memories` after the preset, so an explicit Claude Code opt-in
still fails with `MEMORIES_UNSUPPORTED`.

For General Chat use `kind: "worker"`, explicit `mode: "chat"`, a harness and
the first message. Omit `projectId`, project keys and parent IDs.
`__standalone__` is a display identifier. Never send a second opening turn.
Save a fresh URL-safe `clientRequestId` and the exact request before upload.
The ID is unique across creations on that daemon. After response loss, read
the appropriate receipt and verify its scope, ID and returned session before
opening. A 200 with empty `sessionId` means no matching row in this scope.
The upload may still be in flight. A 409 `CLIENT_REQUEST_INCOMPLETE` means
the row exists without a committed launch. Check again or inspect the host.
A committed receipt returns the session ID. Retrying the identical body
replays the committed result even after settings change. Reusing that ID with
different settings, account, scope, prompt or files returns 409
`CLIENT_REQUEST_CONFLICT`. Never infer success from a list or title.

#### Android chat

Open Chat from a task, agent or existing project orchestrator, or choose
General Chat in **Menu**. Select settled response text and tap **Quote** to attach a
structured excerpt. Use **+** to pick files and open the summary above the field
to review or remove files and quotes. For longer drafts choose **More → Expand
reply**. Enter inserts a newline. Ctrl+Enter or Command+Enter submits an ordinary
message, which can queue behind a running turn. While offline you can keep
editing. Reconnecting never submits a draft.

**More → Model & effort** reads the active conversation’s live choices.
The paired GET and PATCH use `conversation/model-effort`. Older hosts can
still send messages. Never fall back to PATCH `conversation/settings` for a
partial edit because it replaces omitted fields. The daemon checks the
reviewed revision under the controller’s settings lock and applies only
supported selections. A provider-owned model may rebuild its effort menu,
so apply that model first and review the new effort choices. The current
reply keeps its settings. The next dispatch can be a message already in
the queue. Reconnecting only reads the current selections.

Use `--chat` for model changes, fold, draft selection and unconfirmed
delivery, and `--team` for independent lead and child choices. The
`TestAndroidModelEffort`, `TestAndroidProviderModelEffort` and
`TestAndroidPlanModelEffort` tests check provider dispatch without a live
account.

**More → Approval policy** shows the confirmed policy for the selected
conversation. Codex changes take effect on the next dispatch, including an
already queued reply. ACP agents must be idle so a reconnect cannot replay a
pending request under a new policy. Provider selectors change the session
immediately. Claude needs a mapped selector to reset its permissions to
Default. Reviewers have fixed permissions.
Pending one-off decisions stay on their own cards.

Android reads `conversation/config-options?approvalPolicy=true`. The guarded
response includes a revision and only mapped permission choices. Kotlin
rechecks the offer before sending one PATCH to `conversation/config-options/mode`
or `conversation/settings`. Both require `approvalRevision` for this flow.
Under the dispatch and settings locks the daemon checks the current recipient,
model, settings and provider options. The client reads back the result even
when an acknowledgement was lost. Older hosts without a scoped response
remain read-only for this action.

**Remember for this project** uses the confirmed live mode. The scoped
catalog includes the project name, raw defaults and a separate revision for
eligible paired operators. Save and Forget each require confirmation. They
clear both role overrides and leave existing conversations and queue items
on their own policies. Codex Full access is saved as Bypass permissions.
General Chat, provider Plan and unmapped modes have no project action.

Kotlin rechecks the catalog, sends the session and both revisions in
`X-AO-Project-Policy` on the focused PATCH or DELETE and discards the returned
project. The daemon checks the conversation under its settings lock and the
project revision in the SQLite transaction. Read back the catalog after
any outcome before another attempt. Desktop can still use the original
project operation without this header.

Use `--chat` and `--launch` for the footer, warning and inheritance checks.
For comparison captures of the previous app use `--chat --baseline --project-policy`.
`TestAndroidProjectPolicy` checks the paired first dispatch and
`TestRememberProjectPermissionsPinsExistingSessions` checks durable pins.

After a failed provider update the daemon restores and verifies the prior
selection. If that fails, confirm the provider permission in Desktop before
sending more work. A change to the stored policy emits a conversation update.
Desktop sends `preserveApprovalMode` on unrelated edits so even a delayed
snapshot cannot undo the new choice.

Use `--chat`, `--team` and `--general` for the browser journeys. With the
debug APK and `AO_ANDROID_FIXTURE` prepared as for pairing, run
`bash android/emulator-smoke.sh policy` for the focused WebView test. The
pairing suite also checks the selection through the second authenticated device.

While messages wait above the reply field, tap the count for the full queue.
**Steer** promotes the first queued reply into the running turn. For a later
reply, **Steer through message N** shows the recipient and the whole prefix
for confirmation, including any earlier messages from Desktop. An older
host without checked promotion can still display queued messages. Unconfirmed
guidance is never retried automatically. **Check guidance receipt** only
looks up an outstanding direct steer from an earlier phone version. If the
host has no receipt, choose **Start separate reply** and edit the draft to
send a new message. The old receipt stays available in **More**. A native
image without text stays queued for normal delivery when sent on its own.

**More → Interrupt** asks before stopping the turn and cancelling messages
queued behind it, including those from other devices. Agent questions use a separate
answer draft. **Review answer** shows the selected responses before **Send answer**.
If an interrupt is unconfirmed, **Retry interrupt** rechecks the active turn
before submitting. A missing acknowledgement never triggers a background retry.
Earlier phone drafts saved without a conversation ID are available to copy
within the same task instance. Reattach files manually.

Use `--steps` for matched activity groups and Thinking. It checks initially
folded commands and results, partial output, live revisions, history prepend,
Back, rotation and the pinned collapse target. Use `--screens` for completed
Chat and `--changes` for the companion pane. Memory labels use a single
session memory context read when tools are present. If unavailable, the
ordinary tool row remains. Opening output only shows retained activity data.

Use `--feedback` for completed Chat with a synthetic review steer, failing checks
and a damaged message. It checks link destinations, folded logs, refresh position
and large text on both phone widths. Set `AO_CAPTURE` for screenshots and add
`--baseline` with the base bundle in `mobile/.cache/base` for matching views.

Use `--queued` with the production browser fixture for matched queue, review,
fold and delivery checks. The production browser check with `--chat` uses synthetic messages, simulated
live revisions, 64 expanded steps, a wide table, file selections and an isolated
preview. The `--navigation` and `--team` journeys measure the visible conversation
after clipping and hit-test the edges. Use `--baseline` with those journeys and
a base build in `mobile/.cache/base` for matching screenshots. The Android JVM
transport test exercises the authenticated chat routes against the Go fixture.
The two-client handler test substitutes the provider and its receipt store.

#### Android Changes

Open **Changes** on an implementation task. The comparison selector switches
between the workspace and tracked PRs and shows the stack in merge order.
Use the adjacent information button for revisions, merge status and the
provider link. **Files**, **Checks** and **Reviews** stay visible for a PR.
Checks on a closed or merged PR show the last observed snapshot.

On a phone, **Files** starts with a searchable list. Open a file to inspect
its patch and use Back to return to the list. An unfolded window can show
the list and patch together. Search matches both sides of renames. Lists
and patches page locally within the host response limits. Toggle **Wrap
lines** for long lines. **Full screen** uses the same reading anchor. **Beside chat** replaces the task list on wide
windows. Select text in a patch to quote it, or quote the visible page.
Review the resulting lead draft in Chat before sending it.

**Refresh** checks the host. Loading a different revision takes a separate
tap. The phone checkpoints identifiers, offsets and drafts, then asks the
host for the pinned comparison again after recreation. If a revision is
unreachable, load the newer comparison. Provider actions stay on Desktop.

Run `node mobile/discovery.mjs --changes` against the production build for
the isolated fold, review, stale revision and quote scenarios. The JVM
transport test also checks the snapshot pins with the Go secondary fixture.

#### Android files

The production browser check with `--files` uses only synthetic picker and
paired-port replies. It checks version selection, reading anchors, Back,
folds, large text and keyboard focus across Chat, launch and queue drafts.
The secondary fixture sends scratch bytes to the real staging controller and
checks a versioned download, bad fingerprint and pruned version. The emulator
also exercises the picker contract, one disposable MediaStore URI and the
isolated PNG/PDF renderer.

Run `node mobile/discovery.mjs --downloads` for the Results download controls,
progress, confirmation and Retry at both phone sizes. The browser supplies
synthetic replies. For real provider verification run
`bash android/emulator-smoke.sh downloads android/gradlew -p android assembleFixture assembleFixtureAndroidTest`.
It uses a fresh offline API 35 AVD, checks Save intent types, cancels, rotates,
checks that another writer’s bytes survive both a complete and an interrupted
transfer, retries with a rename and compares Android Downloads byte for byte.
See `mobile/src/Download.tsx` and the pinned Retry example in `files.test.tsx`
when adding an entry point.

The `--files` journey continues a long Markdown file after an interruption.
Run `AO_TEXT_READER=1 bash android/emulator-smoke.sh media android/gradlew -p android assembleFixture assembleFixtureAndroidTest`
for the paired reader at cover and unfolded sizes. Use the capture directory
and optional baseline APK described below for matching dark and enlarged
light views. Each open should fetch the original just once. Subsequent
`previewText` reads address that snapshot by ID and byte offset. Planning
rechecks all sections of pinned text and returned responses before submission.

The `--files` journey also checks ZIP navigation, pagination, focus, member
readers, downloads and archive version changes at cover and unfolded sizes.
Use `--files --originals-base` with a comparison bundle in
`mobile/.cache/base` and set `AO_CAPTURE` for matching archive screenshots.
The downloads AVD saves a complete ZIP and six individual entries from
one transfer, including two different files named Site.txt, a 38-page PDF,
a 2,001-page PDF above the renderer limit, an opaque file and an empty file.
It reads each result back from Downloads. The
`--saved` journey returns from a ZIP member to its queue attachment. Run
`ZipArchiveTest` for generated valid and malformed archives and
`AndroidTransportTest` with the secondary fixture for a real queue upload,
download and member read. The adaptive AVD reads a ZIP from a Chat link,
opens a nested PNG and Markdown, checks the HTML restriction and uses Android
Back. The fixture expects one download for the whole archive.

Run `node mobile/discovery.mjs --chat-images` for ordered prompt files,
lazy thumbnails, original downloads and explicit large opens. Use
`--originals-base` with `--chat-images` or `--saved` to capture the same
screens from a baseline bundle in `mobile/.cache/base`. The downloads
AVD also compares the saved prompt document and large image in Downloads.
For session and reviewer mobile pages, request `promptFiles=true`. Use only
a projected token with its sequence and owner. The session
`conversation/attachment` route rechecks the current message or steer,
including the review ID for a reviewer image. The `conversation/image`
route remains raster-only. Never turn a display label into a read.

Build `assembleFixture` and
`assembleFixtureAndroidTest`, then run `bash android/emulator-smoke.sh media`
for the paired reader on a disposable API 35 emulator. Set `AO_CAPTURE` to
an existing absolute directory for synthetic viewer captures, shell process
PSS samples and download counts. Set `AO_MEDIA_BASE_APK` to the absolute path
of a pre-change fixture APK for matching size-error captures. The sample
files contain a 36 MP PNG, a 38-page PDF and a mixed ZIP one byte below
50 MiB. The test opens a second PDF just below 16 MiB.

Run `node mobile/discovery.mjs --html` for task-file focus return, cancellation,
unsupported viewers and expiry on cover and inner displays. Use
`--html-routes` for Chat links, turn files, delivery history, Team outputs,
work-item briefs and restored versions. The `--run` fixture checks that opening evidence leaves
a pending decision and draft untouched. The adaptive AVD suite switches from
v2 to v1 in Chat, taps the saved counter across companion and full width,
folds back to the draft and opens a 400,000-sample HTML report from Results.
It checks that blocked resources stay inaccessible, taps the chart, rotates, scrolls,
returns with both Back controls, types in task search and terminates the document
renderer. Repeated opens must use distinct origins in one report profile.
A fresh fixture process verifies cold-start cleanup of the previous profile.
The fixture captures only the synthetic report layer.

The adaptive HTML suite also opens illustrated reports at 4 MiB and 16 MiB
plus and minus one byte, 20.8 MiB and 50 MiB minus one byte. The last
script shows a versioned marker only after the embedded charts decode.

To reuse the Android binary transport, resolve the exact identity and size
on the paired host, request the pinned raw endpoint through `Daemon` and
check its status and endpoint-specific headers. Pass a fresh `scratch`
descriptor, response source, `Work`, exact byte count and expected SHA-256
to `verifyDownload`. It checks cancellation, EOF and the digest as it streams.
Only byte counts are eligible for progress replies. Keep format limits at
the reader. Rewind the same descriptor for validation and reading, recheck
ownership before handoff and close it on every failure or when its reader
is released. Never reuse a prior pairing’s descriptor.

The HTML route checks use the same saved v1 and current v2 markers as
`frontend/scripts/artifact-html-fixture.mjs`. Only the isolated page can
advance its counter. The shell tests inspect paired requests and never
execute a document.

| Open from | Expected identity and result | Check |
| --- | --- | --- |
| Plain or Markdown Chat link, turn file, work-item brief, Team output, task file | Current revision of the linked or reporting session | `--html-routes`, `--html` |
| Saved presentation, child render, current or previous Planning delivery | Exact delivered owner, artifact ID, v1 and digest even with v2 available | `--html-routes` |
| Workflow decision with a v2 delivery and v3 current | v2, no decision or draft change | `--run` |
| Chat picker, fold, expand, Back, then Results | “Bridge checks underway” counter survives resizing, draft returns, “North bridge open” is interactive | `HtmlViewerTest` |
| Reload, reconnect or change host with identical path | Recheck the pin, reject stale replies and replacement sessions | `--html-routes`, `files.test.tsx`, `HtmlArtifactRoutes.test.tsx` |
| Missing, invalid, mismatched or unsupported revision | No markup, substitute revision or external navigation | `--html`, `files.test.tsx`, `HtmlArtifactTest`, `HtmlArtifactRoutes.test.tsx` |

Use `FileComposer` with a stable draft scope and `useEvidence` with the
originating host handle. A saved HTML result carries its artifact ID, version,
byte count and fingerprint separately from the canonical link. Keep approvals outside the
reader. Do not infer complete review from displaying a preview. Staging has
no remote undo or receipt lookup. Removing a file drops its message reference.
After an interrupted upload the host may retain unreferenced bytes.

##### Saved queue attachments

On Android, tap **Saved on host** in the brief, editor or approval review.
**Reading controls** opens zoom and Markdown source controls. Back returns
to the file row. Preview does not upload files or authorize work. After a
connection change, explicitly recheck the pinned file. Run the production
browser journey with `node mobile/discovery.mjs --saved` for the three entry
points, draft recovery and a concurrent edit.

Use `downloadWorkQueueAttachment` on the same verified host as
`getWorkQueueItem`. The read needs no lead, staging or approval.

```http
GET /api/v1/projects/{projectId}/work-queue/items/{itemId}/attachment?createdAt={createdAt}&revision={revision}&attachmentId={attachmentId}
```

Use the project and item IDs from the full item. URL-encode each query
value once. Preserve the exact RFC 3339 `createdAt` string including fractional
seconds, the positive **item** revision and the selected attachment’s opaque
`path` as `attachmentId`. Send each once. The only optional field is the
boolean query parameter `original`. Send no body.
The path is a saved identifier that binds bytes, name and normalized MIME
type. It cannot be used as a filesystem location or as a byte fingerprint.
Draft, pending, admitted and historical items use the same read as long as
the current item still references the file and the queue store retains it.

A 200 response contains one complete `application/octet-stream` body of
1 to 52,428,800 bytes (50 MiB). Above 16 MiB, previews require supported
UTF-8 text, media or ZIP files. For original downloads above that threshold,
Android adds `original=true` to the same reviewed request so files without
a preview can also be saved. The daemon verifies the saved identity and
rechecks membership and revision before sending the snapshot. It sets
`Content-Disposition: attachment`, `X-Content-Type-Options: nosniff`,
`Cache-Control: no-store` and a sandboxed content security policy.
Require `Content-Length` to match the descriptor’s `bytes` and a strong
`ETag` containing the quoted 64-character lowercase hex SHA-256 of the
raw body, as for an artifact version. Verify both against the actual download
before preview. Discard cancelled, incomplete or mismatched responses and
responses whose pairing or reviewed selection has changed.

| Status | Handling |
| --- | --- |
| 400 | `INVALID_ATTACHMENT_REVIEW` for invalid inputs or `WORK_QUEUE_ATTACHMENT_TOO_LARGE` above the host file limit or outside preview limits without `original=true`. |
| 401 / 403 | Keep the normal secondary authentication and origin checks. |
| 404 | Project, item, reference or stored bytes unavailable. Never search by name or try another owner. |
| 409 | `WORK_QUEUE_CHANGED` for a different creation time or revision, even if the file survived an edit. `WORK_QUEUE_ATTACHMENT_CHANGED` for a failed size or identity check. Refresh the item and require an explicit new selection. |
| 500 / 503 | The host could not complete the read. Discard the response. |

This operation is additive. Older hosts can return 404 or 501 for the
route. Show the preview as unavailable and keep the existing item readable.
Never fall back to a workspace, session attachment or unversioned download.
Queue list and detail payloads remain unchanged.

#### Adding an Android destination

Register implemented screens in the typed Shell screen map in
`mobile/src/ProjectHome.tsx`. Use `nav.open(taskRoute(session, target, agent))`
inside the owning workspace and the shared `Destination` renderer. A queue
item link carries its item ID and revision. Preserve specific message, run,
step and version references when their views are unavailable.
Use the native handle for the outer `Workspace`, the stable project ID for the
route stack and the task **instance** plus agent, form and revision as applicable
for `useView`, `DraftField` and `ReadingPane`. Mark message or file rows with
stable `data-anchor` IDs. Keep confirmations local to the open sheet. A render,
restored route or layout event must never trigger a host action or mark content read.

Use one `ScreenHeader` from `mobile/src/Header.tsx` on the active screen.
Pass the title, short state, optional search and primary action. Use `Views`
for available routes and `HeaderOptions` for filters or secondary actions
(`more`). Keep their predicates, live data and confirmations in the owning
screen. The controls render into `Frame` through portals. The background list
retains its reader and subscriptions while `HeaderScope` suppresses its controls.
The `drawer` and `options` panels of `Sheet` use the title as a dialog name
and share the first row with Close. Put the switcher, selection or first
command at the start of `.panel-list`. Use a regular `Sheet` for a blocking
editor with its own heading and Close.

Keep the standard header at 54 px. A detail uses the whole safe region until
the user chooses **More → Show list** where both panes fit. Exercise the
cover, inner, keyboard and separating hinge cases with
`node mobile/discovery.mjs --navigation` after a production build. Run
`node mobile/discovery.mjs --menus` for first-row sizing, tab order,
dismissal and focus return across root, task and nested menus.
Use `AO_CAPTURE` for screenshots and `--baseline` with the base bundle for
the comparison.

#### Phone pairing and two-device check

Use an isolated Linux user and scratch AO data with an existing authenticated
secondary endpoint. Keep the primary local. Use a disposable Windows Desktop
profile and test phone. Do not photograph the prompt or capture logs containing
codes, headers or response bodies.

1. Confirm the **secondary** port with `ao remote-host status` on Linux.
   Pair Desktop normally with its own fresh code. Check `ao remote-host devices`.
2. Obtain a **different** code using `ao remote-host pair`. On Android enter a
   label and a reachable origin such as `https://lab.example.invalid` (replace
   with the real TLS endpoint) or `http://192.168.1.42:3011` on a trusted LAN.
   A VPN name or IP also works. A Windows SSH forward on 127.0.0.1 belongs to
   Windows. Use a separate forward ending on the phone for a loopback-only host.
   Avoid a public bind. See [permissions and HTTP trust](security.md#android-connections).
3. Confirm the displayed origin. Continue and type or paste the eight
   case-sensitive letters and digits within ten minutes. Verify separate
   Windows and Android records. Close Desktop, keep the route up and reopen AO
   on the phone. Expect **Verified**. Disconnect the route and reconnect to
   check offline recovery. Reconnect uses the saved device, never the code.
4. Try a replacement daemon at the saved address. Expect identity refusal.
   Restore the original route. On Linux run `ao remote-host devices revoke ID`
   with only the disposable Android ID. Check that reconnect reports revocation
   while Desktop can still connect. Forget the last host locally and verify
   the pairing form returns.
5. On cover and expanded windows try large text, keyboard Tab/Enter, TalkBack,
   Android Back, folding and rotation while editing. Check name, address,
   cursor, scroll and the active host survive. A closed code prompt requires
   fresh input. Check that Back cancels confirmation before leaving settings.

#### Find N6 handoff check

Run on physical hardware with the isolated pairing above before revocation.
Record OS and WebView versions, display, keyboard, network and pass/fail
without identifiable data. Repeat compact steps on an ordinary phone.

1. With Windows Desktop closed, test LAN permission refusal and grant where
   offered. Check VPN or local routing after locking the phone and suspending
   Wi-Fi. Confirm stale data is labelled and unlock refreshes once.
2. Switch projects, start a published task, send a scratch file and answer a
   question. Compare an older draft, open Chat beside it, select text and fold
   mid-reply. Pause at a partially open hinge and check both orientations.
   Unfold and rotate with the actual IME up. Try split screen or an external
   monitor if available. Note which posture and display modes were possible.
   Check the hinge, caret, scroll anchor, adjacent pane and Back to the same
   version. Check the quoted diff identifies its revision.
3. Try dark and light, large text, reduced motion and one-handed reach with
   the shortest landscape keyboard space. With TalkBack and Tab, check names,
   focus order, dialog return, visible focus and 48 dp action targets.
4. Move a draft across lanes, approve it separately, verify prerequisites
   and compare pausing a lane with stopping admission. Accept a Planning
   result and check its dependent starts once. Reopen Windows Desktop and
   compare state. Answer a second request there while the phone sleeps.
   Resume and confirm the count clears without a replay or lost draft.
5. Repeat with the phone offline during a send, then switch between two test
   hosts with matching task IDs. Verify one delivery and isolated local drafts.
   Check OEM battery restrictions after a longer suspend. Cut Wi-Fi while
   typing and confirm the draft and selection survive process recreation.
6. On a disposable profile, follow the [candidate rehearsal](android-release.md#physical-upgrade-rehearsal).
   Record physical outcomes separately from Chromium, emulator instrumentation
   and authenticated secondary API results. Mark unavailable checks unverified.

### Backend race tests

For complete suites, the five large packages use the [sharded runner](../.github/scripts/go-test-parallel.sh)
to avoid long serial runs and package-wide timeouts. SQLite-backed tests share a
process-wide goose lock; separate test processes can make progress independently.

From `backend`, on Linux with Bash 4+ and GNU tools:

```sh
# Retain race detection for our code and omit it for generated SQLite/libc.
export GOFLAGS='-gcflags=modernc.org/...=-race=false'
../.github/scripts/go-test-parallel.sh 4 \
  ./internal/storage/sqlite ./internal/service/chat \
  ./internal/session_manager ./internal/storage/sqlite/store ./internal/service/workflow
```

Pass only the affected packages from that list when the change does not require
all five. The runner compiles race-enabled binaries and executes every listed
top-level test with up to four processes running at once. SQLite migration tests
run in eight groups to keep each group within its ten-minute deadline. The runner
does not reuse cached test results.
Run other affected packages normally, for example:

```sh
go test -race -count=1 -timeout=10m \
  ./internal/service/coordination ./internal/service/report ./internal/daemon
```

For a complete Linux race run, the following loop replaces the five-package
command above. CI runs these groups on separate runners. Each runner checks
the partition against `go list ./...`. The controller group runs the cost guard
alone because of its 100 ms database admission limit.

```sh
export GOFLAGS='-gcflags=modernc.org/...=-race=false' skip_global_compinit=1
for group in storage sessions controllers workflow services remaining; do
  node ../.github/scripts/go-tests.mjs "$group" || exit 1
done
```

The required `Backend` check also waits for formatting, build, vet, CI tool tests
and the controlled daemon restart test with a scratch binary. Both required checks
fail if a dependency fails, is cancelled or is skipped.

Install `zsh` and `fish` for shell tests and set `skip_global_compinit=1`.
Tests may need subprocess execution and ephemeral loopback listeners.
Check Windows behavior on Windows.

## Artifact delivery verification

Use the [agent-facing artifact contract](../backend/internal/skillassets/using-ao/commands/artifact.md#choose-the-result)
and [render limits](../backend/internal/skillassets/using-ao/commands/render.md#limits-and-resources)
as the examples' source of truth. Test with synthetic files and disposable
sessions, never real task inventory. The retained desktop smoke runner supplies
independent authenticated HTTP fixtures and scratch client state; it launches no
agent or production daemon and asserts Electron sandboxing.

In a separate checkout with its own `npm ci`, package once, then run scenarios
**sequentially** so desktop focus tests do not compete:

```sh
npm --prefix frontend run thin:package
AO_THIN_SMOKE_ARTIFACT_PRESENTATIONS_ONLY=1 npm --prefix frontend run thin:smoke
AO_THIN_SMOKE_ARTIFACT_PRESENTATIONS_ONLY=1 AO_THIN_SMOKE_ARTIFACT_FALLBACKS=1 npm --prefix frontend run thin:smoke
AO_THIN_SMOKE_ARTIFACT_PRESENTATIONS_ONLY=1 AO_THIN_SMOKE_EXPLICIT_ARTIFACTS=1 npm --prefix frontend run thin:smoke
AO_THIN_SMOKE_ARTIFACT_PRESENTATIONS_ONLY=1 AO_THIN_SMOKE_RESULT_HIERARCHY=1 npm --prefix frontend run thin:smoke
AO_THIN_SMOKE_RENDER_SOURCE_BYTES=1782579 npm --prefix frontend run thin:smoke
AO_THIN_SMOKE_RENDER_SOURCE_BYTES=5242879 npm --prefix frontend run thin:smoke
```

These cover labelled links, compact prose/tables, deduplication, archived-owner
pages, bounded/fullscreen state, retained registration, large evidence sets,
conversation/proposal results and pruned versions. The large pages are exactly
1,782,579 and 5,242,879 UTF-8 bytes. Fixture retention responses test the desktop
contract; backend tests must separately prove persistence/no-turn behavior.
Captures and recordings are written to the runner's printed evidence directory;
retain selected evidence with a concise report rather than registering every
supporting file. Record exact failures and platform gaps. A successful build,
fixture or visible artifact alone does not establish complete validation or task
completion.

## Task group desktop fixture

In an isolated checkout with its own `npm ci`, run
`npm --prefix frontend run thin:package` followed by
`AO_THIN_SMOKE_TASK_GROUPS_ONLY=1 npm --prefix frontend run thin:smoke`.
The sandboxed fixture uses synthetic HTTP data for the inspector, task menu,
related composer, group creation and queue editor. For matching base captures,
copy the smoke runner and `task-groups-fixture.mjs` to the base checkout and add
`AO_THIN_SMOKE_TASK_GROUPS_BASELINE=1`. Set `AO_THIN_SMOKE_EVIDENCE_DIR` to
choose where to save screenshots and video.

For sidebar and board navigation use
`AO_THIN_SMOKE_GROUP_NAVIGATION=1 npm --prefix frontend run thin:smoke`
in the same isolated setup. It checks the 220 px sidebar, keyboard disclosure,
group filtering, Back and composer preselection. It also checks that switching
from a lane scrolled down 600 px to an empty group and back restores the lane
position. Use the same baseline and evidence flags above for matching captures.

## Memory management fixture

In a separate checkout with its own `npm ci`, run `npm --prefix frontend run
thin:package`, then `AO_THIN_SMOKE_MEMORY_MANAGER_ONLY=1 npm --prefix frontend run
thin:smoke`. The authenticated fixture checks host and project collections,
explicit save, Markdown preview, unsaved file-switch protection, creation,
deletion and manual sync. It uses synthetic memories and scratch desktop state,
asserts Electron sandboxing, and prints the screenshot directory. Backend tests
in `internal/service/memories` separately exercise temporary local Git remotes,
automatic push/pull, scope resolution and stale-write refusal.

## Bulk archive performance fixture

In a separate checkout with its own `npm ci`, package the desktop, then run:

```sh
npm --prefix frontend run thin:package
AO_THIN_SMOKE_BULK_ARCHIVE_ONLY=1 npm --prefix frontend run thin:smoke
```

The fixture uses 25 synthetic completed tasks, authenticated loopback HTTP/SSE,
14 ms archive responses and 750 ms session-list reads. It records first-to-last
archive response time, time through final reconciliation, session-list request
counts, screenshots and video in the printed evidence directory. No production
daemon, storage, agents or worktrees are used. For a base-revision comparison,
copy only the fixture/runner scripts to the baseline checkout and also set
`AO_THIN_SMOKE_BULK_ARCHIVE_BASELINE=1`; the same scenario then records the old
request counts without enforcing the new bound. These are controlled client
measurements, not a production-daemon performance benchmark.

## Generated contracts

Run the npm commands in this section from the repository root.

The daemon API is code-first. Edit `backend/internal/httpd/controllers/dto.go` and the operation registry in `backend/internal/httpd/apispec/specgen/build.go`, including schema registration, then run:

```sh
npm run api
```

Commit both `backend/internal/httpd/apispec/openapi.yaml` and `frontend/src/api/schema.ts`. From `backend`, run `go test ./internal/httpd/apispec/...` and focused tests for the changed routes.

Edit SQLite queries or add a migration, then run `npm run sqlc`; never hand-edit `backend/internal/storage/sqlite/gen`. Create migrations with `npm run migration:create -- <snake_case_name>`. SQLite initializes from the baseline and applies tracked migrations in order. Unsupported schema versions are rejected. Keep the baseline immutable.

Use feature branches, conventional commits, and the repository PR template. Never deploy or publish release artifacts as a test.

## Tooling troubleshooting

- **Linked-worktree Git permissions:** the checkout can be writable while shared
  Git metadata is outside the sandbox. If branch creation, fetch or commit fails
  there, request scoped permission for that Git operation. Do not relocate the
  checkout or change shared repository configuration. Check `git status --short`,
  `git branch --show-current` and `git rev-parse HEAD` after a checkout, including
  a failed one.
- **Read-only Go build cache:** set a writable scratch cache for the current shell,
  for example `export GOCACHE="$(mktemp -d /tmp/ao-go-cache.XXXXXX)"`, and reuse it
  for subsequent checks. This does not grant module-cache writes or network access.
- **Missing npm or generator downloads:** a runtime-bundled `node` does not imply
  a development installation with npm. Check `command -v node npm go` first.
  For migration creation alone, `node scripts/create-migration.mjs <name>` runs
  the same repository generator from the root. For sqlc, the pinned command is in
  root `package.json`; run it from `backend` if invoking it directly. Request
  scoped access if module downloads are blocked. `GOPROXY=off` is not a reliable
  fallback for a versioned `go run`, even after an earlier successful generation.
  API TypeScript generation still requires the npm development dependencies.
- **Loopback test listeners:** `socket: operation not permitted` from `httptest`
  or preview-port selection means the test could not open its local listener.
  Request permission for that test command; do not change the daemon listener,
  disable security controls or use production state to make the test pass.
- **GitHub CLI repository and PR updates:** copy the repository identity from
  `git remote -v` and verify it with `gh repo view OWNER/REPO --json nameWithOwner`.
  If `gh pr edit` fails on the deprecated `projectCards` field, use the REST
  endpoint with the same prepared description: write a JSON file containing
  `{"body":"..."}` with a JSON encoder, then run
  `gh api --method PATCH repos/OWNER/REPO/pulls/NUMBER --input /tmp/pr-update.json`.
  Read the published body back and verify it. This fallback does not grant
  publishing authority or justify changing remotes.

Record other failures with their exact command and error. A subprocess launch
failure or file-mode assertion alone does not establish an environment defect;
keep it as an unresolved validation limitation until its cause is established.

## Emoji aliases

Chat rendering uses `gemoji`. After updating that dependency, run `npm run emoji:generate`
to regenerate the daemon search alias table, and commit it with the lockfile.
The shared chat-find fixtures verify that search offsets match rendered prose.

## App artwork

Desktop and mobile share the flat Key Crew SVG in `frontend/assets/ao-logo.svg`. Edit that file and regenerate the desktop, Android launcher, renderer, QR and monochrome tray images from the repository root. Only regeneration needs Sharp.

```sh
npm install --no-save --ignore-scripts sharp@0.35.5
node scripts/generate-brand-assets.mjs
```

Commit the generated images with the SVG, including both Android layers in
`android/app/src/main/res/drawable-xxxhdpi`. Gradle reads these directly.
The adaptive icon in `mipmap-anydpi/ic_launcher.xml` uses the opaque navy
`launcher_background` for both normal and round icons. The generator removes
the SVG tile for the colour layer and uses the tray silhouette for themed
icons. On the 108 dp canvas the keys span about 50 dp, with the rounded
corners inside the [66 dp safe circle](https://developer.android.com/develop/ui/compose/system/icon_design_adaptive).
Keep the desktop export's transparent margin out of these layers.

The adaptive emulator suite renders the installed launcher icon and checks
the edges, key colours, eyes, prompt and themed cutouts. The upgrade suite
checks the signed APK's manifest and compiled layer references. For a visual
check, pin AO Debug before updating with `adb install -r`, then compare the
same shortcut, app drawer, cold start and Recents after the update.

When packaging on macOS, Forge uses `iconutil` and Xcode’s `actool` to compile the flat ICNS artwork into the AppIcon catalog for the app and its launcher. The compiled catalog stays out of source control.

## Prompt and guide verification

Orchestrator keeps role, authority, saved workflow/review policy and current
session paths in the standing prompt. Operational recipes live in focused
`backend/internal/skillassets/using-ao/guides/*.md` files. `ao guide [topic]`
serves those embedded bytes through the daemon; installation uses the same assets
for the absolute file fallback. A guide explains procedure and never grants
publishing, review or merge authority.

When adding instructions, put safety/authority decisions inline and longer
procedures in the relevant guide. Do not add a requirement to read all topics at
startup. Project rules and task text remain supplied separately and unabridged.
The catalog has a title, reading trigger and SHA-256 content revision per topic.

Run `go test ./internal/session_manager -run TestAssembledPromptBudgets -v` from
`backend` for per-route bytes and approximate tokens (bytes / 4, not a tokenizer).
The test bounds Orchestrator-owned text, excluding arbitrary project rules. The
spawn/restore tests cover resolved policy and specialized workflows. Guide tests
cover installed/API content parity and workflow details moved out of prompts.
Queue launch tests also require the saved workflow in the durable initial task
message, where approval checks can recognize publishing authority. Keep this
coverage even though the standing prompt contains the same policy; replay must
preserve already accepted messages and request hashes.

For the visible guide-request row, use a separate desktop checkout with its own
`npm ci`, then `npm --prefix frontend run thin:package` and
`AO_THIN_SMOKE_GUIDES_ONLY=1 npm --prefix frontend run thin:smoke`. The fixture
captures running, completed, failed and expanded requests using disposable data.
For a base-revision comparison, copy only the fixture scripts to that checkout
and also set `AO_THIN_SMOKE_GUIDES_BASELINE=1`. Retain the printed evidence files
outside the repository. The topic and request status remain visible in Chat;
the normal disclosure shows the command, content revision and output. Shell
parsing recognizes direct commands and standard wrappers, not arbitrary scripts.

For visible AO command requests, run the same isolated desktop fixture with
`AO_THIN_SMOKE_AO_COMMANDS_ONLY=1`; add `AO_THIN_SMOKE_GUIDES_BASELINE=1` for
base captures. It covers guide calls in mixed chains and multiple shell calls
inside `functions.exec`, including repeated commands, running/failed states and
expanded output. Every detected invocation stays outside the work folds. These
are static command requests, not per-command execution results: a conditional
branch might not run, and a loop may execute more than once. The status belongs
to the enclosing tool call. Detection reads known tool inputs, shell chains,
pipelines, wrappers, inline shells and command substitutions, plus literal shell
arguments in composite JavaScript. It does not evaluate dynamic JavaScript,
resolve shell aliases/variables or inspect external script files.

For memory-read rows, use a separate desktop checkout with its own dependencies,
package it, then run `AO_THIN_SMOKE_MEMORY_READS_ONLY=1 npm --prefix frontend run thin:smoke`.
The disposable authenticated fixture checks completed, running, failed and missing-file
states, verifies that file content loads only on expansion, and captures the full
saved file beyond the tool's selected lines. For a base-revision comparison, copy
only the fixture scripts and set `AO_THIN_SMOKE_MEMORY_READS_BASELINE=1` as well.
For the rendered-memory change, use `AO_THIN_SMOKE_MEMORY_MARKDOWN_BASELINE=1`
instead: the baseline already has memory rows but only displays raw text. The
current fixture verifies the rendered default and keyboard raw-source toggle,
including metadata preservation and no extra file request when switching views.

For chronological chat expansion, package a separate desktop checkout with its
own `npm ci`, then run `AO_THIN_SMOKE_CHAT_TIMELINE_ONLY=1 npm --prefix frontend run thin:smoke`.
The disposable fixture interleaves thinking, AO requests, memory reads, commands
and compaction. It verifies collapsed visibility, expanded order, keyboard
toggling and retained open details. Copy `chat-timeline-fixture.mjs` and the smoke
runner to the base checkout and add `AO_THIN_SMOKE_CHAT_TIMELINE_BASELINE=1` for
matching before captures. Set `AO_THIN_SMOKE_EVIDENCE_DIR` to the session artifact
directory to retain screenshots and video. Electron sandboxing remains enabled.

For prompt guidance settings, use a separate desktop checkout and its own `npm ci`.
After `npm --prefix frontend run thin:package`, run
`AO_THIN_SMOKE_PROMPT_GUIDANCE_ONLY=1 npm --prefix frontend run thin:smoke`.
The fixture verifies host persistence, project inheritance, overrides and reset
without launching agents. Copy the two guidance/smoke fixture scripts to the PR
base checkout and add `AO_THIN_SMOKE_PROMPT_GUIDANCE_BASELINE=1` for before captures.
Set `AO_THIN_SMOKE_EVIDENCE_DIR` to the session artifact directory to retain the
screenshots there. Both runs keep Electron sandboxing enabled and use scratch data.

For task-agent and reviewer memory controls, package a separate desktop checkout
with its own `npm ci`, then run `AO_THIN_SMOKE_AGENT_MEMORIES_ONLY=1 npm --prefix frontend run thin:smoke`.
The fixture covers host/project profiles, work item reviewers and task-agent
launch controls using disposable HTTP data. It starts no agents. Copy the fixture
and smoke runner to the base checkout and add `AO_THIN_SMOKE_AGENT_MEMORIES_BASELINE=1`
for matching before captures. Set `AO_THIN_SMOKE_EVIDENCE_DIR` to the session's
artifact directory to retain the screenshots; Electron sandboxing stays enabled.

For compaction controls, package a separate checkout and run
`AO_THIN_SMOKE_DSH_COMPACTION_ONLY=1 npm --prefix frontend run thin:smoke`.
The fixture checks capability gating, typed refusals, draft retention, and that
unsupported commands never reach the host. Copy its fixture and smoke runner to
the base checkout and set `AO_THIN_SMOKE_DSH_COMPACTION_BASELINE=1` for comparable
before captures. Set `AO_THIN_SMOKE_EVIDENCE_DIR` to the session artifact directory.
The fixture uses synthetic HTTP responses; real DSH/model validation is the
separate opt-in check documented in [DeepSeek integration checks](#deepseek-integration-checks).

For memory create/update rows, add `AO_THIN_SMOKE_MEMORY_WRITES=1` to the
memory-read fixture above. It exercises native creates, shell edits and a Python
heredoc with `Path` aliases and conditional index writes, including running,
failed and unavailable-file states. Add `AO_THIN_SMOKE_MEMORY_READS_BASELINE=1`
for captures from the PR base with the updated fixture copied over.

Memory write detection is best effort and limited to the configured host/project
memory directory. It recognizes native file write/edit arguments, structured file
changes, apply-patch Add/Update headers, shell redirects, `tee`, `sed -i`, and
literal Python `Path.write_text`/`write_bytes` or writable `open` calls. Python
supports simple path aliases and `/` joins; literal shell/patch calls inside
`functions.exec` are also recognized. It does not execute scripts, inspect external
script files, resolve dynamic expressions, or infer writes from output or prose.
Create/update labels require explicit operation evidence; ambiguous writes use
“Wrote memory”. The enclosing tool status does not prove each conditional request
ran. Expansion shows the current saved file and retains the original tool call.

For compound memory-read detection, add `AO_THIN_SMOKE_MEMORY_READ_PATTERNS=1`
to the memory-read fixture. It supplies a native Bash envelope containing a
literal `for` loop and a frontmatter-filtering `sed` read. Copy the updated
fixture to the base checkout and add `AO_THIN_SMOKE_MEMORY_READS_BASELINE=1`
for matching before captures.

Memory-read detection uses known native read/shell arguments (including JSON
and Claude/DSH envelopes), literal `tools` calls in `functions.exec`, shell
chains and pipelines, inline shells, stdin redirects, and bounded literal
`for … in …` lists with `$name`/`${name}` references. It recognizes numeric or
regex-addressed `sed` print/delete filters, including frontmatter exclusion.
It never executes code, expands filesystem globs, reads external scripts, or
infers paths from descriptions/output. Dynamic values and uncertain directory
changes stay unresolved. Rows describe requested reads within the configured
memory folder; enclosing tool status does not prove each loop/conditional ran.

## Daemon update desktop smoke test

In an isolated checkout with its own `npm ci`, run `npm --prefix frontend run thin:package`,
then `AO_THIN_SMOKE_DAEMON_UPDATE_ONLY=1 npm --prefix frontend run thin:smoke`.
The fixture checks client update eligibility before pairing, pairs a disposable
Linux daemon, checks on-demand discovery and host-qualified requests, simulates
a restart during an open chat, checks the draft and scroll position, and defers
an automatic update. It installs no daemon software. Set
`AO_THIN_SMOKE_DAEMON_UPDATE_BASELINE=1` with the same fixture on the base build
for before captures.

## DeepSeek integration checks

Run from `backend` with disposable state. Live checks spend real turns.
Set `LITELLM_API_KEY` in the environment for live inference. Use the configured
OpenAI-compatible gateway's `/v1` URL for each URL variable.

| Check | Setup |
| --- | --- |
| Claude transfer | Set `AO_TRANSFER_LIVE_URL`, `AO_ACP_RUNTIME_DIR` to the installed ACP runtime and `CLAUDE_CONFIG_DIR` to a scratch folder containing only a copy of the authenticated login. Uses Claude and DeepSeek V4.1 Flash. |
| Steering | Uses a local fixture. Set `AO_DSH_STEERING_URL` for real DeepSeek V4.1 Flash inference. |
| Compaction | Set `AO_DSH_COMPACTION_URL`. Optionally point `AO_DSH_INSTRUCTION_FIXTURE` at a UTF-8 file. Uses DeepSeek V4.1 Flash. |

```sh
AO_LIVE_CLAUDE_TRANSFER=1 go test -race -count=1 -timeout=6m ./internal/adapters/chatdriver/deepseekharnessacp -run '^TestLiveClaudeToDeepSeekTransfer$' -v
AO_TEST_DSH_STEERING=1 go test ./internal/adapters/chatdriver/deepseekharnessacp -run '^TestInstalledDSHSteering$' -v -count=1
AO_TEST_DSH_COMPACTION=1 go test ./internal/adapters/chatdriver/deepseekharnessacp -run '^TestLiveDSHInstructionCompaction$' -v -count=1
```
