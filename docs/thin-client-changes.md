# Thin-client change ledger

## Per-message delivery projection

Messaging 3/6 adds optional presentation facts to existing conversation pages.
The daemon projects captured identities, intent, bounded report context and
delivery evidence without per-card requests or read-side effects. Source enqueue
times use immutable source message creation, surviving queue reorder, and remain
separate from accepted input times; outgoing Sent and passive
Recorded use their own durable facts. Missing and uncertain evidence stays
unknown/unconfirmed. Deferred local starts are not input receipts.

Human report carriers retain their own text, including after promotion to a
steer; legacy report sources without metadata remain unavailable. Immutable
provider receipts invalidate message revisions whether drained followers link
before or after acceptance. A failed link transaction preserves the carrier
receipt without claiming follower processing. SQLite owns change notifications.

The additive contract preserves old clients/hosts and existing Chat cards. No
listener, desktop execution, polling, provider call or agent wake is introduced
by reads. Host-scoped identity/artifact references and existing security gates
remain unchanged. See [message presentation](message-presentation.md) for exact
timestamp provenance and unavailable-data rules.

## Agent planning draft management

The daemon now exposes scoped draft read/edit/delete operations. Agents can
refine authorized project drafts without broadening human queue edit APIs or
changing execution settings. Trusted transport identity, live actor/project
gates and transactional revision/draft checks protect human promotion and
admission. Original creation attribution survives; a separate mutation audit
records edit/delete actor and time even after item deletion. A deletion trigger
retires every work item ID, including human deletion before any agent mutation
and deletion after promotion. Creation rejects retired IDs across projects, so
new proposals cannot collide with history or inherit old revision-based calls.

The existing SQLite item triggers emit normal work-queue change events. The
thin client continues refreshing through its current host-qualified event path;
no new polling, agent wakeups, client execution or daemon lifecycle control is
introduced. Attachment pruning stays within the affected item's namespace.
Primary/secondary listener authentication, Origin/CSP and sandbox rules are
unchanged. The new routes require scoped transport identity, not caller headers.

## Reliable outgoing communication facts

Messaging 2/6 adds daemon-owned `message.outgoing` conversation activities for
structured sends, steers, passive progress, reports, initial requests and queue
follow-ups. Source transactions preserve one logical event through acceptance
and recovery. Native activity/command success cannot manufacture Sent; exact
receipts settle the existing event. Requeueing and TUI rollback preserve uncertain
native attempts and launch evidence, preventing duplicate dispatch. Proven
pre-write failures remain retryable, and unkeyed agent API steers receive durable
attempt handles independent of notification subscriptions. Native replay facts
also gate dispatch after a move to Chat; envelope-like authored content retains
the reserved outer delivery key. Native writes validate the reserved launch under
input admission, so a concurrent relaunch causes a safe retry instead of a receipt
that cannot match its outgoing record. Missing optional recipient metadata skips
message/steer/transition outgoing projections without aborting delivery or
advancing the sender timeline. An unresolved attempt belonging to a replaced
native runtime remains retained and unconfirmed. A shared SQLite eligibility view
excludes that exact attempt from delivery scheduling and pending-work gates,
preventing repeated readiness waits or terminal input drains while later input
progresses. Same-runtime uncertainty still preserves queue order. Sender
conversation and owning-host scope remain intact, while daemon-generated callbacks
retain their own provenance.
Agent-attributed opening task prompts retain their existing failed-turn retry
and consented usage-limit auto-resume behavior while structured metadata records
the actual sender; recovery preserves the original outgoing acceptance event.

The [outgoing source contract](outgoing-messages.md) defines IDs, evidence and
intentional exclusions for the next projection/UI slices. No renderer, transport,
listener, model call, native-history rewrite or desktop capability is added.

## Specialized internal message intent rows

Messaging 5/6 moves reports, requested-response outcomes, mixed-success joins,
queue workflow notices and cooperative pause notices onto the shared compact row.
Urgent questions, blockers, child failures and artifact actions remain visible
outside Details and Worked for. Human report carriers retain human authorship;
retained source reports have no invented processing receipts. Producer metadata
adds optional result/workflow/pause context to existing JSON, with regenerated API
contracts. Original envelopes and conservative legacy readers remain available.

Delivery, earlier requested-response outcome, report claims and authoritative task
lifecycle stay independent. Task-start and resume requests do not claim confirmed
startup/release. Passive progress and passive pause activities are Recorded.
No execution protocol, listener, remote capability, polling, model call, queue
priority, notification policy or security boundary changes. Locale keys, theme
styles, keyboard Details and owning-host navigation use existing shared facilities.

Missing bounded report projections now retain a visibly labelled original-notice
fallback, including the blocker/question, rather than displaying an empty response.
The fallback stays readable outside Details; this does not change delivery facts
or the daemon's report read bounds.

## Integrated message history verification

Messaging 6/6 retires stale queued source turns during page merge after exact
carrier/promotion facts arrive, keeps turnless outgoing/passive notices between
surrounding turn output, and includes unresolved delivery facts in existing remote
tail refreshes. When the daemon's row/byte budget omits an unresolved source,
only its cached history window is reconciled through bounded reads; truncated
windows continue over the remaining mutable range. A branch change aborts that
reconciliation, and settled rows remain cached. Active-tail notices stay above
queued input even before later assistant output arrives. It rejects foreign
conversation/branch pages without changing
provider input or inventing receipt times. New integration regressions and the
production Electron history fixture cover ordering, deduplication, reload and
host collisions. See [coverage and repeatable checks](message-history-verification.md)
for state/provider limits and the merge seams. No new capability or polling is added.
