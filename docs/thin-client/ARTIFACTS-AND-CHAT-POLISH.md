# Artifact discovery and Chat controls

Goal accepted 2026-11-24. Continue the private remote-only variant, preserving
its additive entry points and documented daemon/API ownership.

## Evidence and approach

- Standalone `standalone-7` (Session Artifact) uses DSH Chat with saved Bypass
  permissions. Its workspace sandbox denied a direct write into its separate
  artifact directory; the agent escalated to full access. Scope automatic write
  access to the session's own artifact directory and give an exact short recipe,
  including `__standalone__` links. Preserve approval rules for unrelated paths.
- Add an Artifacts child beneath each project's Orchestrator and beneath the
  host's Sessions section. Read the owning host's APIs; group by lead/session
  and additional agent, retain attribution, and reuse existing artifact viewers
  and actions. Include retained archived history without starting any agent.
- Keep current thinking expansion as the default; add a small composer checkbox
  allowing the reader to keep thinking collapsed without changing model effort.
- For Terminal to Chat, fence input and conclusively stop the owned terminal CLI
  before native history stability checks. Keep durable transition phases,
  identity checks, cancellation boundaries and rollback; never launch competing
  controllers or treat a failed runtime probe as proof of exit.
- General agents: consolidate validation beside the relevant row, avoid duplicate
  summaries, and save the concrete catalog default actually displayed by the
  picker. Preserve saved explicit models, efforts, approval settings and project
  inheritance. Show the lead's active spinner in its tab like additional agents.
- Restore remote `ao render` through an isolated render-only origin. Never put
  the API proxy capability into the page's location, permit general browsing,
  or grant subframes preload/IPC/desktop access. Document any narrow rendering
  exception to the existing frame/request policy and test hostile page behavior.

## Delivery checklist

- [x] Artifact write permissions and concise standalone/project instructions.
- [x] Project and standalone artifact navigation, grouping and retained history.
- [x] Thinking checkbox and active lead tab indicator.
- [x] Stop Terminal before Chat handoff and test rollback/identity safety.
- [x] General agent default-model saving and clean validation.
- [x] Safe remote `ao render` display and instructions.
- [x] Relevant tests, isolated native desktop and safe local-model ASB checks.
- [x] Record implementing commits/merge seams, push, rebuild and safe deployment.

## Implementation and upstream merge map

- `dccea5ca65`, `4df158fc27`: DSH launch-scoped artifact write root, explicit
  standalone recipe, Chat Bypass approval parity, and private stop-first
  Terminal-to-Chat handoff. Preserve ordinary upstream handoff ordering.
- `483536388a`, `4173271b58`, `63af33df39`: concrete General-agent catalog defaults,
  row-local validation, the thinking checkbox and lead spinners in ordinary and
  split tabs. The original host/session thinking preference was superseded by
  the desktop-wide persisted preference in `c1e14e3e3b` (see follow-up below).
- `5daeadb325`, `12cf3d00c6`: artifact library, thin routes and sidebar links.
  Use the daemon's **limit 200 and nextCursor**, not offsets. Include terminated
  records and fetch retained task agents, deduplicating by session ID. Viewing
  retained output must never resume an agent. Reuse `SessionArtifactsView` and
  existing authenticated artifact actions rather than a new file API.
- `adaf4af8da`, `63af33df39`: isolated render origins on the existing proxy,
  exact resource validation, main-frame-only `thin:render` and opaque frames.
  CSP alone does not block WebRTC: retain the empty `Connection-Allowlist`
  response header, DNS-prefetch restriction and Chromium 152 minimum guard.
  Preserve render-host rejection ahead of API fallback and WebSocket routing.
- Native fixture refinements: `fdd7695989`, `af515e7988`, `8c7a823de5`,
  `12cf3d00c6`. Preserve clipboard contents by constructing writable ClipboardItems;
  skip empty MIME entries. Menu assertions must account for retained parent
  menus and accessible names containing visible archive badges.

There are no new HTTP routes, DTOs, generated API changes or SQLite migrations.
All new desktop authority is the narrow render-document exception described in
[SECURITY.md](SECURITY.md). No browser panel/automation, local execution, Cloud,
telemetry or updater was restored.

## Artifact writes and instructions

The installed DSH schema exposes `sandbox-policy.additionalWritableRoots`.
The private adapter adds exactly `<AO_DATA_DIR>/artifacts/<session-id>` through
an owner-only launch overlay, with validated session IDs and a symlink check.
It does not edit the persisted DSH profile or request full filesystem access.
The read-only reviewer Chat path does not receive this write scope.

