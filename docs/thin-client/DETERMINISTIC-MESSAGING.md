# Deterministic agent completion messages

User-authorized goal, 2026-11-23. The completion unit is the requested prompt or
turn, as confirmed by the user. Finishing a turn does not mean a task, review or
PR is complete. Existing main-agent and automated reviewer behavior stays intact.

## Caller contract

Agent-initiated `ao spawn`, `ao task-agent create` and `ao send` must specify
`--notify on-completion` or `--notify none`. Omission fails before starting or
messaging anything. The private daemon validates the corresponding attributed
API requests too. Human desktop starts and internal lifecycle messages do not
acquire subscriptions implicitly. Ordinary upstream builds keep their existing
omitted-policy behavior.

The caller is the explicit AO session identity, including an orchestrator,
worker or task-agent tab. A notification targets that exact caller; replacing
an orchestrator does not redirect private context to a different session.

Every opted-in operation has a stable request ID, returned by the command and
accepted explicitly for safe retries. Repeating the same ID and payload returns
the same work; reusing an ID for different work fails. The choice is per request,
not a sticky subscription to everything an agent does afterwards.

Chat spawn starts the target empty with the selected harness/settings, then
delivers the prompt through the tracked Chat path. Terminal spawn binds the
reserved request to its session and runtime launch before Runtime.Create and
passes a marked opening prompt through native launch argv. Real OpenCode 2
experiments showed that plugin setup precedes the TUI input widget: typing the
first prompt after its early handshake can lose the input. The native launch
option avoids that race. Its hooks can accept and finish the request before
Spawn returns, without a second typed prompt. A durable dispatch timestamp
bounds startup receipt recovery independently of fairness-sweep timestamps. Opting in with an empty
prompt is refused: an empty tab has no requested turn to finish. Ordinary empty
creation remains available with `--notify none`.

For plain send, the target's queued message becomes its own correlated turn.
For steer, completion refers to the turn that accepted the steering, or the new
turn created when idle. Receipt recovery never starts a second turn.

## Durable execution and delivery

Use an additive work-request service and SQLite table. Persist caller, request
identity, normalized payload, target, turn/native delivery identity and outcome
before dispatch. Reserve spawn idempotency before creating a session. Never
depend on an in-memory callback or register a watcher after work has started.

Chat completion follows the exact durable turn record associated with the
request's message ID. Terminal completion requires a launch-fenced native prompt
acceptance and matching stop/failure/interrupt boundary. Opening an idle TUI,
screen scraping, a quiet interval, or a failed runtime probe is not completion.
Native coordination observations land atomically with the accepted lifecycle
projection. A delayed spooled receipt can settle its exact request while
preserving a newer human prompt/activity projection. Recovered Chat history
that proves a turn ended without its outcome produces an explicitly uncertain
receipt; it must never be reported as successful completion. Unsupported Terminal adapters fail before opting into a guarantee
they cannot satisfy; opt-out still permits their ordinary behavior.

Terminal adapters must carry the request marker through their actual admission
and completion boundaries. OpenCode and DSH are the real local-model acceptance
targets. Existing running Terminal processes with old hooks may need an explicit
relaunch; do not restart user work to enable the feature.

Protocol-capable native hooks must spool relevant admission/completion receipts
under the AO data directory before sending them, then remove them only after
daemon acknowledgement. Recover that bounded, launch-fenced spool before
reconciling ambiguous dispatches after restart. Best-effort activity reporting
alone cannot provide this guarantee. DSH's Terminal bridge must also frame a
multi-line AO coordination envelope as one prompt rather than submitting each
line as separate work. DSH uses a bounded base64 transport frame, decoded before
admission/model input, so even an embedded envelope closing tag cannot split
one request into multiple prompts.

The daemon emits a bounded factual receipt for completed, failed, interrupted,
cancelled or uncertain delivery. It includes request/session/turn identity,
outcome and an available final-response excerpt or history command. No LLM is
used to generate the receipt. Pausing for approval does not finish the turn or
grant the caller permission to approve it.

Completion and its pending wakeup are durable together. Delivery uses a stable
idempotency key and the existing semantic messaging path: Chat queues behind
active work and wakes a hibernated controller; Terminal waits for safe input and
preserves an unsent human draft. It never interrupts to force receipt delivery.
Locks, archives, explicit stopped controllers and pending approvals remain
execution fences. Keep the receipt pending and inspectable rather than unlock,
restore, resume or answer a decision automatically.

On daemon restart, reconcile persisted requests with actual session/turn/native
facts. Retry operations that have an idempotent acceptance boundary. Never
silently replay an uncertain Terminal write. Preserve an explicit uncertain
outcome requiring inspection when native acceptance cannot be established.
Transport retries do not create a second logical notification. Notification
delivery does not subscribe to its recipient's next turn, preventing automatic
notification loops.

Provide explicit request inspection through the CLI/API. A daemon recovery
sweep over outstanding durable work is allowed; LLM-authored sleep-and-poll
scripts are unnecessary. Durable request/outcome IDs leave room for future
deterministic workflows without introducing a workflow DSL now.

## Instructions supplied to agents

Add one concise standing-instruction section for orchestrators, workers and
task agents, plus the installed using-ao command guide:

- Choose notification behavior explicitly on every delegation or send.
- Use completion notifications when another agent's response is needed.
- After dispatch, continue independent work or end the turn and wait to be
  messaged. Never hold a tool open with sleep, a polling loop or a background
  waiter just to detect another AO agent's completion.
- Treat completion as a turn outcome; inspect the response before deciding that
  the wider task is done. Use stable request IDs when recovering delivery.
- Avoid routine acknowledgements/start/completion pings. Normal send still wakes
  the recipient with `--notify none`. Use `--progress --notify none` for useful
  human-visible notices that should not become model input.
