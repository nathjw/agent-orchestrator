# Consistent context and timeline inspection

Owner goal, 2026-11-26. Follow-up to INSPECTION-AND-CONTROL.md. This goal explicitly
includes Codex alongside Claude Code, OpenCode 2 and dsh, and supersedes the
previous thinking omission for these inspection views.

## Intended behavior

- Closing/navigating away from an inspector follows actual router and thin-panel
  changes, including sidebar settings, board and agent tabs; no stale overlay.
- Use common semantic types: system/developer instructions, tool definition,
  user request, assistant response, thinking, tool call, tool result, compaction
  and model request. Preserve native role/type separately in raw JSON. A provider
  using a user envelope for tool results must not make them user requests.
- Context defaults to formatted native JSON, with a text view that separates
  blocks/paragraphs and puts tool input before its result. Timeline defaults to
  the parsed view and offers raw JSON for every recorded item. Both use type
  icons/labels; main/task-agent menus expose Context and Timeline with icons.
- Keep request/turn/tool hierarchy. Include recorded system/tool request context
  and thinking in timeline details/rows. Native readers must retain request
  ownership and timestamps; unknown timestamps/fields are labelled, not invented.
- Improve all four native readers and inspect the owner's default-69 example
  task read-only. Prefer harness-owned persistence/export contracts. Where a
  provider does not persist exact request/system/tool input, investigate supported
  observation hooks for future capture and label historic coverage accurately.
- Token allocation uses measured provider facts. Show consistent coverage and
  measured totals for all harnesses; do not turn text byte counts into fabricated
  token categories or imply missing definitions are zero tokens.

## Boundaries and validation

All native input is resolved on the owning daemon, bounded and read-only. Raw
means the recorded JSON (native or explicitly labelled AO event), not a fabricated
provider request. Never include process environments or authentication headers.
Plaintext thinking is included as requested; opaque encrypted reasoning cannot
be decoded. Raw/parsed reads cannot start/resume an agent or send a model prompt.
No new listener, desktop execution, Cloud, telemetry or browser automation.

Keep changes additive at domain inspection types, nativeinspection helpers,
provider readers, sessioninsights service and thin inspector/menu seams. Regenerate
API artifacts for changed response shapes. Test classification, raw fidelity,
thinking, call/result correlation, bounds, identities and navigation; run affected
suites/typecheck plus isolated native Electron review. Build/audit the desktop,
build/deploy the required daemon after backup/idle checks, and record implementing
commits and precise coverage in the ledger. Preserve the owner's example sessions.

## Implementation and merge seams

Daemon implementation: `0872b4ff1b`; UI and coverage labels: `57b8706743`;
missing Codex rollout fallback: `e287c7fad7`; capture metadata minimization:
`b44f30ed51`. The shared `nativeinspection` helpers keep
semantic type, native role, recorded JSON and source provenance separate. Preserve
`Raw`/`RawSource` in the generated API and avoid flattening mixed tool-result/user
messages back into one user request. The owner's instruction explicitly includes
recorded thinking in both views; it supersedes the omission in the earlier
inspection goal. Encrypted reasoning remains opaque recorded data.

| Harness | Context source | Timeline coverage |
| --- | --- | --- |
| Claude Code | Latest saved request, resolved system/tool references, messages and request settings | Recorded requests/model calls, system/tool catalogs, assistant text, thinking, exact call/result and child-agent links |
| OpenCode 2 | Latest captured primary provider body on fresh launches; native history fallback for older runs | Native generations/thinking/tools/results plus captured primary and auxiliary request bodies, system instructions and tool definitions |
| dsh | Native `Session.create(...).deriveMessages()` projection, request header and current context | Request/step loops with system prompt and tool catalog in force, injected instructions/runtime context, thinking and call/result pairs |
| Codex | Verified rollout instructions, tool additions and native items | Turn boundaries, system/developer/runtime context, custom/function calls/results and recorded reasoning; exact wire calls and unrecorded built-in schemas unavailable |

