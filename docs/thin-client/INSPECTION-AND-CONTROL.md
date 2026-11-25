# Remote inspection and agent controls

Owner goal, 2026-11-25. Implement in small commits and keep the shared upstream
UI/services where possible. This document is the design and merge map; record
implementing commits and final evidence in the change ledger.

Harness-specific support and live validation are required only for Claude Code,
OpenCode and dsh, per the owner's clarification. Preserve other harnesses'
existing generic behavior; do not spend this goal adding their integrations.

## Fixes and controls

1. Raise artifact Markdown headings modestly while retaining the 14px body.
2. Resolve task-agent session/artifact links through their owning host and lead,
   including archived agents. Do not mistake absence from navigation for access
   denial; verify the target with its daemon before opening it.
3. Let standalone sessions inspect files they actually changed outside their
   scratch checkout. Keep reads confined to verified session changes, bounded
   and read-only; do not turn file resolution into an arbitrary-host-file API.
4. Add Stop agent and scoped Stop all agents actions in session/task, project
   and host overflow menus. Use existing lifecycle services, retain workspaces,
   native history and artifacts, include task agents/reviewers, report failures,
   and prevent queued/background work from immediately restarting stopped agents.
5. Diagnose OpenCode's unsupported question path with the real installed harness;
   connect it to the existing durable question/answer UI and cancellation flow.
6. Restore the Browser panel with owner-confirmed remote ASB execution and
   streamed view/control through the authenticated connection. Do not bring
   back local agents, Cloud, telemetry,
   updater services or unrestricted app-frame browsing. Record the exact newly
   authorized browser boundary and test it explicitly.

## Recorded standalone changes

The first file-access fix adds `recorded_change` resolution for completed
structured edits attributed to a standalone AO session. The existing file and
revision endpoints return bounded saved text/patches from SQLite; no named host
file is opened. Reads are version-fenced and read-only. The UI labels these as
recorded changes and disables editing, live-file reads, watchers and previews.
Workspace/artifact ownership and unrelated absolute-path rejection stay intact.

The SQL candidate filter uses the writer's JSON string encoding and verifies the
exact path again when decoding; it does not expand a filesystem root. Tests
cover same-path attribution, failed/running edits, quoted/Unicode paths, malformed
payloads, body text impersonating paths, deleted host files, size caps and stale
revision fences. Ordinary session/store/HTTP suites and API drift checks pass;
private session/store suites and applicable HTTP cases pass. The full upstream
HTTP suites under `ao_local` still expect excluded Cloud/mobile/telemetry/browser
capabilities and fail those unrelated expectations; preserve them for upstream.

## Stop controls

The additive `/sessions/stop-agents` operation selects one agent, a task, a
project or this host. Task/project/host scopes also stop reviewers; caller-first
ordering and a second membership read include children spawned just before a
lead stopped. The existing input-operation fence and authenticated provider
shutdown are reused. Explicitly exited callers remain excluded from automatic
completion wakeups. Confirmed shutdown also cancels queued Chat prompts.

History, artifacts, native conversation identities and workspaces are retained.
Resume remains explicit. Partial failures include each affected session and a
safe error code/message; an unknown process probe never becomes a successful
stop. The UI keeps failures visible for retry. No new persisted status, migration,
desktop process execution or arbitrary host endpoint is introduced.

Merge seams: Session Manager's existing ExitAgent, the optional service/controller
operation, the shared session menu and thin project/host/task-agent menus. The
confirmation/result dialog lives outside the menus so closing one cannot lose a
stop result. The original ExitAgent endpoint keeps its already-exited conflict;
the group operation is retryable and also closes retained idle Chat providers.

## OpenCode questions

