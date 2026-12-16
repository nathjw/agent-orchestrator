# Conversation message presentation v1

Messaging 3/6 adds optional `presentation` to existing conversation `messages`
and `activities`. Existing fields, ordering, page cursors, active-branch filtering
and routes remain compatible. The renderer carries the object through snapshot,
tail and page merging; this slice does not change Chat cards. Older hosts omit it;
older clients ignore it. Absence is not evidence of a human or an agent message.
Unknown metadata versions/source kinds have no presentation; original text and
metadata remain available. Never classify a message by prose or `role=user` alone.

## Content and identity

`metadata` retains the v1 producer envelope: declared intent, authored concise
summary, emitter/sender/recipient/subject snapshots, source and correlation IDs,
report claims and earlier requested-turn outcome. These are independent of this
message's delivery. Missing names stay absent. All IDs, reports and artifacts
belong to the host connection serving this response, including task-agent and
project-owned Orchestrator conversations. No live-name lookup is performed.

`direction` is relative to the owning conversation row: incoming messages and
steers, outgoing acceptance activities in their captured sender conversation.
It is computed, never persisted. Self-sends may have both an incoming message and
an outgoing activity, each describing a different boundary.

`source` names the exact conversation message/activity. `text` and `content`
reference fields on existing rows instead of repeating potentially large bodies:

| Kind / field | Content |
| --- | --- |
| `conversation_message` / `text` | Original full message text. |
| `conversation_message` / `content` | Safe attachment/resource summaries already returned with the row; automated messages retain these too. |
| `conversation_activity` / `detail.text` | Original steer, progress or outgoing message text. |
| `conversation_activity` / `detail.content` | Retained structured content/request where captured by the producer. |
| `report` / `outputs` | Durable report outputs; bounded copies are in `reports`. |
| `conversation_message` or `conversation_activity` / `presentation.reports` | Embedded report texts, separate from a human carrier's text. |

`embedded=true` means report context rode a human prompt. Do not label the human's
question as the report author's text. This also applies when promotion replaces
the human carrier with an accepted steer activity; its human content reference is
omitted. Legacy report carriers without source metadata expose no report text
and set `reportsTruncated` instead of borrowing human text. `reports` contains retained report texts and
ordered artifact/PR references keyed by report ID; authors remain in metadata
sources. Report batching may coalesce duplicate or superseded text. These retained
sources do **not** each inherit the carrier's processing receipt. Report outbox
acknowledgement means accepted handoff, never universal recipient processing.

## Delivery and time provenance

All timestamps are optional RFC3339 UTC values. Only use the specific source
listed below: never substitute an unrelated row timestamp, `updatedAt`, the
current time, a requested-response outcome, or turn lifecycle time for a missing
receipt. Display “time unavailable” when a known state has no
exact timestamp; “delivery unconfirmed” when admission itself is uncertain.

| State / time | Exact provenance |
| --- | --- |
| Incoming `queued` / `queuedAt` | Source user message's immutable `created_at` (persisted at enqueue); turn `requested_at` is mutable queue order and is never an enqueue clock. Remains queued while that exact source is waiting, even when an earlier requested response completed. |
| Incoming `processed` / `processedAt` | Immutable input receipt after a successful eager `SendTurn` or on observing a successful ACP response to the exact `session/prompt` request. |
| Incoming accepted steer `processed` / `processedAt` | Exact steer delivery `settled_at`; accepted unkeyed/promoted steer activity's creation time when no keyed receipt exists. Such activities are written only after acceptance. Keyed `created_at` supplies the steer enqueue/reservation time. |
| Batched incoming / both times | Original source user message's `created_at`; follow `deliveredWithTurnId` for a drain receipt or `steerActivityId` for an accepted steer receipt. The carrier can be outside the page. Source completion alone proves nothing. |
| Outgoing `sent` / `sentAt` | Exact outgoing activity's confirmed `acceptedAt`, normalized from SQLite/RFC3339 representation. No recipient processing state/time is exposed. |
| Passive `recorded` / `recordedAt` | Incoming passive activity creation, or outgoing recorded fact. Never provider input and never a wake. |
| `cancelled` | Source queue cancellation without an acceptance receipt, or explicit outgoing cancellation. No invented delivery time. |
| `failed` | Explicit outgoing failure or definite steer rejection. Ordinary failed turns may have crossed the boundary and stay unconfirmed without a receipt. |
| `unconfirmed` | Reserved/uncertain outgoing delivery, pending outbox, started/ended incoming turn without receipt, or missing batch-carrier acceptance. A bound running input or drain carrier awaiting its receipt has `evidence=provider_input_pending` and displays “Awaiting confirmation”. |
| `unknown` | Missing source evidence or unrecognized outgoing state. |

