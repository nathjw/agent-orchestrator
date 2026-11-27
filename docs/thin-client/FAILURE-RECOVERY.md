# Bounded failure recovery

Application failures must not turn project orchestration into application debugging.
The daemon owns automatic recovery; task leads and supervising orchestrators keep
working on the assigned project task and never diagnose an incidental Orchestrator,
reviewer, harness or transport failure. An explicitly assigned application repair
remains an ordinary human-authorized task.

## Retry and escalation

- Automatic review retains its existing three-failed-attempt limit per current PR
  head and selected reviewer. A transient launch/process failure may recover inside
  that budget. Cancelled reviews remain cancelled; cancellation is not retry consent.
- Queue runtime-operation failures use a persisted per-item counter with three
  attempts, separated by 30 and 60 seconds. Coalesced events and daemon replacement
  cannot bypass the delay or reset the counter. Successful recovery clears it.
  PrepareShutdown/Recover and same-lead Resume preserve the failed operation's
  count, diagnostic and retry clock. Restoring a controller does not acknowledge
  a successful workflow retry or start a fresh backoff period.
  Revision conflicts, cancellation, and uncertain controller probes retain their
  existing conservative handling.
  Stop/cancel cleanup uses the same delayed, three-attempt budget, including a
  stopped queue. Exhaustion retains stopping/cancellation ownership and emits a
  human notice; it never claims cleanup completed or wakes an agent to diagnose.
  Explicit Retry rearms cleanup without restarting a cancelled assignment.
  Rearming cleanup preserves any earlier manual reason through successful Stop
  and queue Start. It cannot acknowledge an uncertain receipt or a failed review;
  an error caused solely by cleanup exhaustion can clear after cleanup recovers.
- Reserving attention input is a local wait until its receipt proves acceptance.
  Initial reservation and pending/dispatching waits leave the item's state and
  retry budget unchanged while other lanes reconcile and claim eligible work.
  Finished failed/uncertain attention, retry and direct resume inputs are observed
  from their queue-owned receipts after leaving coordination's outstanding-work
  list. They fence the item and
  emit one human notice before late lead progress/readiness can clear attention.
  Retired receipts cannot wake an agent or re-block explicit human recovery;
  uncertain outcomes remain recorded and their prompts are never replayed.
  Uncertain owned input requires cancellation and human verification rather than Retry.
- A failed startup request retains its validated root target before the manual
  fence is saved, including when coordination finishes before queue bookkeeping.
  Human Retry keeps that existing lead rather than requiring a replacement.
- A failed or uncertain accepted coordination request is never replayed as a fresh
  task prompt: its side effects may already have happened. Its completion callback
  is retired after escalation and the owning queue item requires manual intervention.
  A `delivery_unknown` outcome remains fenced by Resume/settlement: retiring its
  callback does not make queue Retry sufficient or authorize replay. Uncertain
  delivery requires cancellation and human verification of possible side effects.
- Exhausted/cancelled automatic reviews take priority over ordinary CI/review
  follow-up. The queue records a blocked phase with a manual-intervention reason,
  retains its lane and lead, and saves a deduplicated human inbox notification.
  It sends no attention prompt to the orchestrator and rejects corrective lead
  messages while blocked. Already queued queue-owned callbacks are held too.
- The block survives daemon replacement and queue Stop/Start. A late readiness
  observation cannot silently complete the item. A person must repair the cause
  and explicitly retry it, or cancel it. An exhausted review may also need an
  explicit human review rerun; queue Retry does not erase review history/budgets.

Normal code findings, CI failures and missing publication steps retain their
existing task follow-up. Generated worker/orchestrator context and failed-work
callbacks explicitly forbid application-diagnosis delegation or manual review
retry loops.

## Boundaries and maintenance

`work_queue_failed` uses the existing authenticated notification API, host-scoped
inbox and project work-queue navigation. It adds no listener, desktop process
execution, model request, credential access or permission downgrade. The additive
migration preserves notification history and dismissed source-key tombstones,
and stores runtime retry counts in `work_queue_items`.

Upstream merge seams: queue scheduler/runtime/supervision, coordination callback
gating, worker/orchestrator prompt assembly, notification enum/enrichment/target,
and thin inbox attention styling. Regenerate SQL/API artifacts from their sources.
Retain the upstream source and the `ao_local` security profile.
