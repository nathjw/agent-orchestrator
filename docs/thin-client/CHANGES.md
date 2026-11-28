# Thin-client change ledger

This file is the maintenance record for future upstream merges. Entries below
must reference the commit that implements the described trim, not merely the
documentation commit. See [the plan](PLAN.md) for the intended milestones.

## Task pull request stacks (2026-11-28)

- `7e5ad2f0df` reconciles each PR's newest membership observation, including
  successful no-stack results, before displaying older stack layers. Source
  identities and original observation times survive cache collection and
  failed refreshes; newer complete snapshots can restore membership. Tracked
  identities and links use existing browser-URL normalization while per-PR
  action cache keys remain unchanged. Hook and native fixtures cover API-form
  summary URLs, bounded refreshes, external layers and recovery.
- `ea99bd5d33` stabilizes the settings recovery integration fixture by waiting
  for the focused Account tab. The initial list's search toolbar disappears
  when that page opens; settled-view, shuffled and cleanup controls identify
  the fixture race on head and base. Behavior assertions and budgets are
  unchanged; no production settings or stack behavior changes.
- `4d11971b1f` selects the freshest compatible member observation before
  covering a stack. Cache sharing preserves entries that are equally fresh or
  newer, and newer incompatible observations remain eligible for processing.
  Hook regressions cover reordered member snapshots and shared-cache freshness.
- `23f106d320` retains the task's last aggregate stack observations after
  unobserved per-PR cache entries are collected. Failed refreshes preserve merge
  order, outside-task dependencies and observation times without retrying each
  known layer. Default five-minute cache tests cover background collection,
  failed refresh request counts and recovery to a newer provider order.
- `0b9b335c6a` preserves board unresolved-comment counts and reviewer avatars
  across stacked and other PRs. Task reads now cover each returned stack once,
  share per-PR cache observations, and stop their sequential pipeline after
  unmount without cancelling another consumer's shared read. Board refreshes
  use five minutes; the inspector retains one minute. Labels and accessible
  state/comment text use all nine existing locale catalogs. Native regressions
  verify mixed review signals and three complete reads for two stacks plus one
  standalone tracked PR; focused tests cover refresh request counts and cancellation.
- `14d8b72cf7` groups a task's native GitHub stacks on the thin board and
  inspector, retaining bottom-first merge order across open, draft and merged
  layers. Multiple stacks carry their repository names; other linked PRs stay
  separate. Dependencies outside the task remain visible and labelled in the
  inspector. Classic detail cards follow stack order, and the optional shared
  PR selector can focus tracked layers without promoting linked references.
- Preserve the thin-only `TaskPRStacks` presentation and grouping hook, shared
  stack query options/cache, the small board PR presentation slot and inspector
  guards on upstream merges. The full desktop keeps its existing presentation.
  Reads remain host scoped and use the existing authenticated stack API; no
  daemon contract, local execution, IPC or mutation authority changes.
- Reference-only PRs join a discovered stack through a tracked layer. Unknown
  membership retains the PR; a failed refresh preserves the last known order
  and the inspector identifies incomplete information. Stack identities use
  URLs, keeping same-number stacks in different repositories distinct.
- Regression tests cover mixed membership, multiple repositories, merged and
  external layers, cache scoping, disabled reads, focus and refresh failures.
  `AO_THIN_SMOKE_PR_STACKS_ONLY=1` exercises the real sandboxed thin Electron
  board and shipped classic inspector with disposable remote fixture data.
  Native before/after screenshots and a recording are registered with the task;
  they are deliberately excluded from the checkout.
- Integrated private main `5ea07ad81e` without changing the stack implementation.
  The ledger retains both the stack and bounded failure-recovery histories; the
  README retains both features and the existing daemon/security boundaries.
- Integrated private main `50b47cc667` while retaining its explicit merged
  presentation tones and purple indicators. Only the ledger required conflict
  resolution; stack ordering, mixed review badges and bounded reads are unchanged.
- Integrated private main `79dd96105a`, preserving its isolated HTTP fixtures,
  chat settling fixes, translations and serialized CI renderer configuration.
  Existing stack ordering, mixed review badges and bounded reads are unchanged.

## Consistent merged colours (2026-11-28)

- `061fcafc0e` uses the board's existing `status-merged` purple token for
  merged PR badges, merged/done inspector timeline markers, shared PR status
  summaries and task-link preview labels/dots. Passing checks and merge
  readiness retain their existing success colours.
- Preserve the explicit merged presentation tones on upstream merges. This
  changes renderer styling only; no daemon, API, IPC or execution boundary changes.

## Bounded workflow failure recovery (2026-11-28)

- `4fa4d22338` keeps exhausted automatic reviews out of orchestrator attention
  prompts, persists a three-attempt queue runtime budget with 30/60-second
  backoff, and blocks the owning item for manual intervention. The lane and
  lead remain reserved; Stop/Start and late readiness cannot clear the block.
- `51ce1b782b` retires escalated failure callbacks durably, so a person's
  explicit Retry cannot deliver the old failure and re-block recovered work.
- `4e4bedec6d` preserves attention retry eligibility until actual delivery
  succeeds and retains manual-intervention facts through failed Stop attempts.
  Regressions prove transient recovery, three-attempt exhaustion and Stop/Start
  fences; uncertain delivery still requires cancellation rather than replay.
- `5a04dd06b7` bounds Stop/cancel failures with the same delayed three-attempt
  budget, retains stopped-queue diagnostics and sends exhausted cleanup to the
  human inbox. Real-loop regressions prove bounded runtime calls, revisions and
  CDC events; only explicit human recovery rearms cleanup.
- `6e19d2e081` waits for durable attention acceptance and observes finished
  callback-free failures outside coordination's outstanding-work list. Failed
  receipts are retired once; uncertain attention requires cancellation rather
  than replay. Real asynchronous coordination/SQLite regressions cover pending,
  accepted, failed and uncertain delivery, restart, active leads and item ownership.
- `7221e05b9c` keeps expected recovery waits local to their queue item and skips
  success resets. Other lanes cancel, complete and claim work while attention
  waits on a busy orchestrator. Regressions retain receipt identity, revisions and
  retry budgets across pending/dispatching waits; project persistence errors surface.
- `cf8378104e` retains failed-operation counts, diagnostics and original backoff
  through graceful/unclean daemon recovery and same-lead controller restoration.
  Restoration cannot clear an unresolved workflow failure. Controlled recovery
  tests cover counts one/two, exhaustion, successful retries and ownership waits.
- `4cb4d1114e` retains a validated startup target before failure fencing and
  observes terminal retry/resume inputs after they leave outstanding work.
  Real coordination/SQLite regressions retain the lead through human Retry,
  fence new failed/uncertain turns once, and prevent callback or prompt replay.
- `f36ee4d8e8` preserves the original manual reason when Retry rearms cleanup.
  Successful Stop and subsequent Start cannot bypass a retired uncertain-attention
  fence. Cleanup-only exhaustion can still recover; asynchronous receipt tests
  retain cancellation-only uncertainty, lane ownership and stable revisions/CDC.
- Merged private main `51f3b8e451`, preserving both ledger entries. The only
  conflict was this ledger; upstream chat and storage changes are retained.
- Integrated private main `7dc0c05018` with its process/reviewer lifecycle
  ownership and retirement behavior. The migration-registry conflict retains
  both distinct versions; SQL bindings are regenerated from the combined schema.
- Human-only `work_queue_failed` notifications reuse the authenticated remote
  inbox and queue target. An additive migration retains notification history
  and dedupe tombstones. Generated SQL/API artifacts accompany the source.
- Generated worker/orchestrator guidance forbids incidental application-failure
  diagnosis, delegation and manual review retry loops. Failed accepted task
  requests escalate without replaying potentially completed side effects.
- Queue/coordination race regressions cover retries, restart/backoff, review
  priority, callback/message fences and explicit human Retry. Thin tests,
  typecheck, isolated native Electron before/after navigation and artifact audit
  pass. Full validation results and exact baseline/platform gaps are in the PR.
- CI-compatible rechecks use umask022 and isolated HOME/TMP/XDG: all five
  initially failing Go packages pass. The normal Docker entrypoint and all three
  native Electron origin boundaries pass. Hosted validation remains intentionally
  unavailable; no Actions, billing or repository settings are changed.
- Preserve the scheduler/supervision/callback and notification seams on upstream
  merges; see [the recovery contract](FAILURE-RECOVERY.md). No new listener,
  desktop execution, telemetry, model fallback or permission downgrade.

## Top-level outgoing session messages (2026-11-28)

- `5bd4a10189` keeps **Messaged session** blocks outside both **Worked for** and
  ordinary activity groups in thin Chat, including after a live turn settles and
  when reopening history. Commands and delivery output remain expandable in place.
- Preserve the `session.send` command-step action and thin notice guard when
  merging upstream. They reuse existing command parsing, including wrappers and
  absolute executable paths; help, quoted command text and read-only session
  commands retain their normal folds. Full desktop folding is unchanged.
- Validation includes the focused regression/parser checks, complete thin suite,
  both TypeScript checks, Linux thin packaging/capability audit and matching
  sandboxed native Electron base/fixed captures. Exact broader frontend results
  and environment/platform gaps are recorded in the PR and session report.
- No daemon, API, network, credential, execution or permission-boundary change.

## Claude timeline setup repetition (2026-11-28)

- `352191cc54` makes the native Claude reader emit the system prompt and tool
  definitions on their first occurrence and subsequent changes, preserving every
  model request and conversation event. Unchanged setup no longer exhausts the
  bounded timeline before later responses can be read.
- Preserve per-native-conversation, per-query-source comparison on upstream merges:
  main SDK/REPL requests share a catalog; auxiliary requests retain their own.
  Reordered tools stay quiet; changed or reintroduced definitions remain visible
  with native raw JSON. Context still resolves the complete latest request.
- Regression fixtures cover 80 requests, 32 tools, two user turns, the final
  response, changed/restored schemas and auxiliary requests. Affected private
  reader/service race suites, build, vet and new-code lint pass; full-suite
  results and exact environment/platform gaps are recorded in the PR.
- Requires an updated owning daemon; no renderer, API, listener, desktop execution
  or authentication boundary changes. Existing native transcripts are read-only.

## Repeated queue PR cycles (2026-11-28)

- `4086a749c7` restores saved Auto merge supervision when a successfully
  completed item's existing lead tracks another open PR. The same item, lead,
  launch identity, publishing authority and reviewer/task-agent settings survive
  every cycle. No opening prompt or completed PR is replayed.
- Admission atomically checks the current queue generation, running intent,
  successful outcome, saved Auto merge choice, lead/project availability, PR
  ownership and free lane. Occupied lanes wait; Stop/cancel and ordinary stale
  writes cannot reopen work. Current-head reviews and fresh provider merge
  guards remain mandatory for every subsequent PR.
- Completed-item inspection and requested orchestrator follow-ups retain the
  saved workflow. Queued follow-up delivery honours Stop even before a new PR
  reactivates the item. Direct human restrictions remain authoritative.
- `49ea0b643a` reconsiders waiting tracked follow-ups after active work releases
  a lane and before pending starts. A reproduced backlog regression prevents
  continuous pending work from starving follow-up supervision.
- Focused checks cover four cycles, restart discovery, independent PR review,
  lane waiting, ownership, cancellation, generation/revision races, concurrent
  admission and stopped delivery. Broad validation and exact environment gaps
  are recorded in the PR and session report.
- Preserve the candidate/guarded-update SQL, scheduler, supervision and workflow
  context when merging upstream. Generated sqlc bindings change together. The
  review correction adds migration `20261127165608289` for durable follow-up
  ownership and an internal PR-cycle counter. Pause changes use DB-trigger CDC.
  No public API shape, listener or desktop capability changes; an owning-daemon
  update is required and is separate from this implementation.
- `58ffc43c9a` gates unfinished follow-up delivery by request phase rather
  than timestamp ordering. A red/green reservation-versus-completion regression
  preserves Stop, and generic workflow guidance respects each project's default
  branch and explicit base overrides.
- `aaf04de7f1` keeps running follow-up ownership separate from lane admission.
  Delivered turns and active task agents participate in Stop/capture/recovery;
  Start restores captured owners once, and cancel preserves completed history.
  Task-agent input waits for restoration. Full owned-request enumeration keeps
  old receipt history from hiding an in-flight delivery during Stop.
- That correction also increments an internal PR-cycle counter on admission.
  Failed and interrupted original receipts stay immutable but cannot block later
  PRs or replay the original assignment. Isolated regressions cover both outcomes,
  delivered Stop, occupied lanes, direct human input, cancellation and restart.
- `d2f4cbebf4` captures completed follow-up owners when Stop is saved just
  before daemon detach, preserving the same resume set after replacement. The
  pending-delivery regression reserves before Stop and separately checks fresh
  stopped requests are rejected. Both are covered by the complete queue suite.
- `5c2d59bab3` scopes follow-up runtime failures to item/operation diagnostics.
  Other owners still honor Stop, complete and admit new work; recovery-pending is
  a local wait. Persistence/cancellation errors remain visible and unchanged
  failures do not rewrite completed history or create busy CDC/save loops.
- The same correction invalidates shutdown confirmation before the first captured
  controller can restart, preserving the original owner set and generation across
  partial errors/waits and replacement. A later Stop must stop restarted owners.
  Red/green fixtures cover both partial outcomes, restart and repeated failures.
- `543080da59` persists actionable follow-up lifecycle diagnostics through the
  existing item error field and queue/item HTTP reads. Revision/lead fences retain
  completed outcome/time; matching recovery or cancellation clears diagnostics.
  Identical failures are no-ops; changing text refreshes at sweep cadence to avoid
  a CDC-driven loop. Delivery-uncertainty/count guards remain authoritative.
- `c57495027f` retains durable cancellation completion in the pause snapshot and
  excludes it from follow-up ownership, including exited leads/task agents with
  unsettled checkpoints. The checkpoint facts remain truthful. Restart, later
  intent generations and late Resume cannot revive or repeatedly stop the task.
  The ownership-view refinement is in this PR's still-unmerged migration; no
  additional schema/API/frontend surface is introduced.
- `65881f116d` limits cancelled-proof suppression to the latest capture and
  checkpoint-only residue. Current owned live/controller, hibernation or turn facts
  invalidate old confirmation before another Stop; foreign/reassigned captures do
  not. Completion rejects known live ownership and stale/foreign generations.
  Real-store controls cover later leads/new children, unconfirmed shutdown,
  replacement, intent changes, proof renewal and zero unchanged-residue CDC.
- A later ledger-only conflict integrates pinned main `51f3b8e451`, preserving
  its Chat steering/store changes and top-level outgoing-message UI unchanged.
  Incoming Chat/store packages receive fresh affected race coverage. No additional
  frontend change is introduced by this merge resolution.
- Integrated private main `3d5ac08086` once before publication. Its Claude
  timeline implementation, regression tests and maintenance entry are preserved;
  the only conflict was the adjacent ledger insertion.

- Rebased onto private main `7dc0c05018` after PR47 merged during final
  validation. Retained both immutable migration registry entries, generated
  models and every upstream process-cleanup/maintenance change. Queue source
  and regressions are byte-identical to the pre-rebase validated tree; the
  integrated migration/runtime boundary receives scoped verification.

- `c131de6939` retains the ordinary lead/child input and public Resume fence
  after Start until queue restoration invalidates confirmed shutdown. A real
  SQLite/public-HTTP regression covers Stop, Start, public Resume and another
  Stop before reconciliation, plus successful queue restoration and renewed
  shutdown. A wrong capture generation cannot release the fence.

- `a4251f4730` consumes a delivery's retained pauses atomically with its
  revision-guarded completion, including blocked-to-Ready completion after a
  failed Resume. The unmerged feature migration also retires legacy completed
  captures before adopting follow-up ownership, retaining active pauses and
  all completed/native history. Rollback, stale writes, later captures and
  restart/zero-CDC regressions protect the boundary.

- `764985a483` integrates private main `5ea07ad81e`/PR54. Manual reasons
  reject completed PR re-admission and automatic restoration; permanent
  follow-up errors stay local/visible and quiet until explicit cancellation
  recovery. Cleanup retains uncertainty/history and unconfirmed ownership.
  Active-cycle backoff/retry clocks remain authoritative; only a genuinely
  admitted successful new PR cycle resets its runtime budget. Canonical
  bindings retain both counters and every migration. No completed-item Retry
  workflow, model diagnostic work, permissions or approval settings are added.

- `bad9b69d53` exposes Cancel follow-up on eligible completed queue cards,
  including retrying failed shutdown after explicit human confirmation. The daemon
  derives the optional `canCancelFollowup` read capability from current ownership;
  confirmed cancellation removes the action without clearing the earlier manual
  reason or successful outcome. Existing revision-guarded cancellation is reused;
  no completed Retry workflow or local desktop execution is added. Preserve both
  generated API outputs and the mounted/public HTTP recovery regressions.

- `3755a8d6b8` persists a failure revision for completed follow-up human notices,
  retrying inbox delivery after restart without re-alerting acknowledged facts.
  Cycle/failure identity separates later failures. Terminal callback-free Resume
  receipts remain discoverable through a shared failed-input view; observation
  precedes restoration and guarded PR admission. A stale diagnostic CAS keeps
  its callback held until a current manual fence is saved or verified.
- `3f9374622a` retains an explicit Cancel cleanup attempt when discovering a
  failed/uncertain Resume receipt races that intent. Only actual shutdown
  failure fences cleanup; outcomes, checkpoints and earlier manual reasons stay
  intact. Real-store controls cover both receipt outcomes and intent orders.
- `74cfbb747a` integrates merged main `79dd96105a`/PR59 stability changes once
  before final interaction checks. Both feature migrations and their registry
  entries remain, with generated bindings regenerated from source. Native Cancel
  evidence uses disposable authenticated host fixtures and sandboxed Electron.

## Visible compaction and consequential chat outcomes (2026-11-28)

- `379aa85077` keeps compaction markers and available token savings outside
  **Worked for** in the thin client. The same audit keeps permission decisions,
  session/PR actions, nonzero/stopped/unknown tool outcomes and unsuccessful or
  missing subagent outcomes visible. Consequential activities split ordinary
  activity groups too, preventing a second disclosure from hiding them.
- The legacy spawned-session list stays outside the turn fold and initially
  opens in thin orchestrator Chat, exposing current status without two clicks.
  Successful routine tools, finished thinking and successful subagent teams
  retain their folds. Existing warning, context/agent change, question, report
  attention, plan and artifact summaries retain their presentation.
- Preserve `isThinNoticeItem`, the team-outcome guard and both spawned-list
  guards when merging upstream. Full desktop defaults are retained. No daemon,
  API, credential, network, execution or permission-policy change is introduced.
- Initial validation: 55 focused notice/worker-update tests, existing compaction,
  thinking and subagent checks, both TypeScript checks, Linux packaging and the
  649-entry capability audit pass. A sandboxed native Electron fixture captures
  matching base/fixed turns, checks closed-work visibility, expansion without
  duplicate markers, PR metadata/link access and reload persistence. Exact broad
  suite results and platform gaps are recorded in the PR and session report;
  hosted Actions remain owner-disabled and macOS/Windows are not run locally.

## Work queue pause diagnostics (2026-11-28)

- `d45936707e` separates real spawn ownership from coordination receipt
  processing. Routine observation no longer moves a paused item back through
  Stopping or flashes `Waiting for task startup to settle` as Needs attention.
  Genuine in-flight startup retains its lane as Stopping without an error or
  repeated writes. A final intent check fences Stop/cancel before spawning.
- Explicit Chat termination settles unfinished owned turns as interrupted,
  cancels running activities and settles partial streaming output. Unexpected
  controller loss still fails; completed and failed history remain unchanged.
  Session/reviewer generation fences and retained-lead resume are preserved.
- Regression coverage includes pause/cancel before and during startup, stable
  repeated reconciliation, legacy wait cleanup, same-lead resume with one prompt,
  stopped-event/stream-close paths, real crashes and preserved failures. Private
  daemon build, affected-package vet, private-profile regressions, reproducible
  sqlc generation and zero-new-findings pinned lint pass. Exact full-suite results
  and shared-host/disabled-Actions gaps are recorded in the PR and worker report.
- Preserve the separate spawn lease, last intent check and intentional-stop
  cleanup flag when merging upstream. No frontend, listener, authentication,
  migration or desktop execution capability changes. Roll out the updated daemon
  to apply the fix; historical failures are not rewritten.
- Rebased onto private main `8d8fdfa3b1`, retaining its visible Chat outcome
  entry and the pause diagnostics entry. Only the ledger required resolution;
  the backend tree at that point matched validated head `7a9dbc86c4`.
- Review follow-up `5d5e346a65` retains delivery ownership for existing leads
  too, before the final Stop/cancel admission check and until send returns.
  A retained or deferred initial prompt cannot race controller shutdown and
  overwrite interruption with failed-send cleanup. Receipt-only observation
  stays outside the lease. Four blocked-delivery regressions reproduce the
  failed overwrite before the fix and preserve the request, partial output and
  eventual pause/cancel afterward; complete standard/private queue and
  coordination races plus Chat/ownership regressions pass.

## Task summary account details (2026-11-27)

- `de4c3abc47` hides the account picker and subscription limit meters from the
  thin client's task inspector Summary. Account details and plan usage remain
  available in the host's Harnesses configuration; the full desktop keeps its
  existing summary. Preserve the `VITE_AO_THIN_CLIENT` guard when merging upstream.
- Validation: all 316 focused inspector/account tests, 433 thin-client tests,
  both frontend typechecks, Linux thin packaging and the capability audit pass.
  Native Electron captures verify the before/after Summary and retained host
  Harnesses account details with disposable fixture credentials and usage windows.
- Broader checks reproduce on base `8fb36b207d`: the frontend CI selection has
  1,207 passing tests and the same two shell-startup/localization failures; full
  desktop smoke times out at the old topbar Notifications selector on both heads.
  All GitHub workflows are disabled, and macOS/Windows were not checked locally.

## Host process cleanup (2026-11-27)

- `98a941a422` stops boot recovery from recreating settled reviewer providers.
  The existing review sweep retires finished Chat reviewers under their worker
  lock and the Chat send fence. Running passes, unfinished turns, queued input,
  approvals and provider operations prevent retirement. Saved primary/supporting
  history remains readable; supporting panel archival also confirms shutdown
  when earlier idle retirement has already cleared its handle.
- Typed reviewer teardown now uses authenticated persistent-host shutdown when
  no in-memory controller exists. Archived/missing workers no longer protect
  their reviewer hosts during startup reconciliation. Task archive propagates
  Chat shutdown errors and preserves the session/workspace for retry.
- `11023235c1` rechecks the current interface under the worker lock during both
  recovery and sweeping, so a delayed Chat snapshot cannot clear a live Terminal
  reviewer's runtime ownership after an interface change.
- `7f37d3d6c0` and `d928cfd8fd` preserve explicit reviewer Resume across idle cleanup
  sweeps for the current live generation, including automatic passes reusing it.
  A real owner-bound delivery regression
  covers complete review, retirement, read-only inspection, Resume, sweep and
  follow-up in the same native conversation; ordinary automatic reviewers,
  replacement generations and explicit archive retain their cleanup behavior.
- Follow-up merge of main `984c068fab` preserves its HTML artifact, account-usage
  and notification changes. The ledger was the only conflict; the task-summary
  and process-lifecycle records are both retained.
- Rebase onto main `c4c2610acf` preserves attributed work drafts and every main
  ledger entry. Only ledger conflicts required resolution; the backend feature
  patch and tests are byte-identical to published head `7ff54a35e9`. Rebased
  implementation equivalents are `fe8e5bf546`, `d8b2af48bc`, `2f2dfc1830` and
  `033135e66f`; earlier hashes above retain their published review provenance.
- `17d95159a3` keeps the settled controller generation empty when recording
  completed-review retirement, so stopped reviewers no longer block harness
  maintenance. SQLite regressions cover the installer gate, active/resumed
  ownership, stale-generation cleanup, shutdown failure and retained history.
  The subsequent main `8d833533ac` integration preserves reviewer context and
  timeline inspection; its ledger merged without conflicts.
- `56d61934c8` makes the retirement regressions wait for controller quiescence
  after durable turn completion; running/queued-work assertions remain immediate.
  Eleven private installer tests expect excluded cloudflared/Cua capabilities;
  they reproduce on the reviewed head, while the supported installer cases pass.
- `9056a871d9`, `c5daba7228` and `50185a9255` require provider-owned background
  quiescence before automatic reviewer retirement, recheck generation and new
  sends after inventory, and use native-preserving hibernation for the stop. False, failed or unsupported
  checks retain the provider. Cold settled hosts without a controller retain
  unverified ownership without recreating a completed runtime; unfinished-work
  recovery and explicit Resume/archive keep their existing lifecycle paths.
  Deferred live-provider cleanup stays distinct from cold unfinished work that
  needs recovery; `8e0a56a45d` waits for actual inventory admission in the tests.
  `e853679938` orders queued-turn completion after the provider's start receipt.
- `3d3ecad646` integrates actual main `3d5ac08086`, including intentional-stop
  pause handling, notification eligibility, visible Chat outcomes and Claude
  timeline deduplication. The sole conflict retained both intentional-stop
  tracking and native-preserving reviewer retirement in `Controller.Terminate`.
  The stale-generation test adopts main's explicit cleanup-reason argument;
  the remaining lifecycle implementation and regressions are unchanged.
- `ae6dd5414c` lets independent reviewer cleanup proceed after panel errors,
  returning joined failures while retaining failed panels' ownership guards.
  SQLite coverage proves an unrelated completed provider retires only once;
  a real ACP/owned-host regression also verifies retirement avoids native
  `session/close`, Resume retains conversation identity in a new process, and
  explicit teardown still closes the native session.
- `a628495648` grants the interactive retirement hold only through the existing
  user-facing reviewer Resume route. Worker restore and reviewer switching use
  ordinary restoration, including for already-live reviewers, and remain eligible
  for completed-provider cleanup. Real service/SQLite/owner-bound Chat coverage
  reproduces the old hold leak and preserves explicit Resume follow-ups, history,
  native identity and the existing generation/account-admission guards. The
  HTTP route and response shapes are unchanged.
- `3768e40e75` integrates actual main `7e634a84df` (queued-message steering and
  removal clarity) without conflicts. Its queue/store/controller/frontend changes
  and both ledger histories are retained. Combined validation reruns the affected
  Chat/store and reviewer lifecycle boundaries; main's frontend work is preserved
  without an additional broad frontend sweep.
- `f68305a542` preserves subsequent main `51f3b8e451` (thin-chat message blocks)
  without conflicts. Its frontend and documentation changes leave the complete
  validated backend tree byte-identical; completed default/private lifecycle,
  Chat/store, resume/native, API and build/vet/lint results remain applicable.
- `c6b5e849a3` treats a missing ACP inventory hook as unverified, even though the
  transport exposes `ChatProviderHibernator`. Both automatic reviewer retirement
  and the enabled private idle policy retain such providers; explicit Stop/archive
  still works. Actual ACP/SQLite/Chat lifecycle controls cover missing, false,
  error and true inventories for an OpenCode 2 reviewer and idle DSH session,
  retained ownership and native-preserving automatic shutdown. No new provider
  inventory, execution authority or profile setting is introduced.
- `99124fffbe` journals an admitted automatic retirement before transport shutdown,
  preserving a bounded retry after failed host shutdown removes its controller.
  Recovery targets only the captured owner, generation and authenticated host
  instance, without restoring the runtime or closing native conversation state.
  Resume cancels intent before native launch; new generations, turns, passes and
  archive invalidate it durably. Five attempts with backoff retain ownership and
  expose a manual-cleanup error if unconfirmed. Generation/work-fenced settlement
  cannot clear a replacement. Migration `20261127181715449` adds the internal
  operation journal; it stores no bearer credential and grants no new capability.
  `a78c10d390` preserves the manual-cleanup explanation when startup recovery
  records an exhausted shutdown error; no model diagnostic work is started.
- Private `ao_local` hosts enable the existing ten-minute idle hibernation policy
  at every boot; upstream remains opt-in. Orchestrators, viewed sessions and
  background work retain their existing guards and native resume behavior.
- Preserve these ownership/fencing seams when merging upstream, alongside
  PR #42's parallel drafts, supporting reports, synthesis and retained histories.
  No API wire change, thin IPC capability or listener change is added.
  See [host lifecycle behavior and validation plan](PROCESS-LIFECYCLE.md).

## Parallel review stages and reviewer tabs (2026-11-27)

- `f188889fff` starts the primary's independent draft alongside the saved
  supporting roster. All initial reports remain private; the durable barrier
  waits for the primary draft and every supporting PR report before continuing
  the original primary Chat for checked synthesis and final publication.
- `ca853e560c` records accepted queued synthesis through reviewer-owned
  conversations and preserves completed supporting Chat history without exposing
  the primary-only restore action. `9dca0177ce` reuses the primary's tab selection
  behavior and translated label. `0d4a3faf31` gives launch-only Terminal synthesis
  a new process generation; `2447918a1f` retains the primary notification policy
  on launch failure and prevents duplicate fallback reviewer tabs.
- `c3023d76f2` fixes cold recovery of an unsubmitted primary draft. Cold Chat
  startup abandons unsubmitted review batches atomically with their orphaned
  turns under the old controller generation, so the report barrier fails for a
  rerun instead of waiting behind an idle replacement controller. A surviving
  provider host keeps its draft; ordinary cleanup retains explicit cancellation.
  Regressions cover completed supporting reports, live reattachment, generation
  and batch isolation, preserved submitted reports and cancellation semantics.