The observed failure had two causes: the separate artifact root was outside
DSH's workspace, and Chat did not accept native one-shot requests for saved
Bypass permissions. Auto can also initially use a read-only tool mode. The
standing recipe now specifies the exact path, DSH workspace-write parameters,
one `ao artifact add`, and `__standalone__` links. Auto and Bypass accept the
scoped operation without user approval. Other approval modes retain their
normal consent semantics; the artifact scope does not authorize unrelated paths.
Existing native histories and prompts remain intact.

`ao render /tmp/page.html --title 'Preview'` requires an active agent turn.
`--artifact` retains a copy; register its returned path once. Pages must be
self-contained (inline scripts/styles, data images). The normal artifact file
viewer continues to show HTML source; an explicit render event/reference uses
an isolated interactive frame. No external navigation or resources are granted.

## User behavior

- **Artifacts**, first beneath a project, lists that project's output,
  grouped by task/session and additional agent. **Artifacts** beneath a host's
  Sessions lists standalone output. Search includes filenames and owner names;
  retained archived output is available with **Show archived**, off by default.
- **Keep thinking collapsed** in the composer is off initially. Turning it on
  keeps streaming thought blocks closed; manual expansion remains available.
  It changes display only, not model effort or generated tokens. The choice is
  saved for this desktop profile and applied immediately across all chats and
  hosts, including start screens and other open windows.
- A working lead replaces its harness icon with the same spinner used elsewhere.
- General-agent name errors appear beside the name and model/effort errors stay
  with their picker. The untouched catalog default is saved as its real model ID.
- Private Terminal-to-Chat fences input and conclusively stops the owned CLI
  before checking native history stability. Existing durable phases, controller
  generation/identity checks, capability checks and rollback remain enforced.

## Verification and deployment

Real local DeepSeek ASB checks used the isolated daemon on port 3003 and scratch
AO data, retaining the production profile's configured provider and DSH_HOME.
DSH standalone Auto (`standalone-2`) and Bypass (`standalone-3`) both wrote and
registered Markdown directly without user approval and produced standalone links.
The first attempt on the earlier build exposed Auto's read-only default; it was
terminated and the exact workspace-write recipe and Bypass policy were fixed.

With completed turns and the Terminal CLIs still open, DSH
`task-agent-validation-32` and OpenCode `task-agent-validation-33` switched to
Chat, retained their native assistant history and answered a new Chat prompt.
Transition plus follow-up answer took 11.053s and 4.408s respectively. No manual
CLI exit was used. `standalone-5` executed a real `ao render` within its turn,
served its page and registered the retained HTML. A preliminary test outside a
turn correctly received `RENDER_NO_ACTIVE_TURN`; the real-turn rerun passed.
Owned fixtures were stopped; their history/artifacts were retained. No paid
Claude/Codex model was called. The user's Session Artifact was read only.

Full affected ordinary Go suites (DSH agent, DSH Chat, session manager) pass,
including the final Bypass change. Focused `ao_local` tests and private race
checks cover owned-root validation, read-only review exclusion, stop-before-native
probe ordering, identity safety and target failure rollback. Pinned golangci-lint
v2.14.0 reports zero issues. Frontend typecheck and 350 affected frontend tests
pass in the final 31-file selection, including cursor pagination. The initial restricted frontend run
could not bind HTTP fixtures; it was stopped and rerun with local listener access.

A separate sandboxed Electron control test observed four STUN packets without
a connection policy and zero with the render-only `Connection-Allowlist`.
Constructors/local ICE candidates can still exist; packet blocking is what the
native regression tests. CSP blocks HTTP fetches, and frames have no API token,
preload, parent DOM or same-origin authority. The maintained native smoke also
checks artifact libraries/actions, retained archived agents, thinking controls,
lead spinners and all previously covered thin-client flows.

Production deploy: source `4df158fc2725be76110f0e8e866c4448f4be6273`, `ao_local`.
Bundle SHA-256 `e304467d2ce54844a6dc8aa79b7bc7e59c5be68b305a5d387795e6d0f991e3fa`;
executable SHA-256 `b31902a1cac53b3ad9b000b5b92e78fb269b5924704c05996e7eeee1c259774b`.
Fresh idle checks preceded a consistent SQLite backup at
`/data/.config/harness/orchestrator/data/private-update-backups/artifact-chat-polish-20261124T025958Z`.
Post-deploy readiness, executable identity and SQLite quick_check pass. Baseline
72 sessions, 8 projects, 599 messages, 138 turns, 1833 activities, 3 work requests
and 12 reports remain, with exact existing settings, tuning, project config,
host identity and every artifact hash preserved. The real bounded session API
also confirms standalone-7's `hello-artifact.md` is discoverable.

