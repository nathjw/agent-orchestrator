# Completed work: project work queue

Owner goal 2026-11-26. Plan: [WORK-QUEUE.md](WORK-QUEUE.md).

- [x] Durable lane/item storage, frozen settings records and transactional state changes.
- [x] Resolve/default live role settings and apply the frozen snapshots at launch.
- [x] Event-driven scheduler, serialized orchestrator handoff and idempotent leads.
- [x] Stop/resume/cancel, completion evidence and restart/failure recovery.
- [x] Project queue screen and familiar per-item agent settings controls.
- [x] APIs/CLI/guidance, migrations and generated contracts.
- [x] Tests, isolated native/ASB evaluation, documentation and commits/pushes.
- [x] Build/audit and safe deployment with protected-data verification.

Shipped and pushed through `b71d2f7bd7`. The root desktop is rebuilt/audited and
matches the isolated native-tested package. Production ASB runs the final private
bundle after an idle check and consistent backup; all protected data, settings,
identity and pairings are verified. OpenCode Chat and DSH Terminal/restart flows
pass with local DeepSeek Max/bypass settings. All evaluation agents and the
isolated daemon are stopped. WORK-QUEUE.md records merge seams, exact hashes,
backup/rollback requirements, tests and reproduced baseline suite gaps.

---

# Completed work: consistent context and timeline inspection

Owner goal 2026-11-26. Plan: [CONTEXT-TIMELINE.md](CONTEXT-TIMELINE.md).

- [x] Inspect the owner's ASB task and reproduce provider parsing differences.
- [x] Fix router/panel navigation and expose Context/Timeline menu icons.
- [x] Preserve raw JSON and plaintext thinking, with consistent semantic types.
- [x] Improve Claude, OpenCode 2, dsh and Codex native context/timeline readers.
- [x] Include available system/tool context and model request/response hierarchy.
- [x] Improve raw/parsed controls, formatting, item icons and coverage labels.
- [x] Run affected checks/native ASB review, document validation gaps, build, safely deploy and push.


Implemented in `0872b4ff1b` / `57b8706743`, with follow-ups `e287c7fad7` and
`b44f30ed51`. Final daemon `b44f30ed51` is deployed; the thin desktop is rebuilt
and audited. All four owner examples and protected-data checks pass. See
VALIDATION.md / DAEMON.md for exact evidence, identities and coverage limits.

Known follow-up outside this inspection goal: the broad native desktop smoke
stops during task-agent Chat-to-Terminal switching, waiting for its menu to
unmount while the main area is blank. Cause remains unconfirmed. Focused native
Context/Timeline and collapsed-navigation checks pass; do not claim a complete
monolithic native smoke pass.

---

# Completed work: remote inspection and agent controls

Owner goal 2026-11-25. Plan: [INSPECTION-AND-CONTROL.md](INSPECTION-AND-CONTROL.md).
Required cost support is Claude Code; other providers' cost is optional.

- [x] Markdown heading scale, standalone change viewing and task-agent links.
- [x] Remote Browser panel, security boundary and real Electron-to-ASB browser
  pixels/controls, including the long AO profile-path regression.
- [x] Individual/task/project/host stop controls with retained history, including
  live task/host shutdown and stopped-session inspection checks on scratch ASB.
- [x] Durable OpenCode questions and answers, including a real ASB form.
- [x] Context breakdown with searchable recorded source text.
- [x] Expandable session timeline, request/tool/native-subagent detail and usage.
- [x] Board task token/cost totals including archived agents and native board checks.
- [x] Affected tests, native/ASB checks, documentation, builds, safe rollout and pushes.


Implementation and final polish: `2721c5db20`, `6ee278e222`, `4f3659c616`,
`934b26c148`, `9b2c5d8df0`, `bca6bddae9`, `2b68fa5a41`, `7dee0d1d78`,
`1ac3517eae`; native fixture follow-up `0b40678ed1`. Affected full backend
suites, focused race checks, typecheck, the full thin suite, complete native
Electron smoke, real ASB harness/control/browser experiments and the complete
Docker bundle CI smoke pass. Root/lab desktop archives match and are audited.
Final daemon `1ac3517eae` is deployed/verified with all 94 sessions, settings,
artifacts and pairings preserved. Scratch agents/daemon/browser and owned lab
are stopped/removed. Details and exact provider/platform coverage: VALIDATION.md,
DAEMON.md and INSPECTION-AND-CONTROL.md.