The existing ACP form protocol and durable answer flow support ordinary
OpenCode questions. OpenCode 2.1.4 can refuse a question before sending it to
AO: its credential-word filter also rejects benign choices containing words
such as "token". The resulting "question couldn't be shown" message describes
that upstream refusal, not a missing desktop question UI. See the
[upstream diagnosis](https://github.com/anomalyco/opencode/issues/61283).
ACP-only guidance says to retry once with neutral wording, never request
credentials, and use an ordinary reply if the tool still refuses.

AO now recognizes OpenCode's `q0` / `q0_custom` choice pairs without changing
their wire identifiers. Required questions accept a nonblank Other answer;
multi-question forms use the existing paged UI and answer history. Unrelated
schema properties are not marked as alternate answers. Full affected ACP,
OpenCode adapter suites, question UI tests and frontend typecheck pass.

## Remote Browser panel

The additive thin `RemoteBrowser` / `useRemoteBrowser` replacements retain the
upstream inspector/pop-out placement. Web content runs in ASB Chromium and only
JPEG frames plus navigation metadata reach the desktop. URL/back/forward/reload,
pointer, keyboard and explicit paste use a small typed command allowlist. No raw
CDP, evaluation, file URLs, downloads, local webviews or local execution are
exposed. The first version has one viewport per session; upstream native tab,
DevTools, profile-import and annotation automation are not restored.

The daemon's new adapter speaks CDP over inherited pipes, never a debugging
socket. It launches only a host-configured binary with a minimal environment,
an isolated AO-owned profile and Chromium's normal sandbox. Its app WebSocket
uses existing bearer/device auth and the terminal's exact Origin boundary. It
closes the browser process tree on disconnect and daemon shutdown. Unknown
sessions, locked/archived agents and competing viewers cannot launch a browser.

Docker and runtime-reuse builds stage a pinned official Chrome `.deb`, SHA-256,
and a separate Ubuntu ASB installer. ASB installs trusted binaries beneath /opt,
preserves the setuid sandbox helper, skips package updater/maintainer scripts,
and checks prerequisites before activating the bundle. The optional ASB bundle
verification timeout is bounded to ten minutes for first-install dependencies.
The desktop package contains none of these executables. Keep the pin current
when refreshing dependencies. The native ASB test verifies actual page pixels,
mouse focus and typed input against a loopback fixture with downloads denied;
it runs without sandbox-disabling flags or external model calls.

## Context inspector

Click the existing context indicator to open a wide main-area inspector. Show a
compact stacked usage bar, ranked categories with counts/percentages, and a
searchable text/detail pane. Keep measured provider counts separate from source
text whose token allocation is unavailable. Preserve keyboard access, empty,
loading and unsupported states; never make estimates look authoritative.

The pinned Claude SDK exposes categories, system/tool/message breakdowns and
memory/skill entries. Claude's actual ASB transcripts also contain request shapes
(system prompt/tool definitions), content-addressed message blobs, and request
keep/tail references. Reconstruct the latest recorded request rather than call
the visible chat the complete model context. Read bounded native data on the
owning daemon; no model call or provider credential is needed to read text.
Other harnesses may expose less: show exactly what is available and label gaps.

Usage observations have their own append-only bounded read path; they never
change agent activity or conversation sequence. Claude cumulative readings carry
the native query's UUID, which survives consumer reattachment. Neither a new
query nor a controller generation proves a billing reset: Claude restores its
cumulative session cost after an explicit stop/resume. An existing-controller-only context read has
a two-second provider deadline and cannot start or wake an agent. Request text
uses validated native identity, canonical message hashes and strict file/text
bounds. Missing references and omitted thinking/encoded attachments are explicit.

## Session timeline

Add a Timeline view for every agent context (orchestrator, task lead, task agent,
standalone). Use a zoomable time ruler and hierarchical rows: user request,
model responses, tool calls and native harness subagents. Start compact, expand
one request/agent at a time, filter noisy activity, and keep a selected item's
request/response/tool detail in a separate pane. Exclude thinking text from this
view and its payload. Show ongoing work distinctly and keep completed history
inspectable without loading the whole transcript into the DOM.

Overlay measured context and cumulative cost on the same time axis where facts
exist. Do not invent intermediate prices, timestamps or per-tool charges. A
tool's surrounding model spend is not the tool's own price. Prefer existing
durable turn/activity/native usage facts; retain any new observations as measured
facts through the daemon storage boundary, not derived display state.

## Board totals

Show task-level tokens and estimated cost on board cards, aggregating the lead,
task agents (including archived agents) and reviewer without double-counting
native subagent usage. Claude Code is the required cost source; other harness
costs are optional, per the owner's clarification. Show incomplete coverage and
subscription value separately from API spend. Historical archived agents must
not need to be restarted to read their usage.

## Implemented inspection boundary

The thin Context button and Session timeline menu open one inspector within the
main area. Context separates measured category/token counts from searchable
source text. Claude reconstructs its latest saved model request; OpenCode 2 and
dsh read their versioned native histories and explicitly label missing system,
tool-definition and compaction coverage. Other harnesses keep recorded AO text.
Read-only native exports may run the installed harness's persistence command;
they never start/resume an agent, send a prompt or run a model request. A reviewer
has a separate owner, so its meter does not incorrectly inspect the worker.

Timeline pages contain up to 200 conversation messages plus their tools; native
readers cap text at 4 MiB and spans at 2,000. Rows are virtualized, requests start
collapsed, and zoom/search/selected detail stay independent of the chat layout.
Only measured usage points are plotted. Structured thinking/signatures and
reasoning activities are omitted from the payload. ACP Agent calls sometimes
arrive with a reasoning kind: the exact typed Agent/Task tool name distinguishes
these real tool calls from thinking. Scope-aware length-prefixed item IDs and
the current native binding fence attach Claude child transcripts to the correct
parent; no suffix/filename-only ownership guess is accepted.

Task totals batch normalized native tokens across the lead and every additional
agent, including archived rows. Reviewers and harnesses without a native usage
binding can contribute their last reported Chat counter, marked incomplete;
that counter never also contributes when normalized usage exists. Known native
children are already counted in their harness's usage binding. Claude USD uses
one cumulative maximum per native conversation, across reopened queries. Cached host
pricing replaces only its overlapping current native conversation, preserving
older ones after a switch. Four concurrent pricing helpers share a six-second
read budget and a 30-second cache fenced by native identity. Subscription value
stays separate. Costs remain labelled as recorded subtotals because unobserved
historical queries cannot be reconstructed by summing snapshots.

Native ASB evidence: a real Claude request returned measured allocation and cost
while working, reconstructed complete retained request references, and returned
two native child spans under its exact Agent call. The same saved request was
used after a scratch-daemon restart to validate the join without a second model
call. OpenCode's real question form was delivered, answered and retained; both
OpenCode 2 and dsh returned native context text and timeline timestamps from
2026. Native Electron checks now cover source filters, full tool schemas, request/tool/native-child details, task-board usage and the real ASB browser pixel/control path. Final rollout identities are in DAEMON.md; exact coverage and limits are in VALIDATION.md.

## Delivery and validation

- Ship the small fixes first, then remote browsing/stop controls, then the shared
  inspection data and larger views. Preserve upstream source and tests.
- Add focused behavior/security tests, then full affected suites/typecheck and
  generated API/SQL checks where contracts change. Test real OpenCode questions,
  remote viewing and native context/usage on isolated ASB data where practical.
- Review the real Electron UI in an isolated worktree/profile. Rebuild/audit the
  thin package; build the complete daemon bundle when runtime inputs change.
- Deploy only after validation and a fresh idle/backup check, preserve production
  data/identity, document capability gaps, and push cohesive commits as work goes.

## Context source clarification

The owner requested system prompts, tool definitions and injected context as well
as conversation text. Claude sources include the actual saved system instructions,
complete tool descriptors/input schemas and retained user/assistant/tool-result
messages. The UI has explicit source filters so these are easy to find. Source
text is the native recorded model input, not a reconstructed approximation of
what AO might have supplied. OpenCode 2/dsh exports do not currently expose the
complete system/tool/compaction payload; retain the visible coverage warning.
The current view selects Claude's latest saved model request, not every historic
model invocation. Thinking/opaque encoded attachments remain explicitly omitted.