- `0ff09921eb` keeps explicit reviewer archive authoritative over retained
  secondary Chat tabs. Completed supporting histories remain visible while
  their parent reviewer is unarchived; archiving the panel hides every tab and
  recovery keeps it hidden without deleting reports. The regression reproduces
  the completed-panel archive failure before the fix. Both complete review
  profiles pass with the race detector, along with Go build and vet.
- `d49a081209` matches retained secondary chats to the snapshot's canonical
  main run, so tied multi-PR root timestamps cannot hide completed supporting
  tabs. The two-PR regression covers both root orderings and explicit archive;
  complete default and `ao_local` review/service race suites, Go build and vet
  pass. The parent archive check remains authoritative.
- The task strip exposes every supporting identity, including same-harness
  reviewers, preserves selection through refreshed state and supports multiple
  review chats in split panes. Reviewer Chat forwards worker files/artifacts and
  host-aware Browser links through the existing shared workspace and shows its
  saved approval choice. Latest supporting Chat histories remain readable after
  their runtimes retire; Terminal panes last until the next panel or teardown.
- Preserve the internal primary-draft runs, `parent_run_id` readiness filters,
  parallel snapshot version, synthesis receipt, exact-head/cancellation checks,
  per-worker lock, reviewer launch fences and saved per-member settings on
  upstream merges. Previously saved sequential panels retain their old barrier.
  The two additional sqlc queries use existing schema; no migration or public API
  shape change is needed. The branch is rebased onto main `f9e110ccb6`,
  retaining its HTML-preview smoke coverage and local daemon update workflow.
  The ledger was the only rebase conflict; both entries are preserved. The
  implementation and tests at that rebase were byte-identical to published head
  `45eb832927`, so its completed validation remained applicable.
- Validation: 373 thin tests and 362 focused task/reviewer UI tests pass, as do
  both frontend typechecks, review race tests under default and `ao_local`
  profiles, native CLI E2E, the complete CLI/supervisor/HTTP race suites, Go build
  and vet, and changed-code lint. The full linter's 18 findings reproduce on
  base `7205599abd`. The complete frontend CI selection has 1,229 passing tests,
  three skips and two failures that reproduce on the base: optimistic startup's
  missing query provider and existing untranslated renderer strings.