Historical coverage note (superseded by the 2026-11-26 goal above): the owner's
context clarification adds explicit System prompts and Tool
definitions filters. Claude exposes its latest saved model request; OpenCode 2
and dsh currently expose partial native histories. Hidden payloads, omitted
thinking/attachments and lack of historical per-model-call selection remain
explicit limitations rather than a claim that the chat transcript is complete.

---

# Completed work: Claude cost during the first request

Authorized 2026-11-25. The owner's ASB session recorded usage throughout one
long prompt, but its `claude-opus-5-5` model is absent from the installed helper's
price catalogue. Native USD also waited behind the asynchronous context probe,
and the client could prefer an older cost read over a newer streamed total.

- [x] Verify the pinned SDK's optional structured usage reader during a real
  multi-call Claude request; native cost arrived before the request completed.
- [x] Add bounded, coalesced native cost reads between model calls, with safe
  fallback for older/incompatible CLIs and stale-read protection.
- [x] Publish final cost before the slow context query; display newer streamed
  native readings immediately while preserving proxy-specific helper prices.
- [x] Complete affected suites, a scratch ASB multi-call evaluation and packaging.
- [x] Commit/push, safely update the idle backed-up ASB install, and record evidence.

Runtime fix `235e869f36`; final client refresh/freshness fix `c68998c514`.
The real ASB first-prompt test returned cost at 2.258s, before completion at
18.505s. All 448 affected frontend tests, typecheck, full runtime/desktop builds
and audits pass. Production has the verified complete bundle, all protected
data/settings/artifacts/identity are intact, and the idle Claude controller was
reloaded with its original native conversation. Close/reopen the rebuilt thin
desktop to load its final display changes. Detail: SESSION-COST.md,
VALIDATION.md and DAEMON.md.

No price table or new desktop execution/provider access is added. Merge seams:
`build-acp-runtime-helpers.mjs` and the shared `SessionCostMeter`.

---

# Completed work: harness submenu pointer navigation

Fix `0b20884446`; native regression `76638489f6`. The outer tab menu no longer
steals focus during a diagonal mouse route into the harness list. Pointer grace
covers nested option/dropdown/context rows, both opening directions and expiry;
selection and keyboard dismissal retain their existing behavior.

All 185 affected UI tests, full typecheck, real Linux native ellipsis/right-click
flows, root/lab packaging and capability audits pass. The rebuilt archives match;
the isolated lab is removed and evidence is in VALIDATION.md. Close and reopen
the thin desktop to load the fix. ASB/daemon state and task behavior are unchanged.
Merge context: CHANGES.md.

---

# Previous work: explicit artifact handoffs

Authorized 2026-11-25 after the owner's next default-project run. Shipped
`422785f946`: every requested artifact uses the owning agent's supplied root,
is explicitly registered before completion and is returned as a registered link.
Delegators pass filenames/that contract; readers use scoped artifact commands.
Known command recipes execute without AO-source/help/guide-directory rediscovery.

Full affected ordinary suites, private ownership/link checks and pinned lint pass.
An isolated ASB local-model handoff completed seven turns/four work requests:
both children and the lead registered `report.md` in three distinct roots, with
zero AO-tool probes, guide/help reads or temporary Markdown handoffs. The updated
production daemon and guides are verified with protected data intact. A fresh
orchestrator/session loads the rules; the desktop and task strategy are unchanged.
Details: [MESSAGING-EVAL.md](MESSAGING-EVAL.md), VALIDATION.md and DAEMON.md.

---

# Previous work: focused CLI guidance

Authorized 2026-11-25 after the owner's repeat run. Shipped `75082fdfc4`: direct
shell invocation, accurate daemon/project discovery, copyable notification
choices, consistent automatic join reporting and scoped request IDs. Assignment
strategy and the lead's actual work behavior are unchanged.

