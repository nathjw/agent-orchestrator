# Cooperative task pauses

Implementation plan:

1. Persist a correlated pause request with its checkpoint, reason, acknowledgement
   and explicit release. Require the requesting session for resume/cancel and the
   target lead for acknowledgement. Reject stale IDs and conflicting retries.
2. Deliver the checkpoint instruction through Chat steering, wait for both the
   acknowledgement and an ended turn, and notify the requester once. Hold
   automated input until release; retain ordinary human Stop and input controls.
3. Add thin CLI commands and compact Chat lifecycle notices with details on
   demand. Document the agent protocol and cover lifecycle, recovery, duplicate
   delivery, authorization and queued-input boundaries.

This is a cooperative checkpoint, not controller termination, queue Stop, task
completion or a resource scheduler. The same lead retains its context and PRs.
The host owns all records, input delivery and state transitions; the thin desktop
only displays authenticated conversation metadata.

## Protocol

| Fact | Meaning |
| --- | --- |
| Requested | The requester recorded a checkpoint and reason; delivery or an ended turn alone does not acknowledge it. |
| Acknowledged | The named lead explicitly acknowledged from its active Chat turn. Automated input is held while that turn finishes. |
| Paused | The acknowledged turn ended and no lead turn is running. One correlated readiness notice goes to the requester. |
| Resuming | The original requester released this pause ID. Only the matching resume input may cross the automated-input hold. |
| Resumed | Provider acceptance/start evidence for the resume is durable; retained automated follow-ups can proceed in the ordinary queue. A queue claim's optimistic running state is insufficient. |
| Cancelled | The requester withdrew this particular request. Its hold is released and a correlated withdrawal is delivered. |

Use the [agent CLI protocol](../../backend/internal/skillassets/using-ao/commands/work.md#cooperative-checkpoint-pauses).
The original requester releases or cancels the request; only its named lead can
acknowledge it. One lead can have one active pause. Request IDs are durable and
exact retries are idempotent; conflicting reuse and stale actions fail explicitly.

The host saves the request before steering, then uses the existing correlated
work outbox for each instruction and readiness notice. Successful protocol turns
do not cause completion-message ping-pong. The ordinary completion callback for
the acknowledged turn is replaced by the pause notice only when the work caller
is also the pause requester. Other callers retain their completion notifications.
Failed or uncertain
request/resume delivery produces one ordinary failure receipt, committed with
the failed work outcome. `pause get` exposes the exact delivery phase and error.
No failed or interrupted unacknowledged turn can establish a cooperative pause.
Readiness notification ownership stays with the requester while its visible
sender is the lead, so task Stop cannot capture the shared orchestrator through
this protocol. Queue completion waits for the final transition's publication.
Errors from one pause are collected without stopping later pauses or the ordinary
coordination sweep. A conflicting delivery ID remains visible as an error while
unrelated dispatch, turn observation and completion notifications keep advancing.

Pause acknowledgement serializes with Chat dispatch. Queue preview and claim
filter held automation using the same durable pause facts, so restart/drain and
mid-turn steering cannot silently resume the lead. Human input, including trusted
user-authored document feedback and browser annotations relayed as automation,
and Stop remain
available. An explicit pause also suppresses queue attention nudges, completion
and automatic merge readiness; it adds no resource policy or scheduler. Queue
Stop/cancel, locks, archive and unavailable controllers remain authoritative.

## Desktop and compatibility

The existing authenticated host connection carries the new `work-pauses` app
routes. No listener, preload privilege, local process execution, Cloud account,
telemetry emission or desktop permission is introduced. Command classification
is maintained only for the retained upstream CLI registry.

Chat displays checkpoint, reason, lifecycle state and lead identity in a compact
notice. Exact IDs and executable guidance stay under **Pause details**. The
original provider input stays intact for context/timeline inspection. Pauses
survive daemon restart; compact notices survive the thin client's work folds.
Older clients can show the original protocol input as ordinary automation.

This first version requires Chat participants and uses the target harness's
existing live-steering support. Terminal requests are rejected explicitly;
unsupported steering is reported instead of being silently queued. It neither
forcibly interrupts the provider at a guessed checkpoint nor infers a pause from
prose. New host/CLI code is required to invoke the protocol.

Native visual verification uses isolated Electron builds and disposable,
authenticated HTTP fixtures. The same nine views are captured against base
and changed renderers, including both sender receipts and recipient messages.
Actual host transitions and dispatch boundaries are covered separately by
SQLite-backed service/controller tests.

A resume that definitively failed before acceptance can be withdrawn with `pause cancel`. Pending, uncertain or already-started resume delivery cannot be withdrawn through this protocol; inspect its exact receipt and use ordinary task controls.