- Linux thin packaging, capability audit and before/after native Electron smoke
  pass with the OS sandbox enabled, zero renderer errors and disposable paired
  fixture data. Captures show the primary plus two supporting tabs, both private
  conversations and primary waiting/synthesis states. Model inference and live
  daemon deployment were not part of this UI check. Registered evidence and
  final package-suite results are in [the session report](ao://sessions/agent-orchestrator/agent-orchestrator-38/artifacts/report.md).
- Exact gaps: the broad backend sweep was interrupted by SIGTERM; no complete
  monorepo pass is claimed. Docker fresh-install validation cannot access
  `/var/run/docker.sock`; macOS/Windows runners are unavailable. Hosted workflows
  remain owner-disabled. No listener, auth, sandbox, preload, local execution,
  Cloud, telemetry or updater authority is added. Rollout requires the compatible
  daemon and rebuilt desktop; do not downgrade while a parallel panel is active.

## Routine automatic review findings (2026-11-27)

- `fe75225caf` keeps **Review found changes** in the thin inbox and unread count
  without the human-attention cue or an icon pulse when automatic feedback is enabled
  and the owning host reports a ready worker able to continue. Manual feedback,
  blocked/stopped/exited workers, unknown policies and failed session reads retain
  attention. Input requests, merge decisions, startup failures and inbox errors
  keep their existing urgency.
- Preserve host identity on the shared inbox's sidebar callback, the thin-only
  unknown-policy mapping in `useWorkspaceQuery.ts`, and the session-state guard
  in `NotificationNavigation.tsx` on upstream merges. Matching session IDs on
  another host must never quiet a notification. This reads existing authenticated
  session facts. These sidebar seams add no IPC or execution capability.
- Review follow-up `368d374073` also requires positive `reviewAutoInject`
  eligibility on each notification. The daemon reads the exact source result,
  checks session/PR ownership and retains original run/provider-feedback flags.
  Enabling feedback later or starting another automatic review cannot quiet an
  older manual result. Missing/foreign results, missing provider identity and
  read failures stay unknown and urgent.
- Preserve the additive notification DTO and regenerated OpenAPI/TypeScript,
  sqlc query and service enrichment together on upstream merges. This uses
  existing tables without a migration or new listener/authentication surface.
  Older daemons omit eligibility and retain attention; routine findings require
  the matching daemon. Live blocked/stopped-worker guards still apply.
- Stream follow-up `8e204dbc95` refreshes the owning thin host's notification
  queries alongside its existing CDC/policy/SCM refresh. Delayed provider rows
  can change saved eligibility after the notification first arrives, even while
  the notification SSE stream is healthy and REST polling is stopped. Preserve
  the host prefix (including complete unread history and inbox queries),
  reconnect recovery and the existing queued catch-up for in-flight reads.
  Conversation-only traffic and other hosts do not refresh this cache.
- All 120 focused notification/transport checks pass, including mounted healthy
  streams, original eligibility true, feedback OFF, delayed observation false,
  feedback ON without reload or a replacement notification event, unchanged
  automatic controls and same-ID isolation on another host. The exact reviewed
  head `94877e0ffd` reproduces the stale cache in those tests and sandboxed native
  Electron. Final complete-suite/native results are retained in the session report.
- Fifty focused notification tests and the isolated native OFF/result/ON,
  mixed manual/automatic and unknown-result flows pass. The exact reviewed head
  `b22dc45997` reproduces the old unread result losing attention after enabling
  feedback. The real-store regression also covers preserved comment flags,
  later results and foreign PR/session ownership. Captures and final suite
  results are registered in the implementation session.
- The complete affected notification, SQLite-store and HTTP/API packages pass
  with race detection and CI's SQLite settings. SQL/OpenAPI/TypeScript
  regeneration is reproducible; the public-boundary check passes. The first
  HTTP run's unrelated artifact-permissions failure under a `0077` file mask
  passes in the complete race suite under CI's normal `0022` mask.
- The `ao_local` daemon builds and affected-package vet checks pass. Complete
  frontend validation on rebased source `d6257d21ed` runs all 856 files:
  15,410 cases pass, two fail and seven are skipped. All 49 thin-client files
  and 461 thin-client cases pass within that full selection; both typechecks
  pass too. No full-run timeout, OOM or quota failure occurs.
- Both failing cases reproduce on clean main `984c068fab`: the optimistic-chat
  fixture lacks a query provider, and localization finds the same 29 entries.
  The complete two-file baseline has 98 passes and those two failures. Its
  earlier cold-import hook timeout and 32 pending cases are retained separately;
  the focused retry changes only the import-hook budget, keeping every product
  assertion. The registered report preserves exact commands and results.
- Initial head `b22dc45997`: all 431 thin tests, both frontend typechecks,
  Linux packaging/capability audit,
  public-boundary check and three native Electron API-boundary tests pass.
  Sandboxed native captures cover automatic/manual/blocked/stopped findings,
  mixed input requests, both sidebar sizes, inbox acknowledgement and fullscreen.
  The broad localization failure reproduces with an identical 29-entry diagnostic
  on clean baseline `9a16f6880093`; detailed results and captures are registered in
  the implementation session. Hosted Actions remain owner-disabled; native
  Windows/macOS and live-host execution are unverified. The guarded-navigation
  integration requires unavailable `xvfb-run`.
- Initial integration retained private main `fcb8c3213f` and its parallel review panels.
  Adjacent change-ledger additions are kept together; the native notification
  scenario and independent multi-review scenario both survive the merge.

- Rebase onto private main `984c068fab` retains its amber notification glow,
  count styling, account-summary trimming and bounded HTML previews. Ledger
  conflicts preserve every independent entry; the eligibility guard and both
  notification fixture modes remain intact.


## Repeatable local daemon updates (2026-11-27)

- `346e9c13a4` adds the owner-invoked `deploy-local-daemon.sh` and
  `scripts/local-daemon.py` for the existing Linux x64 `ao-host.service`.
  The default builds working-directory source, reuses matching installed
  ACP/tmux inputs when Go is available, and otherwise selects the complete
  Docker builder. `--bundle` installs a complete checksummed artifact offline.
  No implicit pull, ASB/SSH dependency, new service or desktop IPC is added.
- Preserve the additive `--local-runtime` seam in `scripts/asb-daemon.py` when
  upstream changes build/packaging: source snapshots, `ao_local` compilation,
  runtime-input comparison and archive packaging remain shared with ASB.
  Local build scratch defaults to disk beneath `~/.ao/fork-builds/tmp`.
- The updater checks service/data/run-file ownership and `KillMode=process`,
  validates archive paths/links and bundle/profile/runtime provenance before
  downtime, stops only its daemon, makes an integrity-checked SQLite/settings/
  pairing backup, switches releases atomically and verifies the actual process
  binary plus existing authenticated loopback access. Existing agents and all
  saved work remain; new provider runtimes load on their next restart. Automatic
  rollback is restricted to matching schema markers; migration failures retain
  their backup and stop the service without rewinding SQLite.
- All 27 script tests pass on native Python 3.14 and CI's Python 3.12. Real
  Docker and installed-runtime builds and the complete bundle smoke pass.
  Two isolated real-systemd updates verify default/offline paths, backups,
  settings, artifact and credential preservation with no production redeploy.
  Hosted workflows are manually disabled; no remote CI or macOS/Windows local
  deployment is claimed. DAEMON.md records evidence and deliberate scope.

## Amber notification glow and single-line labels (2026-11-27)

- `575a51c768` replaces the thin notification row's warning-coloured label and
  visible attention/error subtitles with a single neutral label. Attention uses
  a warm amber bell with a soft glow, a deeper amber light-theme count and soft
  gold in dark mode. Routine counts are also plain text; compact counts retain
  their position without a pill. Tooltip and accessible attention/error details,
  host-scoped classification, acknowledgement and navigation remain unchanged.
- Preserve this thin-only presentation and updated native-smoke expectation on
  upstream merges. The existing pulse respects reduced motion; its static glow
  adds no row background, border, API, IPC or desktop authority.
- All 373 thin tests, both frontend typechecks, Linux packaging/capability audit,
  three Electron API-boundary tests and the public-boundary script pass. Native
  captures cover both themes/widths, routine and urgent counts, failures/recovery,
  keyboard focus and reduced motion. Normal and hover count contrast pass.
- The CI-related selection retains one base-reproduced localization failure;
  updating the older native-smoke assertion also selects the complete frontend
  suite. Its results and baseline comparisons are recorded in the registered
  follow-up report. The guarded-navigation check lacks `xvfb-run`; hosted Actions
  remain owner-disabled. Native macOS/Windows and live-host execution are unrun.

## Text and icon notification attention (2026-11-27)

- `e72721fbd5` removes the warning background and inset ring from the thin
  sidebar notification row, replaces the urgent count's filled badge with plain
  text, and removes the redundant collapsed inbox-failure dot. Semibold warning
  text, the existing ringing-bell/alert icons and reduced-motion-aware icon
  pulse carry the attention state. Ordinary hover and keyboard focus remain.
- Preserve this thin-only styling on upstream merges. Attention classification,
  accessible names, unread counts, acknowledgement and host-scoped navigation
  remain unchanged; no API, IPC or desktop authority is added.
- All 371 thin tests, nine focused notification tests, both frontend typechecks,
  Linux thin packaging/capability audit, three Electron API-boundary tests and
  the public-boundary script pass. Matching sandboxed Electron captures cover
  light/dark, expanded/collapsed attention and inbox-failure states.
- The full CI-selected frontend suite has 782 passes and one existing
  `CenterPane.tsx` localization failure, reproduced on exact `main`. The
  guarded-navigation integration cannot start without `xvfb-run`; hosted
  workflows are manually disabled. Native macOS/Windows and live-host execution
  are not claimed verified. Registered session evidence records these gaps.

## External browser default for Chat links (2026-11-27)

- `f9a847ece9` sends thin Chat HTTP(S) links to the desktop's existing external
  browser operation by default, including keyboard, modifier and middle clicks
  and hover-preview title/domain links. The context menu still offers an
  explicit **Open in Orchestrator Browser** action.
- Preserve the thin-only `externalByDefault` selection in
  `chat/ChatMarkdown.tsx` and the separate default/menu callbacks in `AppLink`.
  Files, HTML previews, session/artifact navigation and unavailable remote
  host-local addresses retain their existing handlers. Upstream builds retain
  their current Browser default. No API, IPC or network authority is added.
- All 354 thin tests, 171 focused shared/chat tests and both frontend
  typechecks pass. Linux thin packaging and capability audit pass. Matching
  sandboxed Electron base/fix flows verify the external handoff and explicit
  Browser action with zero JavaScript errors; captures are registered with the
  implementation session. The task report records broader CI-selection results
  and exact gaps. Hosted workflows are manually disabled; native Windows/macOS
  and a live remote-provider turn are not claimed verified.

## Agent CLI launch under inotify pressure (2026-11-27)

- `683fc95710` replaces each filesystem CLI call's response watcher with a
  cancellable 50 ms check of its own atomic reply file. The daemon's shared
  request watcher remains. Concurrent sandbox commands no longer need new
  per-user inotify instances, avoiding the intermittent launch error that
  re-saving a work item merely retried. Keep the confined signed envelopes,
  nonce/replay journal, cancellation and socket-fallback boundaries on merges.
- The Linux regression denies `inotify_init1` with `EMFILE` in a CLI child only,
  reproduces the exact original error before the fix, and verifies one launch
  with the saved attempt and complete mailbox cleanup afterward. Concurrent
  reply routing and the existing cancellation/lost-response regressions pass.
- Complete transport race tests, Linux CLI E2E, private-profile boundary tests,
  real Codex worker/reviewer sandbox smoke, both daemon builds, vet, SQL/API
  regeneration without drift and Windows/macOS transport cross-compiles pass.
  Full pinned lint matches all 18 findings on untouched base `4a8e2c651e`.
- Full backend race runs were attempted, then deferred for the shared broad-Go
  slot after temporary-filesystem quota failures. Docker access and native
  Windows/macOS execution are unavailable; all hosted workflows are disabled.
  These are recorded gaps, not passing checks. The session's registered report
  records validation and review status. No live daemon was deployed. The updated
  bundled CLI must be used; pinned old release paths retain the old behavior.
  The thin desktop, API/schema, listener/authentication and limits are unchanged.

## Markdown reading width and embedded images (2026-11-27)

- `146c48fbad` makes Markdown documents follow the thin client's saved Chat width
  preset: Normal, Wide, Wider or Full width. The shell publishes the existing
  width variable on the document root so expanded artifact/file portals inherit
  it too. Shared Markdown retains its previous width when no preference is set
  by the shell; upstream builds keep their existing behavior.
- Embedded document images open the existing Chat image dialog by click or
  keyboard, with Escape and the close button dismissing it. Relative workspace,
  snapshot and artifact image resolution stays on the existing host boundary;
  failed sources retain alt text and thumbnails stay inert. Linked pictures open
  the image viewer without nesting a button in a link.
- Preserve the shared Markdown renderer/image seams and the shell root variable
  when merging upstream. No API, preload, network, filesystem or execution
  capability is added.
- Focused tests (33), all thin tests (288), both TypeScript checks, Linux thin
  packaging and capability audit pass. Sandboxed native before/after checks
  measure 832px before and 1600px after at Full width, verify every preset,
  saved preference reload, and image mouse/keyboard dismissal. The complete
  upstream frontend and renderer smoke results are recorded in the task's
  registered validation report; repository Actions is disabled at verification.
- Rebase onto `cdd8b5eca7` preserves both independent desktop smoke branches:
  readable coordination posts from main and this PR's Markdown/image checks.
  The shared insertion point was the only conflict; the document implementation
  is unchanged. The original implementation was `fa800df8c9` before replay.
- Review follow-up detects image descendants beneath emphasis, strong and
  nested inline formatting, keeping their zoom buttons out of external links.
  Three formatted cases fail before the fix and pass with recursive detection.
- Rebase/review validation: 36 focused tests, all 327 thin tests, both TypeScript
  checks and Linux package/audit pass. Both retained native smoke branches pass
  with no renderer page errors; the broader initial-run gaps above remain.

## Work item defaults (2026-11-27)

- `83a6bb32dd` refreshes clean defaults forms when a background refetch
  replaces cached data, updating both the draft and saved baseline. Unsaved
  edits and pending saves remain protected. Regressions seed stale cached
  settings, deliver changed daemon defaults and verify that an interface-only
  save preserves the newly disabled Auto merge choice and other fresh settings.
  A separate deferred-refetch test retains dirty edits. All 268 thin tests and
  both TypeScript checks pass.
- `7c8043a9c0` adds host-menu **Work item defaults**, copied into the typed remote
  project config at creation, and **Project settings → Work items** for later
  project overrides. Both editors reuse the New work item launch controls.
  Explicit review/merge off choices and empty task-agent lists survive; saved
  items, idempotent retries and open navigation drafts retain their settings.
- Preserve `ProjectConfig.workQueueDefaults`, the CLI mirror, queue-service
  precedence, generated API types, settings capability flag and the thin
  template/cache/navigation seams on upstream merges. New-project copying and
  project saves reject older daemons rather than silently dropping templates.
  Model preparation respects host-disabled models inside each copied role.
- Host templates stay in verified-host-scoped desktop preferences. Project
  copies use the existing authenticated config API and JSON storage; no new
  route, migration, listener, local execution or desktop authority is added.
  Deploy the compatible daemon before using the new controls. See
  [work queues](WORK-QUEUE.md) for precedence and legacy fallback behavior.
- Thin tests, both TypeScript checks, complete normal-profile domain/queue/HTTP
  suites, affected race checks and vet, and pinned changed-code lint pass.
  Linux packaging, the capability audit and sandboxed native before/after
  captures pass; the native flow verifies saving both levels and submitting the
  project defaults. Final validation details and screenshots are registered in
  the implementation session.
- Full backend testing also encounters existing session-import and credential
  lookup failures reproduced on the untouched base, plus missing `zsh`.
  Broad `ao_local` HTTP tests retain upstream expectations for deliberately
  excluded browser/Cloud capabilities and fail at the profile fence. Full
  frontend testing exposes upstream browser-import/native-binding and shell
  fixture failures and was stopped after remaining unfinished. These checks
  are not marked passed. Hosted Actions remains
  intentionally disabled; native platform CI and bundle checks are unavailable.

## Direct host project navigation (2026-11-27)

- `ea33a1b50f` removes each host's collapsible Projects section. Project rows
  are direct host children after Sessions; host, Sessions and individual project
  expansion, route reveal and search behavior remain independent. Obsolete saved
  Projects collapse keys do not hide projects.
- The host **⋮** menu adds **New project**. Hosts with no projects show
  **+ Add project** after Sessions; search-filtered projects do not trigger that
  shortcut. Both actions retain the owning host's remote creation flow and
  project defaults, and are disabled while disconnected. Keep the creation flow
  outside the dropdown so menu dismissal cannot unmount its dialogs.
- All 255 thin tests, frontend/E2E TypeScript checks, Linux thin packaging and
  capability audit, and the three Electron API-origin boundary tests pass.
  Matching sandboxed native captures exercise populated/empty hosts and menus;
  creation on a nonselected or collapsed host, remote folder ownership and
  reopening after cancellation pass with zero renderer errors. Screenshots are
  registered session artifacts, not committed assets.
- Complete frontend suite: 839 files and 15,169 tests pass; four failures in
  upstream startup, harness version formatting, localization coverage and the
  host-bundle fixture all reproduce on untouched base `60458a1655`. Ten tests
  are skipped. Renderer smoke passes 188 cases; its windowed chat-settling
  failure also reproduces on that base. These broad suites are not marked green.
- Windows/macOS packaging, full daemon-bundle and browser-runtime integration
  are not local passes. Repository workflows are disabled at verification time;
  no remote CI result is claimed. See the task's registered validation report.
- `21de11f823` guards both project creation entry points with the shared setup
  pending state, including a synchronous Shell check for stale callbacks. This
  retains the original mounted flow, retry UI and prepared-clone recovery while
  registration/initialization is pending. The bug reproduces at `9fd48688e8` in
  both deferred unit cases and sandboxed Electron. All 258 thin tests, 125 shared
  creation/clone tests, both TypeScript checks, package/audit and native delayed
  failure recovery pass. Native retry reuses one clone for two registrations;
  Keep checkout succeeds and both host B actions work again after settling.
- Rebase onto private main `fc755fffe1` retains both this section and Work item
  defaults above. Navigation replays as `b184bd2d96` and the pending-flow guard as
  `a7fe1b4fb1`. Host menus include both New project and Work item defaults;
  new projects still copy only their host's work-item template. The combined
  Shell fixture uses the real defaults resolver alongside clone recovery tests.
  All 287 thin tests, 51 focused Shell/sidebar tests, both TypeScript checks,
  Linux package/audit and all three native navigation, pending-recovery and
  work-item-defaults flows pass on the combined tree. Earlier broad-suite and
  hosted-CI gaps remain documented rather than treated as current passes.
- Preserve the additive thin sidebar/Shell seams and native fixture when merging
  upstream. No daemon/API, preload, execution or network capability is added.

## Project orchestrator context controls (2026-11-27)

- `4dedbc8ac0` adds **Remind orchestrator** and confirmed **Reset orchestrator…**
  to live remote project orchestrator menus. Reminders use the daemon's current
  spawn/restore instruction builder and normal message queue; reset reuses clean
  orchestrator replacement, project launch defaults and host-scoped navigation.
  Old conversation history is retained. `/compact` and Remind remain separate
  operations.
- Chat hides and refuses `/new` and `/clear`, including manually typed commands,
  arguments, case variants and structured text. Drafts remain editable; native
  Terminal commands are unaffected. Preserve the shared menu/composer seams and
  daemon Chat guards when merging upstream. See [context controls](ORCHESTRATOR-CONTEXT.md).
- All 227 thin tests, 291 shared composer/menu tests, both TypeScript checks,
  focused private-daemon regressions, 9 bundle-script tests and Go vet pass.
  Changed-code lint reports zero issues; full lint retains unrelated baseline
  findings. The Linux package and capability audit pass. Isolated sandboxed
  Electron captures cover the before/after menu, reminder delivery, cancelled
  reset, blocked `/clear` retaining its draft, and fresh-session navigation.
- Broader backend runs encountered inherited live agent-CLI environment,
  host disk-quota failures and existing private-profile test expectations; two
  private-profile failures reproduce on the untouched base. They are not marked
  passed. Platform packaging and complete daemon-bundle checks run in private CI.
  Native screenshots are registered with this implementation session rather
  than committed. Reminders require the updated daemon; no deployment, new
  listener, authentication, desktop execution or IPC capability is introduced.
- `6b4eda23a8` corrects the confirmation to promise retained conversation history
  without claiming the worker-only archive browser lists retired orchestrators.
  The native fixture now waits for menu-close completion before reopening.
- `5775c1122e` removes the temporary ncurses source-URL change from `c188d338f8`.
  Shared build-source proposals stay separate from Reset/Remind; the final tmux
  source, version and checksum match the current private base.
- `f6398d91e9` validates queued replacements before persistence, including
  retained text blocks. Older queued reset commands fail at drain time without
  blocking later safe work; provider dispatch rejects retained retry input too.
  Fake-provider regressions cover both `/clear` and `/new`, unchanged rejected
  edits, retained queue entries, automation batches and replay, with an HTTP
  refusal-envelope regression. No native Terminal behavior changes.
- Merge from private main `fdcadf6c31` retains Global Settings, explicit Board
  navigation, work-queue drafts and Claude Monitor facts. Resolve the native
  smoke fixture by preserving the independent Orchestrator and Monitor flows;
  keep the reset dialog mounted alongside Global Settings. Both change-ledger
  sections remain intact, and the shared tmux source/version/hash are unchanged.

## Global Settings dialog (2026-11-27)

- `93dd7037df` replaces the thin sidebar's Appearance footer with Settings.
  It opens the shared project-settings dialog layout with Appearance and Remote
  hosts sections, keeping the current page behind it. Appearance retains the
  desktop's theme and chat-width preferences; Remote hosts retains the existing
  authenticated pairing, editing and forgetting controls. Host menus no longer
  contain Remote hosts. With no saved hosts, Add remote host opens that section
  directly; forgetting the final host leaves setup accessible through Settings.
- Preserve the thin-only settings component and the shared dialog's optional
  navigation label/description when merging upstream. Project dialogs retain
  their existing defaults. Host-specific defaults, archive and harness pages
  remain separate. No daemon API, preload capability, local execution, Cloud,
  telemetry or network permission is added.
- `50e85f5917` preserves a covered project and its unsaved draft when Settings
  is opened from the project's Harnesses recovery page. The shell regression
  verifies that the project editor stays mounted through both global sections
  and returns on close; the native fixture also exercises the recovery route.
- `6e965531ec` merges private main `627f68cfb5`, preserving its explicit Board
  navigation and inert project labels. The Board test uses the retained Harnesses
  panel instead of the removed Appearance page and verifies that the global
  Settings dialog leaves the underlying Board selection intact.
- All 229 thin tests, frontend and E2E typechecks, thin packaging/audit and the
  three real Electron API-boundary tests pass on Node 24.22.3. The focused native
  settings fixture verifies first pairing, editing, forgetting the final host,
  width changes, preserved route, Escape dismissal and restored footer focus.
  Native before/after screenshots use identical fixture data and window sizes.
  Full-suite results and environment gaps are recorded in the task/PR report.

## New work item navigation drafts (2026-11-27)

- `58f65bb18d` retains a New work item draft in a thin-only renderer store keyed
  by verified host ID and project ID. Returning to Work queue reopens the editor
  with its exact prompt, lane, lead/reviewer settings, task-agent presets and
  automatic review/merge choices. Changed project defaults do not replace it.
- Cancel, Close and Escape discard it. Successful submission clears only the
  matching draft, even after navigation; a late response cannot erase a newer
  draft. Failed submissions preserve the stable client request ID for retries.
  Drafts are memory-only, so renderer reload or desktop shutdown clears them.
- `68f49a91ed` additionally retains pending submission state and failures with
  the draft. Prompt/settings edits and closing stay blocked across navigation
  until the response settles. The store also rejects picker updates while
  submitting. Deferred success/failure tests reproduce the reviewed race,
  attempt prompt/lane/interface/review/merge edits without cancelling first,
  and verify successful clearing or visible failure with the same retry ID.
  The native fixture defers its POST across sidebar navigation and checks the
  restored form's lock before releasing the response.
- Preserve this UI store and functional settings updates on upstream merges.
  No daemon storage, API, IPC, local execution or desktop capability is added;
  saved work items retain their existing edit/read-only behavior.
- All 197 thin tests, 44 shared picker/preset tests and frontend typecheck pass
  on pinned Node 24.22.3. The native queue fixture exercises leaving through
  project navigation, restoring the form and clearing it after submission.

## New work item automation defaults (2026-11-27)

- `3bd0c94908` defaults Automatic review and Auto merge on in the thin client's
  New work item editor, even when inherited project defaults are off. Either
  choice can be disabled before saving. Hosts without automatic merge support
  keep that option off and unavailable.
- Editing existing items preserves their saved settings, including false or
  absent Auto merge. Keep this creation-only initializer and the host capability
  guard when reconciling upstream. The daemon/API defaults and merge guards are
  unchanged. Component tests cover defaults, opt-out and saved choices; the
  sandboxed Electron queue fixture now checks the initial enabled state.

## CLI transport and cancelled-task rollout (2026-11-27)

- PRs #6/#7 are merged, with all private platform and daemon bundle checks green.
  Both local and ASB daemons run main `4da037c484`; the thin client is rebuilt,
  audited and restarted. Existing data, settings, pairings and provider history
  are verified; the requested cancelled navigation session is archived with its
  artifacts/history retained and its clean checkout snapshotted before release.
- [AGENT-CLI-TRANSPORT.md](AGENT-CLI-TRANSPORT.md) records exact binaries, bundle,
  backups, native CLI checks, client/cache preservation and merge invariants.
  Local main tracks private origin; its former upstream tip remains a backup
  branch. This documentation-only follow-up does not require another deployment.

## Sandbox-compatible agent CLI (2026-11-26)

- Follow-up `a4786fe059` permits only exact POST Stop/Archive routes through
  input fences. A cancelled queue lead was otherwise reported as a read-only
  task agent and could not be archived. Send, Resume, Restore, settings and
  interface changes remain fenced; lifecycle/worktree safety checks remain in
  their existing services. See WORK-QUEUE.md for the regression and merge seam.

- `9068a26744` adds the private, authenticated CLI IPC transport and removes the
  five queue MCP workarounds. Codex, Claude Code, OpenCode and dsh use ordinary
  `ao` commands in Chat/Terminal launch and restore paths, including native
  reviewers. HTML/browser tools and scoped queue services remain. `e44276751d`
  additionally confines standalone archive metadata to its own task.
- Keep the launch wiring in `ao_local`, the private mailbox grants, signed
  session/reviewer identities, durable dispatch receipts and existing service
  fences. No general network/sandbox relaxation, TCP listener, desktop execution
  or provider-secret persistence is added. See
  [AGENT-CLI-TRANSPORT.md](AGENT-CLI-TRANSPORT.md) for the exact security contract.
- `917e036f5e` and `42d7269199` align native E2E expectations with namespace-safe
  liveness checks: an inaccessible PID and unreachable endpoint do not authorize
  deleting an unverified run file. `a91a77f06f` corrects the existing OpenCode 2
  restore-matrix fixture to use its current ID/directory/event export format.
- Real Codex Linux worker/read-only reviewer shell checks pass, including review
  submission. All four real Chat harnesses pass read-only CLI checks against an
  isolated ASB daemon. That fixture is stopped; ASB production is unchanged.
- The local daemon runs `e44276751d` with eight sessions, native identities,
  settings, transcripts, saved reviews and all 161 artifact hashes preserved.
  Five idle controllers were refreshed without sending a prompt. CLI E2E,
  affected Go suites/races, private boundary checks, 178 thin tests and typecheck
  pass. The implementation record distinguishes existing broad-suite/lint and
  native-platform/container gaps from those passes.
- Private PR #6 retains the normal PR workflow. After the repository transfer,
  restore only the previously owner-authorized **Private test builds** and
  **Private ASB bundle** workflow selection; the remaining workflows stay off.
  A pre-transport provider needs an idle Stop/Resume to acquire credentials;
  preserve active work until it can be refreshed.

## Private repository transfer (2026-11-26)

- The owner transferred the private copy from `nathjw/agent-orchestrator` to
  `nathanw-io/agent-orchestrator`. The clone's shared `origin` fetch/push URL now
  uses `https://github.com/nathanw-io/agent-orchestrator.git`; linked worktrees
  inherit it. Branch tracking and the disabled upstream push URL are retained.
- Current repository/build-guide links and historical evidence URLs use the new
  address. Historical descriptions retain the owner at the time of the work.
  Fetch and authenticated repository identity/privacy checks pass. No workflow,
  credential, daemon binary or desktop capability changes are required.

## Private build workflows selectively enabled (2026-11-26)

- The owner requested enabling only **Private test builds** and **Private ASB
  bundle**, with a feature-branch push and PR. GitHub reports these two workflows
  active and repository Actions enabled; the other 21 workflows stay disabled.
- The existing workflow definitions from `70189aab9c` and `4ffa7a67d9` are retained.
  This documentation branch starts at main's shutdown record `7b51914547`; its
  watched build-guide change starts the combined ready-PR build after publication.
- Workflow enabled state lives in GitHub settings. Source, host navigation and
  the thin-client/private-daemon boundaries remain intact. The earlier all-off
  entry below is the historical pause superseded by this selected activation.
- The initial PR run stopped before jobs because the dependency policy was
  `local_only`. The owner explicitly approved `allowed_actions: all`; both
  private workflows remain active and the other 21 remain disabled. Their
  existing action SHA pins are preserved.
- Main `716e879591` is merged into the branch, preserving both the queue
  follow-through entries and these activation notes. The PR's own changes
  remain documentation-only against that current main.

## Queue workflow follow-through

- `bd45d7be00` supplies explicit queue publishing/review context to the saved lead
  and supervision context to its orchestrator. Generic freeform sessions and
  extra agents retain their own scope; direct human restrictions and normal
  harness approvals still win. Existing accepted launch payloads are preserved.
- Scoped inspection, registered-artifact reading, corrective messaging and PR
  tracking use the existing AO tool server. Corrections target only the saved
  lead, require idempotent request identity and always subscribe to completion.
  Terminal orchestration uses the pinned CLI equivalent. PR claim retains
  repository/ownership checks and disables takeover; it does not push or merge.
- Durable settled work with no PR or a known PR/review blocker produces Needs
  attention and one notice per actual request/PR boundary. The lane stays held.
  Unknown, active, interrupted and waiting-input states cannot prove completion.
  Preserve Stop/cancel fences, immutable accepted requests, existing review/merge
  gates and the exclusion of attention records from child settlement.
- Merge seams: queue runtime/scheduler, coordination ownership query, private
  standing prompts, CLI/MCP/controller contracts and generated API/SQL. No new
  listener, migration, generic executor, approval bypass or desktop runtime.
  Complete affected suites, private-profile checks, races, vet, pinned lint and
  frontend typecheck pass. The local daemon is updated with history/settings
  preserved; an actual attention-to-existing-lead follow-up was verified.
  See [the implementation record](QUEUE-FOLLOW-THROUGH.md) for deployment and
  the historical direct-to-main completion limitation.

## All GitHub Actions paused (2026-11-26)

- The owner requested disabling all automation and recording the pause on
  private `main`. GitHub now reports repository Actions `enabled: false` and
  all 23 registered workflows `disabled_manually`. This includes the private
  build workflows introduced by `70189aab9c` and `4ffa7a67d9`.
- The enabled state is a GitHub setting. Workflow definitions, their triggers,
  navigation changes and the private build boundaries are preserved. The Git
  update documents the pause; future activation needs an explicit owner request.
- The documentation branch starts at verified main `2c6caa2dd6`. The prepared
  incident recovery commit remains local. Exact server-state and source checks
  are recorded in VALIDATION.md.

## Private desktop and daemon test builds

- `70189aab9c` adds the manual **Private test builds** workflow. Both components
  default on: native thin desktops for Linux x64, Windows x64 and both Mac
  architectures, plus the existing complete `ao_local` Linux x64 daemon bundle.
- Desktop jobs use only the locked frontend/shared UI installs and `thin:*`
  build boundary, then audit the result. Downloads retain the launchers, isolated
  profile, sandbox helper, source identity and checksums. Archive before upload
  to preserve Unix executable permissions and macOS app bundles.
- The existing private daemon workflow gains `workflow_call`; retain its manual
  entry, Docker builder, component smoke and separate artifact. No release,
  deployment, signing credential, Cloud configuration or desktop execution
  capability is added. All action references are commit-pinned; artifacts expire
  after seven days. Keep the upstream full-desktop conductor workflow separate.
- Follow-up `4ffa7a67d9` adds relevant ready-PR triggers to `main`, preserving
  manual component selection and skipping drafts. Both components run on PRs;
  record GitHub's tested merge commit in artifacts. Current private `main` merged
  cleanly before publication, preserving its host-grouped sidebar and ledger.
- Local Linux packaging/archive checks and the relevant suites pass; exact
  checks and remaining native/hosted gaps are in VALIDATION.md. Repository
  Actions settings remain disabled; enabling them is a separate setting change.

## Codex Chat queue launches with Auto permissions

- `e12a3f799d` adds the narrow `work_queue_launch` tool to the existing stdio AO
  server. Codex Chat startup supplies its exact item/attempt arguments instead
  of running a CLI in the shell sandbox, which can hide the healthy host daemon's
  PID/network namespace and incorrectly report a stale run file. Terminal and
  other harness startup retain their pinned executable; saved dispatches remain
  byte-identical and explicit Retry creates a fresh attempt.
- Both launch paths share the same daemon HTTP helper. Caller identity comes
  from `AO_SESSION_ID`; tool arguments cannot rewrite prompt/settings or supply
  another caller. Keep bounded/strict arguments and the existing attempt,
  orchestrator, stopped/cancelled queue and duplicate-create fences. This is
  neither a shell executor nor an arbitrary CLI/API bridge. No approval mode,
  listener, browser capability or desktop artifact changes.
- Complete affected CLI, queue, coordination, session-manager and controller
  suites, targeted private-profile/race checks, vet and pinned new-code lint pass.
  The local daemon is updated and its idle Codex conversation restored with
  history and Auto permissions preserved. Its new tool is available; an actual
  stale-attempt call is rejected without starting work. After the owner authorized
  Retry with Auto merge, the original item started `agent-orchestrator-2` in about
  12 seconds through one completed MCP launch call. Its saved prompt/settings and
  automatic review/merge choices remain intact; the worker is active and the item
  is Running. See WORK-QUEUE.md and DAEMON.md for the rollout and backup.

## Separately managed same-host daemon

- `da6c055163` adds `ao remote-host enable --loopback-only` and its primary-only
  control API. Reuse the authenticated secondary listener's existing
  `StartLoopback`, device pairing, expected-host guard and control-route fence.
  Persist both `LoopbackOnly` and `NoPublicTunnel`; restart and credential rotation
  must never widen the bind or launch a connector. Refuse to relabel an already
  LAN-bound listener. CLI status prints the local address without tunnel advice.
- The owner explicitly authorized an independently managed daemon on the desktop
  machine. Keep the desktop's execution exclusions: it connects through ordinary
  explicit host pairing and never starts, adopts or shuts down that daemon.
  This daemon's agents have the local user's authority outside ASB.
- Installed under `~/.ao/local-host` as `ao-host.service`, using separate data and
  the existing private ACP/Node/tmux runtime. Local Browser uses an explicitly
  selected system Chrome with daemon-owned state. ASB remains on port 3012;
  authenticated local access binds only `127.0.0.1:3011`.
- Complete CLI/HTTP/API/mobile-bridge suites, private-profile restrictions,
  targeted races, vet, pinned new-code lint, desktop typecheck and all 163 thin
  tests pass. Actual code exchange, device access after restart, identity/control
  fences and the existing ASB connection pass; the verification device was
  revoked and no agent prompt was sent. No desktop rebuild was needed.

## Codex reviewer approval settings

- `91e93324f3` honors explicit Codex reviewer approvals in Chat and fresh/restored
  Terminal launches. Missing/default stays read-only; Bypass uses the native full
  access policy only when explicitly configured. Do not infer Bypass from an OS
  sandbox error or copy the worker's approvals into an implicit reviewer.
- `52c3dbe7e4` carries the matching selected reviewer's approval setting through
  startup recovery. Review identity/model/effort still come from its own saved
  history; changing the selected harness never retargets an older reviewer.
  Keep OpenCode's absent-policy restore behavior. Chat restores correct older
  hard-coded Auto values from an explicit reviewer launch configuration.
- Merge seams: Codex reviewer adapter, daemon Chat wrapper, Chat's review-owner
  policy resolution and review-engine recovery. No schema, desktop capability,
  kernel setting, listener authentication or ASB egress change is involved.

## Project work queues

- Per-item Auto merge: `816ebbd9b2`; confirmed-empty checks, bounded retries and
  missing-local-write coverage: `a19a700497`. Existing/new items default off and
  false is omitted from settings JSON to preserve legacy create fingerprints.
  Pending items can edit it; admitted items keep frozen settings. Auto merge
  completes only after every tracked PR is confirmed merged and owned work settles.
- Reuse the host PR ActionService and default squash method. Its fresh CI,
  review, conflict, stack and expected-head guards remain. BeforeMerge rechecks
  current item/queue intent, ownership and readiness after the provider reads;
  preserve its nil/default manual-call behavior and JSON exclusion. New service
  construction happens before queue startup so the dependency is available.
- The explicit opt-in permits the existing conservative no-checks path only
  after provider-confirmed zero started checks/statuses and a known age of two
  minutes. No force/admin merge or CLI-policy change. Per-item retry backoff
  prevents unrelated CDC traffic repeatedly fetching SCM; merged facts still
  complete immediately and explicit Retry clears the cache.
- Merge seams: domain settings/summary and generated API, queue runtime/scheduler,
  the PR pre-mutation callback, daemon wiring and the thin WorkQueue surface.
  Auto merge capability is advertised so older hosts keep the checkbox disabled.
  Cards show the saved choice and completed opted-in items read Merged. No local
  execution/IPC, Cloud, new listener or migration is introduced. Validation and
  the preserved-state ASB deployment are recorded in WORK-QUEUE.md and DAEMON.md.

- Work-item picker fix `ee12c4b7b0` merges lead/reviewer edits into current React
  state. Shared model controls can issue model, mode-clear and effort callbacks
  together; do not replace these functional updates with captured role objects.
  Harness changes retain approvals while allowing the new catalog default to
  persist. Real picker regression tests and the native queue fixture cover
  changing both models/harnesses, selected effort and successful submission.
  This is renderer-only; the existing private daemon remains compatible.

- Storage plan `224a5ea2dc`, transactional persistence `426661a768`, implementation
  `a38b68ed42`. `WORK-QUEUE.md` records the workflow, API/runtime seams and evidence.
  Preserve the owner-confirmed Ready-to-merge completion policy, current-head
  review evidence, sequential lane reservations and the single project startup
  constraint. Do not replace daemon events with agent pings or UI polling.
- Frozen per-item lead, task-agent preset and reviewer settings seed ordinary
  sessions before launch. Keep exact effort/approval intent, per-session reviewer
  overrides, queue-scoped preset discovery and ordinary spawn idempotency.
- Stop/cancel uses existing scoped process shutdown and input fences. Preserve
  captured controllers, request continuations and exact-result forwarding so saved
  joins receive one correct callback after resumed work. Startup attempts and
  revisions fence late commands and writes; uncertain provider delivery never
  authorizes a duplicate lead. Queue state is not a stored session display status.
- New tables/triggers are additive. Queue changes use the existing CDC envelope
  with `workQueueChanged:true`; the shared event history remains untouched.
  The thin renderer adds only remote API/UI surfaces and keeps Artifacts first,
  Orchestrator second and Work queue third. No desktop execution or Cloud path
  is restored. Preserve upstream source and its excluded-capability tests.
- Native testing found a reconnect-time client construction bug; ASB testing
  found asynchronous orchestrator publication ahead of input readiness. Both
  have explicit regression tests and follow-up fixes. Restart checkpoints retain
  desired Running/Stopped intent and adopt known live controllers without treating
  unknown probes as proof of death. Follow-ups: `617f3e77a3` fixes startup/reconnect and checkpoints restart intent;
  `2cd2c8147a` adopts live native work without replay; `098c78eff8` keeps retries
  explicit and fences uncertain input. `b71d2f7bd7` pins startup to the current executable for preserved older
  orchestrators without changing saved receipt bytes or resetting sessions.
  Production runs `b71d2f7bd7`; native
  Electron, real OpenCode and DSH/restart evaluations pass. The default queue is
  stopped and existing data/pairings are preserved. Exact evidence and reproduced
  pre-existing test gaps are in WORK-QUEUE.md.

## Scoped agent stop controls

- Implemented in `934b26c148`. Stop one agent or all agents in a task, project
  or host through overflow menus. Group scopes include reviewers and additional
  task agents; history, workspaces, native identities and artifacts stay intact.
  Reuse the existing ExitAgent fence/controller shutdown, cancel queued prompts
  and stop callers before children, with a second membership read for late spawns.
- Explicitly exited callers are also fenced from deferred coordination dispatch
  and saved joins; completion notifications remain pending until an explicit
  resume. Do not reintroduce automatic restart through an alternative send path.
- Results distinguish confirmed/already stopped agents from failures. Keep the
  outside-menu confirmation/result dialog, safe error codes, owning-host routing
  and retry. Failed/unknown runtime probes must never count as a successful stop.
- Full lifecycle/chat/coordination/HTTP suites, new race regressions, 197 affected
  frontend tests, typecheck, schema drift and pinned new-code lint passed. Native
  UI/ASB integration remains part of this goal's final evaluation and rollout.

## OpenCode question forms

- Implemented in `4f3659c616`. Recognize OpenCode's paired `qN` / `qN_custom`
  choices, mark only genuine alternate-answer fields and reuse the shared paged
  form/history UI. Preserve provider field identifiers and metadata. Regression
  tests cover required Other answers, multiple selection and unrelated fields.
- The installed OpenCode 2.1.4 can reject forms before contacting AO, including
  harmless credential-word false positives. ACP-only recovery guidance suggests
  one neutral-wording retry then a normal reply, without soliciting credentials
  or bypassing the native filter. No model call is added by AO. Diagnosis and
  the primary upstream source are in INSPECTION-AND-CONTROL.md.
- Full affected ACP/OpenCode adapter suites, 36 question UI tests and frontend
  typecheck passed. Required harness-specific scope is Claude Code, OpenCode and
  dsh; Claude alone is required for cost. Keep other generic harness behavior.

## Recorded standalone file changes

- Implemented in `6ee278e222`. Completed session-attributed edits outside the
  scratch workspace resolve to bounded read-only recorded snapshots. No live
  arbitrary host file access is added. Preserve exact session/path attribution,
  revision fences, size limits and the UI's no-watch/no-preview/no-edit boundary.
- Merge seams: workspace resolution/file/revision services, one generated SQL
  lookup and the optional `recordedChange` file source. The generated API adds
  only a resolution kind. No migration or filesystem-root expansion is needed.
- Full ordinary session/store/HTTP suites, private session/store and applicable
  HTTP cases, 596 affected frontend tests, typecheck and pinned new-code lint
  passed. Full upstream private HTTP expectations for excluded capabilities
  remain an explicit validation gap; see INSPECTION-AND-CONTROL.md.

## Artifact links and Markdown headings

- Implemented in `2721c5db20`. Artifact Markdown retains 14px body text with a
  clearer 20/18/16px heading hierarchy. Scope stays on thin artifact documents.
- Remote links absent from the sidebar are verified with their owning daemon's
  session API, including project/ID checks. Task-agent artifacts open that
  child's artifact library directly; they no longer rely on the lead's artifact
  inspector. Deep links preserve owner/path, including archived output, while
  ordinary session artifact behavior stays unchanged. Terminated task-agent
  surfaces remain read-only.
- Merge seams: `use-session-link-navigation.ts`, optional parent identity in
  `session-links.ts`, thin artifact route/search props and the artifact CSS.
  No browser capability, new IPC, local execution or daemon route was added.
- 192 affected thin/link tests and frontend typecheck passed. Wider goal checks
  and native review are tracked in INSPECTION-AND-CONTROL.md and VALIDATION.md.

## Native Claude cost before prompt completion

- Implemented in `235e869f36`, with client freshness/quiet-turn follow-up
  `c68998c514`. The owner's real `claude-opus-5-5` session had
  transcript usage but no matching helper price, so the first estimate waited
  for the final result. Native cost also waited behind the context snapshot,
  and an older API reading could hide a newer streamed total in the client.
- `frontend/scripts/build-acp-runtime-helpers.mjs` adds a guarded patch for the
  pinned SDK's optional structured usage reader. Assistant/stream-stop events
  coalesce reads with one in flight, a two-second timeout, unchanged-value
  suppression and result/controller revision guards. Unsupported APIs use the
  existing transcript/result fallback; provider exception text is discarded.
- Final cost publishes before the asynchronous context query, whose later
  update carries context only. `SessionCostMeter` shows streamed native totals
  immediately while retaining authoritative proxy/helper pricing. Existing
  credentials, rates and accounting stay on the daemon host. No desktop
  execution, telemetry, local daemon, provider SDK or provider network access
  is added; no storage/API contract changes.
- `c68998c514` polls quiet running turns once per second and records the native
  reading revision at API request start. A newer streamed total wins over an
  older in-flight response; a subsequent fresh API total wins over a stale chat
  snapshot, including legitimate lower totals. Unsupported endpoints still stop
  polling, idle polling stays at 30 seconds, and no model price is inferred by
  the renderer.
- Upgrade seam: recheck both exact-match runtime patches and the experimental
  SDK method when updating Claude/ACP. Rebuild the complete ASB runtime bundle;
  a daemon-only rebuild cannot install this fix. Detail/evidence:
  [SESSION-COST.md](SESSION-COST.md), VALIDATION.md and DAEMON.md.

## Baseline

- Upstream: `v0.15.3` / `dec37bc994`.
- Private origin: `nathjw/agent-orchestrator`; public source retained as `upstream`.
- Implementation ledger: no trims applied when this file is first committed.

Subsequent entries will include implementing commit, affected paths, removed
behavior, reused upstream boundaries, tests, known limitations, and merge notes.

## Plan and account-free host transport

- Plan commit: `7651f5b3cc` (`docs: plan remote-only desktop thin client`), pushed
  before implementation.
- Implementing trim: `19506ff5d2` (`feat: add account-free thin client host connections`).
- Paths: `frontend/src/thin-client/hosts.ts` and its tests.
- Removes dependency on `remotes-main.ts`'s AO account requirement, account host
  directory, and local-daemon identity. Does not fabricate a Cloud session.
- Reuses upstream `remote-request`, `remote-registry`, `remotes-store`, and
  password-free renderer views. Preserves per-device token exchange, exact
  host identity/version checks, credential downgrade restrictions, and retry
  after spending a one-time pairing code.
- Validation: 6 new tests, plus existing request/registry/store/IPC suites;
  72 tests passed across 5 files.
- Merge note: review upstream changes to pairing, device token rollback/revoke
  behavior, registry lifecycle, and credential storage against this adapter.

## Separate remote-only application and privacy boundary

- Implementing trim: `0524c208b7` (`feat: build a remote-only desktop without a local daemon`).
- Dedicated entry points: `frontend/src/thin-client/main.ts`, `preload.ts`, and
  `renderer/`, with `forge.thin-client.config.ts`, `vite.thin.*.config.ts`, and
  `scripts/thin-client.mjs`. No upstream desktop main or preload is imported.
- A separate route tree contains home, new remote chat, and host-qualified
  project/session routes only. It lazily reuses upstream session/chat/terminal
  and board components, remote project creation, project settings, and remote
  agent configuration. Its own shell never offers a local execution target.
- The main process provides named, origin/frame-checked host/preference/copy/link
  IPC operations. No generic IPC, daemon controls, command execution, local file
  operations, editor launches, telemetry, Cloud sign-in, or updates are exposed.
- The renderer network filter admits only app assets and live token-bearing
  proxies. CSP, sandbox/context isolation, denied permissions/downloads, blocked
  popups/navigation, HTTP(S)-only external links, and packaging fuses constrain
  local authority. Embedded browser/automation is replaced by a disabled view.
- The centralized replacement manifest in `vite.thin.renderer.config.ts`
  replaces telemetry, error reporting, Cloud session/client hooks, and the
  browser panel at build time. Original source implementations/tests remain
  untouched for merging and normal upstream builds.
- Shared source seams: four small renderer guards/bridge adaptation in
  `api-client.ts`, `bridge.ts`, `useWorkspaceQuery.ts`, `useSettings.ts`; Forge's
  profile selector; and additive package scripts. The API guard rejects local
  calls even when an explicit API URL is provided. Global settings become local
  presentation defaults; explicit host settings still query the upstream daemon.
- Validation at this commit: frontend typecheck passed; 25 thin tests passed;
  initial Linux package built and archive contained only renderer/main/preload
  assets plus package metadata, with no daemon or agent runtime tree. Later
  validation updates below record real Electron and broader suite results.
- Merge notes: preserve all IPC/network/CSP boundaries and explicit host IDs;
  update reused component props and the replacement exports when upstream
  changes them. Never remove a guard merely because an old local flow fails in
  the thin build. Review any new default/unscoped HTTP calls as local capability
  regressions. See `SECURITY.md` for remaining authority and privacy scope.

## Completed browser-hook removal and artifact auditing

- Implementing commit: `abaf32d652` (`fix: finish browser ablation and verify thin client boundaries`).
- The native desktop check exposed two integration requirements hidden by the
  component-level mocks: shared sessions need `SessionTopbarProvider`, and the
  upstream `useBrowserView` hook accesses native browser events even when the
  browser panel is absent. The thin root now supplies the provider and the
  build replaces the browser hook with an inert model. Preload retains only
  inert browser close/overlay compatibility callbacks, with no browser IPC.
- `scripts/audit-thin.mjs` / `npm run thin:audit` inspects the actual archive:
  no execution runtime trees or native dependencies, no subprocess/cloud/update
  modules in main, no original telemetry/Sentry/Cloud/browser implementations in
  the renderer, and enforced frame/object CSP restrictions.
- Thin source was formatted for review without formatting upstream components.
  Root README and AGENTS now link this maintenance directory so future merges
  discover the private variant before following the normal upstream dev flow.
- Validation: typecheck and thin boundary tests pass; native pairing, remote
  project/chat rendering and chat send work without a local AO daemon. Final
  verification, including terminal I/O, is recorded in `VALIDATION.md`.

## Reproducible native smoke and final acceptance record

- Test/documentation commit: `faa89b476b` (`test: add native thin client smoke check and validation record`).
- Adds `scripts/smoke-thin-desktop.mjs` / `npm run thin:smoke`, which runs the
  real Electron thin client against a disposable authenticated host fixture,
  checks chat and terminal I/O plus negative local-access boundaries, and
  captures screenshots outside the repository. This adds no application
  capability or test-only bridge to the packaged client.
- The isolated lab was then checked out at this exact commit and the committed
  package, artifact audit, and native smoke commands all passed. Packaged fuse
  values were independently read and confirmed. Full details and gaps are in
  `VALIDATION.md`; no live ASB or native macOS/Windows acceptance is implied.

## Root install and run commands

- Implementing commit: `0a6a3ef32d` (`feat: add root install and run scripts for thin client`).
- Adds executable `install-thin-client.sh` and `run-thin-client.sh` at the root,
  keeping setup separate from the upstream build/start scripts.
- Install uses Node 24 on PATH or bootstraps pinned Node 24.22.3 from the official
  distribution after SHA-256 verification, under the thin client's build-tools
  directory. It installs locked shared UI/frontend dependencies with lifecycle
  scripts disabled, runs thin tests and typecheck, then packages/audits AO Remote.
  It never builds the daemon, runs upstream prepackage, publishes, or launches UI.
- Run executes only the platform-specific thin package, needs no Node/npm, and
  gives a build instruction when missing. Its data directory comes from the
  dedicated absolute `AO_THIN_DATA_DIR` or `~/.ao/thin-client`, replacing inherited
  upstream `AO_DATA_DIR`. It preserves arguments, signals and exit status.
- Validation: a complete Linux x64 install with Node initially absent from PATH
  passed bootstrap, 25 thin tests, typecheck, packaging and archive audit using
  scratch data. Additional isolated checks cover launcher paths/arguments with
  spaces, missing builds, data isolation/overrides, failure propagation, and
  rejection/cleanup of a mismatched Node download checksum.
- Merge note: retain the `thin:*` pipeline and explicit data boundary. Review the
  pinned build-time Node version if upstream changes its supported toolchain;
  the native package path must stay consistent with `forge.thin-client.config.ts`.

## Linux sandbox startup and smoke-test correction

- Implementing commit: `77cfe2665f` (`fix: preserve Linux sandboxing when launching thin client`).
- The user's root-script launch exposed Ubuntu's restricted user namespaces and
  the unprivileged bundled `chrome-sandbox`. The shared setup script at
  `scripts/prepare-thin-sandbox.sh` reuses only an executable root-owned mode-4755
  helper from the installed Chrome/Chromium paths, linking it into ignored build
  output. Root install/run, thin development, and smoke paths use that setup.
  No daemon or upstream desktop entry point changed.
- The environment override alone could not work because Chromium selects its
  adjacent helper first. Launches clear `CHROME_DEVEL_SANDBOX`, whose empty value
  disables setuid sandboxing. The thin main forces global sandboxing and refuses
  explicit sandbox-disabling switches. The setup requests no privilege and
  changes no system policy; Chromium still requires a working sandbox.
- The earlier Playwright smoke implicitly injected `--no-sandbox`. The corrected
  check sets `chromiumSandbox: true`, rejects that argument, and checks Linux
  renderer PID namespace, seccomp and no-new-privileges state. Only the smoke's
  fake credentials use the basic password store, avoiding desktop keyring prompts.
  No test credential-store override is added to the real launcher.
- Validation: 29 thin tests, frontend typecheck, Linux packaging/audit, corrected
  native fixture smoke and a separate packaged-root-launch process check pass.
  See `VALIDATION.md` for exact evidence and continuing platform/ASB/suite gaps.
- Merge note: preserve the central Linux setup across all thin launch paths;
  review Chromium helper ABI and system helper locations when Electron changes.
  Keep explicit OS sandbox checks in future native tests. The symlink is local
  build output, not an included setuid binary or a portable distribution artifact.

## Original desktop navigation and branding

- Implementing commit: `09d09ef0b7` (`feat: restore upstream navigation and branding in thin desktop`).
- The owner requested the original sidebar's appearance and original app title
  and icon. The plain custom sidebar is replaced by a thin composition using
  upstream's `TitlebarNav`, `AOMascot`, `ui/sidebar`, `RemoteHostsSection`,
  `ProjectIcon`, `NavRowHighlight`, resize hook and resize handle.
- Original row styles/`SidebarTopNavRow` and session status/marker presentation
  moved from `components/Sidebar.tsx` to `SidebarNavigation.tsx` and
  `SidebarSessionStatus.tsx`. The original sidebar imports the same pieces and
  retains its public `SessionStatusDot` export. Its behavior stays covered by
  the existing tests. This small extraction avoids importing the full sidebar's
  Cloud/account/updater/local-execution dependencies into the thin app.
- `thin-client/renderer/Sidebar.tsx` supplies remote-only Projects/Sessions,
  active-row highlighting, disclosure, host choice, search over loaded lists,
  and Remote hosts/Agents/Appearance footer rows. All project/session callbacks
  retain host IDs, including when hosts share project/session IDs. Unscoped
  projects and cached data for an unauthorized host do not appear. Local paths,
  Cloud accounts, updates and other excluded actions are absent.
- The HTML/visible brand reads `Orchestrator`; Electron's app/window name follows
  upstream's `Orchestrator.inc`. Packaging and runtime use the original assets,
  including the macOS app icon catalog. The private executable/bundle identity
  and thin data directory are retained, so branding does not select upstream
  desktop data. No native permissions, executable runtime, or IPC was added.
- Artifact auditing now rejects the original full sidebar and verifies that the
  packaged icon bytes match `assets/icon.png`. Native smoke additionally checks
  branding, search, active rows, collapse, resize/reset, footer navigation and
  dark mode alongside the previous remote chat/terminal/security checks.
- Validation: 34 thin tests, 305 existing navigation/presentation tests, frontend
  typecheck, Linux packaging/audit and real sandboxed Electron review pass. The
  existing live-ASB, full-suite and native macOS/Windows gaps still apply.
- Merge note: review the two extracted presentation files when resolving
  upstream edits inside the old sidebar. Preserve the re-export for existing
  consumers, explicit remote callbacks, artifact exclusion and original assets.
  Do not switch the thin entry point back to the full upstream shell to get a
  new visual change; reuse its presentation without its extra authority.

## Restore project agents, defaults, model policy and interface diagnosis

- Implementing commits: `136737dd6f` (`feat: restore remote project agent settings and defaults`)
  and `32d8cb35e2` (`fix: honor remote terminal defaults and verify agent settings`).
- The thin shell previously exposed only the General page of
  `ProjectSettingsForm`. It now uses the upstream modal presentation and exposes
  General and Agents, restoring each role's harness/model/effort/approval
  controls. `ProjectSettingsDialog.tsx` is extracted from `SettingsDialog.tsx`;
  the original dialog wraps the same component with its existing save status.
  Portal ownership, outside-click behavior, focus restoration and popup handling
  remain shared. Only `LocalAgentPicker` is additionally exported from the
  original form for reuse; its runtime behavior is unchanged.
- `thin-client/renderer/ProjectSettings.tsx` supplies remote-only navigation and
  save-state handling. Project drafts stay mounted while sections change or
  host harness-recovery settings cover the dialog. No local-only settings tabs
  or new Electron IPC are exposed.
- Global **Agents** becomes **Harnesses**; project settings retain **Agents**.
  `ProjectDefaults.tsx` reuses `ProjectSettingsEditor` and its remote pickers.
  `project-defaults.ts` stores nonsecret templates by host ID in the isolated
  profile. Creation copies role model/effort/approval settings, reviewers and
  review policy into the remote config, matching tuning to the selected
  harness. Optional `agentDefaults`/`initialAgents` props in the original creation
  flow/sheet preselect saved harness choices and preserve explicit user choices.
  The daemon has no project-template preference API; these desktop templates do
  not change CLI/other-client defaults.
- Live diagnosis confirmed an unset project orchestrator model falling back to
  disabled GLM. Thin-only preparation now reads host settings/catalogs, resolves
  enabled runnable choices and updates remote role config before new starts.
  Empty enabled catalogs fail closed; approvals and unrelated project config
  remain intact. Incompatible effort is cleared only when the new model
  explicitly reports its supported levels; unknown effort support preserves an
  explicit effort. Shared `spawn-orchestrator.ts` invokes this preparation only
  under the thin build flag and with a remote host. The new-project path reuses
  `openRemoteOrchestrator` instead of bypassing it with a bare POST.
- Host-owned default interface updates now accept `hostId` in
  `useUpdateSessionInterface` and invalidate only that host's settings. Thin new
  task preparation reads the target host's preference, opens the original chat
  page or the upstream `NewTaskDialog`/`TaskComposer`, and retains explicit host
  scope. The dialog's project filter now accepts remote projects when a host is
  supplied; its ordinary upstream Cloud flow is preserved.
- The ASB host explicitly refuses running `opencode-v2` Chat/TUI handoff with
  `INTERFACE_HANDOFF_UNSUPPORTED`. The chat-to-terminal disabled reason no longer
  incorrectly says terminal-to-chat. A UI bypass would not enable a transition
  the daemon refuses. The tested DeepSeek catalog also reports no effort levels;
  the UI explains why effort choices depend on harness/model support. Both
  capabilities require upstream host support; no daemon changes were made.
- Validation: 558 tests across 18 files plus 17 orchestrator-spawn tests across
  2 files (575 relevant tests), typecheck, Linux package/audit,
  fixture native settings/defaults/effort/approval/terminal-default checks and live
  ASB settings/model-selection checks pass. The disposable ASB project/session
  was removed and the diagnostic device revoked. A live test reply did not run
  because its controller stayed stopped; see `VALIDATION.md` for this exact gap.
- Merge note: reconcile upstream modal changes in the extracted shared dialog;
  retain its wrapper contract. Review creation-sheet props, scoped settings
  mutation/cache keys, thin-only spawn preflight and the remote task-dialog
  filter. Preserve host namespaces, original validation and unsupported-capability
  errors. Migrate desktop templates only when upstream supplies a suitable
  host-owned API; do not silently treat these preferences as daemon defaults.

## Save project defaults before leaving the page

- Implementing commit: `04198a573d` (`fix: save thin project defaults before navigation`).
- The upstream editor debounces autosave for 650 ms. The thin shell now receives
  its save state, submits pending edits before navigation, and waits for a
  successful save before switching host, page, project or session. Failed saves
  remain visible. Keyboard new-task requests use the same guard.
- The native regression check selects effort and immediately leaves Project
  defaults, verifies the persisted template, then reopens the page. It waits for
  the upstream option menu's closing animation before clicking Back; that menu
  intentionally swallows outside clicks while it closes.
- Validation: the 41 thin tests, frontend typecheck, Linux packaging, artifact
  audit and expanded native smoke pass. The native run also retains the original
  settings, effort/approval, terminal-default, chat, terminal and OS sandbox
  checks, with no renderer exceptions.
- Merge note: preserve `ProjectSettingsEditor`'s save-state/submit contract when
  updating it upstream. Keep this navigation guard in the additive thin shell;
  no daemon or original editor implementation changed for this fix.

## Installed harnesses first, with a quiet built-in entry

- Implementing commit: `d4d6391f67` (`feat: prioritize installed remote harnesses in thin client`).
- The additive `thin-client/renderer/Harnesses.tsx` wraps the original harness
  manager. The default list includes only external harnesses whose host snapshot
  reports `installed`; authentication problems do not hide installed harnesses.
  Unknown/uninstalled entries and Unreal Agent appear through **Show all
  harnesses**. The view preference is remembered in this desktop profile under
  `ao.thin.harnesses.show-all`, independently of daemon settings.
- Unreal Agent is compiled into the upstream daemon: its binary resolver returns
  the daemon executable. The desktop does not falsify that installation snapshot.
  Its optional row instead appears last, with a muted icon/name and **Built into
  host** label, replacing login/update attention marks. Its explicitly opened
  account/models/health pages retain their original behavior.
- Shared seam: `LocalHarnessContent` accepts optional `filterAgent` and
  `quietAgents` presentation props. Ordinary upstream callers omit them and keep
  their existing catalogue, ordering and status UI. Selected rows, explicit
  recovery targets, active install jobs and authentication workflows bypass the
  filter. The thin shell also forwards focus/login/diagnostic requests to keep
  project setup recovery working when the target is hidden by default.
- Validation: 214 tests across 11 files pass, including 45 thin tests and the
  original ordinary/remote/Cloud harness settings and description suites.
  Typecheck, Linux packaging, archive audit and the real Electron fixture check
  pass. Native screenshots of the default and full catalogues were inspected;
  preference persistence, neutral Unreal status and all previous sandbox and
  session checks pass without renderer errors.
- Merge note: retain the optional list props and recovery/active-job exceptions
  when updating the upstream manager. Keep the filtering and remembered choice
  in the thin wrapper. Revisit the explicit Unreal classification if upstream
  stops embedding it or adds built-in metadata; avoid changing daemon inventory
  or treating a display filter as a harness execution restriction.

## Private daemon deployment and literal OpenCode effort support

- Plan: `f74ffd11a0`. This is the owner's explicit extension of the original
  desktop-only scope; the desktop still cannot execute a daemon or agent.
- `5e9716d1bb`: ACP model-specific discovery in `chatdriver/acp/model_catalog.go`,
  shared `modelcatalog` and daemon wiring. Read each model's published variants;
  invalidate old ID-only caches. No provider-tier inference or inference request
  is used to discover capabilities.
- `615b410d91`: root `build-asb-daemon.sh`, `deploy-asb-daemon.sh` and
  `scripts/asb-daemon.py`. Resolve private main to a full commit, build static Go
  in an isolated checkout, reuse only matching upstream ACP/tmux inputs, package
  provenance/checksums and transfer through ASB. No Git credential enters ASB.
- `2b7022519a`: fix the second effort gate in `session_manager/manager.go` that
  still rejected OpenCode after discovery worked. Validate its literal saved
  per-model levels; Chat forwards model/effort, TUI encodes `model#variant` in
  `adapters/agent/opencodev2`. Custom labels and numeric variants have regressions.
- ASB [`dad68e9`](https://github.com/nathjw/agent-sandbox/commit/dad68e9): optional
  bundle manifest/CLI flags, bounded archive validation, SHA checks, immutable
  staged releases, verification, atomic symlink switch, health/executable check,
  receipts, compatible rollback and cached reuse. Legacy harnesses keep their
  behavior. Existing daemon data and process-only systemd kill mode are preserved.
- ASB config [`54d534b`](https://github.com/nathjw/agent-sandbox-config/commit/54d534b)
  selects host-supplied bundles; `f04589d` refreshes stale model catalogs on boot.
  Plain `asb harness` reuses the pinned private executable rather than fetching
  an upstream release. Local checkouts and the installed CLI include concurrent
  ASB origin changes through `0a424d5`; no published history was rewritten.
- Validation: real local DeepSeek turns completed at low/high/max, including a
  fresh session under the final private profile. Identity and all baseline
  projects/sessions survived updates. See `DAEMON.md` for commands and backups;
  `VALIDATION.md` distinguishes passing checks from environment/platform gaps.
- Merge seams: retain the catalog version/callback, short-lived ACP discovery
  lifecycle, the spawn effort allowlist and adapter config spec. Review native
  model-reference syntax when OpenCode changes. No schema/API migration changed.
  Runtime-input changes require a compatible runtime rebuild; never silently
  reuse desktop-linked native binaries against ASB's older libc.

## Thinking in Chat and correct selections after reconnect

- `442b8212fc`: thin-only `readableItems` and `ReasoningBlock` changes retain
  provider text and render expandable thinking using existing Markdown/activity
  components. Running thoughts open; completed thoughts fold; empty events hide.
- `65d1f1c613`: keep a completed thought outside the turn's folded work history,
  so reading it requires one disclosure. The original tool-history folding and
  ordinary upstream desktop behavior remain. Regression fixtures now include a
  complete turn as well as streaming and turnless activities.
- `1bebcc6b25`: the persistent ACP relay retains latest complete config options
  from setter responses and notifications, scoped to its native session. Resume
  consumes those values instead of initial default GLM/effort labels. A legacy
  idle OpenCode binding reapplies its durable selection after the live-read gate
  opens. Running prompts are never reconfigured during this repair. No private
  host protocol version bump or database change was needed.
- Validation: real sandboxed Electron displayed the local model's persisted
  thinking, showed DeepSeek/high after restart and sent another successful turn.
  Backend ACP/persistent-host suites, frontend tests, typecheck, package/audit
  and fixture native checks pass. Diagnostic sessions were stopped through the
  project removal API (which preserves archived history), the clean fixture
  repository was removed, and its device was revoked with a verified 401.
- Merge seams: preserve upstream activity rendering and turn grouping. Review
  `noticeRuns`, native session catalog replacement semantics, early notifications
  and reconnect gate/correlation ordering. Do not issue setters before the reader
  opens or mutate an active prompt to correct display state.

## Compile-time local daemon profile and final Unreal removal

- `5ac8b3797d`: `ao_local` selects constants in `internal/localprofile` and
  build-tagged Unreal registration/CLI files. The builder requires that profile,
  verifies Go build info and rejects embedded Unreal provider dependencies.
  Artifacts have separate `-local-linux-x64` cache names and private permissions.
- Small guards in daemon startup, telemetry/Sentry, mobile connectors/account
  tokens, CLI, router and installers remove AO-owned telemetry/identity export,
  Cloud linking/address publication, Expo push, automatic harness/version updates,
  external pricing fetches, tunnels, browser automation and computer-use tools.
  Normal upstream builds/source/tests remain available. Shared API specs remain
  unchanged; excluded requests receive `LOCAL_PROFILE_DISABLED`.
- The thin shared `agent-options` seam excludes Unreal from all pickers while
  retaining labels/types for historical sessions. This supersedes the earlier
  optional **Built into host** row; **Show all harnesses** still reveals other
  uninstalled harnesses. Native and unit regressions cover both catalogs.
- ASB config [`68bef58`](https://github.com/nathjw/agent-sandbox-config/commit/68bef58)
  suppresses OpenCode background update/catalog fetches and supplies SDK privacy
  controls for new children. Existing providers keep their environment until
  restarted; independent vendor harness networking is not governed by the Go tag.
- Live daemon checks confirm Unreal absent, excluded routes refused, update
  advisory disabled, matching running executable and preserved baseline data.
  [DAEMON-SECURITY.md](DAEMON-SECURITY.md) lists exact exclusions and remaining
  authority. GitHub project polling and vendor traffic remain observable through
  ASB; this is not a claim of zero egress.
- Merge seams: inspect every new startup worker, external client, adapter/command
  registration and HTTP capability. Preserve compile-time guards and tagged
  boundary tests; environment defaults alone cannot enforce this profile.

## Session defaults, project archive and reliable agent switching

- Plan: `98035cd6cc`, [SESSION-WORKFLOWS.md](SESSION-WORKFLOWS.md). The owner
  clarified that only starter prompts, not the welcome heading, are configurable.
- Daemon fix: `6d2cfb6506`. Codex account setup was refused on the live ASB
  host with `CODEX_ACCOUNT_SETUP_INCOMPLETE` / `account_storage_unsafe`: AO's
  explicit data root had mode `0775`. The private daemon prepares only its own
  dedicated, current-user-owned state root at `0700` before account setup,
  through an `O_NOFOLLOW` directory descriptor and ownership check. It rejects
  root/relative paths, never chmods repositories/parents recursively and keeps
  the original account safety checks. Ordinary upstream startup stays unchanged.
- Desktop implementation: `3ac3eba0d7`, with the no-enabled-model guard in
  `c5bf6c6b8c`. Automatic switching is blocked with an explanation when every
  concrete target model is disabled or unavailable; harnesses without fixed
  catalog models retain native defaults. Adds `SessionDefaults.tsx`,
  `session-preferences.ts`, `ProjectArchive.tsx` and `switch-defaults.ts` under
  the private renderer. Preferences use stable external-store snapshots;
  general-session harness/model/effort/approval defaults are keyed by verified
  host ID. Starter label/text preferences span this desktop's hosts. Empty or
  blank suggestions hide; restoring defaults uses upstream's translated text.
- Sidebar: Sessions remains present when empty and its '+' explicitly targets
  `__standalone__` on the selected connected host. Project/workspace menus add
  confirmed archive. Shell delegates removal to upstream `useRemoveProject`,
  preserving optimistic tombstones, host-qualified caches, navigation, failure
  rollback/readback and dirty-worktree protection. Original repositories and
  durable history remain. No new lifecycle API or destructive physical deletion.
- Shared seams: optional worker-only role filtering in `ProjectSettingsEditor`;
  thin-only standalone launch defaults in `TaskComposer`; Chat tab agent rows in
  `SessionView`; catalog/project/default selection and loading state in
  `AgentSwitchPicker`; actual daemon error details in Chat/Terminal switch
  notices. Target model/effort comes from the matching project role or a valid
  runnable enabled catalog choice, without inheriting another harness's tuning.
  Catalog load failures offer retry rather than a silent blank list.
- Shell now mounts upstream `GlobalToast` instead of showing only toast titles.
  Thin errors remain visible until dismissed. Explicit switch failures use a
  prominent, opaque top-center notice with expandable code/request ID/details.
  `error-details.ts` follows cause/reason wrappers, selects diagnostic fields,
  bounds output and redacts credential-named fields; it does not dump transport
  objects or headers. Upstream toast timing and non-thin launch defaults remain.
- Validation: native fixture covers defaults, prompts, empty-host shortcut,
  archive cancel/confirm, Chat switching with an actual valid payload and visible
  error details; real disposable ASB Codex Chat → Terminal → OpenCode → Codex
  succeeds. The private daemon fix is deployed. Baseline identity, all four
  projects and all 21 original sessions were verified after cleanup. See
  `VALIDATION.md` for commands, evidence and environment qualifications.
- Merge seams: reconcile upstream settings form save/validity contracts,
  `useTaskLaunch` precedence, agent picker catalog readiness/permission discovery,
  provider-switch refusal wrappers, `SessionTabAgentMenu` and project removal
  cache keys. Keep private logic in its additive modules; preserve existing API
  envelopes, native handoff identity guards, busy refusals and dirty-worktree
  protections. The data-root fix belongs before credential/account initialization
  in private startup. No schema, migration, local desktop IPC or network
  capability was added. Normal source/tests stay available for upstream merges.


## Conversation layout, archive restoration and project children

- Plan: `46e1ecea90`, [CONVERSATION-NAVIGATION.md](CONVERSATION-NAVIGATION.md).
- API/storage: `b76780ef5b` adds `GET /projects/archived` and
  `POST /projects/{id}/restore` through the existing controller/service/store
  boundaries. Source metadata uses optional `archivedAt`; OpenAPI and frontend
  schema were regenerated together. Two generated sqlc queries list archived
  rows and atomically clear the archive timestamp only when no active project
  occupies that path. No migration or direct DB access from the client/CLI.
- New additive `project/archive.go`, `projects_archive.go`, and store archive
  adapter retain stored config, identity, original registration timestamps,
  workspace repository associations and history. Missing folders remain visible
  as degraded entries. Restore is idempotent for an active ID, rejects conflicting
  active paths and does not resume existing sessions. Normal configured project
  automation can run again when registration becomes active.
- UI: `9b38975e98` adds the private Archive page, host-scoped project restore
  actions and the upstream `ArchiveModalHost` in the thin shell. Both the global
  archive button and project menu expose existing session browsing/native restore,
  including upstream unavailable-history handling. An older daemon's missing
  project API gives an update instruction while session browsing remains usable.
- Private `project-sessions.tsx` orders orchestrators, pinned tasks, remaining
  active tasks using upstream attention-state priority, then unpinned Ready/Merged
  tasks under a collapsed Completed disclosure. Working/waiting tasks remain
  active. Opening a completed task or searching reveals it without changing its
  lifecycle. Host-qualified selection and existing status presentation remain.
- Private `chat-width.tsx` stores Normal/Wide/Wider/Full presets in this desktop's
  profile. ThinShell supplies one CSS variable; thin-only style seams apply it
  to transcript/composer layout. `1f3bd358bc` applies it to `ChatComposer`'s inner
  wrapper too. Native smoke measures the actual composer box: checking only the
  outer dock had missed this second width cap during initial verification.
- Private `ThinkingGroup.tsx` groups multiple finished thinking activities per
  turn under a counted disclosure with bounded expanded scrolling. The running
  thought remains separate/open and answers/questions/errors retain their normal
  positions. Individual activity IDs stay attached for DOM navigation. Ordinary
  upstream thinking behavior remains behind the existing build guard.
- A thin-only Context usage pending readout explains the first-measurement gap.
  ContextMeter continues showing real provider values immediately once reported;
  no estimated token counter or fabricated reasoning was added. Unit tests update
  running reasoning and usage before completion. Two real OpenCode/local DeepSeek
  turns delivered thinking only at completion; this does not identify which
  harness/LiteLLM/inference layer buffers it. No provider settings were changed.
- Validation: API/service/storage suites, generation/drift checks, Go build/vet,
  private profile checks, related UI suites, production package/audit and native
  Electron smoke pass. Live ASB project/native-session restore retained exact
  config/history and all baseline IDs. Details/limits are in VALIDATION.md.
- Merge seams: project Manager/Store interfaces, active-path registration rules,
  generated spec/query types, `ArchiveModalHost` restore/cache contracts,
  `WorkspaceSession` derived status/pinning, turn `workedRuns`/notice rendering,
  ChatComposer layout wrappers and ChatWorkspace custom settings slots. Keep
  private preferences/components additive, preserve provider timing and history
  truth, and retain all normal upstream source/tests and capability exclusions.

## Taller expanded thinking group

- `7009e8abb4` increases the private `ThinkingGroup.tsx` content height limit
  from 24rem (`max-h-96`) to 43.2rem, exactly 1.8×. Counted disclosure, live
  thinking and overflow scrolling retain their existing behavior.
- Validation: five thinking tests, frontend typecheck, Linux package and artifact
  audit pass. An isolated native Electron check measured 691.1875px (691.2px CSS
  maximum), with no renderer exceptions. Temporary visual evidence:
  `/tmp/ao-thin-smoke-evidence-PFYeYd/thinking.png`.
- Merge seam: this is a single private component class change; preserve the
  requested height multiplier when reconciling future thinking layout changes.


## Collapsed navigation and chat control refinements

- `1a61920b1e` adds private `CollapsedSidebar.tsx`: a real 48px layout column
  with vertically stacked Expand/Back/Forward controls. Expanded titlebar chrome
  stays mounted for router history tracking but is hidden while collapsed. The
  old offcanvas edge button is removed from this thin sidebar; upstream sidebar
  source and expanded resize behavior remain available.
- Width selection is now only in Appearance. `chat-width.tsx` defaults unset,
  unavailable or invalid storage values to Full width and preserves saved choices.
  Thin transcript/composer CSS fallbacks match. The composer width picker import
  and rendering were removed from the shared ChatWorkspace seam.
- Thin transcript padding reserves 48px on the right for the existing quick-jump
  rail. Its content resize now retriggers the existing crowding check, covering
  preference changes with an unchanged viewport. Pointer/keyboard navigation,
  marker semantics and the ordinary upstream overlap guard stay intact.
- ContextMeter shows measured abbreviated counts (for example 156k of 1M) beside
  its ring, or the used count when the window is unknown. Exact numeric values,
  percentage, quotas and the first-measurement pending state remain available.
- Thin `toWorkspaceSession` projection labels orchestrators Orchestrator across
  navigation/cards/tabs; IDs and durable names remain unchanged. Worker labels
  and ordinary upstream projection retain their existing behavior.
- Validation: 673 related tests across 22 files, frontend typecheck, native
  Electron smoke, production packaging and capability audit. Native checks
  measure the rail/main boundary and stacked controls, exercise Back/Forward,
  select widths solely through Appearance, verify the unset Full default, jump
  through real turn markers at full width and show token/role labels. See the
  validation record for evidence and platform/CI limits.
- Merge seams: keep the router history subscription stable across visibility
  changes, preserve sidebar inert/focus behavior and host-qualified navigation,
  review ChatWorkspace gutter/resize/marker geometry with upstream changes, and
  keep role labels as thin display projection. No main/preload, daemon, API,
  storage schema or execution capability changed.

## Chronological thinking and collapsed sidebar geometry

- `f3f9de9cc9` replaces turn-wide thinking collection with adjacent groups built
  from the original work sequence. Messages, tools, notices and a running thought
  break adjacency. Completed thinking stays inside **Worked for…** in its original
  position; only an unfinished thought stays outside while a turn settles. The
  private disclosure and its 43.2rem height remain unchanged.
- The thin collapsed rail is positioned inside the shared sidebar's animated
  layout gap. The thin shell sets `--ao-sidebar-collapsed-width: 56px`, reserving
  its 48px rail plus an 8px gutter. Expansion now animates that one gap from 56px
  to the saved expanded width, avoiding the old instant removal of a separate
  rail followed by a second expansion from zero. Upstream's unset fallback is
  still zero and its resize/slide behavior remains available.
- Thin build guards suppress the old floating navigation clearance in
  `CenterPanelShell`, `PageTopbar`, ChatWorkspace's ChatHeader and `CenterPane`.
  These controls already live in the separate rail, so Chat and Terminal tabs
  now start at the panel edge. Ordinary upstream clearance remains unchanged.
- Validation: 618 relevant tests across 34 files, frontend typecheck, Linux x64
  packaging/audit and isolated native Electron smoke pass. The native check
  samples expansion geometry, measures the 8px gutter and zero tab padding in
  both interfaces, and renders two thinking groups around a message/tool inside
  the work history. See VALIDATION.md for evidence and exact platform gaps.
- Merge seams: preserve original run ordering before notice/fold partitioning;
  keep adjacent group keys tied to the first run; retain live thought visibility.
  Keep one animated sidebar placeholder, the upstream zero-width fallback and
  the thin-only clearance guards. This supersedes the turn-wide grouping in
  `9b38975e98` and the separate layout-column geometry in `1a61920b1e`. No daemon,
  API, main/preload or security boundary changes were needed.

## Restore the remote notification bell

- `4c6eedbe41` opts the thin shell's project/session `CenterPanelShell` into
  upstream's existing notification controls. The original bell, unread badge,
  drawer and task-control placement return without a parallel notification UI.
  Home/new-session welcome pages retain quiet headers. The remote notification
  SSE subscription was already present in ThinShell and remains the single owner.
- Shared `useNotificationsQuery` returns a disabled, confirmed-empty local inbox
  for thin builds. The remote inbox queries still run normally. This avoids the
  missing local daemon appearing as an inbox error and prevents Clear all from
  trying to clear a nonexistent local inbox. Full-desktop queries are unchanged.
- Native fixture coverage delivers needs-input and PR-merged events over the
  existing authenticated stream, verifies the live badge, displays both rows,
  acknowledges their concrete IDs, navigates to the owning host's session and
  clears one/all remotely. It explicitly hovers the upstream clear button's row
  and waits for lazy session rendering before reopening the drawer.
- Validation: 215 related tests across 26 files, frontend typecheck, Linux x64
  packaging/audit and isolated native Electron smoke pass. See VALIDATION.md.
- Merge seams: keep the thin shell's notifications opt-in, the shared hook's
  thin-only local-inbox guard, remote host-qualified query/action/navigation
  keys and the single existing stream subscription. No daemon/API change,
  deployment, Cloud runtime, OS notification bridge or new local authority.

## Reviewer inspection commands, Chat and approval settings

- `1651ae43a5` expands OpenCode 2's restricted reviewer policy from an observed
  inventory of 47 shell calls. Newly permitted inspection shapes include
  `gh pr view`, bare Git status/log/show/diff, exact branch-list forms, remote
  listing, merge-base/rev-parse and ls/grep/head. The log confirms permission
  rejections for these commands. Curl and general sed/find execution remain
  excluded. Browser-opening gh flags, mutating branch forms, redirection,
  compound resources, substitutions and external diff/textconv helpers are
  rejected by regression cases. Native OpenCode checks pipeline nodes separately.
- `a17b421949` keeps ready-to-merge tasks active; only unpinned Merged tasks move
  into Completed, retaining the existing active/blocked/pinned behavior.
  `081075aca6` aligns the broader projection/native fixtures with that change.
- The pre-implementation plan is `c0ef78c9a6`, REVIEWER-CHAT.md. `081075aca6`
  opts OpenCode 2's reviewer into the existing typed Chat controller. No duplicate
  transcript, review owner or result store was introduced. The shared native ACP
  wrapper forwards one optional ReadOnly binding; other bindings remain unchanged.
- `opencodev2policy/policy.go` holds the permission overlay shared by the native
  reviewer and ACP binding. Empty/default keeps inspection/reporting restrictions;
  explicit Auto, Accept edits and Bypass use the harness's corresponding posture.
  The review launcher carries the role's permissions and authoritative prompt-root
  environment into Chat. Daemon wiring preserves upstream Auto for other harnesses.
- Chat service derives OpenCode review ReadOnly after restoring durable approvals,
  so a Bypass reviewer remains Bypass after reconnect. Other harnesses remain
  read-only. Approval changes through the live reviewer conversation stay fixed;
  project/session launch settings apply to a fresh reviewer; recovery preserves
  the conversation's saved choice, and an existing process keeps its posture.
- The private ReviewerInterface control is added through one optional inspector
  presentation slot and existing trigger `interfaceMode`. It is available only
  for thin OpenCode 2 reviews, is disabled while busy, defaults to saved behavior
  and lets the next pass explicitly choose Chat or Terminal. Existing replacement
  rollback/history behavior is reused. Native handoff remains a separate boundary.
- `6c30723926` repairs the older CLI fake's missing archive Manager methods,
  discovered while running the full backend suite. It changes no production code.
- Validation: complete affected backend suites, focused race checks, private
  profile checks, vet/build, 386 UI tests across 20 files, typecheck, package/audit
  and native Electron smoke pass. Real installed OpenCode on ASB proves default
  inspection/write refusal, Bypass execution/write and resume identity; an isolated
  real DeepSeek/LiteLLM request also passes. Exact broad-suite gaps are recorded
  in VALIDATION.md; no claim is made that every repository test passed.
- Merge seams: reviewer Chat capability/profile; shared native ACP ReadOnly
  admission; role permissions through ReviewerChatStart and lifecycle wiring;
  approval restoration before driver launch; scoped prompt-root environment;
  inspector optional control and original run ordering. Preserve the default
  restricted policy and explicit override semantics, single-source permission
  construction and upstream implementations/tests. No migration, generated API,
  ASB installer change, Cloud/telemetry runtime or desktop IPC expansion.

## Task Board navigation and merged exited tasks

- `cd9e5079b7` reuses the shared session topbar's Board button and existing
  host-qualified project navigation for thin project tasks, in both Chat and
  Terminal. The Orchestrator link stays available; standalone sessions have no
  Board. New task remains an orchestrator action, and full-desktop worker
  behavior is unchanged behind the thin build guard.
- The reported merged `refactor: dedupe…` task (`default-2`) has execution status
  `exited`, SCM status `merged` and exited activity. The private project-session
  projection now recognizes either the combined merged status or the independent
  merged SCM fact. Unpinned, inactive merged tasks go under Completed even if
  their board column is still Ready. Ready-to-merge alone remains active, as do
  actively working/blocked tasks; pins retain their position under Orchestrator.
- Regression coverage exercises remote Board routing, general-session exclusion,
  ordinary full-desktop behavior, exited/merged grouping and ready/working
  exceptions. The native fixture now uses the reported exited/merged combination
  and navigates to Board from both interfaces. A previously added inspector test
  also drops an unsupported Testing Library `exact` option, allowing typecheck.
- Validation: 438 relevant tests across 20 files, frontend typecheck, isolated
  native Electron smoke, Linux x64 packaging and artifact audit pass. See
  VALIDATION.md for commands and evidence. No daemon rebuild/deployment or user
  session mutation was needed.
- Merge seams: retain the thin-only Board visibility condition while reusing
  upstream's button/handler, the owning session's project and route host. Keep
  the private Completed predicate aware of separate execution and SCM status,
  its activity guard and pinned exception. No API, main/preload, schema or local
  execution capability changed.

## Choose an interface at creation and contain the start dialog

- `0552a0837f` adds a private **Start in → Chat UI / Terminal UI** menu to the
  new-chat page and task/session dialog. The existing shared launch hook holds
  the override for this draft, resets it on host/project changes, resolves
  harness interface restrictions and includes the choice in the existing API
  request and immutable retry snapshot. Neither creation form changes the
  host's saved default; selecting an interface preserves prompt/agent tuning.
- Permission discovery follows the selected interface rather than only the
  host default. The Terminal start form exposes its inherited approval policy
  and supports a per-launch choice through the same existing turn-settings
  handler. Project inheritance and matching host-owned desktop Session defaults
  retain their existing precedence; the daemon remains authoritative.
- `6e5cb48ca9` keeps the inherited approval label visible if discovery returns
  no choices or excludes that value. It cannot offer an unsupported approval
  as a new choice and never silently replaces the policy to make the menu render.
- The thin shell passes its main panel as the original Radix dialog's portal
  container, plus the Appearance width. The optional shared props position both
  dialog and overlay inside that panel. Full width is the panel width minus a
  small margin; Normal/Wide/Wider cap it at the existing preference sizes. The
  sidebar remains visually uncovered, including when resized or collapsed.
  Ordinary full-desktop dialog positioning stays unchanged.
- The reported OpenCode Auto label was investigated on ASB without modifying
  sessions. Both recent Terminal launches retained durable Bypass permissions.
  The running general session also had `--dangerously-skip-permissions` and an
  allow-all rule on its selected AO agent. The native label does not establish
  a downgrade to ordinary Auto; no daemon/adapter permission change was needed.
- Validation covers all four task/general-session and default/alternative
  combinations, permission selection/inheritance, unsupported Chat and safe
  retries. Native Electron checks real authenticated fixture launch payloads,
  routes, dialog/overlay bounds at all four widths, retained defaults and later
  terminal input. Typecheck, relevant suites, Linux packaging/audit pass; see
  VALIDATION.md for exact results and limitations.
- Merge seams: private picker presentation; thin-guarded launch override;
  interface-dependent permission discovery and saved replay mode; the optional
  dialog container/style props supplied only by ThinShell. Retain upstream
  launch/idempotency paths and harness capability checks. No API, main/preload,
  daemon, schema or local-execution authority was added.

## Persistent DSH configuration shared with ASB

- ASB `123cac5` adds DSH to `globalAgents` and the optional agent-manifest
  `globalConfigHarness` reference. It uses that harness's existing seed and
  persistent home, avoiding a duplicate agent config tree. `fa42c93` makes the
  backup and default-home link swap work across the VM and `/data` filesystems.
  Missing entries are imported without overwriting persistent data; the full
  old home is backed up. Active old-home processes and foreign links are refused.
  Warm refresh repairs the link without reapplying unchanged configuration.
- Config `ee1e31b` enables `globalAgents.dsh` on the agent profile. The shared
  home patch supplies the existing LiteLLM catalog/defaults to Web, ACP and
  headless, disables telemetry plugins and gives automation its MCP tools.
  Web retains its UI settings and isolated preset/MCP client. Telemetry opt-out
  is supplied through service environments; DSH rejects it inside `.env`.
  Web's permission-mode environment is not copied into other launchers.
- `2bbaf0a110` adds the DSH home-level patch and `.env` to the daemon model-cache
  fingerprint. Existing invalidation watched only ACP profile files and would
  miss later changes to this shared source. Tests cover file creation/edits at
  both default and explicitly overridden homes. No desktop/API/schema changes.
- The running ASB now has `~/.dsh -> /data/.config/harness/dsh`, retains all three
  profiles, and serves Web successfully. Real isolated ACP and headless calls
  to local DeepSeek pass; the actual AO daemon discovers all three local DSH
  models. Deployment, backup references and validation gaps are in DAEMON.md
  and VALIDATION.md. All 37 pre-update AO sessions and the host identity remain.
- Merge seams: ASB global agent planning/hash gate, persistent-home migration,
  the config repository's single harness seed, and AO's DSH fingerprint paths.
  Preserve the home-wide overlay in addition to ACP profile inputs. No local
  desktop execution, Cloud runtime, telemetry SDK or new network bind is added.

## DSH launch model and model-specific efforts

- `22cade9abc` fixes three daemon-side gaps: pre-launch DSH model discovery
  omitted effort choices, Chat remapped `medium`/`xhigh` to `high`/`max`, and
  Terminal ignored the chosen model/effort in favor of its headless profile.
- DSH now reuses the existing per-model ACP discovery path: select each model
  in a temporary session, read its own literal effort choices, send no prompt.
  A DSH catalog-schema fingerprint invalidates older persisted model-only lists.
  The desktop's existing effort picker then works before either launch mode.
- Chat passes literal model/effort values and requires the session to advertise
  them. Model selection precedes effort validation against the refreshed options.
  No fixed provider vocabulary or cross-harness effort substitution remains.
- Terminal launch and restore append a final `--patch` overlay for DSH's
  `agent-default-model` plugin. It contains only the selected provider, model
  and optional `reasoningEffort`. A malformed route or missing AO data directory
  fails rather than silently ignoring a requested setting. Unset tuning retains
  the existing profile behavior.
- Patches live beneath the daemon's `agent-runtime/deepseek-harness` directory,
  with mode 0600, under a private directory. Session/settings hashes give
  different choices separate files. Shared DSH profiles, credentials, defaults,
  and Harnesses model visibility settings are untouched. No desktop build,
  API/schema change, ASB/config change or additional desktop authority is needed.
- Tests cover literal/model-specific catalogs, no inference during discovery,
  launch/restore overlays, immutable launch choices, bad routes and pre-launch
  Chat/Terminal task/general-session requests. Real ASB tests exercise AO's
  native Chat driver with `medium` and Terminal adapter with `xhigh` against
  local DeepSeek, overriding the shared GLM default. See VALIDATION.md and
  DAEMON.md for results and deployment provenance.
- Merge seams: DSH's discoverer callback and catalog fingerprint; its ACP
  binding's advertised-option policy; its Terminal model/effort config spec
  and launch/restore overlay. Preserve the original DSH/live tests and the
  shared ACP transport. Thin UI production code remains unchanged.

## DSH effort admission and one creation screen

- `611d15756a` completes DSH effort support at the central session-manager
  boundary. The previous catalog/adapter fix (`22cade9abc`) left a fixed
  harness allowlist rejecting explicit DSH effort before any provider call;
  Chat could also clear inherited effort. DSH now uses the existing saved,
  model-specific catalog validation in both interfaces. Published values pass
  unchanged and unpublished values are still refused before allocation. An
  effort-only request pins the catalog default model for the Terminal overlay.
- Regression tests exercise actual `Manager.Spawn` with explicit and inherited
  Max, verify durable metadata and the Chat/Terminal launch arguments, reject
  an unpublished level before creating state, and cover effort-only selection
  and explicitly clearing an inherited setting. A separate isolated ASB daemon
  reproduces the old HTTP rejection and passes real Max Chat/Terminal requests
  with the new bundle. Preserve this admission seam alongside discovery and
  the native adapters when merging upstream; adapter-only checks miss it.
- `adb78d6579` routes every thin new-task/general-session action to upstream's
  existing start page. The thin shell no longer branches into `NewTaskDialog`
  for a saved Terminal default or fetches settings merely to choose a surface.
  The shared launch hook owns the saved interface and per-launch override.
  Project model preparation, connected-host checks and pending-default save
  guards remain in the shell. The upstream dialog source/tests stay available.
- The same page now supplies prompt, model/effort/approval controls, project
  selection and Appearance widths for either interface. Native Electron checks
  verify both saved defaults, project/general entries, unchanged Terminal starts,
  per-launch switches both ways, inherited approvals and all four widths without
  a dialog overlay. Failure screenshots/text are captured from fixture data.
- Only private shell routing and its native smoke check change for the desktop;
  no IPC, local execution, Cloud or daemon authority is added. Deployment and
  exact validation records are in DAEMON.md and VALIDATION.md.

## Native OpenCode 2 / DSH forks and interface handoff

- Plan: `738c15554f`; implementing commit: `34297dc355`; idle native TUI
  acknowledgement: `9fed173d98`; pinned-lint follow-up: `ba887a9fb0`.
- [Provider contracts, experiments, limits and merge seams](FORK-HANDOFF.md)
  describe the implementation. OpenCode 2 now uses native export/import with
  explicit destination cwd instead of ACP's source-cwd-bound fork. DSH uses
  its installed persistence/fork APIs and supplies settled native replay.
- Both providers share an optional native workspace copier with Terminal fork
  planning; source conversations stay intact and children have independent
  IDs. Terminal copies require launch-stamped identity and settled native
  history. The old Claude/other harness paths remain.
- DSH Terminals use an AO-owned interactive ACP bridge because its shipped
  headless profile is one-shot. Exact model/effort selection, permission
  decisions, cancellation, readiness and native identity remain on ASB.
- OpenCode hooks carry major-version identity and native admitted-prompt facts;
  duplicate idle/completion events do not fabricate a second completed turn.
  Shared ACP native replay preserves the concrete lifecycle/dispatch contracts
  and uses the same item scope as live messages. Strict daemon handoff/history
  checks are retained.
- OpenCode 2.1.4 does not reliably emit a hook when an idle imported conversation
  opens. `9fed173d98` preserves the native TUI argv and gives each managed launch
  its own `XDG_STATE_HOME` under AO data. The optional
  `AgentInterfaceHandoffIdentityProbe` accepts exactly one selected native tab in
  the expected cwd from that launch's state. Stale hints, old launches, global
  tabs and multiple tabs cannot establish ownership. Terminal fork planning
  uses the same proof. Preserve this boundary when merging upstream hooks,
  launch preparation or handoff code; argv alone is insufficient.
- Real isolated ASB full-API tests pass Chat forks, Terminal-origin forks,
  real-prompt and repeated idle Chat → Terminal → Chat cycles, daemon restarts
  and child shell cwd checks for both providers. DSH's installed persistence SDK
  also passes the opt-in retry/source-preservation test.
- Source `ba887a9fb0` is deployed with `ao_local`. All 52 baseline sessions,
  eight projects, host identity and exact harness defaults remain. No desktop,
  ASB/config, API or migration change is needed. See DAEMON.md and VALIDATION.md
  for artifact hashes, backups and the intentionally excluded-feature test gaps.

## Default context for the private desktop

- `9030c1370d` omits the default **Orchestrator desktop Browser panel**,
  **Showing pages in chat** and **Session Artifacts** sections from the private
  daemon's generated task/orchestrator/general-session standing instructions.
  Both Chat and Terminal use the same boundary, including with legacy remote
  browser configuration. The CLI/bug-triage guide pointers, human prompt,
  coordination and project rules remain.
- Merge seams: `session_manager.Manager.aoSkillPointer` returns its base CLI
  pointer early under `localprofile.Enabled`; `artifactPrompt` returns empty.
  Upstream section bodies, skill files, commands, explicit artifact-output
  behavior and normal-build tests are retained. This changes default context,
  not the underlying artifact/report APIs or user-authored instructions.
- New private-profile tests cover all three session roles and both interfaces;
  the full normal session-manager suite, focused private race test, private vet
  and pinned package lint pass. The private bundle is deployed and retains all
  56 baseline sessions, eight projects, host identity and harness defaults.
  See DAEMON.md for hashes/backups. Already-delivered model context is not
  rewritten; new starts and prompt regeneration use the trimmed instructions.

## Windows install, run and ASB daemon scripts

- Implementing commit: `c2c97c9e9a` (`feat: add Windows PowerShell 7 thin-client and ASB daemon scripts`).
- Adds PowerShell 7.4+ `install-thin-client.ps1`, `run-thin-client.ps1`,
  `build-asb-daemon.ps1` and `deploy-asb-daemon.ps1` beside the shell scripts,
  with the same arguments, data-directory isolation and exit behavior. The
  installer bootstraps a checksum-verified Node 24.22.3 `win-<arch>` zip and
  pins npm `os`/`cpu` to the host for its own calls. Both thin-client scripts
  restore the caller's environment. The ASB wrappers prefer `py -3`.
- `audit-thin.mjs` normalizes asar separators. Before this, Windows listings
  used backslashes, so the excluded-runtime check passed vacuously and entry
  reads failed.
- `asb-daemon.py` writes Linux bundle modes explicitly on Windows: source tar
  modes for runtime files and umask 077 defaults for created files. A Windows
  build previously packaged `daemon/ao` and tmux/node binaries as `0666`.
  It refuses symlinked runtimes on Windows. Metadata and checksum files use LF.
- Validation: Windows x64 under PowerShell 7.7 with Node absent from PATH
  passed bootstrap, 83 thin tests, typecheck, packaging, audit and a native
  launch. A deliberately failing npm step stopped the installer with exit 1. The
  ASB bundle mode fix was checked with stubbed asb/ssh/go. No real Windows ASB
  build or deploy has run.

## Fresh ASB guests seeded from an upstream release runtime

- Implementing commit: `525a6dc155` (`feat: seed fresh ASB guests from an upstream release runtime`).
- A sandbox with no Orchestrator install could not be deployed. The harness
  installs only a complete bundle, while the builder copied ACP/tmux from an
  existing install. `--runtime-release TAG` seeds them from the official
  `Untrivial-ai/agent-orchestrator` `linux-x64.deb` after verifying GitHub's
  published SHA-256. It keeps only `resources/acp-runtime` and `resources/tmux`,
  caches them under `~/.ao/fork-builds/runtimes`, and keeps the runtime-input
  diff check against the tag. `v0.15.3` matches current main.
- Runtime entries are copied from archive to archive under the tarfile `data`
  filter instead of being extracted. Symlinks and modes survive on every host
  OS. This replaces the Windows symlink refusal and mode table from `c2c97c9e9`.
  Python 3.12+ is now checked explicitly. `install-thin-client.sh` pins npm
  `os`/`cpu` like the PowerShell installer.
- Validation (Windows): the real v0.15.3 deb downloaded and verified, then the
  cache was reused. A stubbed fresh-guest build produced 6,797 unique entries,
  kept its three `.bin` symlinks, and left node, tmux and the daemon
  executable. Its metadata records the v0.15.3 runtime commit and signature.
  The existing-install path was rechecked, including a symlinked runtime. Not
  yet run: the Linux `dpkg-deb`/`zstd` unpack paths, the updated
  `install-thin-client.sh`, and a live deploy.

## Claude Code Chat session cost

- `2e0cfd3ec6` adds the optional `AgentSessionCostReader` port and a host-owned
  `GET /sessions/{sessionId}/cost` read. Session Manager resolves the current
  native identity/config/account environment; the Claude adapter imports the
  existing `status_line_pricing.py` from that profile rather than executing the
  ANSI status line or copying its rate tables. The bridge has private AO caches,
  bounded time/output, discarded stderr and explicit coverage warnings. The
  original Terminal status-line/config remains untouched.
- The shared Chat composer displays the estimate beside context usage for
  general sessions, tasks and orchestrators. Native USD cost is the fallback;
  unknown is distinct from zero, and subscription value remains separate.
  `c3d0d1503e` excludes local/unscoped thin views and quiets older daemons;
  `24a94091c0` refreshes on turn completion/usage; `01275ed944` covers persistence
  lag. `39f9023f59` makes explicit API/subscription route annotations authoritative
  and tests helper-exception redaction. `5d779f341f` also preserves that funding
  attribution when the helper defers to native USD cost.
- [SESSION-COST.md](SESSION-COST.md) documents setup, semantics and exact merge
  seams. No migration, pricing collector, shared ACP lifecycle change,
  ASB/config edit or new desktop execution/credential capability is needed.
- Full affected Go suites and 497 UI tests pass, with focused private race/vet
  checks, actual installed-helper fixture validation on ASB and native Electron
  evidence using the final packaged assets. Full lint retains one unrelated
  archive-controller import-format failure; new-code lint is clean.
- The daemon and root desktop package are updated. Final daemon source is
  `5d779f341f`, desktop source `01275ed944`. DAEMON.md and VALIDATION.md record
  hashes, retained data and the recovery from a host OOM during concurrent
  validation. All 56 baseline sessions, eight projects and durable conversation
  history IDs survive. The crashed Terminal processes require native resume
  where still needed; the SSH forward is restored.

## Independent agents beneath a task

- `4842b67b2a` adds named task agents sharing the parent's checkout and branch,
  with their own harness, model, effort, permissions, starting interface and
  conversation. They are non-owning workers: no separate board rows, PR claims,
  checkout creation/removal, inherited transcript or automatic review workflow.
- The new migration, narrow state writers and existing input/controller
  boundaries enforce independent archive and reversible lock states. Management
  publishes a durable input fence before stopping the controller, closing scoped
  shells and canceling queued Chat work. Incomplete stops remain fenced and pin
  the checkout. Unlock and Restore never start or replay work.
- Chat uses existing durable history. Terminal keeps bounded scrollback snapshots
  before shutdown. Explicit permanent task deletion includes its agent histories;
  automatic expiry preserves them. Main/reviewer flow remains the default.
- `6512fdce73` fixes clickable tabs using upstream's original tab component and
  suppresses the misleading stopped-controller warning in deliberately locked
  history. `57755834ec` corrects the native smoke's Archive selector.
- `c67be42633` adds a direct host-scoped lookup for extra-agent links, since the
  normal sidebar query intentionally excludes them. It also completes the native
  Git project fixture and waits for menu exit before clicking the next control.
- [TASK-AGENTS.md](TASK-AGENTS.md) records the accepted scope, lifecycle semantics,
  API/CLI, snapshot bounds and exact merge seams. This requires the private daemon
  update as well as the thin desktop; older daemons retain their original tabs.
- Full affected backend suites, focused private race checks, frontend typecheck,
  89 thin tests, 737 related renderer tests and 297 ChatWorkspace/task-agent tests
  pass. The complete native Electron smoke passes with OS sandbox checks and no
  renderer exceptions. Root and isolated-lab application archives are identical.
- The private daemon is deployed on ASB after consistent backup and isolated
  OpenCode/local-DeepSeek and DSH Terminal checks. Existing data, identity and
  settings are preserved. DAEMON.md and VALIDATION.md record hashes and evidence.

## Task-agent interaction refinements and local desktop controls

- `aaea371fc2` reuses the actual normal `NewChatPage` within the task, adding a
  tab name and fixed parent, with separate drafts and ordinary launch readiness,
  model/effort/permission/interface controls. It replaces the extra toolbar with
  tab ⋯ actions, harness icons/activity spinners and locked history without a
  composer. Shared optional `ChatWorkspace` slots and custom `TabMenuSpec` entries
  retain upstream defaults. Extra-agent Chat/Terminal switching uses the existing
  host-scoped interface handoff hook and draft/admission dialogs.
- `70c28c4b5e` creates sibling agent forks under the same task with native context
  and the current shared checkout, never a file seed/restore or cleanup-owning
  branch. It restricts forks to the latest settled turn and fences locked,
  archived, missing-parent and stop-pending states. `44a3902f20` also preserves
  the native fork through session-service spawn admission; a real OpenCode test
  exposed the previously cleared callback. Preserve both admission seams during
  merges. The same commit series adds explicit coordination commands to lead
  and orchestrator standing prompts and the installed using-ao skill; no reactive
  coordination or transcript injection is introduced. See TASK-AGENTS.md.
- `4cad2c1fc7` restores native Terminal paste without exposing clipboard reads:
  the thin preload requests focused `webContents.paste()`, and xterm's ordinary
  DOM paste path normalizes/brackets the input exactly once. Explicit fullscreen
  is allowed only for the trusted main frame and own webContents. Other origins,
  subframes and permissions remain refused. Copy/selection, font and fullscreen
  callbacks retain the upstream Terminal command routing. See SECURITY.md.
- `d8ee072be9` suppresses generated next-prompt suggestions in the thin renderer,
  including cached suggestions. The private daemon disables the service before
  history/provider work and does not wire its background generation runner.
  Direct API requests also return empty; configured starter prompts remain.
- `bfcaf3c4be` makes native tests wait for normal start readiness and assert no
  suggestion requests. `ef5f3d01ad` preserves/restores the clipboard using the
  pinned Electron 44 async ClipboardItem API during native paste testing.
- The user-authorized real unowned-PR experiment used private draft PR #1 in
  `nathjw/agent-orchestrator`. The existing daemon and CLI attach successfully
  with normal harness credentials. The other-machine failure remains
  unreproduced; no speculative claim behavior change is made. The PR is closed,
  its temporary branch is deleted and the creation worktree is removed.
- Full affected Go suites, focused private race checks, vet and pinned new-code
  lint pass. Frontend typecheck, 91 thin tests, 272 focused and 864 broader UI
  tests pass (groups overlap). Complete sandboxed native Electron smoke and
  root/lab packaging/audit pass. Real OpenCode and DSH use only local DeepSeek
  inference for copied-history/recall, CLI coordination, strict interface round
  trips and lifecycle checks. VALIDATION.md records exact evidence and gaps.

## Deterministic requested-turn completion messages

- Plan: `485e1e56cd`; durable domain/storage/coordinator core: `a26135ad58`.
  API/CLI/native integration: `ad1a6962c3`; final native failure/history and
  desktop input protection: `f928db6977`. Detailed contract and merge map:
  [DETERMINISTIC-MESSAGING.md](DETERMINISTIC-MESSAGING.md).
- Private agent-originated `ao spawn`, `ao task-agent create` and `ao send` must
  choose `--notify on-completion` or `--notify none`. Attributed legacy API
  mutations enforce that choice too. Human desktop actions remain unsubscribed;
  ordinary builds preserve their omitted-policy behavior. `ao work get/list`
  inspects retained requests without starting work.
- Reserve a stable work ID before I/O. Exact retries return the original request
  and child; changed payloads conflict. Chat follows the actual durable provider
  turn, including batching/steering. The factual callback is generated without
  inference and delivered with a stable semantic message ID. Completion means
  this requested turn ended, not that the wider task or PR is finished.
- Migrations `20261123125548607_coordination_work_requests.sql` and
  `20261123142352702_coordination_dispatch_timestamps.sql` are additive. Preserve
  work history after session deletion; keep dispatch time separate from recovery
  sweep/fairness time. Regenerate sqlc rather than editing its output.
- Terminal startup binds its request/target/runtime launch before Runtime.Create
  and uses native launch argv for the first prompt. Real OpenCode 2 discarded an
  early typed prompt even after plugin setup; native argv avoids that race.
  Early admission/completion wins over a later startup probe failure. Never
  replay an uncertain native write or infer successful completion from idle.
- Managed OpenCode 2 and DSH carry prompt identity through admission and actual
  success/failure/interruption. OpenCode child executions are excluded; status
  idle cannot consume the authoritative outcome. DSH frames multiline messages
  as one bounded input, including embedded closing tags, and excludes thinking
  text from its final-response excerpt.
- Native receipts are fsynced into a bounded private AO-data spool before HTTP.
  Drain before restart reconciliation and remove only after acknowledgement.
  Accepted lifecycle revision, work admission/outcome and pending callback land
  transactionally. Late receipts retain their outcome without overwriting a
  newer human prompt. Recovered history without an outcome remains uncertain.
- Chat callbacks queue behind busy turns and wake hibernated controllers. Locks,
  archives, approvals and explicit stops remain execution fences. Existing
  terminal composer protection is reused; tracked native messages additionally
  park observed unsubmitted desktop input when the harness lacks an inspector.
  See the design's input limitations before changing this boundary.
- Private standing instructions and the embedded using-ao guide require the
  choice, explain receipts/retries, and prohibit sleep/poll/background waiters
  for other AO agents. The existing main-agent/automatic-reviewer flow remains.
- No desktop execution, Cloud account, browser capability, telemetry or updater
  is added. Native opt-in currently qualifies managed OpenCode 2/DSH; other
  supported harnesses use Chat or explicit opt-out. Old native processes require
  an explicit relaunch to load the protocol; do not restart user work for them.
- Concurrent private-origin change `2a95522b2e` (GitHub FORBIDDEN check-run
  handling) was preserved by rebasing without conflicts; its full adapter suite
  passes. No force push or other-host work was overwritten.

## Named General agent presets

- Plan `59bb5715bf`, core/contracts `8c47c9b9b4`, shared editor `68940ca3d3`,
  distinct control labels and standalone coverage `35081484cf`. Full contract,
  commands, evidence and merge map: [GENERAL-AGENTS.md](GENERAL-AGENTS.md).
- The daemon owns a named catalog alongside existing role settings. Projects
  inherit it unless `ProjectConfig.generalAgents` is present. Preserve the
  pointer-array representation: absent inherits, `[]` is an explicit empty list.
  The additive settings migration and regenerated sqlc/API artifacts retain
  source and existing preferences; no running session changes on a settings save.
- `ao agent-preset list/get` discovers effective settings and their source.
  `ao spawn --preset` and `ao task-agent create --preset` apply concrete harness,
  model, effort and approvals through existing launch/work APIs. Task-agent scope
  follows its actual parent; standalone uses globals. Existing explicit notify
  choices, retry conflict behavior, approval fences and provider validation stay.
- The shared editor reuses existing readiness/model/effort/approval controls,
  supports global/project lists, and joins normal validation/autosave. Thin role
  templates remain desktop-owned; General defaults are host-owned. Optional
  props preserve the upstream role/Cloud controls and native mode defaults.
- Concise standing instructions and the embedded using-ao guide explain named
  lookup/spawn and cross-check reviews without altering the automatic reviewer
  workflow or adding polling, automatic agents or reactive workflows.
- Complete affected backend suites, focused private/race checks, final CLI suite,
  pinned new-code lint, frontend typecheck, 990 broader UI tests and the final
  affected UI rerun pass. Real OpenCode Chat/DSH Terminal preset launches verify
  saved settings, exact retries and one completion callback. Project override,
  explicit empty list and inheritance reset pass. No paid Claude call was made.
- Full isolated native Electron smoke, root/lab thin packaging and audits pass;
  their app archives match. The private ASB daemon is deployed after a consistent
  backup, with baseline records, tuning, project configs, settings, identity and
  the desktop tunnel preserved. The user's open desktop was left running and
  needs a restart for the new UI. DAEMON.md/VALIDATION.md record exact hashes,
  fixture cleanup and platform/CI gaps. No local execution, Cloud, telemetry,
  browser, updater or new network listener is added to the thin artifact.

## General settings UI cleanup

- `fc4f477ff1` reduces each General agent to three familiar grouped rows:
  Name with a quiet remove icon, Agent with harness/model/effort together, and
  Approval. Inherited entries display readable effort/approval names. Controls,
  host-scoped saves, inheritance and launch configuration stay unchanged.
- Copy is shorter: Add agent, Customize, Use project defaults, concise validation
  and one-line section descriptions. CLI examples remain in agent instructions
  and docs. Redundant effort/storage explanations are removed from settings.
- `a95067bc21` focuses the scratch Electron window before the existing native
  keyboard paste check and captures inherited settings after scrolling into view.
  An initial smoke failed that later paste check; its full rerun passes without
  changing the app's focused-window-only paste guard.
- 106 focused tests, final affected-label checks, typecheck, the full native
  Electron smoke, a 900px-width check and root/lab package audits pass. Archives
  match. GENERAL-AGENTS.md records screenshots, exact hashes and platform gaps.
  The rebuilt checkout desktop needs restart; the private daemon is unchanged.

## Prompt reports and authenticated remote artifacts (2026-11-24)

- `404c2c7639` removes the demonstrated fixed five-minute done-report delay in
  `ao_local`, retaining the existing durable coordinator and delivery fences.
  CLI saved receipts, bounded artifact/report lookup commands and explicit
  all-role reporting guidance prevent the TLDR lead's observed discovery loop.
- `6d9ccc6ae4` restores remote artifact reads/actions through the connected host's
  existing authenticated raw-file route. Private URL validation and relative
  asset roots preserve session/host confinement; the renderer allowlist, local
  execution ban and active HTML/browser exclusions remain in force.
- Tests/native fixtures through `c365f38384` cover reads, relative images, copy,
  edit, versions/restore and delete. See [REPORTS-AND-ARTIFACTS.md](REPORTS-AND-ARTIFACTS.md)
  for exact evidence, commands/merge seams, the 24 ms real report delivery check,
  deployed bundle identity, backup and validation limits.

## Artifact discovery, Chat controls and safe remote renders (2026-11-24)

- Plan `992cb6b250`; daemon `dccea5ca65`, `4df158fc27`; UI `483536388a`,
  `5daeadb325`, `4173271b58`, `12cf3d00c6`; isolated render `adaf4af8da`,
  `63af33df39`. Exact merge seams, observed failures/fixes, verification and
  deployment identities: [ARTIFACTS-AND-CHAT-POLISH.md](ARTIFACTS-AND-CHAT-POLISH.md).
- Add project and standalone artifact libraries, preserving archived ownership
  and existing remote actions. DSH receives an owned artifact write root and
  direct recipe; saved Chat Bypass now matches its Terminal approval behavior.
- Stop the owned Terminal CLI before native stability probes in private handoff;
  preserve rollback and identity fences. Show lead activity in ordinary/split
  tabs. The optional thinking checkbox shares explicit host/session scope and
  keeps the existing streaming expansion default. General validation stays next
  to its field; the displayed catalog default saves without reselection.
- The owner's remote `ao render` request authorizes a narrow, interactive
  render-document exception. Keep opaque render-only origins, no API capability
  in URLs, response CSP and empty Connection-Allowlist, exact subframe requests,
  trusted-frame IPC, and Chromium minimum enforcement. No general browser or
  local execution capability is restored. Preserve upstream source and behavior
  outside the private branches.


## Artifact page UI refinement

- `5bc2d1ac09` aligns artifact nav active/idle styling with session rows, replaces
  outlined owner cards with app surfaces, defaults archived output to hidden,
  nests task agents and adds owner-overview/transcript navigation.
- An optional shared viewer breadcrumb slot removes the duplicate header while
  retaining file menus/actions, parent-worker attribution and Orchestrator naming.
  Optional picker content positions the thinking checkbox after model/effort;
  remote render padding preserves every isolation policy.
- Typecheck, 853 affected frontend tests and the explicit isolated native
  artifact/composer scope pass. Full default native smoke/its earlier OS focus
  gap is not relabelled as passed. See the follow-up in
  [ARTIFACTS-AND-CHAT-POLISH.md](ARTIFACTS-AND-CHAT-POLISH.md) for evidence/merge seams.


## Project navigation and handoff refresh state

- `0aad2577d1`: Artifacts is the first project child, then Orchestrator, pinned
  tasks and active tasks. The orchestrator uses the existing mascot and retains
  working/attention indicators at the row end. Artifact/mascot icon slots match
  session indicator width; the standalone artifact row uses the shared submenu
  offset as standalone sessions. This is private sidebar presentation only.
- `d02f98a690`: Chat suppresses transient refresh alerts during optimistic arrival
  and controller handoff. A successful live-page query now clears the separate
  remote refresh-error flag, including the normal query invalidation performed
  after a switch. Older-history reads and failed live reads retain failures.
  The transition lifecycle, API errors and actual post-handoff alerts are intact.
- Preserve the private project ordering and shared status components when merging
  sidebar changes. Preserve both the Chat handoff guard and live-page recovery
  in `useConversation.ts`; hiding every refresh error would mask genuine failures.

- 285 affected tests, typecheck and the real isolated native artifact/composer
  scope pass, including measured alignment and row-order checks. Root/lab thin
  packages are rebuilt, audited and identical. VALIDATION.md records evidence,
  exact archive hash and retained default-smoke/platform gaps. No daemon update.

## Persisted thinking display and commands in progress

- `c1e14e3e3b` replaces host/session-scoped transient thinking state with one
  desktop-profile preference. Both composer placements subscribe to same-window
  and native storage events, so changes apply immediately to every chat and
  survive reload/restart. Default streaming expansion and manual controls stay
  intact. No provider/model settings change.
- The private `RunningCommandsPanel`, above the composer, exposes unresolved
  shell work in running turns, including generic MCP command inputs. Expand for
  the command, duration, directory, process/terminal handle and latest available
  output. Completed/failed/history work and stopped/transitioning controllers
  cannot appear as live work. Detached process liveness is not inferred from a
  completed tool call. Real ASB metadata shapes informed the supported inputs.
- Merge seams: preserve the thin `ChatWorkspace` guard, the profile-wide hook in
  `thinking-display.tsx`, both checkbox placements and the string-or-number
  `CommandDetail.processId` matching the Codex adapter. Existing daemon/API,
  local-execution exclusions and security authority are unchanged.
- 741 affected tests, typecheck, isolated native artifact/composer checks and
  matching root/lab package audits pass. Exact evidence and unrun full-native/
  platform checks are in VALIDATION.md; behavior is in
  [ARTIFACTS-AND-CHAT-POLISH.md](ARTIFACTS-AND-CHAT-POLISH.md). No daemon update.

## Background shell waits

- `bba3d03a88` follows the real ASB **Process Tests** examples: DSH completes its
  `bash` launch before blocking on `job_output` with `job_id` and `wait: true`.
  That wait has no command input and was omitted by the first command panel.
- The private panel now correlates unresolved waits with explicit background
  launch receipts, including timeout-to-background receipts. It shows the
  original command, job handle, elapsed time and previous/current output. ACP
  text-content results are decoded for both background and foreground shells.
  Missing launch history falls back to the job ID. No activity record is mutated.
- Preserve the active-turn/controller/approval guards and wait identity: a
  completed launch or output read never establishes ongoing process liveness.
  The row clears when the wait returns, even if the background job continues.
  There is no new process polling, execution, IPC or daemon/API surface.
- All 746 affected tests, typecheck, isolated native artifact/composer checks and
  matching root/lab package audits pass. Tests/native fixture use the observed
  DSH shapes. See VALIDATION.md and ARTIFACTS-AND-CHAT-POLISH.md for exact checks,
  evidence and retained platform gaps. Restart the rebuilt desktop; no daemon update.

## Desktop and private daemon dependency security refresh

- Plan/baseline `c7bda97386`; dependencies and compatibility seams `33e34f9621`;
  compiler-target cache `3cfda93119`; browser/async test fixtures `42bc9826e9`.
  The owner scoped this pass to the thin desktop, daemon and their build tools.
  Separate mobile, docs-site, Cloud/Daytona tooling and external harnesses remain
  unchanged. Exact versions, holds, overrides and provenance:
  [DEPENDENCIES.md](DEPENDENCIES.md).
- Upgrade Electron 44.7 → 45.4.1, Forge 7 → 8, rendering/sanitizing/editor/terminal
  libraries and compatible private Go modules. Refresh the patched Claude runtime
  transitives and bundled tmux/libevent/ncurses/utf8proc. Root, desktop, product UI
  and ACP-runtime npm audits all report zero findings; private Go source and
  bundled-binary scans are clean. No API/schema or merged migration changes.
- Preserve `.cjs` entry/preload/audit paths and Forge's new hook signature, diff
  parser options, Lexical runtime node guards, shared Motion peer compatibility
  and the explicit Vitest mock lifecycle on upstream merges. Keep the documented
  storage/ACP/compiler/translation pins; failed upgrade trials must not be hidden
  by removing tests or weakening packaging patch tripwires.
- Keep the compiler command/target in native runtime cache identity. The portable
  tmux build was verified on real ASB in an isolated terminal; no system packages
  were installed. After the owner's separate rollout approval, production ASB
  was updated to the exact `42bc9826e9` managed bundle using the idle/backup
  procedure. Running executable identity, readiness, database integrity, all
  baseline data/settings/artifact hashes, listener authentication and the
  existing desktop SSH forward pass. See DAEMON.md for the private backup path
  and provenance; there were no new code or schema changes during rollout.
- Independent root/lab thin packages match and pass capability/fuse audits;
  actual Electron 45 math/diagram rendering, artifact editing and the complete
  native suite (including terminal input/paste/fullscreen) pass. Full frontend/Go
  attempts and remaining baseline,
  environment, race-timeout and platform gaps are recorded in VALIDATION.md.

## Live cost, task-agent worktrees and Chat polish

- Plan `15295e2a6e`; live Claude cost `0433b55d1c`; task-agent file/review actions
  and linked-worktree service/API `2885260ed1`; artifact typography and explicit
  steering guidance `ad2b2c8eea`; Chat column alignment `37cfdfb225`.
  [Design, behavior and merge seams](LIVE-COST-AND-WORKTREE-REVIEW.md).
- Preserve the live bridge's reuse of the installed pricing helper, explicit
  partial/unknown states, subscription annotations, final native fallback and
  redacted compatibility failures. Do not move rates, credentials or provider
  requests into Electron. New helper-version updates require the real-module
  regression, including direct/all-Anthropic routes.
- Keep task-agent file actions host-scoped and absolute identities intact.
  External checkout access is private-profile/read-only and limited to live
  Git-registered worktrees of the session's repository, with a common-directory
  check and filesystem-order confinement on every read. Keep absolute writes
  rejected, stored session roots unchanged and the original upstream boundary.
  Never replace an unresolvable file with a main-checkout basename match.
- Compact artifact styling is scoped to expanded thin artifacts. Both Chat
  columns reserve the same quick-jump gutter at each Appearance width. Standing
  guidance and embedded command examples recommend steering for corrections
  to active work and queuing for independent follow-up; notification policy
  remains separate. Existing native processes retain their loaded instructions.
- Full affected default Go/UI suites, private focused/race checks, actual ASB
  Git tests, a genuine Claude CLI with mock-provider live pricing, native
  Electron workflows and matching root/lab package audits pass. The native
  scenarios began in `3462f3c305`; `5c4bf7fc5d` and `c063420f99` preserve both
  settings-dismissal/default behavior and four-width geometry, and wait for the
  inspector's final layout. Production ASB runs `3462f3c305`; root/lab desktop
  archives match. Idle backup and all preserved-data checks pass.
  See VALIDATION.md for evidence and exact private-suite/platform limits.

## Complete Docker builds for ASB

- Plan `ce21fb7fcc`; implementation `caafae632b`; proxy-aware Node downloads
  `8969706fa9`; manual private build/smoke `dbeb833200`; failed-build install
  guard and artifact refinements `77bfa27e05`.
- Root shell/PowerShell build/deploy scripts retain their names. Docker is now
  the default and builds all three required components from a committed source
  snapshot: static `ao_local` daemon, pinned Node/patched ACP adapters and pinned
  tmux/static support libraries. There is no installed-host runtime dependency,
  host compiler requirement, Electron build or upstream release seed. Build
  needs no sandbox. Deployment is `./deploy-asb-daemon.sh SANDBOX`, with the
  equivalent `.ps1` on Windows. The explicit `--builder reuse` preserves the
  older native-Go path for pre-container refs and specialized builders.
- Additive merge seams: `scripts/asb-container/{Dockerfile,package.py,smoke.py}`,
  host routing in `scripts/asb-daemon.py`, and the manual-only private workflow.
  Existing frontend ACP/tmux scripts remain the pin/patch source of truth. Keep
  Go's image aligned with `backend/go.mod`; the build rejects toolchain drift.
- Only narrow tracked source enters Docker; no `.git`, credentials, installed
  runtime, desktop state or ASB service data. Digest-pinned Bookworm toolchains
  avoid the desktop's newer glibc. The archive preserves executable/link modes,
  normalizes metadata, rejects escaping links, records source/runtime/profile
  and migration compatibility, and has a SHA-256 sidecar. Cached archives are
  checked before reuse. Failed builds never enter ASB installation.
- No ASB/config repository change was needed: the existing generic complete
  bundle transaction owns validation, staging, activation, readiness and rollback.
  The artifact is host-independent; previous-release compatibility comes from
  ASB's receipt. It does not guess an unmanaged upstream install's old schema.
- Six local Python tests, all 27 existing CI-script tests, shell syntax and
  whitespace pass. Clean manual run
  [45386322226](https://github.com/nathanw-io/agent-orchestrator/actions/runs/45386322226)
  built source `dbeb833200` in 4m53s and passed a fresh-data component/daemon
  smoke. The downloaded bundle passed again inside ASB with production PID
  `411488` unchanged. Node 22.23.5, tmux 3.8 and glibc <=2.36 are verified.
  The ASB dependency allowlist was retained; the complete build ran on the clean
  runner. Actions was temporarily enabled solely for this manual test, then
  restored to disabled. No production deployment or data mutation occurred.
- See [CONTAINER-BUILD.md](CONTAINER-BUILD.md) for commands, exact bundle hash,
  evidence, network requirements and native Windows/macOS/arm64 verification gaps.

## Messaging refinement and automatic joined assignment results

- Plan `1e5cbf5701`; core `4e22b84d8fc5`; native timeline fixture `c5caf60e4e`;
  coordination comments/gate cleanup `a4a401256a`; focused native scope and
  fixture synchronization `fe53dec55c`. The owner confirmed an explicit
  saved join: selected children end, one lead synthesis runs, then the daemon
  returns that result to the original caller. Ordinary turn callbacks remain.
- `ao send --progress --notify none` records one idempotent turnless Chat notice
  without provider/controller input. Normal send is explicitly documented as
  waking its recipient even with `--notify none`. No routine acknowledgement,
  starting or completion pings; actionable blockers/corrections still use the
  existing semantic send/steer path. Terminal progress targets are refused.
- `ao work result` returns the exact correlated response, bounded excerpts and
  registered artifact links. `ao work get` derives callback queued/processing/
  finished state from durable records. No latest-turn substitution or polling.
- `ao work join` transactionally binds up to 16 selected request IDs before
  launch, consumes their individual callbacks, and persists its exact synthesis
  dispatch frame before delivery. The ordinary work outbox tracks that summary
  turn and automatically delivers `[AO assignment result]` to the original
  caller; the lead need not remember `ao report --done`. Missing members,
  failures, input fences and uncertain delivery remain explicit. Chat leads only;
  no workflow DSL or implicit task/PR completion. Later done reports also
  supersede older waiting checkpoints in the same batch, retaining history and
  acknowledging every claimed record.
- Merge seams: coordination service/daemon adapters, CLI HTTP commands, strict
  app-API DTOs plus regenerated OpenAPI/TS, migration
  `20261124123854815_coordination_join_members.sql` and sqlc queries, shared
  `agent.progress` timeline display, and concise `ao_local` standing/embedded
  instructions. Preserve atomic reservation and immutable replay text. Native
  delivery and permissions fences are reused. Upstream command classification
  is metadata only; private telemetry stays disabled. The preserved SQLite
  vacuum test accounts for an extra pointer-map page separately from its bounded
  freelist reclamation. No new desktop execution/IPC, listener, auth exemption,
  Cloud, telemetry, browser or updater capability.
- Complete affected ordinary Go suites, private focused/race checks, pinned
  new-code lint, generated contracts, typecheck, 65 timeline tests and 129 thin
  tests pass. The real isolated ASB assignment used the same prompt/folder/
  settings: seven total turns versus eleven; two lead turns versus six; no manual
  pings, roster/transcript checks, word-count calls or final report. Synthesis and
  artifact were delivered automatically in 1.763 seconds. A real duplicate
  progress test persisted one notice with no new model turn/message. Owned eval
  agents/daemon were stopped and history retained separately from production.
- Focused native progress checks pass with OS sandbox enforcement, no response
  controls and no submitted model prompt. Linux lab/root packages match and
  audits pass. The complete native smoke retains an explicit environment gap
  in existing animation/window-focus checks; no full native pass is claimed.
  The idle, backed-up production ASB now runs `a4a401256a`; all protected-data,
  actual-executable, readiness and listener-auth checks pass. Restart the rebuilt
  desktop to load its progress renderer. The owned temporary lab is removed;
  evidence remains outside its checkout.
- Full evidence, limitations and operational rollout:
  [MESSAGING-EVAL.md](MESSAGING-EVAL.md), [VALIDATION.md](VALIDATION.md),
  [DAEMON.md](DAEMON.md). Keep raw provider history and credential-bearing service
  logs outside Git. Desktop/native platform gaps are recorded with their exact
  evidence rather than inferred from compilation.

## Efficient CLI guidance after the owner's rerun (2026-11-25)

- Implementation `75082fdfc4`, following `default-55`–`default-58`. The owner
  explicitly scoped this follow-up to correct/efficient harness usage, leaving
  assignment strategy and the lead's repository-analysis behavior unchanged.
- Private standing guidance and the embedded catalog say to invoke the installed
  `ao` executable through the harness shell/exec tool, with a direct example,
  existing project/session environment IDs and help only when needed. No guessed
  JavaScript/MCP `tools.ao` entry point is required.
- Shared role text corrects `ao status` to daemon-health diagnostics and uses
  session listing for active-worker discovery. Copyable spawn/send examples,
  including the Copilot reminder, include the explicit notification choice.
- Worker/report/work guidance consistently exempts saved-join synthesis from a
  second manual done report. Delegators request registered deliverables and a
  final response. Child-ID examples include the lead and a fresh assignment
  label; host-wide IDs are retained only for exact retries.
- These are small text seams in existing templates and embedded guides. No
  runtime protocol, API/schema, storage, security boundary, permissions, desktop
  code or ACP/tmux input changed. Ordinary worker reports remain supported.
- Full affected ordinary suites and private rendered-prompt/embedded-guide
  checks pass, as do pinned new-code lint, formatting and whitespace checks.
  Delivery and preserved-data evidence are in VALIDATION.md and DAEMON.md;
  the audit/context is in MESSAGING-EVAL.md. No claim is made that a model
  rerun was performed for this text-only follow-up.

## Explicit artifact handoff contract (2026-11-25)

- Core `422785f946`, after the owner's `default-59`–`default-62` run. The parent
  brief assigned final child files in `/tmp/opencode`; children returned file
  confirmations without registration. Preserve the diagnostic run, not its
  incorrect handoff recipe.
- Private role guidance now requires every requested file, including task-agent
  outputs, to be written directly in the agent's own supplied artifact root,
  registered once before turn completion and returned as a registered link.
  Delegators pass a filename/contract rather than shared `/tmp` paths or their
  own root. Child readers use work results and scoped artifact reads. A raw path,
  file confirmation, report attachment or legacy root-file listing is not
  registration. No registration step is waived by the task-agent report exemption.
- The private artifact prompt gets the project ID at its one call site and
  supplies an escaped canonical link with actual project/session ownership;
  standalone sessions receive their resolved `__standalone__` link. Existing
  spawn/restore coverage now checks root/link ownership. Missing data-dir context
  omits artifact instructions rather than producing a bogus root path.
- Known AO recipes execute without source/guide-directory/help verification;
  unknown operations and actual errors retain scoped help. Known presets are
  used directly. The last artifact-section manual-report ambiguity is removed
  for extra agents and joined synthesis.
- Merge seams are existing private prompt/embedded-guide text and one internal
  signature/caller. Preserve upstream artifact text, private capabilities,
  DSH's scoped write recipe and transient renders. No API/migration, permission,
  filesystem authority, automatic registration or desktop change. Actual task
  research/review strategy is unchanged. Tests, model handoff and deployment
  evidence are in VALIDATION.md and DAEMON.md.
- The isolated real local-model handoff passed: seven turns, four completed
  requests, three explicitly registered reports in distinct owning roots and
  successful scoped reads. Zero AO-tool probes, guide/help reads or temporary
  Markdown handoffs occurred. Evaluation agents/daemon are stopped; the owner's
  original run and staged files remain intact. Production now runs `422785f946`
  after an idle backup; binary/guide, integrity, protected-data and authentication
  verification pass. Fresh launches receive the guidance; no desktop rebuild.

## Harness submenu pointer navigation (2026-11-25)

- Fix `0b20884446`; native regression scope `76638489f6`. Reproduced in the real
  thin desktop: a diagonal move toward a lower harness crosses a tab-menu row.
  That ancestor menu takes focus and dismisses the independently rooted picker;
  Radix's immediate-parent submenu grace does not cover the outer row.
- Existing `ui/menu-focus.ts` now records an open option submenu's pointer route.
  Option/dropdown/context rows preserve focus while a mouse moves toward its
  visible side panel within a bounded one-second triangle. Left-opening panels
  are supported. Entering the panel, returning to the trigger, reversing/leaving
  the route, expiry or removed content releases the guard. Clicks and keyboard
  handling remain with the existing primitives; no persistent open override.
- Merge seams are the existing option-trigger leave handler and shared menu-row
  move/leave handlers. Preserve consumer callbacks/default prevention, selection
  close behavior and ordinary focus return. No layout/styling, API, daemon,
  permissions, desktop IPC or remote/local execution capability changed.
- All 185 affected UI tests in 29 files and full frontend typecheck pass. Native
  regression passes slow gap/diagonal traversal, selection, Cancel and Escape
  from both the ellipsis and right-click tab menus. Before/after screenshots were
  visually reviewed. Root/lab packages match and capability audits pass. Exact
  evidence/platform limits are in VALIDATION.md. The lab is removed; restart the
  rebuilt thin desktop to load the fix. No ASB daemon update is required.

## Remote controls and inspection foundation (2026-11-25)

- Implementing commits: recorded changes `6ee278e222`, OpenCode questions
  `4f3659c616`, scoped stops `934b26c148`, remote browser `9b2c5d8df0`.
  Earlier artifact resolution/heading adjustment: `2721c5db20`.
- Preserve the additive remote-browser adapter and thin pixel/control replacements;
  do not restore upstream local browsing. Browser packaging uses a separate
  pinned official Chrome payload, normal sandbox and pipe-only CDP. ASB bundle
  prerequisites live in agent-sandbox `c59373f` and config `5d653da`.
- Inspection foundation adds measured usage facts, source-query epochs, bounded
  existing-controller context reads and Claude saved-request reconstruction.
  Keep usage outside activity/idle accounting, and never sum cumulative samples
  or infer a counter reset from a daemon/controller or SDK-query restart. Generated SQL comes
  from the new migration/queries. Runtime patch drift guards and tests remain
  required when upgrading Claude ACP/SDK.
- Required harness integrations are Claude Code, OpenCode and dsh. Claude alone
  requires monetary cost. Existing other-harness generic behavior is retained.
- Full affected foundation Go suites and 53 runtime tests pass; the real Claude
  ASB request reconstructs 44 source sections/58,406 text bytes with all message
  references resolved. Thinking and encoded attachments remain omitted explicitly.
  Combined Electron integration, inspection views and final rollout are pending.

## Working-directory bundle source and diagnostics (2026-11-25)

- Docker preflight diagnostics: `3990ffb17e`. Missing Buildx, socket access,
  unavailable engines and non-Linux containers get actionable errors together;
  raw Docker diagnostics are not copied into the error. Eight tests pass.
- Owner-requested build/deploy default: `f07261c6f3`. Both root entry points use
  current working source, including uncommitted tracked changes and new source
  files, with no implicit `origin/main` fetch. A temporary index/local snapshot
  object retains reproducible hashes without changing the branch or user index.
  Ignored/local binary and untracked environment/key/credential files stay out.
  Explicit `--ref` retains committed-source builds. Nine build tests pass.
- Inspection foundation is `bca6bddae9`: append-only usage measurements, native
  query epochs, bounded existing-controller context reads, and Claude request
  reconstruction. It adds one migration; rollback across that schema boundary
  requires a consistent pre-update database backup.

- The live cost resume check found Claude restores cumulative totals across SDK
  query replacements: USD 0.1974276 became 0.2018294 after another request.
  Aggregation therefore keeps a maximum per native conversation rather than
  adding query maxima. Source query UUIDs remain provenance/deduplication facts,
  not evidence of a new bill. This correction is required with the inspection
  views; fresh streamed readings also outrank cached generic native fallback.

## Context, timeline and task usage views (2026-11-25)

- Implementation `2b68fa5a41`, on inspection foundation `bca6bddae9`. The thin
  Context meter and Session timeline overflow entry open a main-area inspector
  with searchable text, measured allocation, expandable/virtualized spans,
  zoom/filter/detail, and context/cost observations. Thinking is omitted from
  the timeline payload. A reviewer never accidentally inspects its worker.
- Native readers cover Claude Code, OpenCode 2 and dsh. Preserve native directory/
  identity validation, bounded reads and the distinction between Claude's saved
  model request and other harnesses' partial recorded histories. Claude children
  attach by exact ACP scope/native binding and explicit parent tool relation.
- Board totals include archived task agents/reviewers, normalized tokens and
  explicit partial-counter fallbacks. Claude costs use cumulative native totals
  rather than summed resumed-query readings; host pricing, subscription separation
  and binding-fenced caches remain daemon-owned. No public price service or local
  desktop execution is added.
- Current affected backend suites, frontend typecheck, 364 UI tests and nine
  bundle tests pass. Real ASB checks cover all three harnesses, a durable OpenCode
  question, in-flight Claude allocation/cost, native child spans, resumed cost
  counters, all stop scopes, archive membership and retained history/workspaces.
  Native Electron visual review, final packaging and production deployment remain
  the active delivery steps; do not infer their completion from this entry.

## Final inspection UI and remote browser path correction (2026-11-25)

- `1ac3517eae` adds explicit System prompts / Tool definitions / Messages source
  filters, neutral unused-context allocation, readable allocation labels and a
  timeline that fits its pane at default zoom. The native fixture covers real
  input schemas, search, native children, zoom and dismissal; the board also
  verifies aggregated task tokens/Claude cost, including archived membership.
- `7dee0d1d78` fixes Chrome's Unix socket length failure under long ASB AO paths.
  Keep its private cwd and relative TMPDIR together: moving temp files outside AO
  state or disabling the Chromium sandbox is not an acceptable merge resolution.
  Native long-profile and full Electron-to-ASB pixel/control checks pass.
- Context coverage is provider-owned: Claude's latest saved model request includes
  system prompts and full tool schemas. OpenCode 2/dsh expose partial native
  histories; do not imply unseen system/tool context was reconstructed. Thinking/
  opaque attachments and historical per-model-call selection remain explicit
  coverage limits. See VALIDATION.md for exact tests and native evidence.

- Native follow-up `0b40678ed1` verifies task-board token/USD badges and updates
  the stale artifact heading smoke expectation to the new 20px scale. The complete
  Electron smoke passes, including actual native Terminal paste/fullscreen;
  focused inspection and real remote-browser checks pass independently.
- The final complete bundle is built by explicit private Actions run 45621745842
  from `1ac3517eae`. Actions are restored to disabled; no release workflow or
  publishing path is used. Production identities/data checks are in DAEMON.md.

## Consistent context and timeline inspection (2026-11-26)

- Plan `33897f35d5`; daemon/native reader and API implementation `0872b4ff1b`;
  thin UI, coverage labels and merge documentation `57b8706743`; native fixture
  timing corrections `be13c1df90` / `8f8398ddc2`; missing Codex rollout fallback
  `e287c7fad7`; capture metadata minimization `b44f30ed51`. This explicitly supersedes the earlier omission
  of thinking and extends native inspection to Codex at the owner's request.
- Preserve raw recorded JSON/provenance, semantic role/type and tool call/result
  separation. Context defaults to Raw JSON; Timeline defaults to Parsed text.
  Shared icons/type labels, paragraph spacing and input-before-result detail
  replace flattened messages. Context and Timeline both appear with icons in
  main/task-agent menus. Router, panel and same-session sidebar intent dismiss
  the main-area inspector.
- Keep native request/system/tool records: Claude saved request/hash references,
  dsh pure current-context/header projection, verified Codex rollout records and
  optional passive OpenCode `http.request` body capture on new provider launches.
  Existing OpenCode runs cannot recover unrecorded wire bodies; Codex built-in
  schemas/model-call boundaries may be absent. These limits are visible.
- Exact provider allocation remains token-based; a consistent UTF-8 recorded-text
  breakdown is separately labelled in bytes. Never convert bytes into token
  categories or zero-fill unrecorded context. Current native branch history does
  not displace queued, other-branch or not-yet-persisted AO turns.
- Preserve identity/workspace/owner fences, bounded reads/responses, mode-0600
  atomic capture journals and exclusion of transport credentials. No new desktop
  execution, IPC capability, outbound service or listener. See CONTEXT-TIMELINE.md
  and SECURITY.md for the exact merge invariants and evidence.
- Final bundle source `b44f30ed51` is deployed to ASB. All 101 sessions, eight
  projects, 53 artifact files, app/project settings, native identities and three
  pairings are verified intact. All four owner examples pass deployed API checks;
  no production prompt was sent. Exact hashes, backup and runtime provenance are
  recorded in DAEMON.md. Desktop install/audit and isolated focused native checks
  pass; full final native rerun is recorded separately in VALIDATION.md.

- Full desktop smoke reached task-agent interface switching, then failed waiting
  for its menu to unmount after Chat-to-Terminal. This broad-suite gap remains
  explicitly recorded; focused inspection/navigation, affected suites and real
  ASB checks pass. No full native smoke pass is claimed for this revision.


## Host-grouped sidebar navigation (2026-11-26)

- `frontend/src/thin-client/renderer/Sidebar.tsx` replaces the host dropdown and
  combined project list with one visible, collapsible section per saved host.
  Sessions, standalone artifacts and Projects belong to that host. Project and
  section expansion choices remain independent when collapsing/reopening a host;
  project rows no longer repeat the host in a small subtitle. Host names retain
  the existing selection behavior for general actions and footer settings.
- Search temporarily reveals loaded matches through collapsed ancestors, then
  restores the previous expansion choices. Route changes reveal the owning host
  and project without reopening collapsed hosts on routine workspace refreshes.
  Connection/retry status remains host-scoped; rejected-host caches stay hidden.
- `Shell.tsx` renders creation controls per host and binds directory initialization,
  project registration, defaults and orchestrator startup to that explicit host.
  Keep this binding when merging upstream shared project-creation changes.
- Sidebar regression coverage includes duplicate IDs across hosts, general-session
  ownership, independent nested collapse, search restoration, navigation reveal,
  cached offline rows and rejected-host hiding. The isolated Electron fixture has
  an `AO_THIN_SMOKE_HOST_TREE_ONLY=1` scope for two authenticated hosts, deliberate
  ID collisions, collapse, search and per-host project browsing. No preload,
  transport, daemon or local execution capability changes are introduced.

- Verification: all 169 thin tests (32 files), frontend and E2E typechecks,
  Linux production thin packaging/capability audit, and the final sandboxed
  two-host Electron smoke pass with no renderer errors. The broad upstream
  frontend attempt was stopped after unrelated failures: a missing native
  `better-sqlite3` binding and the optimistic-chat fixture's missing QueryClient.
  No full upstream suite, macOS/Windows native or live-host pass is claimed.

## Project menu ordering and Board colors (2026-11-26)

- `e9721ecb66` updates only the thin sidebar: Work queue, Artifacts and
  Orchestrator precede tasks in the shared Board lane order (Building,
  Validating, In review, Ready). Agent activity time sorts each lane newest
  first, with update time as the fallback. Pins no longer override status or
  keep merged tasks out of Completed. Merged tasks still working or waiting for
  input stay active; search and route selection reveal completed tasks.
- Task circles reuse `getSessionStatusDotView`, including Board attention/merged
  overrides and working pulse. Orchestrators retain their mascot and activity
  indicator. Preserve this thin-only choice when merging upstream sidebar
  marker changes; no daemon, transport, preload or local execution boundary
  changes are involved.
- Verification: all 178 thin tests (32 files), frontend and E2E typechecks,
  Linux thin production packaging and capability audit pass on Node 24.22.3.
  `AO_THIN_SMOKE_PROJECT_MENU_ONLY=1 npm run thin:smoke` verifies ordered rows,
  active/merged colors and the Completed disclosure in sandboxed Electron with
  isolated fixture data, with no renderer errors. Matching before/after native
  captures are session artifacts, not repository files. This is fixture
  verification, not a live-host or macOS/Windows pass. Remote validation is
  pending because all repository workflows were disabled at PR preparation.

## Board task usage footer styling (2026-11-26)

- `ae0a533fa1` gives `TaskUsageBadge.tsx` a padded, subtly tinted footer with
  a divider matching the shared session-card layout. A quiet Task total caption,
  token/cost icons and tabular values distinguish the metrics. Wrapped metrics
  stay right-aligned; subscription value keeps its own labelled row.
- Formatting, partial-total markers, coverage explanations, host-scoped queries
  and card navigation are preserved. Keep this thin-only footer when reconciling
  upstream session-card footer changes; no daemon, transport or preload changes
  are involved.
- Verification on current main: all 178 thin tests, frontend/E2E typechecks,
  Linux thin production packaging and capability audit pass with Node 24.22.3.
  Sandboxed Electron checks cover light/dark themes at 1440px and 1050px, token-only,
  token/cost, zero, partial and subscription totals, 14px inset, containment and
  footer navigation, with no renderer errors. Before/after captures are session
  artifacts. Native macOS/Windows and remote CI remain unverified; all repository
  workflows are manually disabled and were left unchanged.

## Copy session name and ID (2026-11-27)

- `1c6e3302cc` adds **Copy session name and ID** to the shared session menu
  when built as the thin client. It copies the displayed name, a newline and
  the full session ID through the existing write-only clipboard bridge, with
  the existing success/failure toast. Chat and Terminal use the same entry.
- Preserve the thin-client guard when merging upstream session-menu changes.
  No daemon request, preload capability or clipboard-read permission is added.
- Verification after rebase: all 189 thin tests, 44 shared menu/fork tests,
  frontend/E2E typechecks, Linux packaging and capability audit pass using
  Node 24.22.3. Native clipboard and remote CI results are recorded in the
  session report.
- Rebases preserve the sidebar-collapse and input-sizing ledger entries.
  The copy action applies unchanged, with no implementation conflict.

## Nested session artifacts and saved sidebar collapse (2026-11-27)

- `16e1a42044` indents standalone Artifacts and general sessions beneath Sessions.
  The existing Sessions disclosure hides both. Host and nested menu collapse
  choices persist in the isolated desktop profile under verified host IDs;
  startup and delayed workspace loading preserve them. Route changes still
  reveal the destination, and search expansion remains temporary. Preserve these
  thin-only navigation choices when merging upstream sidebar changes.
- Node 24.22.3 verification: all 186 thin tests (32 files), frontend/E2E typechecks,
  Linux thin production packaging and capability audit pass. The sandboxed
  two-host Electron fixture checks indentation, Sessions collapse, saved collapse
  after reload and a full quit/relaunch, with no JavaScript exceptions. Restart
  logged one transient refused proxy request before reconnecting. Matching native
  before/after captures are session artifacts, not repository files.
- The broader upstream CI-related suite has 744 passing, 53 failing and 3 skipped
  tests. All 53 failures reproduce on the clean base: missing native SQLite
  bindings in browser-profile imports, browser-runtime token race assertions and
  existing renderer translation coverage. No full upstream pass is claimed.
  Windows/macOS packaging and the remote daemon bundle remain remote CI checks;
  the enabled Private test builds workflow supplies those runners. No daemon,
  preload, transport or local execution capabilities change.

## Host settings beside host navigation (2026-11-27)

- `3e5a89811c` moves Project defaults, Session defaults, Archive, Remote hosts
  and Harnesses from the thin sidebar footer into each host heading's **⋮** menu.
  Appearance stays in the footer. The existing project menu presentation is
  reused; collapsed and offline hosts retain access to their settings menu.
- Panel navigation carries the menu's host ID and waits for pending defaults
  saves before changing hosts. Its host overrides the underlying route only
  while the panel is open; Back to sessions preserves that route. Keep this
  thin-only host ownership when merging upstream navigation changes. No daemon,
  transport, preload or local execution capability changes are involved.
- Node 24.22.3: all 195 thin tests (32 files), frontend/E2E typechecks, Linux
  thin packaging and capability audit pass. The sandboxed two-host Electron
  fixture checks all five menu entries, cross-host targeting, route preservation
  and collapsed-host access, with no JavaScript exceptions. Native before/after
  captures are registered session artifacts, not repository files.
- Windows/macOS packaging and the private daemon bundle require remote CI.
  The local Docker API refuses this account's socket access. Full upstream
  suites were not rerun for this thin renderer change; their existing failures
  are recorded above. No live-host validation is claimed.
- Merging `1eba8a0b99` retained both appended ledger sections; the host menu
  and the content-sized chat input implementation merged without code conflicts.
- With no saved hosts, Appearance retains **Back to host setup**, returning to
  the automatic pairing form. The native shell navigation test covers this both
  on a fresh profile and after forgetting the final host.

## Content-sized chat inputs (2026-11-27)

- `9d905d2135` lets the shared Lexical editor consume an inherited height cap.
  Thin `ChatWorkspace` sets an active-chat limit of 20rem, twice the previous
  10rem cap. On the empty start screen it measures the remaining panel height
  after the heading, settings, attachments and launch tray, updating the limit
  on panel/control resize. Short and cleared drafts retain their compact size;
  excess text scrolls inside the editor.
- Keep the thin-only workspace sizing and shared editor's 10rem fallback when
  merging upstream composer changes. The height observer disconnects and clears
  the start-page override on navigation or the first send. No daemon, transport,
  preload, local execution or persisted-setting changes are introduced.
- Verification on Node 24.22.3: all 186 thin tests and all 620 tests in the five
  shared ChatComposer/ChatWorkspace/NewChatPage suites, frontend/E2E typechecks,
  Linux thin production packaging and capability audit pass. The sandboxed
  Electron fixture checks soft wrapping, long multiline input, content growth,
  scrolling, clear, window resize and saved-draft restoration with no renderer
  errors. At 1440x1000 the start input reaches 683px and active chat caps at 320px.
  Matching base/changed screenshots are registered session artifacts. Remote CI
  is pending; macOS/Windows native jobs and the private daemon Docker bundle
  remain remote validation gaps (local Docker socket access was denied).
- Rebase onto the sidebar/artifact changes retained both appended ledger
  sections; composer implementation and shared-source boundaries are unchanged.
  Post-rebase suites, typechecks, package/audit and the native fixture pass
  against `4316c4b298`; matching screenshots were refreshed from that base.

## Host-scoped agent favourites (2026-11-27)

- `8b034af819` keys model favourites and their saved settings by the picker's
  owning host ID. The favourites list and model-row stars use the same scoped
  store across new sessions, active chats and harness switching. Switching hosts
  updates mounted readers immediately; starring/removing the same model on one
  host leaves the other host's settings intact.
- The legacy unscoped list remains preserved for the full local desktop, but
  is not assigned to any remote host because its owner cannot be recovered.
  Remote lists start empty. Keep host propagation through both picker levels
  and separate host storage when reconciling upstream picker changes.
- These remain nonsecret renderer preferences in the isolated desktop profile.
  No daemon, transport, preload, filesystem or execution authority changes.
- Node 24.22.3 verification: all 197 thin tests, 42 focused picker/store tests,
  frontend/E2E typechecks, Linux thin packaging/capability audit and all 9 daemon
  bundle script tests pass. A sandboxed two-host Electron fixture reproduces
  the leak on the base and verifies separate favourites, active-chat reads,
  renderer reload, full restart and independent removal after the fix, with no
  JavaScript exceptions. Matching screenshots are session artifacts.
- The explicit broader frontend run has 1,337 passing, 53 failing and 3 skipped
  tests; all 53 failure signatures reproduce on the unchanged base in browser
  profile SQLite bindings, browser-runtime token races and renderer translation
  coverage. The initial CI-related graph-discovery command exited with signal
  143 before results. macOS/Windows packaging and the remote daemon Docker bundle
  remain remote CI checks; local Docker socket access was denied.

## Agent tabs for standalone sessions (2026-11-27)

- `1418915850` makes standalone sessions reuse the existing task-agent
  create/list/manage and shared-workspace lifecycle. The service and manager
  accept a ready standalone worker as a parent, borrow its scratch folder, and stop/archive its extra tabs
  before parent cleanup. Each tab keeps its own Chat/Terminal identity and history.
- Additive migration `20261126145606325_standalone_session_agents.sql` replaces
  only the parent-insert trigger with NULL-safe project ownership matching.
  Parent kind, ready-workspace, preparation, nesting and active-state checks stay
  enforced. Permanent deletion preserves standalone child number floors before
  the existing cascade, preventing reuse of old session IDs.
- Explicit agent links route to the standalone parent with that tab selected.
  Standalone artifact libraries discover agents omitted from root session lists,
  retain archived deliverables, and tolerate older hosts' unsupported rosters.
- Preserve these narrow seams when merging upstream; keep the normal session
  creation controls, host-scoped transport, durable task-agent guards and borrowed
  workspace rules. Each host needs the new private daemon/migration. No desktop
  process, filesystem, IPC, Cloud or authentication capability changes.
- Review follow-up keeps standalone child file reads and tab identities scoped
  to the child that recorded an edit. The parent hosts the pane; it never borrows
  a sibling's or parent's saved edit. Standalone task-agent scratch handling uses
  the existing bounded snapshot path, with no live outside-file reads or writes.
  Child ownership, sibling isolation and stale-snapshot refusal have regressions;
  the native fixture opens the child-owned edit through that child's API.
- Merged private main `d66171fda6`, retaining host-scoped settings and automatic
  review card indicators; the append-only ledger keeps both concurrent entries.
- Node 24.22.3 verification: all 217 thin tests after the main merge, 589 shared
  composer/session tests, both typechecks, Linux packaging/capability audit and
  the fresh sandboxed Electron standalone-tab/artifact flow pass. Private daemon
  build, Go vet, sqlc drift and Linux CLI E2E pass. The registered session report
  retains exact broad-suite baseline failures, timeout retries and platform gaps.

## Work queue card automatic review indicator (2026-11-27)

- `c1927ba2f6` shows **Auto review** with the existing shield-check icon on
  queue cards whose saved `autoReview` setting is enabled, matching the
  existing **Auto merge** row. Both choices render independently on pending,
  active and completed cards through the shared thin `QueueCard` component.
- Preserve the item-summary flag when merging upstream queue changes. This is
  presentation only; no settings, scheduling, daemon API, preload or execution
  capability changes are introduced.
- Node 24.22.3 verification: all 192 thin tests, frontend/E2E typechecks, Linux
  thin packaging and capability audit pass. Matching sandboxed Electron captures
  use identical disposable queue fixtures with all four review/merge choices;
  no JavaScript exceptions or agents were started. Initial parallel-install test
  timeouts cleared on a full thin-suite rerun. Broader upstream checks retain
  browser-import native-binding and localization failures reproduced on clean
  `2037cc5b5e`; Windows/macOS packaging and remote CI remain separate checks.
- Merge from `0ca5a24979` preserves the host-favourites ledger and pending-item
  draft handling; the card indicator applies without implementation conflicts.

## Work queue item titles (2026-11-27)

- `61329f2e60` adds optional titles to the thin queue editor and cards, and uses
  the saved title as the lead session's explicit display name. Full prompts and
  untitled items retain their existing behavior. Pending titles can be changed
  or cleared; admitted titles and accepted launch payloads remain frozen.
- Preserve the additive `work_queue_items.title` migration, optional API fields,
  generated SQL/OpenAPI/frontend contracts and empty-title create fingerprints
  when merging upstream queue changes. The compatible private daemon is needed
  for title saves. No desktop authority, listener or preload capability changes.
- Verification and native before/after evidence are recorded in the task's
  registered report. Docker bundle and non-Linux desktop validation use the
  private test-build workflow; local Docker access is unavailable. No live
  daemon deployment or existing lead-session rename is included.
- Merging the queue-draft and host-favourite fixes from `0ca5a24979` retains
  both features. Titles now live in the same host/project-scoped in-memory draft
  as prompts and settings, survive navigation, and freeze during submission.
- Rebase implementation `ebcb96f1c7` onto `d66171fda6` retains the new
  Automatic review card badge and host-grouped settings alongside titles,
  including draft restoration and submission locks.

## Explicit project Board navigation (2026-11-27)

- `7fa7bb0b50` adds **Board** above **Work queue** in each thin-client project's
  children. Board owns the existing host-scoped project navigation and selected
  highlight. Clicking the project name does nothing; its chevron, creation
  button and actions menu retain their independent behavior.
- Preserve the explicit Board row and native smoke selectors when reconciling
  upstream sidebar changes. Offline hosts disable Board like Work queue;
  duplicate project IDs remain scoped to their owning host. This changes no
  daemon API, preload, transport, authentication or execution capability.
- Node 24.22.3 verification: all 224 thin tests, 39 sidebar regressions, frontend
  and E2E typechecks, Linux packaging/capability audit and 9 daemon bundle script
  tests pass. A focused sandboxed Electron fixture verifies Board selection,
  Work queue navigation and the inert project label with no JavaScript errors.
  Matching before/after captures and broader-suite results are session artifacts.
  The initial full desktop smoke stalled and was stopped before the focused
  rerun. Docker socket access is denied locally; the container bundle and
  Windows/macOS desktop builds require private CI.

## Claude Code Monitor background commands (2026-11-27)

- `304f067f81` recognizes Claude Code's completed **Monitor** start receipt in
  **Commands in progress**, keeps persistent shell watches visible between turns,
  and matches native task lifecycle/output updates by task ID. Reported expiry,
  terminal task outcomes, fresh provider processes and agent switches clear watches.
  WebSocket monitors remain outside shell presentation.
- The private daemon requests selected raw SDK task messages and user-role
  deliveries with the `task-notification` origin. It projects bounded task facts as
  completed system activities with scoped, stable event identities, including
  ordinary history capture. Turn completion cannot settle these background facts.
  Structured task statuses determine completion; output remains display data.
  ANSI control sequences are stripped before decoding native monitor envelopes.
  Ordinary prompts/tool results are not requested on the extra stream; no output
  file is read and no process polling or execution capability is added.
- Preserve the narrow `claudeacp` subscription and ACP task normalization, the
  shared semantic detail types and housekeeping-row suppression, and the thin
  panel's receipt/event matching when merging upstream. The matching private
  daemon is required for output and lifecycle tracking. No database migration,
  HTTP endpoint, generated API contract, preload or thin package authority changes.
- The isolated sandboxed Linux Electron fixture reproduces the missing panel on
  the unchanged base, then verifies launch, output refresh and stop. Registered
  session evidence records before/after captures and the exact validation results
  and platform gaps. No real provider turn or daemon deployment is included.
- Merged private main `627f68cfb5`, retaining explicit Board navigation and
  its native fixture selectors. The ledger conflict preserves both entries.
- Final Node 24.22.3 checks pass: 587 tests across the full thin suite and shared
  Chat workspace/timeline suites, both typechecks, Linux packaging/capability
  audit, and sandboxed Electron launch/output/stop comparisons against `627f68cfb5`.
  ACP/Claude adapter race tests, complete chat tests in two groups, affected vet,
  the private daemon build and all 9 bundle-script tests pass. Permission-fixture
  packages pass with CI umask `022`. The supplemental repository-wide race run
  was interrupted after the unsharded chat timeout; later unrelated suites remain
  unrun. Docker socket access is denied locally; container and non-Linux builds
  remain unverified. Hosted Actions are disabled by the owner because credits are
  exhausted. No live daemon deployment or real provider turn was run.
- Review follow-up `9a435a21f6` emits the task reset at successful setup of a
  freshly spawned Claude provider process, preserving live reattachments. Repeated SDK `init`
  messages from model or permission changes leave active watch receipts/output
  intact; regressions cover both fresh-process startup and reattachment.
- Merged private main `180994fe8d`, preserving Draft support and both ledger
  entries. The native smoke fixture combines both flows without product conflicts.
  All 597 thin/shared Chat tests, both typechecks, Linux thin packaging/audit and
  the private daemon build pass on the combined tree; adapter race suites and vet
  also pass on the review fix. Existing native captures identify their exact heads.

## Work queue Draft support (2026-11-27)

- `7803dfce06` adds a persisted Draft choice for pending queue items, editor/card-menu controls,
  separate counts, and host capability gating. Drafts retain normal pending
  editing, moving and deletion while the scheduler skips them, including at a
  lane's head. Release returns them to their saved order.
- Preserve the additive Draft migration and constraint, revision-fenced pending
  edits, both claim-query exclusions, omitted-field edit preservation, capability
  flag and regenerated SQL/API bindings when merging upstream queue changes.
  A matching host daemon is required. Deployment remains separate; no desktop
  execution, IPC, listener or authentication authority is added.
- Node 24.22.3 verification: all 234 thin tests, both frontend/E2E typechecks,
  Linux thin package/capability audit, private daemon build, Go vet, pinned
  new-code lint and all 9 bundle-script tests pass. Matching sandboxed Electron
  captures and the full Draft lifecycle pass without JavaScript exceptions or
  starting agents. The task’s registered report records native evidence,
  broad-suite resource interruptions, baseline frontend failures and CI results.
- Broader checks run serially with low concurrency after shared-host memory/temp
  pressure. Docker access is denied locally; the complete daemon bundle and
  non-Linux packages require remote CI. No live daemon deployment is included.
- Merge from private main `627f68cfb5` retains explicit Board navigation,
  its native smoke selectors and both ledger entries. Queue UI, daemon, SQL and
  API implementation remain unchanged; native evidence is refreshed on that base.


## Additional adversarial reviewers (2026-11-27)

- `210b8af2f3` adds an optional roster of up to eight additional reviewers in thin
  project defaults, project settings and queue items. Each has its own harness,
  model, effort and approval choice; duplicate harnesses have independent identities.
- The daemon freezes the roster and exact PR queue, collects internal reports,
  then starts the main reviewer with all reports for independent verification and
  one final provider review per PR. Supporting results do not decide readiness,
  retry budgets, worker notifications or automatic merge. Failures and ambiguous
  crash outcomes cannot become approvals. Existing single-review triggers remain.
- Preserve the additive reviewer-slot migration, shape-repair compatibility,
  snapshot/dispatch barrier, ID-based Chat recovery, separate runtime/prompt paths,
  main-only read models, CLI config round-tripping and queue-owned snapshots on
  upstream merges. No listener, authentication, preload or desktop execution
  capability changes; a compatible host daemon is needed and deployment is separate.
- Linux thin packaging and capability audit, frontend/E2E typechecks, thin and
  shared project tests, affected review race suites and pinned lint pass. A real
  sandboxed Electron fixture verifies two models on one harness, saving, reload,
  removal and project autosave without JavaScript exceptions or agent startup.
  Before/after captures and exact broad-suite gaps are session artifacts.
- Hosted workflows remain disabled. Broad backend race validation encountered
  host inotify exhaustion and an external SIGTERM interruption; passes and exact
  remaining gaps are recorded individually, without claiming a full CI pass.
  Native macOS/Windows and Docker validation are separate environment gaps.

- Merging private main `fc755fffe1` retains provider goals and work-item defaults.
  Additional reviewers now use the shared work-item settings fields in queue and
  host/project default editors; host model filtering also covers template rosters.
  Both feature ledgers and native fixture entry points are preserved.
- Final lifecycle coverage includes retirement of supporting runtimes while
  retaining reports/history, atomic dispatch, all trigger sources, multi-PR
  queues and legacy cancellation mapping.

## Provider goals in thin Chat (2026-11-27)

- `064dc47c5e` adds a read-only **Goal** panel above the composer, with the current
  objective/status and expanded provider reason, token/time usage or round limit.
  Goal completion is independent of turn completion. Explicit clears remove the
  panel; snapshot metadata survives transcript pagination and desktop reloads.
- Codex native goal notifications and best-effort history recovery use generated
  provider contracts. Child-thread goal events cannot replace the root's goal.
  Claude Code's pinned ACP goal metadata preserves its active/clear semantics;
  it does not expose a distinct completed outcome. DSH successful native goal
  receipts and version-1 durable goal changes carry phase, reason and round limits.
  Activation is displayed only when supplied by the live receipt.
- OpenCode V2 has native goals but its ACP bridge forwards neither the plugin's
  change events nor its read; legacy OpenCode has no supported Chat goal contract.
  DSH changes without a goal-tool receipt require native history recovery.
  These transport limits and primary contract references are in [GOALS.md](GOALS.md).
- Preserve completed `goal.updated` system facts, the branch/provider-scope-aware
  current-state query, daemon snapshot-reader wiring, generated SQL/API contracts,
  bookkeeping-row suppression and additive thin panel when merging upstream.
  No database migration, new endpoint, execution control, preload capability or
  network/authentication change was introduced. A matching private daemon is
  required; desktop installation alone cannot recover discarded provider facts.
- Node 24.22.3 verification includes all 678 thin/shared Chat tests, both
  TypeScript checks, Linux packaging/capability audit and matching sandboxed
  Electron captures covering live status/usage, reload and clearing, with no
  JavaScript errors. Complete affected adapter/storage race suites and both full
  Chat service groups pass; pinned lint reports zero new issues. The session's
  registered report records remaining check results and exact environment gaps.
  Initial restricted-host and temporary-filesystem quota failures were rerun
  using CI flags, umask 022 and task-owned disk-backed scratch space. Native
  Windows/macOS and Docker bundle checks are not claimed locally passed. No
  real provider turn or live daemon deployment was performed.
- Merged private main `60458a1655`, preserving Orchestrator Reset/Remind and
  its independent native fixture flow alongside the Goal flow. Keep both
  conditionals and their separate early returns on future fixture merges.
- On the merged `6d9ddf5f47` tree, all 917 thin/shared Chat and composer tests
  pass across 41 files, both typechecks pass, and Linux package/audit plus exact
  base-`60458a1655` sandboxed Electron comparisons pass. Captures cover every
  displayed status, usage/round fields, reload and clear without JavaScript errors.
- Review correction `eb6fdaeaf0` assigns recovered Codex goal observations replay
  IDs before service history validation, including null clears. Identical later
  observations remain ordered rather than deduplicating a repeated clear away.
  The real adapter/service/store regression resumes present/null conversations
  14 times and checks durable state after repeated reads and clears.
- The same correction resolves native edits' inherited empty provider scopes,
  fences goals at the current provider binding, and retains visible reset/switch
  boundaries regardless of scope. Storage regressions first reproduce both a
  missing parent goal and stale goal resurrection after provider-away/back plus
  another native edit, including both boundary event types. SQL bindings are
  regenerated from source. Focused race regressions and the thin/native display
  checks pass; complete affected suites and exact-head review are recorded in
  the implementation session's registered report. Hosted Actions remains disabled.
- The full Chat rerun exposed an existing provider-turn snapshot timing failure
  on both pre-fix `41c0ad274f` (3/50) and the review-fix tree (2/50). Its assertion
  now waits for the turn and activity rows together before checking correlation;
  no production lifecycle behavior changes. The synchronized test passes 50
  race runs, and its complete Chat group is rerun before handoff.

### Readable coordination posts in Chat (2026-11-27)

- Implementation `2bd3671f3c`; private-main integration `4fc3ff1fb2`. The
  additive `CoordinationPost` card presents task/sender names, response outcomes,
  progress, report states, readable excerpts and existing session/artifact links.
  Request IDs, original envelopes and agent delivery instructions move into a
  technical-details disclosure. Finished responses do not imply finished PRs.
- Completion and synthesis receipts use the exact known daemon text envelope;
  unrecognized formats remain visible prose. Failed contributors remain visible
  in a combined result. Superseded reports have an earlier-report note. Sender
  names resolve only within the current Chat link provider's owning host.
- Preserve the thin guards in `WorkerUpdates`, `OriginMessage`, `SteerMessage`,
  `ActivityRow` and the orchestrator's direct-steer run. Keep the steer renderer
  responsible for attachments, annotations and delete-delivery warnings. The
  shared plain-reference hook moved to `chat/agent-prose.ts` and retains its
  existing export, so session mentions and paths keep their previous behavior.
- No daemon/API, provider input, storage, network, IPC or execution changes. Human
  and ordinary provider posts retain their normal rendering. A leading robot
  marker uses the card icon; its original text remains in details. See
  [CHAT-POSTS.md](CHAT-POSTS.md) for the implementation map and fixture switches.
- The Linux x64 package and capability audit pass. Matching base `11e8348911`
  and implementation `663e736a66` sandboxed Electron fixtures pass all nine
  post states, expanded technical details and no-prompt assertions, with zero
  JavaScript errors. Registered screenshots and the self-contained comparison
  live in the implementation session artifacts rather than Git. Full local
  validation and exact gaps are recorded with the final verification report.
- Hosted Actions is intentionally unavailable under the owner's policy; no
  settings/runners were changed and hosted checks are not claimed passed.
  Windows/macOS native execution and the private daemon bundle are not claimed
  locally verified for this presentation-only change.
- Follow-up `c5db6d87ef` preserves subdued urgency for superseded reports and
  readable labels for unfamiliar outcome/state keys. Integration `6acaa2aff2`
  retains private main's flattened host/project navigation (`11e8348911`).
  Queue notices `663e736a66` summarize saved-task start requests and recorded
  attention reasons, linking the known lead through the same owning-host
  snapshot. Exact executable paths, attempts and delivery commands stay in
  technical details; a start request does not claim the task has started.
- The final focused regression file passes all 39 cases. The complete frontend
  CI shards reported 846 files, 15,221 passed checks, four failed and ten skipped
  on the earlier integrated snapshot, with known baseline localization/startup
  failures and two environment failures resolved by whole-file reruns (history
  under isolated load, bundle layout under CI umask 022). The renderer smoke's windowed
  turn-settling assertion also reproduces on the unchanged base. All 2,628 final
  affected-suite checks in 122 files and both typechecks pass. Nine-state native
  comparisons and exact gaps are recorded in the
  implementation session's registered report.

## Work queue attachments (2026-11-27)

- Implemented in `b47b6cb87b`, with duplicate-reference validation in
  `4436fd7e0b`. Merge `0f37460078` preserves private main's flat host/project
  navigation and both independent native smoke flows. Matching native captures
  use base `11e8348911`.
- Adds picker/paste/drop, removable file chips and new-image thumbnails to thin
  work item prompts, reusing Chat's reader, display components and file limits.
  Unsent attachments remain in renderer memory across queue navigation.
- Saves daemon-owned canonical files and a separate additive descriptor column.
  Pending edits preserve omitted lists, scope retained references to the item,
  and keep revision/admission fences. The regenerated SQL/API bindings and
  `attachmentsSupported` capability must be preserved on upstream merges.
- Queue lead preparation reads saved bytes only for the current queue identity.
  Existing spawn projection and restore retain files in the task workspace;
  durable deferred prompts include their paths without starting an early turn.
- Linux native before/after captures use an isolated sandboxed Electron checkout
  and disposable HTTP fixture. Client packaging and capability audit pass.
  The task report records complete verification results and exact platform gaps.
  This change does not deploy/restart a live daemon or restore desktop execution.

- Verification on the merged tree includes all 292 thin tests, both frontend
  typechecks, the private daemon build, complete queue race suite, generated
  SQL/API drift checks and Linux packaging/audit/native attachment lifecycle.
  The registered task report distinguishes broader upstream fixture failures,
  host inotify exhaustion, missing test shells and unavailable Docker/non-Linux
  checks. Hosted workflows remain manually disabled. No real-provider turn or
  live daemon deployment is included.

- Follow-up `5ba2966b03` blocks silent loss of unsent files if the host no longer
  advertises attachment support. New draft files can be explicitly removed to
  submit text only. Unit and sandboxed native navigation regressions cover it.

- Review follow-up extends the real router's attachment deadline to queue POST
  creation and PUT editing. Unmarked/unrelated requests retain the REST budget.
  Queue files now use a distinct, symlink-fenced canonical namespace; per-item
  create/edit/delete fences and committed-state pruning remove replaced,
  removed, deleted and failed-upload bytes without racing scheduler claims.
  Preserve this namespace and cleanup when merging attachment-store changes.

- Rebased the attachment series from approved head `74f94b82bb` onto private
  main `25e279237b`, retaining adversarial reviewer settings, readable Chat posts
  and shared preview width/image improvements. The sole ledger conflict keeps
  both histories. SQL/API regeneration has no drift, and the attachment editor,
  runtime, timeout and cleanup code matches the previously approved head.

## Work queue categories (2026-11-27)

- Implemented in `9a4348b1f2`. Integration with private main `dd15ba0dca`
  preserves both image-gallery and CLI-transport changes, both native smoke
  flows, and all three ledger entries.

- Adds fixed Feature/Bug/Chore/Other selection to the thin new/pending work-item
  editor and compact badges to draft, pending, active and completed queue cards.
  New/legacy items default to Other; admitted briefs retain their category.
- Preserve the additive category migration, four-value database/API validation,
  omitted-edit retention and legacy Other create fingerprint compatibility on
  upstream merges. Regenerate the SQL/API bindings from their sources.
- The `categorySupported` capability gates older hosts. Host/project-scoped
  in-memory drafts retain category choices across navigation and retry, and
  cannot silently drop a selected category after capability loss.
- Verification includes category persistence/restart, revision/admission fences,
  strict values, API projection and native Electron fixture evidence. Exact
  results and remaining platform/CI gaps are recorded in the task report.
  This change requires the matching daemon; it deploys or restarts no live host.

## Sidebar notifications (2026-11-27)

- `6eec3b1946` replaces the thin sidebar's first New session shortcut with
  **Notifications**, available throughout the shell and in its collapsed rail.
  Ordinary thin page headers no longer duplicate the bell. Fullscreen panes
  retain an in-pane trigger because their subtree covers the sidebar. Host/project
  session creation controls remain available.
- Routine unread updates get a count badge. Unread, unresolved input requests,
  merge decisions and review change requests highlight **Needs attention** and
  pulse the icon only when motion is allowed. Acknowledgement or resolution
  quiets those notices; host inbox query failures show **Inbox unavailable**
  until recovery. The existing remote unread pages supply these facts.
- Preserve the shared inbox's additive sidebar-trigger and session-navigation
  callbacks, thin-only header guards, host-qualified unread facts and shell's
  pending-settings-save navigation boundary when merging upstream. Notification
  links from host panels close the panel before revealing their session.
  No daemon/API, listener, authentication, execution or preload changes.
- All 345 thin tests, 73 shared notification/topbar tests, both TypeScript checks,
  Linux thin packaging/capability audit and sandboxed Electron before/after
  scenarios pass. Native checks cover routine/urgent/resolved/error states,
  acknowledgement, focus return, reduced motion, collapsed navigation, queue,
  Archive, Chat links and clearing without a provider turn or JavaScript errors.
  Evidence and broad-suite results/gaps are registered in this task's artifacts.
- A repository-wide frontend run was interrupted by external SIGTERM. Its
  unrelated startup-test and missing native test-dependency failures are checked
  separately, with smaller complete shards used for the remaining validation.
  Hosted Actions remains owner-disabled. Docker, daemon bundles and native
  macOS/Windows verification are not claimed for this presentation-only change.
- Integration `b3a5839a4d` preserves private main `dd15ba0dca`, its image gallery,
  CLI sandbox fix and both independent native fixture flows. All 355 combined
  thin tests, 73 shared notification/topbar tests and both typechecks pass;
  Linux packaging/audit and sandboxed native comparisons are refreshed against
  that PR base. Normal fixture access, a native SQLite dependency and a short
  disk-backed temp alias resolve the broad-suite environment failures. Existing
  startup, date-format and localization failures reproduce on the unchanged base.
- Rebase `3ab3a5cf9d` onto private main `ee179b9e24` preserves work-queue
  categories and all three feature ledgers. The recorder retains notification
  and image-gallery modes; notification code matches original `9ad9f02a7d`.
  All 362 thin tests, 73 shared notification/topbar tests and both typechecks
  pass. Linux packaging/audit, matching sandboxed notification before/after
  flows and the category lifecycle fixture pass without JavaScript exceptions
  or starting agents. Prior broad-suite/platform gaps remain documented.
- Review follow-up `ef533a9041` retains an in-pane fullscreen notification
  trigger and portals its inbox into the visible fullscreen subtree. Ordinary
  thin page headers remain quiet. The menu targets only the visible owner.
- Thin unread snapshots follow all host-scoped cursors in a separate cache,
  retaining the ordinary rendered page for acknowledgement/history behavior.
  Older unread decisions drive attention; cursor cycles and later-page failures
  produce a load error. Reads are cancellable and IDs stay isolated by host.
  This adds existing-API reads for inboxes larger than one page, no new authority.
- All 362 thin tests, 498 affected shared checks, both typechecks, Linux package
  audit and matching native review reproductions/original navigation flows pass.
  Captures cover all three urgent types on page two, resolved/routine history
  and an interactive fullscreen inbox. Prior broad/platform gaps remain recorded.
- Follow-up rebase `5a63a7c89f` preserves private main `eb658da5cc` and its
  Chat web-link handoff. Notification review fixes are byte-identical to the
  published `2f82598acb`; smoke blocks/recording retain all independent modes.
  All 370 thin tests, 498 affected shared checks, both typechecks, Linux
  packaging/audit, native notification/fullscreen flows and the intercepted
  web-link handoff fixture pass. No real browser or agent turn is started.

- Rebase onto private main `714704ad3d` preserves work-item startup notifications,
  category/gallery behavior and Chat external links. Shared fixture insertion and
  recording remain independent of the notification-only scenarios.
- Review fix `b1a160fd25` retries failed unread snapshots despite connected SSE,
  then stops polling after success. Its regression keeps the all/history query
  healthy with 100 recent read rows while older unread page two fails, and
  verifies count/attention recovery without acknowledgements or stream events.
- The new `work_queue_start_failed` type also raises the sidebar attention cue.
  Sessionless queue links use the shell's pending-save/host-panel navigation
  boundary, retaining their owning host/project even when Archive is open.

- Final checks: all 371 thin tests, 501 affected shared checks, both typechecks,
  Linux package/audit and sandboxed native recovery, pagination/fullscreen,
  original navigation, startup-failure and Chat-link flows pass. The recovery
  comparison proves count/attention restoration without acknowledgements. Cold
  native session waits allow 45 seconds (`9a7a805243`); earlier 15-second waits
  timed out while loading. No JavaScript exceptions or real agent turns occur.
  Prior broad-suite/platform gaps remain recorded; hosted workflows stay disabled.

## Maximised Chat image gallery (2026-11-27)

- Implementation `934ce34de4` adds a thin-only, full-window image dialog with
  X/Escape close, previous/next buttons, arrow keys, position count and focus
  restoration. Image fitting preserves the full aspect ratio. The existing
  compact dialog remains available to the upstream build.
- Preserve `ChatImageViewerScope` around each `ChatWorkspace.Timeline`, keyed
  by its proxy base and conversation identity. `ChatImage` registers resolved,
  mounted thumbnail URLs; opening snapshots their DOM order. Separate chats,
  drafts, linked images and failed thumbnails stay outside that gallery. New or
  older history joins when it is rendered and the viewer is reopened. This
  intentionally preserves the transcript's existing history/windowing limits.
- Shared seams: `chat/ChatImage.tsx` and the scoped wrapper in
  `chat/ChatWorkspace.tsx`. No daemon/API, storage, IPC, desktop execution or
  network grants change; images retain the owning host's resolved proxy URL.
- Ten new regression tests cover navigation, boundaries, inserted history,
  scope changes, host URLs, failed images, nested Escape and upstream behavior.
  All 346 thin tests and both frontend typechecks pass. Linux packaging,
  capability audit, general native smoke and matched sandboxed before/after
  image flows pass with zero JavaScript errors. Evidence is registered in the
  implementation session rather than committed to Git.
- The affected shared/CI selection exposes existing localization/startup test
  gaps; its exact results and baseline comparisons are recorded with the PR.
  The browser-profile file passes all 57 cases after installing its native test
  dependency. Hosted workflows remain manually disabled; Windows/macOS native
  execution and real remote-provider turns are not claimed verified.

## Work-item startup failure inbox alerts (2026-11-27)

- Queue reconciliation publishes per-attempt `work_queue_start_failed` facts
  through the existing notification writer/hub, including startup preparation,
  ended orchestrator dispatch and failed lead creation. Pending/blocked failures
  retry delivery without replaying an accepted launch.
- The additive notification migration retains history/dedupe tombstones and
  permits project-owned startup facts before a session exists; existing types
  still require their session. SQL bindings and API types are regenerated.
- The shared inbox renders the failure icon/reason and the thin client navigates
  directly to the owning host/project queue. Existing acknowledgement/clear
  actions remain host scoped; no desktop capability or permission is added.
- Merge seams: queue scheduler/runtime error transitions, notification intent
  enrichment/persistence, API notification kinds/targets and shared inbox
  navigation. Preserve the existing session/PR notification behavior and thin
  build guard. Upstream implementations remain in source.
- Implemented in `4d4d33dbc4`. Complete affected domain, queue, notification,
  SQLite/store, HTTP/spec/controllers, daemon and CLI suites pass with race
  detection. All 353 thin tests, 116 notification UI tests, frontend/E2E
  typechecks, ordinary/private builds, private boundary tests and pinned
  new-code lint pass. The sandboxed native Electron fixture verifies receipt
  while Chat is open, queue navigation without a lead, acknowledgement and
  reload. Thin packaging/audit pass (649 entries; unchanged 88,133-byte main).
- Validation gaps are recorded in the PR: the base revision reproduces 50
  unrelated frontend failures in shell startup/browser-profile import; full
  pinned lint has 18 existing findings outside this change. Upstream full
  daemon tests that expect excluded telemetry/mobile/Unreal capabilities are
  retained and are not counted as private-profile passes. Native Windows/macOS
  and the complete Docker bundle were not run locally. All repository workflows
  are manually disabled, so remote checks cannot run. No live host was deployed.

- Merge resolution: retained private main `eb658da5cc` (Chat external links),
  combined both optional recording flags in the shared Electron fixture, and
  preserved the independent Chat-link and startup-notification smoke flows.

## Full-app Chat HTML previews (2026-11-27)

- Implementation `bb0667d4d5` in `thin-client/renderer/RemoteRenderFrame.tsx`
  uses a native modal dialog in
  the browser top layer for **Expand preview**, filling the app window across
  sidebar/chat constraints. **Reduce preview** or **Escape** returns it inline
  without reloading the page. Native cancellation handles Escape
  even while an opaque sandboxed iframe control has focus.
- The same iframe stays mounted through each transition, retaining page state.
  The existing render-only host URL, `allow-scripts` sandbox and no-referrer
  policy are preserved. No daemon/API, IPC, fullscreen permission or network
  boundary changes. Preserve this thin-only component when merging upstream.
- Component regressions cover expansion, reduction, native cancel, retained
  iframe identity and sandbox attributes. The native Electron fixture
  adds matched base/current captures and checks full-window geometry, resize,
  Escape from the page/header, repeated opening and retained input state.
  Use Electron's native input delivery for Escape; CDP key dispatch bypasses
  browser modal cancellation.
- All 373 thin tests, frontend/E2E typechecks, Linux packaging and capability
  audit pass. The final sandboxed native fixture passes with zero JavaScript
  errors. Matched base/current screenshots and a keyboard recording are
  registered in the implementation session. Shared frontend CI and native
  Windows/macOS gaps are recorded in the PR; hosted workflows remain disabled.
- Review follow-up marks the expanded native dialog `data-state="open"` so
  Chat's shared Escape guard leaves native cancellation available during a
  running turn. The integrated ChatWorkspace regression proves no interrupt
  while expanded and preserves normal Escape interruption after returning
  inline. The native fixture now uses a running turn, focuses Reduce preview
  explicitly, and asserts that closing the preview sends no interrupt request.


## Agent-raised work drafts (2026-11-27)

- Adds a scoped `ao work-queue raise` path accepting only brief fields, files,
  category and lane, with immutable retry identity. The daemon uses project
  defaults and always saves a draft for human promotion.
- Saves the submitting project agent's ID and name without a cascading session
  reference; exposes attribution in queue summaries/details with transcript links.
- Keeps agent queue administration blocked, validates live project membership,
  and preserves the remote-only desktop/security profile. Generated SQL and API
  contracts, migration compatibility, CLI/service/transport/UI regressions and
  isolated native fixture evidence cover the boundary.
- Main integration preserves the merged Back-navigation and parallel-review
  changes. Both appended queue regression blocks and ledger entries are retained;
  the saved reviewer roster, settings and permissions remain unchanged.

## Consistent mouse Back navigation (2026-11-27)

- Implementation `d4fb9810b0` adds a thin-root dismissal registry shared by mouse,
  keyboard, sidebar and native history Back. The topmost temporary view closes
  before route history moves. Dialog depth and presentation priority preserve
  nested previews; close callbacks retain busy/save guards and focus restoration.
  Explicit X/Escape close creates no empty history step. Ordinary Back/Forward,
  including unindexed hash-link entries, remains Chromium navigation.
- Shared seams are the dialog root, project settings frame, maximized pane hook,
  artifact view and titlebar. Thin shell panels, inspection, artifact owners and
  the queue's custom item/lane/confirmation views register their own close action.
  Hidden inspector previews stay out of the dismissal registry. The provider is
  absent from the full desktop, so these hooks add no upstream navigation policy.
- Merge `22203bb312` retains private main `7205599abd` and its native full-app HTML
  preview. Follow-up `05eb07845b` registers that preview above ordinary dialogs;
  Back reduces it without replacing its opaque sandboxed iframe or losing page
  state. Both independent smoke recording modes survive the merge.
- No daemon/API, storage, IPC, host authentication, network grant or desktop
  execution capability changes. Temporary navigation state lives in the renderer.
  Preserve the additive thin entry points and excluded upstream implementations.
- Fifteen regression cases cover nested and trigger-controlled dialogs, mouse
  pointer/compatibility events, first-route and keyboard Back, busy submissions,
  manual close, route Back/Forward, unmount cleanup, actual queue details and
  retained HTML frames. All 388 thin tests and both frontend typechecks pass.
  Linux package/audit and matched sandboxed native image, Markdown, queue,
  settings, Archive and HTML flows pass. The audit retains 649 entries and the
  unchanged 88,133-byte main bundle. Recordings and comparison screenshots are
  registered in the implementation session, outside Git.
- The broad desktop smoke reaches an existing notification-button selector gap
  on both the current base and this change. Full frontend results are recorded
  with the PR. Hosted workflows remain manually disabled; native Windows/macOS
  and deployment are not claimed verified.

- Review follow-up `9a647c2bca` uses the shared platform-specific Back binding
  with exact modifiers: macOS Cmd+[ and Windows/Linux Alt+Left. Option+Left and
  modified editing chords leave the focused work-item draft and attachments
  intact. The real queue regression asserts that clear/purge are not called.
- Artifact-library View transcript and verified task-agent artifact links now
  push indexed router entries, preserving host/project/owner/path. Forward
  navigation with an active file no longer looks like Back to the history
  blocker; native Back inside a subsequent opaque iframe reduces the preview
  before returning to the library. Preserve these indexed transitions on merges.
- Both findings reproduce against reviewed head `413051e3bc63` and pass with the
  fixes. All 404 thin tests, 95 complete shortcut/link/platform checks, both
  typechecks, Linux packaging/audit and extended sandboxed native flows pass.
  The affected CI selection reports 4,039 passes and the same two baseline
  shell/localization failures. Native checks exercise indexed transcript and
  archived-agent links, frame state, Back/Forward order and no reload, plus
  simulated macOS draft preservation. Actual macOS caret movement remains an
  unrun platform check; the Linux native Alt+Left path passes. Capability and
  main-bundle audit results are unchanged.
- Host panels now dismiss before the route editors they cover. Archive and
  host work-item defaults leave the same queue editor, prompt and attachments
  intact after Back; a subsequent Back still closes the editor normally.
  Integrated shell/queue tests assert no draft clear, attachment purge or
  remote deletion while dismissing the panel. The sandboxed native mouse-Back
  fixture covers both panels with a populated draft; the reviewed head
  reproduces the loss and the fixed build preserves it. Dialogs opened above
  the host panel keep their higher dismissal precedence.
  All 406 thin tests and both typechecks pass; the affected shell CI selection
  has 775 passes and only the existing localization failure. The history test
  now waits for browser rollback before issuing its next Back.

## Reviewer context and timeline access (2026-11-27)

- Reviewer Chat now enables its input's context control, including before usage
  arrives, and opens the existing Context / Timeline inspector for that exact
  primary or supporting reviewer. Host/reviewer query keys and component state
  keep the lead, other reviewers and other hosts separate.
- Added read-only reviewer context/timeline routes and regenerated API artifacts.
  The inspection service uses the review conversation owner for durable/live
  measurements; native resolution uses that review's harness and provider/TUI
  binding with the worker's directory. Missing native data retains labelled AO
  reviewer history; unknown review IDs fail without reading the lead history.
- Preserve the optional reviewer-native reader seam, the shared inspection views,
  and the thin-only context button when merging upstream. Desktop capabilities,
  listeners, authentication, storage schema and agent admission remain unchanged.
- Validation and implementing commit: recorded in the task PR and session report.
  Both desktop and daemon must be upgraded for the new routes.

- Compatibility follow-up on current private main `fcb8c3213f`: archived reviewer
  context/timeline and Chat/Terminal native history are covered with runtime and
  Chat launchers unavailable. The owning review ID and retained history remain
  intact; 42 focused reviewer-tab seam tests and the archived Go checks pass at
  one worker. This adds coverage without changing API implementation/contracts.

## Large HTML artifact previews (2026-11-27)

- Implementation `ebb9d944bf` removes the shared artifact reader's 256 KiB
  preview rejection for remote `.html`/`.htm` artifacts in the thin build.
  Review follow-up bounds the normal source view to 1 MiB/25,000 lines; larger
  or denser files remain previewable in read-only 64 KiB sections. Hover cards
  use a separate 64 KiB excerpt query and parser budget. Other text previews
  and the existing edit limit stay bounded.
- HTML retains its source view and binary detection. No daemon/API, IPC,
  host authentication, render-origin, sandbox or network allowlist changes.
  The proxy exposes the existing Content-Range response metadata for section
  validation, preserving other exposed headers and the same authenticated route.
  Preserve the thin-only extension/build guard in
  `frontend/src/renderer/hooks/useSessionWorkspaceFiles.ts` on upstream merges.
- Initial checks: all 382 thin tests, 78 focused artifact/workspace tests, frontend and E2E
  typechecks pass. Linux packaging and the capability audit pass (649 entries;
  unchanged 88,133-byte main). Native sandboxed Electron reproduces the error
  on base and loads the same 380,104-byte document through its final line after
  the fix, with zero JavaScript errors. Matched screenshots are registered in
  the implementation session; the smoke fixture has an explicit large-HTML mode.
- Shared frontend-suite results and exact remaining gaps are recorded in the
  PR. Native Windows/macOS were not run; all hosted workflows remain manually
  disabled. No installed desktop, live host or daemon was changed for validation.
- Review follow-up preserves a content fingerprint for complete read-only HTML
  independently of edit permission, so Pierre invalidates its source cache after
  a same-path rewrite. The mounted regression uses the real renderer, checks an
  unchanged-content control and a same-size rewrite, and retains the same viewer.
  The native large-HTML fixture also exercises refetch through its focus listener
  and checks that editing remains unavailable.
- Controlled chunked responses announce 1 TiB while generating only small chunks;
  tests establish cancellation, finite buffers, separate hover caching and bounded
  DOM parsing without creating huge files. Source sections preserve UTF-8 across
  byte boundaries, discard preceding bytes if a host ignores Range, keep only the
  current section, and abort replaced reads. The native fixture browses the entire
  1,310,741-byte report through 21 sections and refreshes an edit beyond an unchanged
  cached prefix. It separately retains the original 380,104-byte inline preview
  and content-revision regression. Matched captures and exact final checks/gaps
  are recorded in the PR and implementation report.
- Rebased onto private main `9a16f68800`. The shared fixture retains both main's
  archived-agent report link and the dynamic HTML artifact path. Both independent
  change-ledger entries and main's deployment documentation are preserved; the
  HTML preview implementation is unchanged by the conflict resolution.
- Section refresh follow-up keeps the current source DOM mounted while a
  version-only range read is pending, preserving scroll position and selection
  for unchanged content. A 416 from a shorter report cancels that response and
  returns to section one instead of retrying an invalid offset. Mounted and
  sandboxed native regressions cover a delayed unchanged focus refetch and a
  shorter rewrite that still needs sections; read/edit/security bounds stay intact.

- Reviewer inspection integration preserves private main `c4c2610acf` (agent-raised
  drafts, large HTML sections, notification styling and task-summary changes).
  The ledger conflict retains both independent histories; merged API artifacts
  are regenerated from source. Reviewer owner IDs, archived history and admission
  boundaries are unchanged by the integration.

## Test stability across integrated main (2026-11-28)

- Preserve thin startup sandbox/permission assertions while isolating mocked
  modules, Chromium flags, IPC handlers and Artifact Library request history.
  Integrated main `f9e110ccb6` and `fcb8c3213f` retain the private entry points,
  `ao_local` profile and excluded upstream source/tests.
- Test commits `26fbb48d58`, `81390aca16` and `c1e4214224` isolate CLI transport
  fixtures, keychain homes and asynchronous workspace/catalog work. Product
  connection and lifecycle behavior stays with the existing implementation.
- Full frontend validation exposed a missing query provider and untranslated
  shared renderer copy. Repair the fixtures and translations while retaining
  assertions, English wording and all supported locale/interpolation checks.
  Bound the history fixture's repeated serialization work without lowering
  either production limit; preload the real lazy settings section for tests.
- See VALIDATION.md and the registered task report for exact heads, commands,
  seeds and completed versus interrupted results. Hosted Actions remain
  owner-disabled; native platform prerequisites are reported separately.

- Merge of main `c4c2610acf` preserves the large-HTML, task-summary, notification
  and attributed work-draft changes. Both appended ledger sections are retained;
  FileContentPane keeps the bounded source-view path and translated recorded-edit
  notice. Further validation targets this integrated tree rather than treating
  earlier-head results as coverage for the new schema and storage behavior.

- Cold shell-fixture follow-up reproduces a 10-second import-hook failure with
  32 startup cases unrun. Collect the real lazy-chat dependencies with the test
  fixture instead of timing compilation as hook work. Cold/warm one-worker
  checks each pass all 100 cases with unchanged assertion and timeout budgets.

- Isolated frontend integration of main `8d8fdfa3b1` preserves reviewer inspection
  and important chat notices alongside the stability/cold-import repairs. The
  existing lead's active backend source tree remains pinned during this merge;
  exact separate head/tree coverage is recorded in the validation report.

- Multipart failure coverage now holds a second upload part in flight before
  delivering the first failure, then checks that its abort settles before server
  cleanup. A controlled late failure reproduces the former scheduling assumption;
  the strict fewer-than-all-parts assertion remains, with no product upload change.

- Full-suite seed4101 exposed more fixture ordering assumptions: directly
  appended focus targets, future-dated API dedupe state, retained Zustand spies,
  one-use render error text, React's global snapshot ID counter and lifetime
  workspace warning dedupe. Isolate teardown/clocks/state, preserve stable ID
  relationships in snapshots, and exercise warning dedupe in its own fresh test
  module. Production focus, telemetry, image and conversation behavior is unchanged.

- Additional seed4101 cases now use independent fake SDK tokens/rate buckets
  and stop flags on teardown; the real SDK's in-memory storage is token-scoped.
  Installer maker fixtures clear their build mock per case, retaining all
  executable-name, signing and no-publish assertions. Both files pass all86
  cases with each of seeds4101/4102/4103; thin telemetry remains excluded.

- Warm syntax highlighting no longer breaks the fenced-code fixture: assert
  the exact code element text even when syntax spans are cached. File-explorer
  request/store resets now cover both test groups, retaining one-request and
  read-only endpoint assertions. Whole files136/136 and39/39 pass three seeds.

- Repository picker cases now import a fresh component module for each own-repo
  fixture and restore their bridge method; no test must run first. SCM stream
  fixtures stay open until their own abort signal and assert unmount closes them.
  Markdown routing clicks omit unrelated hover work, while the actual hover
  preview uses a controlled clock and explicit unmount. This avoids a reproduced
  third-party double-open timer escaping teardown without changing product code.

- Standard native desktop smoke now opens the visible sidebar Notifications
  control, preserving unread/attention, click/navigation and clearing assertions.
  Keep the lead's localized Working indicator distinct from the task-agent's
  existing Agent working indicator. Supply the required repo field in the GET
  project fixture, matching its PUT response and the generated wire contract;
  otherwise inspector polling can poison the shared new-chat project cache.
  Focused Notifications and complete standard sandboxed Electron flows pass.

- Full-suite seed4102 exposed four further fixture-lifetime assumptions. Give
  preload telemetry and main Sentry a fresh module lifetime per case, assert the
  preload's initial policy lookup separately, and restore folder-picker spies.
  Chat-find timer assertions now drive JSDOM's 60 Hz rendering/focus-fixup phase
  before requiring zero pending timers; teardown finishes that phase before
  resetting the clock. Search cancellation/focus/network assertions are retained.

- Clear the 16 pinned golangci-lint findings with behavior-preserving import,
  comment and declaration cleanup. Remove the review helper with no callers in
  either profile and inline its always-zero launch index. Preserve directory
  close error handling; document the effective Unix uid_t representation at its
  existing uint32 comparison rather than changing ownership checks. Full lint
  and both-profile build/vet pass; affected complete package/race repetitions
  are recorded separately from the earlier exhaustive backend coverage.

- Align the renderer-smoke CI container with the existing Playwright1.65.1
  lockfile (`v1.65.1-noble`, Chromium headless shell1255). Application
  dependencies and disabled hosted workflows are unchanged. The actual local
  CI container uses UID1001, its own dependency installation and Node24.22.3.

- Pin a settling chat turn's fading live row after Motion's popLayout microtask
  finalizes its absolute position, still before paint. The earlier measurement
  was invalidated by a later correction, producing5.484375px drift in a real
  windowed chat. Deferred-measurement and fractional-scale controls each yield
  zero drift; removing AO's translation alone does not. The original strict
  <1px browser assertions, spacing, fade and slide durations remain unchanged.
  All four original settle cases pass three repetitions; both affected React
  files pass299cases for each4101/4102/4103. Native before/after evidence and
  final changed-tree coverage are recorded separately in the validation report.

- Keep renderer fixture HTTP inside the browser context, with explicit spec
  page routes taking precedence even when registered earlier. Unspecified API
  reads and writes return a synthetic missing-fixture response rather than
  reaching a service on the host. Chat navigation waits for its mocked
  conversation response before asserting layout or interactions: the document
  load event alone omits cold lazy-module initialization. Rendering deadlines,
  strict geometry assertions and motion remain unchanged.

- Serialize renderer CI pages because individual specs deliberately apply
  4-6x CPU throttling while streaming. Preserve the 5s hold assertion and
  120s stress-test budget. Wait for the fake workspace snapshot before board
  and reload assertions, and finish the last CDC delivery before teardown;
  delivery errors now have an explicit assertion. The fake API fallback
  matches root API URLs, permits actual source-module imports, and supplies
  schema-checked background settings and notification responses. Unspecified
  required requests still return actionable errors. All five affected files
  pass cold/warm checks in reversed file order (32 cases each, no retries).

- Make snapshot queue-priority and cancellation fixtures wait for controlled
  cache misses before releasing a render or cancelling queued work. Real disk
  reads can finish in reverse request order, invalidating the old fixture's
  newest-first precondition. Remove the polling interval and guessed delay;
  explicitly finish pending work before removing the scratch directory. Keep
  the priority, dropped-request and cancellation assertions, and leave the
  production queue unchanged. All 20 cases pass four focused runs; a temporary
  FIFO mutation still fails the original priority assertion.

## Steering queued prompts and removing messages (2026-11-28)

- Steering a queued prompt now sends every preceding queued message with it in
  the current durable order, as one provider input. Later messages remain queued.
  Reservations and successful transcript updates are atomic; definitive refusal
  restores the complete prefix, and ambiguous outcomes fail the complete prefix
  without automatic redelivery. Earlier automation retains its sender metadata.
- The thin queue's removal action uses a visible × button and the existing
  authenticated cancellation route. Steer tooltips explain the inclusive prefix.
  Preserve the shared queue/store seams and thin-only icon on upstream merges.
- No new API, migration, listener, desktop execution or IPC capability is added.
  Upgrade the paired daemon for inclusive steering; the desktop alone cannot
  change an older host's queue delivery. Checks and native fixture evidence are
  recorded in the task PR and session report.
- Review follow-up keeps the delivered prefix before the selected prompt in
  its steer segment, after earlier assistant work. Mounted and native tests use
  the persisted steer/delivery receipts and reload the conversation; ordinary
  batch placement, the steer's timestamp and its visual-turn identity survive.

## Stability validation integration boundary (2026-11-28)

- Merge pinned main `7dc0c0501827` once before final validation. Retain both
  appended ledger sections; all source files merge automatically, including
  chat settling, queued-message steering, notification fixtures and lint cleanup.
  Main's reviewer process retirement and queue changes remain their owners'
  implementations. Earlier exact-head backend/renderer results remain separate
  from changed-tree coverage; preserve the thin and private daemon boundaries.


## Explicit cooperative checkpoint pauses (2026-11-28)

Implementation: `849269bbf6`; origin-main integration: `f190ec6203`.
Follow-up safeguards: `af1bdcf601`; translations: `5750d1b53c`.

PR #60 review follow-up isolates each pause's reconciliation errors from later
pauses and ordinary coordination work, retaining all errors in the sweep result.
A persistent delivery-ID collision regression covers cross-project dispatch,
completion observation and notification without duplicate healthy delivery.
Further review corrections require provider binding/start evidence before
releasing a queued resume, match the original work caller before replacing a
completion callback, and preserve trusted user-authored feedback through live,
sleeping and queued Chat delivery. The renderer is unchanged by these fixes.

- Adds durable checkpoint request/acknowledgement/pause/resume/cancel facts and
  the thin `ao work pause` CLI over authenticated daemon app routes. Stable IDs,
  original requester ownership, actual turn settlement and durable delivery
  prevent prose-only pause inference and acknowledgement loops.
- Holds automated Chat input, completion callbacks and queue supervision while
  paused; ordinary human controls remain available. There is no capacity
  governor, resource monitoring or automatic test gate.
- Reuses shared Chat presentation for compact lifecycle cards and details on
  demand. The remote-only entry points and all excluded upstream source/tests
  remain intact. No network listener, local execution or telemetry is enabled.
- Ready notices belong to the requester while displaying the lead's identity;
  they cannot add the shared orchestrator to lead-owned queue work. Queued resume
  cards retain their pending state through the ordinary worker-report renderer.
- Adds a new migration and regenerates sqlc/OpenAPI/TypeScript; never modifies
  shipped migrations. Preserve the new host/service/queue seams and shared
  presentation when merging upstream. See [the protocol](COOPERATIVE-PAUSES.md)
  and the session's registered validation report for tests and native evidence.