Full affected ordinary suites, private prompt/guide checks, pinned new-code lint,
formatting and whitespace pass. The updated ASB daemon and installed guides are
verified, with protected data/settings/artifacts/identity intact. No desktop
rebuild is needed; fresh launches receive the new guidance. Details and merge
seams: [MESSAGING-EVAL.md](MESSAGING-EVAL.md), VALIDATION.md and DAEMON.md.

---

# Previous work: messaging refinement and joined assignment reporting

Authorized 2026-11-24, including the owner's explicit saved-join confirmation.
Design, implementation and ASB comparison: [MESSAGING-EVAL.md](MESSAGING-EVAL.md).

- [x] Remove redundant ping instructions and explain normal-send wake behavior.
- [x] Add passive progress, exact results/artifact links and callback inspection.
- [x] Discourage repeated polling/history checks and exact approximate-length polishing.
- [x] Supersede stale waiting checkpoints while preserving report history/acks.
- [x] Add saved joins with one lead synthesis and automatic original-caller delivery.
- [x] Run affected full ordinary suites, private/race checks, lint, contracts and UI tests.
- [x] Evaluate the same assignment/settings/folder on ASB without altering the original.
- [x] Build/audit matching thin packages and deploy/verify the idle, backed-up ASB daemon.
- [x] Verify the new native progress UI; document the full desktop smoke gap.
- [x] Commit/push the implementation, fixture and final operational evidence.

Shipped core `4e22b84d8fc5`, native progress fixture `c5caf60e4e`, cleanup and
production daemon `a4a401256a`, focused native checks/evidence `fe53dec55c`.
ASB now runs the verified bundle with existing
data/settings/artifacts/host identity preserved. The evaluation used seven total
model turns versus eleven, and two lead turns versus six, with no manual pings,
roster/transcript checks, word-count calls or final done report. The final
synthesis and artifact reached the caller automatically in 1.763 seconds.
The checkout's thin package is rebuilt; close/reopen the desktop to load it.
The focused native progress check passes with sandbox enforcement and no model
input. The complete native smoke remains limited by existing animation/window
focus checks; that gap is explicit in VALIDATION.md. All affected ordinary Go,
private/race, lint, API/typecheck and timeline/thin tests pass. Exact checks,
evidence and limits: VALIDATION.md and DAEMON.md.

---

# Previous work: artifact discovery and Chat controls

Goal accepted 2026-11-24. Plan and checklist:
[ARTIFACTS-AND-CHAT-POLISH.md](ARTIFACTS-AND-CHAT-POLISH.md).

Shipped: daemon `dccea5ca65` / `4df158fc27`; controls/defaults `483536388a`,
`4173271b58`, `63af33df39`; libraries `5daeadb325` / `12cf3d00c6`;
render isolation `adaf4af8da` / `63af33df39`. Changes are pushed, the checkout
package rebuilt/audited and matched to the isolated lab, and the private ASB
daemon safely deployed/verified with existing data intact. 350 affected frontend
tests, typecheck, complete affected Go suites, private/race checks, pinned lint
and real local-model ASB flows pass. Native checks pass all new flows but the
complete smoke stops at an OS window-focus requirement for existing Terminal
paste; the product guard is unchanged. Exact evidence and gaps are in the plan.
Close/reopen the desktop to load its rebuilt package.

UI follow-up `5bc2d1ac09` refines artifact navigation, archive defaults, nested
ownership, overview/transcript links, a single breadcrumb, thinking placement
and render padding. Typecheck, 853 affected tests and the explicit real Electron
artifact/composer scope pass. Root/lab packages are rebuilt, audited and match;
the daemon is unchanged. Evidence is in ARTIFACTS-AND-CHAT-POLISH.md.

---

# Previous work: reporting and remote artifacts

Goal accepted 2026-11-24. Evidence and approach:
[REPORTS-AND-ARTIFACTS.md](REPORTS-AND-ARTIFACTS.md).

- [x] Inspect the actual TLDR lead/agents, callbacks, report timing and artifact.
- [x] Remove the private done-report settlement delay and acknowledge CLI saves.
- [x] Add concise all-role communication/deliverable instructions and lookups.
- [x] Restore remote artifact reads/actions without widening desktop authority.
- [x] Test daemon/CLI boundaries, native artifact flows and real ASB delivery.
- [x] Document commits, push, rebuild and safely deliver the private daemon.