OpenCode's supported `context.session.hook("http.request", ...)` observes a cloned
Fetch Request body. It never consumes or mutates the outgoing Request or response
stream. The observer records no headers, URL, environment or account settings.
Known top-level credential fields in a JSON body are removed. Opaque SDK model
metadata is excluded; the body already contains its public model identifier. Files stay under
`AO_DATA_DIR/agent-runtime/opencode-v2/inspection`, with directory mode 0700 and
atomic mode-0600 writes, serialized per native session. Limits: 2 MiB/body,
64 recent requests and 8 MiB/journal. Invalid/oversized/non-JSON observations fail
open for model execution; they cannot manufacture missing request history.
Resume/reopen a provider to load the updated observer. Existing sessions and raw
native histories are never rewritten. Exact AO owner/native ID checks guard
journal reads; new hooks stay optional for older SDKs.

Dsh inspection uses its pure persistence projection, not profile initialization,
network calls or an agent resume. `request/header.reason` is a string while turn
completion reasons are objects; retain the raw union or the whole header silently
disappears. Codex verifies the native session header and working directory before
reading rollout content. Claude reference/hash and OpenCode export identity
checks remain authoritative. Never join children or request bodies by an unrelated
session's timestamp or a provider-ID suffix.

The service prefers rich native history for the current verified branch, retaining
other branches, queued requests and AO turns not yet present in native persistence.
Claude timeline setup appears on its first recorded request and when it changes,
rather than repeating the same system prompt and tool definitions on every model
call. Unchanged tools stay omitted when another tool changes or the catalog is
reordered; removed tools appear again when reintroduced. Main conversation and
auxiliary request catalogs are tracked independently. Every model request keeps
its native raw record, and Context still resolves the complete latest request.
Raw/parsed records share bounded response budgets (4 MiB, 2,000 items; individual
large fields are explicitly truncated/omitted without emitting invalid JSON).
Provider token categories remain measured facts. Every harness also gets a
consistent recorded-text breakdown in UTF-8 bytes, never an estimated token chart.

The thin-only content component owns icons, semantic labels, paragraph spacing,
input-before-result formatting and the view toggle. Context starts with JSON;
Timeline starts with parsed text. Sidebar navigation explicitly dismisses the
inspector, including same-session clicks and settings panels without a URL change;
router location changes also dismiss it. Keep these seams in `ThinShell`,
`SessionInsights`, the shared session menu's thin guard and task-agent menus.

## Validation and retained evidence

Read-only parser executables ran **inside ASB** against the owner's `default-69`
examples, so private native recordings were not copied off the sandbox. Claude,
OpenCode 2, dsh and Codex identity/classification checks passed. Dsh exposes 27
native tool definitions and three model steps in this example. A separate fresh
OpenCode/local-DeepSeek request in an empty scratch daemon captured four primary/
title requests and 11 tool definitions; owner binding, private file mode and
absence of transport headers/URLs were verified. Production sessions were not
prompted, restarted or changed by these checks.

Affected full Go suites, race-enabled reader/service suites, pinned new-code lint,
generated contract checks, frontend typecheck and all 147 thin tests pass. The
isolated Electron fixture verifies the actual native sandbox, raw/parsed defaults,
system/schema/thinking records, tool order, nested child spans, zoom, navigation
and menu icons without submitting any prompt. Its menu action test waits for
Radix's closing menu to unmount before clicking the next navigation item.

Final packaging/rollout identities and test evidence are recorded in VALIDATION.md
and DAEMON.md. No Windows/macOS native execution is claimed for this goal.

Codex currently uses the existing plain-JSONL rollout locator. If no supported
rollout is available (including compressed-only histories), retain recorded AO
conversation context rather than presenting an empty native view.

## Reviewer inspection

Reviewer Chat uses the same context button and Context / Timeline inspector as
lead and task-agent Chat. The button remains available before the provider has
reported usage. Primary and supporting reviewer tabs each inspect their own
retained conversation and native binding on the selected host; switching views
or reviewers does not reuse another owner's cached data.

The owning daemon exposes authenticated `GET /api/v1/reviews/{reviewId}/context`
and `GET /api/v1/reviews/{reviewId}/timeline` reads. The timeline accepts the same
bounded `before` pagination as session inspection. Unknown reviewer IDs return
`REVIEW_NOT_FOUND`. Native readers use the reviewer's harness and Chat/Terminal
identity, with the worker's worktree directory and project environment. If native
history is unavailable, the inspector retains labelled recorded reviewer events.
It never falls back to the lead conversation, starts/resumes an agent or sends a
prompt. The shared response's `sessionId` identifies the inspected reviewer on
these routes. Existing native coverage and size limits still apply.

This requires both the updated thin desktop and daemon. An older daemon's route
error stays visible; the desktop does not substitute the lead's inspection.