Limits: private Actions remain disabled; no release/publishing workflow, native
macOS/Windows run, unrelated full repository suite or paid inference was run.
Full upstream `ao_local` suites that require excluded Cloud/browser behavior
remain intentionally incompatible as previously documented.


### Final desktop evidence and precise native gap

The real isolated Electron run reaches and passes all new-feature checks:
project/standalone libraries, archived-agent output opened without a resume,
streaming-thought opt-out and reset, lead spinner, opaque render inline script,
no preload/parent DOM/API-token exposure, blocked HTTP and zero STUN packets.
Existing artifact read/image/copy/edit/history/restore/delete and additional-agent
flows also pass before the later focus check. Screenshots were visually reviewed:
`/var/tmp/ao-max-validation/ao-thin-smoke-evidence-afhdcM` (also prior library/render
captures in `.../ao-thin-smoke-evidence-cOAicZ`).

**The complete native smoke is not green on this run.** It stops at the existing
Terminal paste focus precondition: Electron reports `contents=true`,
`window=false`, despite bounded activation retries. Temporary topmost activation
also failed and was removed. The focused-window-only product paste guard remains
unchanged. No successful final Terminal paste/fullscreen or downstream smoke
assertions are claimed. Earlier attempts also caught a wrong archived heading
selector, empty clipboard MIME entries, and retained parent menus; their fixture
fixes are committed. The missed ordinary-tab spinner and mismatched thinking
scope were product issues found and fixed during this verification.

Root and independent lab builds/audits pass and have identical app.asar SHA-256
`2525b5c098ded410f8900fc460ac48692b5c939f58035ab226a556353d78739b`.
The audit finds 632 archive entries, 87309 bytes of main code, and no excluded
runtime or SDK module. Native testing used scratch data and real Electron's OS
sandbox; the user's desktop data and existing process were not used or restarted.
Close and reopen `./run-thin-client.sh` to load the rebuilt UI. Source/test
refinements through `6c8238885b` document focus diagnostics; only the scratch
window was targeted. The isolated ASB daemon is stopped; production remains ready.


## Follow-up artifact UI refinement

Implemented in `5bc2d1ac09`, following the owner's UI review.

- Artifact sidebar links use the same muted resting text and `NavRowHighlight`
  as session rows. Only the exact host/scope has `aria-current=page`.
- Library groups use soft app surfaces and the shared search input. No outlined
  cards surround each owner. **Show archived** starts unchecked and includes
  retained archived owners/agents when selected; a hidden archived parent also
  hides its children. Task agents are nested beneath the worker.
- Clicking an owner heading opens that owner's existing artifact gallery.
  **View transcript** is a separate, explicitly labelled link to its remote
  session or the worker's `?agent=` tab. It does not resume an agent.
- The optional `SessionArtifactsView.renderBreadcrumb` slot puts library,
  worker, agent and file navigation in the existing viewer header, retaining
  the native file-action menu. It is also used by the owner gallery. There is
  no additional library header above it. Orchestrator names use the role label.
  Default shared-view behavior is retained when the slot is absent.
- The thinking checkbox follows model/effort controls through the optional
  `TurnSettingsBar.afterPicker` slot. `ChatComposer` retains a trailing fallback
  for start screens/draft controls; the session surface hides that fallback
  when the picker supplies the checkbox. The preference is now desktop-wide;
  preserve the shared subscription described in the follow-up below.
- Remote render content has 8px of outer padding. The opaque iframe and all
  request, CSP, Connection-Allowlist and trusted-frame restrictions are intact.

Verification: full frontend typecheck and 853 tests in the complete 27-file
thin/viewer/composer/settings/chat-workspace selection pass. An old chat-tab
assertion expecting a harness logo while working was updated for the already
shipped lead spinner. The optional breadcrumb has shared-view regression
coverage, and archive filtering, role names, transcript URLs and sidebar active
state have focused tests.

The isolated real Electron run passes the explicit artifact/composer scope:
`AO_THIN_SMOKE_ARTIFACTS_ONLY=1 npm run thin:smoke`. It exercises overview and
file navigation, one breadcrumb with worker/agent attribution, archive toggle,
nested agents, owner-labelled transcript URLs, existing artifact actions through
delete, checkbox position/behavior, padded render and its network isolation.
It reports zero unexpected renderer errors. Screenshots (including visually
reviewed light/dark libraries and breadcrumbs):
`/var/tmp/ao-max-validation/ao-thin-smoke-evidence-hc2N9U`.
This explicit scope finishes before the unrelated Terminal focus checks; it is
not a claim that the complete default native smoke passed. The earlier OS focus
gap remains recorded above. No backend changes or ASB deployment are needed.