Processed means recorded inclusion in agent input, not understanding, obedience,
response completion or authoritative task/PR completion. `evidence` identifies the
boundary; `carrierTurnId` and `steerActivityId` preserve source/carrier associations.
Promoted steers resolve the source turn to its single user message. Missing or
ambiguous source messages have no source enqueue time; no mutable queue timestamp
is substituted. Queue reordering never retimes delivery.
`CoordinationCallback` and `ConversationTurn` lifecycle fields remain available
with their existing meanings. Neither callback completion nor the original work's
outcome changes delivery of its later callback.

## Provider and history limits

Codex's eager send response establishes admission. ACP's deferred `SendTurn`,
local binding and synthetic start precede remote prompt acceptance. Claude Code
and other ACP providers keep the prompt request open while working. The daemon
records when it observes the successful reply, which can be later than the first
visible output. A persistent host can replay that exact reply after reconnect.
Errors, cancellation and compaction supply no prompt receipt. Without a receipt,
the warning returns when the prompt ends. Generic turn completion, historical
bindings, imports and reconnect alone never establish admission.
Old/native records without structured metadata remain ordinary timeline history.

The new receipt table is keyed by AO turn ID and verified provider turn ID.
Recording is first-write-wins, survives restart, and never retries provider input
when persistence fails. SQLite triggers update revisions only for inputs with
a delivery presentation, whether the receipt arrives before or after the drain
links. Ordinary prompts and assistant replies retain their annotation revisions
and timestamps even when the prompt carries other agents' messages.
Linking failures leave the carrier receipt intact and do not
invent follower acceptance. Retried turns have separate identities and receipts.

## Read bounds

The existing page/byte budgets select timeline rows first. Projection adds at most
three batch SQL queries per page: message evidence, keyed steer evidence, report
content. Indexed source/carrier lookup handles receipts outside the page. It never
loads another conversation's names, calls a provider/model, inspects the filesystem,
wakes an agent or writes storage. No per-card request or polling is added.

At most 64 report copies are attached per page, with 16 output references each;
references over 2048 characters are omitted and labels are capped at 280. `reportsTruncated` and
`outputsTruncated` expose omitted/partial data, including unavailable source rows.
Overlong references are omitted rather than converted into incorrect links. Full source IDs
remain available for explicit Details inspection. Text is bounded by the existing
report contract; message/activity full text is reused rather than copied.

## Compact Chat row (Messaging 4/6)

The thin renderer adopts v1 direct `agent_message` / `agent_progress` inputs and
all structured outgoing activities. `MessageItemRow` adapts their retained text,
content and diagnostics to `MessageRow`. Incoming reports, requested-response
results, joined requests, queue notices and checkpoint pauses retain their
existing specialized renderers for Messaging 5. Embedded report context never
relabels its human carrier. Unsupported presentations retain the existing history.

`MessageRow` is presentation-only. Its props are a stable source `id`, useful
`text`, `originalText`, optional `presentation`, retained `content`/`envelope`,
bounded visible `diagnostic`, optional urgent `notice`, and attachment `children`.
For old hosts, `legacyIdentity`, positive `queued`/`progress` flags and `createdAt`
provide conservative fallback: queue and passive recording have times; missing
state is unknown, never processed. Structured facts always take precedence.
Outgoing rows never display recipient processing times. Known states without
exact times say “Time unavailable”. Questions and failure diagnostics remain
outside Details even when the normal preview is clamped to two lines.
Question punctuation alone does not make prose urgent: questions already in the
preview are shown once, without clamping; questions omitted by an authored summary
remain visible in ordinary text. Declared decisions and failures retain their
attention labels. An exact v1 outgoing activity with `state=pending` displays
“Pending delivery” without a receipt time, even on hosts whose projection calls
pending intake `unconfirmed`. Pending records with a nonempty diagnostic retain
“Delivery unconfirmed”: report retries also remain pending until acknowledged,
and that state alone does not establish clean intake. Outgoing report rows keep
their unresolved producer diagnostic visible outside Details; confirmed retries
retain earlier diagnostics in Details only. Uncertain attempts retain
“Delivery unconfirmed”.

Recorded identity names take precedence over current names. Missing names resolve
only against `ChatLinkProvider`'s owning-host workspaces and an unambiguous session;
otherwise the original ID is displayed. Explicit project/session IDs form exact
canonical links through that provider, including artifact links in full text.
Outgoing rows never fall back to the author's identity. Reports without a captured
recipient identify the destination role as “Project orchestrator”, without a
session link; other outgoing messages say “Recipient not recorded”.
Attachment files use the receiving Chat's session and host API. Retained outgoing
content JSON and full steer requests are decoded for attachment display while
their original envelopes stay inspectable. Details
starts closed and its state lives in that Chat's host/session-scoped context,
keyed by source identity, surviving row refresh/remount without writing storage.
A single content region renders the body and attachments in both states. Opening
Details reveals the complete original message plus producer content absent from
it, so title-only workflow metadata never replaces a task's full prompt.
Attachments and artifact actions remain after the body, including while expanded.
Details appears only when the complete text differs from the preview or the
rendered preview overflows its two-line limit. Overflow is remeasured on resize;
urgent questions and failures remain unclamped. Keyboard focus temporarily
unclamps a differing preview without replacing its Markdown, keeping summary-only
links visible and focused. Leaving the preview restores truncation; selecting
Details reveals the full body. Short complete messages have no Details control.
Diagnostics is directly available for those messages, and is revealed when a
longer message is expanded. It always starts closed and retains
raw text, source JSON and exact result inspection commands.

