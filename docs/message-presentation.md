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
| Incoming `processed` / `processedAt` | New immutable provider input receipt after an eager `SendTurn` successfully returns; captured independently of turn start. |
| Incoming accepted steer `processed` / `processedAt` | Exact steer delivery `settled_at`; accepted unkeyed/promoted steer activity's creation time when no keyed receipt exists. Such activities are written only after acceptance. Keyed `created_at` supplies the steer enqueue/reservation time. |
| Batched incoming / both times | Original source user message's `created_at`; follow `deliveredWithTurnId` for a drain receipt or `steerActivityId` for an accepted steer receipt. The carrier can be outside the page. Source completion alone proves nothing. |
| Outgoing `sent` / `sentAt` | Exact outgoing activity's confirmed `acceptedAt`, normalized from SQLite/RFC3339 representation. No recipient processing state/time is exposed. |
| Passive `recorded` / `recordedAt` | Incoming passive activity creation, or outgoing recorded fact. Never provider input and never a wake. |
| `cancelled` | Source queue cancellation without an acceptance receipt, or explicit outgoing cancellation. No invented delivery time. |
| `failed` | Explicit outgoing failure or definite steer rejection. Ordinary failed turns may have crossed the boundary and stay unconfirmed without a receipt. |
| `unconfirmed` | Reserved/uncertain outgoing delivery, pending outbox, started/ended incoming turn without receipt, or missing batch-carrier acceptance. |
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
local provider binding and synthetic turn-start event occur before remote prompt
acceptance; they do not create receipts. Such input remains unconfirmed in this
projection unless an exact accepted steer supplies evidence. This deliberately
preserves supported/unsupported evidence differences. No historical binding,
import, native prompt, turn completion or reconnect is backfilled as admission.
Old/native records without structured metadata remain ordinary timeline history.

The new receipt table is keyed by AO turn ID and verified provider turn ID.
Recording is first-write-wins, survives restart, and never retries provider input
when persistence fails. A receipt invalidates affected source message revisions
through SQLite triggers, whether the carrier receipt arrives before or after
the drain links. Linking failures leave the carrier receipt intact and do not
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
