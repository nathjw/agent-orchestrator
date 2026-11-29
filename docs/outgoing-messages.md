# Outgoing communication facts

Messaging 2/6 records outgoing communication as existing `conversation_activities`
rows: `kind = ao_action`, `detail.action = message.outgoing`, detail `version = 1`.
The canonical outgoing source kind for the next read projection is
`conversation_activity`; its source ID is the activity's `id` (also its
`providerItemId`). Read it in its owning conversation and daemon host. No command
parsing, extra transport, message polling or provider work is involved.

The activity stays in the sender conversation selected at source creation, using
the same project-narrative preference as `ConversationForSession`. Acceptance
updates that row's detail/revision, preserving its sequence, creation time and
branch. No row is manufactured when no sender conversation exists. Historical
sources are not backfilled on migration or on later updates.

## Source identity mapping

| Producer | Activity ID after `ao-outgoing:` | Detail `sourceKind` / original source |
| --- | --- | --- |
| Tracked send, steer, spawn, join or queue follow-up | `work:<requestId>` | `coordination_work`; `requestId` |
| Direct Chat, idle steer fallback, active steer, transition-held input, native send | `delivery:<recipient-ID-length>:<recipientId>:<deliveryId>` | `conversation_message`, `steer_delivery`, `transition_message`, or `native_send` |
| Passive progress | `progress:<recipientActivityId>` | `progress_activity`; original progress activity |
| Worker report | `report:<reportId>` | `worker_report`; `reportId` and `outputsSource` |

For Chat, `deliveryId` is the client message ID, falling back to the message ID.
A steer uses its client message ID. An agent-authored API steer without one gets
a fresh daemon `steer:<id>` handle before dispatch and uses the same reservation
and acceptance path; separate unkeyed calls remain distinct attempts. Native sends
use the existing session-send handle. Transition replay retains its client message
ID across mode changes.
Agent-created initial Chat prompts use `spawn:<accepted-child-sessionId>`.
They retain the opening task prompt's legacy `human` origin so failed-turn retry
and consented usage-limit auto-resume remain available. Their structured metadata
and sender fields record the actual agent author; consumers must use that
provenance rather than infer authorship from the legacy origin alone. Recovery
does not create another outgoing send or change the original acceptance evidence.
Tracked deliveries use only the work activity, never a duplicate Chat/steer row.
Different recipients and repeated intentional sends remain distinct.

`sourceId` in detail identifies the logical source key; source-specific fields
(`conversationId`, `messageId`, `clientMessageId`, `requestId`, `reportId`,
`transitionId`, `outboxId`) identify the underlying records. The source kind may
change when a pending transition is accepted by Chat; the activity ID does not.
Native attempts also retain `runtimeLaunchId`, fencing acceptance to that launch.
The reserved launch and TUI mode are revalidated under the guard’s input lease
before native I/O. A changed runtime refuses the write as a retryable pre-write
failure; retry reserves the current launch without weakening receipt matching.
For authored native content, including text that resembles an AO envelope, the
dispatched outer envelope carries the reserved delivery ID. Trusted wrapping added
by semantic sends retains its own known correlation key.

## Detail and evidence

`messageMetadata` preserves the [v1 producer contract](message-metadata.md):
sender, emitter, accepted recipient identity, purpose, authored summary and
correlations. A spawn fills its recipient only when the existing work record is
bound to the actual child. `text` retains original content, including whitespace;
no generated summary replaces it. `content` retains Chat attachment content or
the full steer request. Reports retain their full text and reference their
ordered durable outputs with `outputsSource`; `carrierId` preserves batching.
The work request's payload remains the original spawn/request envelope.