- Respect locks, archives and human approval boundaries.

## Explicit synthesis joins and quiet progress

Refinement `4e22b84d8fc5` adds `ao work join`, `ao work result` and
`ao send --progress`; see [MESSAGING-EVAL.md](MESSAGING-EVAL.md) for the verified
commands, end-to-end evaluation and merge seams.

A saved join reserves 1–16 child request IDs before dispatch, consumes those
individual callbacks, then runs exactly one synthesis turn on its Chat lead.
Its original caller receives that turn's result and artifact references through
the ordinary durable callback path. This explicitly declared stage removes the
need for the joined lead to remember a final `ao report --done`. It does not
change ordinary turn-completion semantics or assert that a wider task succeeded.
Missing members remain inspectable; failed members stay failures. Stops, locks,
archives and approvals remain fences. Replays reuse the persisted synthesis
frame and delivery identity rather than regenerating a different message.

Quiet progress is a turnless system activity on a Chat recipient, not an agent
message. It does not invoke the provider, wake/resume a controller or generate an
acknowledgement. Terminal recipients are refused. Request result reads and
callback-state inspection use existing durable facts; no status polling or LLM
inference is introduced. Older same-worker waiting checkpoints are omitted from
a delivery batch containing a later final report, while durable history and all
claimed-record acknowledgements are preserved.

## Implementation and validation sequence

1. Commit this plan before implementation; update ACTIVE-WORK.md.
2. Add domain/storage request identity, outcomes and durable wakeup state with a
   new generated migration and sqlc queries. Test retry identity, atomic state
   transitions and restart reconciliation.
3. Add the small coordination service, typed API and daemon wiring. Reuse
   session lifecycle and semantic delivery rather than moving daemon logic into
   the desktop. Regenerate OpenAPI and frontend schema together.
4. Add explicit CLI policy/receipt handling and narrow native boundary hooks.
   Keep normal upstream defaults outside the private profile. Update standing
   instructions and command docs.
5. Exercise completion/failure, queued work, concurrent requests, fast finish,
   duplicate/uncertain requests, daemon restart, caller busy/hibernated and
   lock/archive/approval boundaries. Run affected full ordinary suites and
   focused private/race checks, typecheck and generated-contract checks.
6. Test real OpenCode and DSH against local DeepSeek in disposable ASB sessions,
   including caller wakeup without a child-authored `ao send`. Build the private
   daemon, back up live data and deploy only when no user work is active.
7. Record implementing commits, exact evidence and limitations in CHANGES.md,
   VALIDATION.md and DAEMON.md. Preserve upstream source and merge seams.


## Implementation map

- `backend/internal/service/coordination`: durable work reconciliation and factual
  callbacks; no provider inference or desktop logic. Spawn/turn/outcome state
  lives in SQLite, not an in-memory subscription.
- `backend/internal/httpd/controllers/coordination*` and the generated API:
  submit/inspect/list work under the existing app API listeners. Request bodies
  reject unknown fields and are capped; payload hashes/native launch internals
  stay out of responses. Caller identity is cooperative attribution, not a new
  authentication boundary.
- `backend/internal/cli/work.go`, send/spawn/task-agent integration: explicit
  per-command policy, stable request handles, safe inspection and exact retries.
  Untracked steering recovery remains read-only and uses its original route.
- `backend/internal/daemon/coordination.go`: narrow adapters over the existing
  session semantic messenger and Chat steer-or-send boundary. No new listener.
- `backend/internal/nativeevents`: 0700 spool / 0600 bounded files beneath the AO
  data directory, atomically published after fsync, serialized across consumers
  by an OS lock. Receipt paths reject symlinks/nonregular files and retain original
  timestamps and launch identities. Recovery runs before uncertain work sweeps.
- `backend/internal/lifecycle/manager.go` and SQLite store: native acceptance,
  outcome and activity revision land together. Work admission receipts remain
  available after the ordinary short accepted-delivery ring rolls over.
- `backend/internal/session_manager`: tracked native startup binds before launch;
  normal upstream startup stays unchanged. DSH input encoding is enabled only
  after the live process acknowledges its version. Private standing instructions
  cover every agent role; the embedded using-ao guide documents commands and
  prohibits LLM-authored completion polling.
- OpenCode 2 managed plugin: inbox.delivered is admission, execution outcomes are
  authoritative, child-session boundaries are excluded, and status/idle cannot
  erase an admitted prompt's identity. A launch-only handshake invents no native
  conversation ID or completed turn. DSH reports success/failure/interruption
  separately and carries the original marker through the whole RPC turn.

Terminal qualification is intentionally capability-based. OpenCode 2 and DSH
are the local-model acceptance targets. Other harnesses can use their supported
Chat interface or explicit opt-out until equivalent native boundaries are proven.
Old running Terminal processes are not restarted automatically. No thin renderer
feature, Cloud service, telemetry sender or local desktop execution is added.

## Native input scope

Tracked deliveries reuse the terminal's input fence and existing composer guard.
For a harness without a surface inspector, newer desktop keyboard input than
its last confirmed human prompt parks the tracked message conservatively. A
later idle/tool event is not proof the draft was submitted. Submitting it, or an
explicit terminal relaunch, clears that uncertainty. Clearing a draft without
submitting may leave the callback pending in this first cut. Inspect wakeState
and wakeError rather than forcing Enter or answering an approval prompt.

This extra input bookkeeping is scoped to the running daemon and AO's desktop
terminal path. Direct writes outside the terminal mux, or an unsent native draft
across daemon restart, are not claimed as fully protected by that bookkeeping.
Native receipt correlation and no-replay guarantees remain separate from editor
inspection; do not remove existing surface inspectors when merging upstream.
Chat callbacks append a queued message without editing the human chat composer.