Both rebuilt/audited desktop archives match:
`605b30c30a2590d686a73c87e9c81eb0a8c7c745c80626918a9d7c1d3f214b74`.
The existing app process and ASB daemon were left running; close/reopen the
checkout desktop to load the refinements.


### Project ordering, icon alignment and handoff feedback

`0aad2577d1` moves Artifacts before Orchestrator and gives Orchestrator the AO
mascot; working/attention markers remain at its row end. Equal icon slots and
shared standalone submenu positioning align label columns. `d02f98a690` hides
refresh alerts while Chat is arriving/controller ownership is transitioning,
and clears the separate stale remote-refresh flag when the normal live-page
query succeeds after handoff. Actual post-transition failures stay visible;
older-history success does not erase a failed live refresh. Preserve both the
UI guard and successful-live-read cache recovery in future upstream merges.

285 affected tests, typecheck, native navigation/alignment/artifact scope and
matching root/lab package audits pass. Exact evidence/limits are in VALIDATION.md.
The daemon and API are unchanged; restart the rebuilt desktop to load these fixes.

### Saved thinking preference and visible shell work

`c1e14e3e3b` replaces the in-memory host/session preference with one nonsecret
localStorage key, `ao.thin.keep-thinking-collapsed`, in the isolated desktop
profile. The hook uses `useSyncExternalStore`, a same-window change event and
native storage events to update all mounted chats/windows immediately. Both the
composer fallback and model/effort-row checkbox use it without a session scope.
Off remains the default; manual thought expansion remains available. Preserve
this shared preference when merging upstream Chat/composer changes.

The same commit adds the private `RunningCommandsPanel` above the Chat composer.
It reads existing activity snapshots and displays unresolved native commands or
MCP tools with structured command input, attached to a running turn. It excludes
settled/rolled-back turns, exited commands and pending commands blocked by an
approval/input request. Controller handoffs/stops and saved copies suppress it.
The disclosure exposes bounded command/output text, directory and provider
process/terminal handles with elapsed time, including an explicit no-output
waiting state. `CommandDetail.processId` accepts the string handles already
emitted by the Codex normalizer, alongside numeric IDs. Preserve the thin build
guard in shared `ChatWorkspace`; there is no daemon/API change or new execution
authority. Only the elapsed display has a UI timer: there is no process polling,
extra provider prompt or shell execution. Finished tool calls are not evidence
that a detached process remains alive, so those are not inferred/tracked.

Read-only metadata inspection on the real ASB showed native command activities
and generic MCP inputs containing `command`, `cwd`/`workdir`; no command contents
or credentials were printed. No production state was changed. 741 affected
tests, frontend typecheck, the isolated native artifact/composer scope and
root/lab package audits pass. VALIDATION.md records screenshots, archive identity
and the retained full-native/platform gaps. Restart the rebuilt desktop; no
daemon deployment is needed.

### Background waits from Process Tests

`bba3d03a88` addresses the requested **Process Tests** standalone session on real
ASB. DSH's `bash` launch completes with ACP text `started background job <id>`;
the later blocking call is `job_output` with `{job_id, wait: true, timeout_ms}`
and contains no command. A foreground timeout can instead return
`[still running after <ms>ms; moved to background job <id>]`. Output updates and
terminal status arrive inside ACP `content` text blocks while `detail.output`
is empty. No daemon change is necessary: these facts already reach the desktop.

The private panel derives a display row from an unresolved blocking wait and
uses its exact job ID to find the earlier launch and latest available read.
It preserves the wait's identity/status and the original launch time/directory.
The header says **Waiting for background process**; expansion shows the command,
job handle and text output. Missing/paginated launch history shows the job ID.
Ordinary shell rows now also display ACP text output. Completed/failed waits,
nonblocking reads, kills, rolled-back work and blocked approval requests cannot
produce a new background-wait row. A completed launch alone never produces one;
the row ends when the wait returns, rather than claiming that a detached process
has necessarily exited. Existing controller/handoff guards are preserved.

Merge seam: keep the normalization and output decoding in the private
`RunningCommandsPanel.tsx`, with its observed-shape unit/native fixtures. There
are no provider calls, process probes, shell execution or new permissions.
Production Process Tests was inspected read-only and left unchanged. Verification
and rebuilt package identity are recorded in VALIDATION.md.