Shipped: reporting/instructions `404c2c7639`; remote artifact routing `6d9ccc6ae4`;
native fixture coverage through `c365f38384`. Full affected ordinary Go suites,
private/race regressions, typecheck, 534 UI tests, pinned new-code lint, package
audit and the complete native smoke pass. A real local-model lead/two-agent
workflow delivered its done report in 24.115 ms. The idle, backed-up live daemon
is updated and verified; the checkout thin package is rebuilt. Close and reopen
the desktop to load it. Evidence and exact validation limits are in
REPORTS-AND-ARTIFACTS.md.

---

# Previous work: named General agent presets

Goal accepted 2026-11-24. Design: [GENERAL-AGENTS.md](GENERAL-AGENTS.md).

- [x] Durable daemon global presets and project inheritance/overrides.
- [x] CLI lookup and named spawning with existing notification choices.
- [x] Global/project editors reusing existing tuning controls.
- [x] Concise agent instructions, affected checks and real verification.
- [x] Commit/push, merge ledger, thin package and safe daemon delivery.

Shipped: plan `59bb5715bf`; core `8c47c9b9b4`; shared editor `68940ca3d3`;
final labels/standalone coverage `35081484cf`. Affected Go suites, private/race
checks, pinned new-code lint, typecheck and 990 UI tests pass. Real local-model
ASB and full native Electron checks pass. The private daemon is deployed and
verified after backup; the checkout thin package is rebuilt and audited, with
the same archive as the isolated lab. Details and exact gaps: GENERAL-AGENTS.md.
Follow-up UI/copy cleanup: `fc4f477ff1`, native test focus/evidence `a95067bc21`.
Compact settings, 900px review, affected checks, packaging/audits and the full
native smoke pass. The rebuilt desktop needs restart; daemon contracts stay the same.

---

# Previous work: deterministic completion messages

Goal accepted 2026-11-23. The user confirmed the requested prompt/turn is the
completion unit. Design and merge seams: [DETERMINISTIC-MESSAGING.md](DETERMINISTIC-MESSAGING.md).

- [x] Inspect existing send/spawn, Chat turn, native hook and report-outbox paths.
- [x] Confirm completion semantics and record the design before implementation.
- [x] Add durable work requests, correlation, outcomes and notification state.
- [x] Add/test the coordinator core: fast completion, retries, caller fences,
  idempotent spawn, failures, batched Chat correlation and uncertain steering.
- [x] Implement daemon request execution, recovery and safe callback delivery.
- [x] Add typed API and regenerate OpenAPI/frontend contracts.
- [x] Require explicit notification opt-in/out in private agent CLI/API calls.
- [x] Cover start, additional-agent creation, send and steering/recovery paths.
- [x] Add native Terminal correlation for supported harnesses; verify OpenCode/DSH.
- [x] Supply concise communication/no-polling instructions to every agent role.
- [x] Run affected suites, private race/recovery tests and real local-model checks.
- [x] Commit/push, update merge ledger and deploy a verified private daemon safely.

Plan: `485e1e56cd`. Core: `a26135ad58`; integration: `ad1a6962c3`;
final native evidence/input fixes: `f928db6977`. Pushed and deployed to ASB.
Ordinary affected suites, focused private checks, race/recovery checks, pinned
new-code lint and frontend typecheck pass. Real OpenCode Chat and DSH Chat/Terminal
flows pass with one callback and no duplicate child on exact retry. Fresh OpenCode
Terminal exposed an early-input race; native argv delivery now binds its request
before runtime launch and passes the real first-turn test. Both native caller
harnesses receive callbacks. A DSH completion spooled while the isolated daemon
was offline recovered on restart into exactly one callback. Live deployment is
verified: executable, migrations, SQLite integrity, baseline IDs, settings,
host identity and existing SSH forward all pass. Disposable sessions are
archived and the isolated daemon is stopped.

