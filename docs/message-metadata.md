# Message metadata v1

This is the producer contract for the messaging series. It adds facts to existing
records; it does not add a message ledger, delivery projection, or new Chat cards.
Full text, attachments, native prompt blocks, queue priority and notification policy
remain separate and retain their existing behavior.

## Fields

`MessageMetadata` is optional on conversation messages, coordination work requests
and report responses. The same object lives under `messageMetadata` in steer,
passive progress and pause activity details. It is persisted as
`message_metadata_json` on `conversation_messages`, `coordination_work_requests`
and `reports`; activities use their existing detail JSON. Steer reservations also
retain the source envelope in their existing request JSON before provider I/O,
including failed and uncertain deliveries. Retry comparison excludes only that
daemon-resolved envelope; caller purpose and identity remain part of the request.

The interface-transition outbox preserves caller purpose in `message_intent` and
`message_summary`, and any trusted producer envelope in `message_metadata_json`.
Replay forwards both with the existing client message ID and sender/authorship
fields, including after restart, acknowledgement retry, or rollback to the source
interface. For direct sends without a producer envelope, the Chat relay resolves
identities when it records the conversation message; those names describe that
capture time, not the earlier outbox enqueue. Legacy outbox rows have empty fields
and are never classified from their body text.

| Field | Meaning |
| --- | --- |
| `version` | Contract version, currently 1. |
| `id` | Existing source identity: client message ID, conversation message ID when no client ID exists, report ID, progress/pause activity ID, or work delivery ID. No new global ID allocator. |
| `sourceKind` | Trusted producer family: `agent_message`, `agent_progress`, `worker_report`, `work_result`, `queue_notice`, `pause_notice`, `joined_request`. Never inferred from prose. |
| `intent` | Purpose, independent of source, operation, delivery and outcome. |
| `summary` | Optional deliberately authored concise text, at most 280 characters. No generated summary or replacement of the full content. |
| `emitter` | The session author, or the daemon for generated carriers and callbacks. |
| `sender` | Optional actual session author; absent on daemon-generated callbacks. |
| `recipient` | Destination identity when known at capture. |
| `subject` | Agent whose result/protocol state a daemon notice describes. |
| `requestId`, `replyTo` | Existing request ID and source delivery identity, e.g. a callback `work-wake:X` replies to `work:X`. |
| `reportId`, `workItemId` | Existing durable source associations where known. |
| `relatedRequestIds` | Explicit join members, not inferred dependencies. |
| `reportState` | Existing worker claim (`checkpoint`, `needs_input`, `stuck`, `done`), not task completion. |
| `requestedTurnOutcome` | Earlier requested turn outcome, not delivery of this message: `completed`, `failed`, `interrupted`, `cancelled`, `delivery_unknown`. |
| `sources` | Source envelopes inside a daemon report carrier, retaining individual report IDs, authors and report claims. |

`MessageIdentity` has `kind` (`session` or `daemon`), optional `sessionId`,
`projectId`, and `displayName`. Session/project IDs belong to the daemon serving
the record. Consumers must retain the owning host connection for navigation and
artifact links. Names are capture-time snapshots; never use names as lookup keys.
Absent names remain absent. Do not resolve a current name and label it historic.
The existing flat sender fields stay for old readers.
A checkpoint-pause notice always identifies the pause target (the lead) as its
`subject`, even when the paused receipt reverses sender and recipient. The daemon
remains the emitter; delivery direction never changes whose protocol state it describes.

## Purpose and trust

`MessagePurpose` is the writable input, with `intent` and `summary`. Intent values
are `request`, `guidance`, `decision_request`, `answer`, `progress`, `report`,
`response_result`, `combined_result`, `task_start_request`, `workflow_followup`,
and `unknown`. Omission means unknown unless a trusted producer knows the purpose.
The public send, steer and work-request DTOs accept purpose, not source provenance,
identities, report claims or turn outcomes. `ao send --intent ... --summary ...`
passes purpose through normal sends, steers and completion-tracked work. Passive
`--progress` has fixed progress intent and accepts summary. Notification opt-out
still captures metadata; it only disables callbacks.

An agent can claim intent `response_result`; that remains source `agent_message`
and does not manufacture a daemon callback or a requested-turn outcome. Body
prefixes, XML-like envelopes, role=user, tool output and arbitrary prose never
establish this metadata. Existing sender identity is cooperative daemon-local
attribution, not a new authentication system; scoped CLI ownership checks remain
in force. Human-authored feedback is not upgraded to an agent message.

