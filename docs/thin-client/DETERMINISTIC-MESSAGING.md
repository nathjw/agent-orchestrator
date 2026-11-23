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

Spawn starts the target with the selected harness/settings and then delivers
the requested prompt through the tracked delivery path. Opting in with an empty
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
projection. Unsupported Terminal adapters fail before opting into a guarantee
they cannot satisfy; opt-out still permits their ordinary behavior.

Terminal adapters must carry the request marker through their actual admission
and completion boundaries. OpenCode and DSH are the real local-model acceptance
targets. Existing running Terminal processes with old hooks may need an explicit
relaunch; do not restart user work to enable the feature.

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
- Opt out for acknowledgements/status messages that need no response, avoiding
  conversational notification loops.
- Respect locks, archives and human approval boundaries.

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