The previous refinement goal was closed following the user's confirmation that
it is working well. Historical PR-claim investigation below records its actual
limits; no unobserved root cause or speculative fix is claimed.

---

# Previous task-agent refinement work

User-authorized goal: finish every item below, validate the affected boundaries,
commit/push changes and record implementing commits in CHANGES.md. Keep the normal
main-agent/automatic-reviewer workflow and the remote-only desktop boundary.

- [x] Reuse the actual normal task/session Chat start screen for extra agents,
  adding a name and removing project selection and other irrelevant controls.
- [x] Move Rename, Lock/Unlock, Archive/Restore and Resume into the tab's ⋯ menu;
  use harness icons and replace the icon with a spinner while active.
- [x] Fork an extra agent into a sibling tab under the same task, sharing its
  current checkout; never create, restore or clean up a branch for that fork.
- [x] Switch extra agents between Chat and Terminal using normal interface
  handoff, draft confirmation and daemon admission.
- [x] Hide the prompt composer for locked/history-only extra agents.
- [x] Make task-agent listing, spawning, history inspection and messaging
  discoverable to the lead and orchestrator through daemon CLI instructions.
- [ ] Fix the reported failure claiming an existing unowned PR. Investigation
  passes for direct API, `ao session claim-pr` and complete new-task
  `ao spawn --claim-pr` flows against real private PRs. The other-machine failure
  remains unreproduced; diagnosis needs that machine's actual error/command and
  project/harness context. Do not treat passing experiments as a bug fix.
- [x] Fix explicit Terminal paste from keyboard/context menu on Linux/Windows,
  and the Terminal context-menu fullscreen action; audit other related commands.
- [x] Disable automatic next-prompt suggestions in the UI and daemon so they are
  neither generated nor shown; retain user-configured starter prompts.
- [x] Complete focused/full affected tests, isolated native Electron review,
  relevant disposable ASB checks, package/audit, documentation and private pushes.
- [x] Update the private ASB daemon after backup when safe; preserve existing
  sessions, identity and settings. Leave active user work undisturbed.

Implementation commits: `70c28c4b5e` (sibling forks and coordination),
`d8ee072be9` (no generated suggestions), `4cad2c1fc7` (native paste/fullscreen),
`aaea371fc2` (shared start page and tab controls), `44a3902f20` (preserve native
fork context through session-service admission). Full affected backend suites,
focused private race checks, frontend typecheck, 91 thin tests, 272 focused UI tests
and 864 broader renderer tests pass. The complete isolated native Electron smoke
passes, including actual native paste and fullscreen. OpenCode and DSH pass live
CLI coordination, copied-history/model-recall sibling forks, shared checkout,
strict Chat/Terminal round trips, lock refusal and parent archive. Root and lab
application archives match. Private daemon `44a3902f20` is deployed after a
consistent backup; all baseline session/project/history IDs, exact settings and
host identity survive, and the running executable hash matches the bundle.

PR experiment: temporary private draft
`https://github.com/nathanw-io/agent-orchestrator/pull/1` on
`test/ao-pr-claim-20261123-1130` is closed and the remote/local temporary branch
and creation worktree are removed. Its only diff was a four-line note. The
existing daemon `4842b67b2a` claimed it with no previous owner (HTTP 200,
`takenOverFrom: []`); the CLI returned exit 0. An initial SSH-only test daemon
omitted the normal harness's GitHub credentials and returned SCM_UNAVAILABLE.
Repeating with the harness environment corrected that test setup. No product PR
claim fix is claimed. A failure on the other machine still needs its exact error,
request ID and project/repository/authentication context to diagnose further.

A second fresh unowned draft PR, `nathjw/agent-orchestrator#2`, tests the remaining
complete new-task `ao spawn --claim-pr <URL> --no-takeover` path on daemon
`44a3902f20`. It returns exit 0, creates exactly one task and records that task as
the PR owner. No prompt/inference is needed. The temporary task is archived, the
PR is closed, its `test/ao-pr-spawn-20261123` branch is deleted, and the isolated
daemon is stopped. Both identified CLI paths reach the same session claim API;
the thin renderer has no separate PR-claim mutation. Further changes require
evidence from the affected machine rather than speculation.