Outgoing events remain outside Worked for and activity folds. A completed single
CLI send/report with an exact request, report or delivery ID (explicit flag or
recorded CLI receipt) and a matching recipient, if named, is replaced by the
structured row. Its original
tool data moves into Diagnostics. Compound commands, failed tools, uncorrelated or
ambiguous calls remain available. Absence of a tool correlation never hides an
outgoing event and tool exit status never supplies a delivery fact.

Verification fixtures: `AO_THIN_SMOKE_MESSAGE_ROWS_ONLY=1` runs the production
thin desktop against disposable data; `AO_THIN_SMOKE_MESSAGE_ROWS_BASELINE=1`
captures the same cases on the base renderer. Install the separate checkout's
own dependencies and package it first. The fixture covers desktop/narrow widths,
light/dark themes, native Enter/Space disclosure controls and no prompt POSTs.
No API/storage generation changes are required by this renderer-only slice.

## Intent presentation (Messaging 5/6)

The thin client uses `MessageRow` for supported incoming specialized producers as
well as outgoing rows. The header separates intent/result/report claim from the
message's delivery label and clocks. A completed response can still be Queued;
report Done says “Task reported complete”, never authoritative task/PR completion.
Non-successful join children stay visible, and Diagnostics
retains the exact request IDs and each `ao work result` command. Registered artifact actions stay visible
and use the owning Chat host's existing artifact handling.

Decision requests lead with exact question lines and a declared summary or first
remaining context line, preserving full text in Details. Reports needing input or
blocked reports retain their full cause/question outside the fold. Other previews
use producer context, a declared summary, or original text clamped to two lines.
Unknown versions/kinds/intents keep readable original text. New typed provenance
wins over misleading envelope prefixes. Legacy completion/queue readers recognize
only their exact known envelopes; evolved legacy envelopes remain ordinary prose.

Report carriers expand into top-level source rows with retained report texts and
outputs; there is no Agent Reports disclosure in the thin client. A human carrier
keeps its own message, including in the queued-prompt dock. Each coalesced source
has unknown delivery because carrier processing does not prove every retained
source was included. The UI labels the carrier's state and exact clocks explicitly
as “Report batch”, keeping that receipt separate from each source's unknown
delivery in Details. Missing batch receipts show a neutral “Report batch” label.
Outgoing single-report rows keep their own Sent facts. Older
reports retain supersession context and their original text. Nothing deletes or
rewrites duplicates in native history.

Cooperative pause inputs use captured protocol facts; resume inputs say Resume
requested, independent of queued/processed delivery. Timeline-only `agent.pause`
activities use their existing structured fields and Recorded creation time, never
Processed. Legacy resume envelopes prove only a request. Queue startup requests
and daemon-confirmed startup use distinct labels. Queue notices with progress
intent still use their real input delivery: intent alone never implies passive
recording. Existing protocol, stop/lock/archive gates and agent wakes are unchanged.

Native/legacy limits: absent structured receipts remain unknown; unsupported
versions and evolved envelopes retain raw text; report read limits and truncated
outputs from Messaging 3 remain in force. Exact response commands are inspectable
in Details rather than new executable UI controls. No per-message request or
polling was added. Full original content, metadata and commands remain inspectable.

Disposable desktop coverage: `AO_THIN_SMOKE_MESSAGE_INTENTS_ONLY=1` runs 20 intent
fixtures through production thin Electron at 980px/light and 390px/dark, with
keyboard Details toggling, collapsed urgent content and overflow checks. Set
`AO_THIN_SMOKE_MESSAGE_INTENTS_BASELINE=1` against the base assets for before
captures. Fixtures contain no real agents, paid prompts or production state.

If an individual report projection is absent (including the per-page report cap),
its row explicitly labels structured details as unavailable and shows the retained
original carrier notice for context. That fallback ignores a source summary and
is not line-clamped, so a late blocker/question remains visible with Details
closed. Present report projections still use their exact report text. Missing
projection is not evidence that the original notice contained no response.

Layout regression fixtures: set `AO_THIN_SMOKE_MESSAGE_INTENTS_ONLY=1` and
`AO_THIN_SMOKE_MESSAGE_LAYOUT_ONLY=1` to check full task prompts with title-only
metadata, short/long results, report attachments and supplemental producer content.
The same fixtures support `AO_THIN_SMOKE_MESSAGE_INTENTS_BASELINE=1` for before
captures. They check body/attachment order and node continuity, useful expansion,
direct Diagnostics, keyboard controls and narrow/wide layouts.