| `state` | Evidence and time |
| --- | --- |
| `pending` | Durable coordination, transition outbox, or report intake; no `acceptedAt`. |
| `sent` | Exact Chat queue acceptance, accepted steer receipt, tracked-work acceptance, native exact-message receipt, or report delivery acknowledgement. `acceptedAt` is that source's recorded boundary. |
| `unconfirmed` | Reserved steer/native I/O or uncertain tracked delivery. Never Sent, even if a command returned success. |
| `failed` | Rejected steer, work that failed before acceptance, or a definite native rejection. Bounded `diagnostic` explains the attempt. |
| `recorded` | Passive progress activity; `recordedAt` is its original creation time. No provider input or processing is implied. |

Source-backed timestamps retain their SQLite representation in opaque activity
JSON; normalize with the store's timestamp rules in the later read projection.
Native acceptance uses RFC3339Nano. Missing times remain null/absent. Activity
creation/update times are timeline facts, not substitutes for acceptance.
`deliveryMode` identifies queue, steer, passive, report, transition or native;
tracked work retains its requested operation (`send`, `steer`, `spawn`). The
saved tracked request's notification policy is independent of callback state.

An outgoing row never claims recipient processing, understanding or task
completion. A later turn failure cannot revoke confirmed send acceptance. Report
acknowledgement confirms the report's delivery boundary, not model processing.
Native pane/activity success without an exact receipt remains unconfirmed.
Untracked native initial prompts have no exact initial-prompt receipt and remain
unconfirmed; runtime creation alone does not make them Sent.

## Atomicity, recovery and intentional exclusions

SQLite source triggers insert/update activities in the source transaction;
existing activity triggers emit CDC once. There is no second durable ledger or
manual change-log emission. Native sends reserve an activity before provider I/O;
exact acceptance settles it inside the fenced session observation transaction.
Accepted retries return the existing result. An unresolved reserved native
identity cannot redispatch. Existing native facts are checked before dispatching
to Chat after an interface change: unconfirmed attempts stay blocked, and confirmed
attempts acknowledge the outbox without another Chat message or turn. Payload and
sender conflicts remain errors. When the stored unconfirmed attempt belongs to a
known launch that differs from the current runtime, transition draining retains
the source row unacknowledged and its activity unconfirmed. A shared SQLite view
excludes the exact retired attempt from active delivery scheduling and pending-work
gates, so later retained input proceeds under the usual readiness and admission
gates. A retired attempt alone causes no error retry, readiness wait or terminal
input drain. The exclusion survives daemon restart through the existing attempt
and session launch facts; it adds no delivery timestamp or new acceptance claim.
Payload/caller/purpose conflicts, human input, tracked/daemon producers and missing
launch evidence are not excluded. A matching late receipt that records acceptance
returns the source to the acknowledgement path without another send.
Same-runtime uncertainty and fresh write failures still stop the drain. Requeueing through another interface transition preserves
the attempted state, diagnostic and original runtime launch; rollback to TUI does
not reset an uncertain attempt to pending. Only still-pending intake can update
its transition/outbox association. A definite pre-acceptance rejection can retry safely.
Session/protocol reads and guard failures proven to precede native I/O record a
retryable failed attempt. Once the guard attempts a write, an error remains
unconfirmed unless an exact acceptance receipt has already settled it.

Daemon-generated callbacks retain `work-wake:<requestId>`, `replyTo`, subject and
requested-turn outcome on their recipient records. Their original work activity
retains the request correlation; there is no fictional model-authored counterpart.
Daemon workflow requests with a real caller conversation retain daemon emitter
provenance. Queue startup's synthetic self-caller has no outgoing counterpart.
Reports retain individual worker outgoing rows even when a daemon carrier batches
them or piggybacks on human input; the human message is not an agent send.

Human feedback, provider/native history, shell/help/inspection commands, quoted
commands, metadata-free legacy rows and unsupported metadata versions create no
outgoing rows. Direct-message, steer and transition sources missing a recipient
session ID retain their source records, but skip the outgoing projection. Missing
optional recipient metadata cannot make these projections abort the source
transaction or advance the sender timeline; other lookup/admission errors still
propagate normally.
Requests rejected before a durable source or native attempt can be
reserved retain their API error without inventing a sent event. This slice does
not rewrite history or implement the unified read projection or Chat renderer.