Purpose participates in exact-retry comparisons. Resolved names do not: renaming
an agent must not make the same request conflict. Omitted purpose preserves old
request fingerprints. Original content is retained, including passive progress
whitespace; no silent summary rewriting is performed.

## Capture and carriers

Direct Chat relays and steers resolve session identities at intake. Queued source
messages retain their metadata through claim, promotion and batching; existing
source-turn/carrier links remain authoritative. Metadata is not appended to the
provider's prompt. Coordination requests record metadata before dispatch, including
for native delivery. Work callbacks are daemon-emitted, have the earlier agent as
subject, and carry a separate requested-turn outcome. Joined synthesis is a daemon
request, and its eventual callback has combined-result intent.

Reports snapshot the worker identity at creation. Standalone and piggyback batches
carry source envelopes with the resolved destination. A piggyback carrier may be
a human message: the report metadata describes the embedded report context, **not**
the human's original text or authorship. Consumers must retain that distinction.
Reports and their outputs remain durable even when text is coalesced for delivery.
Queue startup and attention producers assign their intents explicitly; pause and
queue continuation producers identify workflow follow-up without inspecting text.

## Delivery evidence for later slices

Metadata never asserts Sent, Processed, Recorded or a delivery time.

- **Sent** is outgoing daemon acceptance of that exact send. Successful durable
  reservation/acceptance can support it; a tool command string, optimistic row,
  model response, timeout or uncertain transport result cannot. Failed/uncertain
  attempts must not claim Sent. Do not show recipient processing on outgoing rows.
- **Queued** means retained incoming input has not yet been proven included in
  agent input. Preserve its actual recorded enqueue time.
- **Processed** means recorded inclusion in receiving agent input. It does not
  mean understanding, obedience, response completion or task/PR completion. Use
  the exact source's durable provider admission/steer acceptance or verified native
  prompt receipt, resolving source-to-carrier links for batches. A general turn
  start, report outbox acknowledgement or callback completion is not a universal
  per-message processing timestamp. Uncertain acceptance stays unconfirmed.
- **Recorded** applies to passive progress. Its activity creation time is a
  recording fact; no model input, turn or wake exists, so Processed is inapplicable.

Existing request/callback times, turn requested/start/completion facts, steer
receipts, native acceptance and report outbox facts remain separate. Display queue
and processing times together only when each is recorded with valid provenance.
Never substitute current time, a report's creation time or an unrelated turn time.

## Absent data and handoff

Legacy rows stay empty: there is no history rewrite or timestamp/name backfill.
Missing/invalid metadata has no structured classification. Unknown future version,
source and intent strings remain readable; consumers must fall back to original
text and may not assume they understand a newer contract. New authored inputs
reject unsupported intents. Raw persisted JSON remains available for future code.

Messaging 2/6 now records outgoing facts using the existing activity machinery;
see [outgoing communication facts](outgoing-messages.md). Messaging 3/6 adds the [conversation read projection](message-presentation.md).
The compact Chat presentation remains for later slices. A spawn captures its recipient snapshot atomically when its target is bound. Legacy reports have no creation-time name snapshot. Caller-generated
reply associations beyond existing work callbacks are not added in this slice.

## Specialized content (Messaging 5/6)

Optional producer-owned v1 fields live in the existing metadata JSON; no migration,
backfill or history rewrite is needed:

- `result`: bounded response `text` and `diagnostic`, registered `artifacts` with
  exact hrefs, and `children` with their existing request IDs and outcomes. The
  callback producer copies these from the same work record used for the envelope.
- `workflow`: saved task `title`, emission `state` (`start_requested`, `started`,
  `followup`, `queue_state`) and the producer's actionable `reason`. Confirmed
  startup comes only from the existing daemon startup notice. Follow-up text
  excludes launch/retry instructions; the complete original envelope remains.
- `pause`: protocol `id`, `state`, `checkpoint`, `reason` and optional
  `continuation`, captured at emission. `resuming` is a resume request. The
  separate `resumed` activity remains the protocol confirmation.

Public writable purpose remains only intent/summary. New context does not grant
callers provenance, change idempotency, request fingerprints, notification policy,
queue priority or pause/release gates. Joined requests use a deterministic bounded
excerpt of their authored synthesis instruction as the summary; no model is called.
