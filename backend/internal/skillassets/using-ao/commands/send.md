# ao send

Normal send wakes the receiving model even with `--notify none`; that flag only
disables a completion callback to the sender. Do not send routine starting,
acknowledgement or completion pings. For an optional human-visible update use
`ao send --session ID --progress --message 'Useful progress' --notify none`.
It records a notice in the recipient's Chat timeline without model input, a new
turn, controller resume, or automatic response. Terminal targets and combinations
with steering, recovery or completion-request flags are rejected.

Send a message to a running agent session without killing and respawning it.

Plain `ao send` delivers a separate message. If a Chat session is busy with a
running turn, the message is queued and delivered as its own turn after the
current turn ends; it does not reach the running turn. To correct or redirect
an agent mid-turn, use `--steer`.

Choose based on when the information matters:

| Situation | Delivery | Effect |
|---|---|---|
| Typo in a brief, wrong branch/file, changed requirement for ongoing work | `--steer` | Adds guidance to the active Chat turn, or starts a turn when idle |
| Independent review, next step after the current job, non-urgent report | Plain send | Runs separately after the active Chat turn ends |

Do not queue a correction the worker needs now: it may finish the entire job
before reading it. Steering cannot undo work already performed and does not
confirm the recipient acted on it. If the harness rejects steering, explain the
limitation; do not silently queue a time-sensitive correction or kill/restart
the agent. `--notify` selects completion wakeups independently of delivery mode.

## Syntax

```
ao send [flags]
```

## Completion notification choice

Inside an AO session on the private local daemon, explicitly choose
`--notify on-completion` or `--notify none`. Omission fails before new work.
Opt in when a response is needed: the daemon messages the caller when this
requested turn ends, including failure/interruption. It does not wait for the
whole task or PR. Opt out for acknowledgements or information needing no reply.
Use `--request-id ID` for an exact retry of opted-in work; inspect it with
`ao work get ID` before retrying any transport failure. See [work.md](work.md).
Never run a sleep/poll loop or background waiter for another AO agent.

## Flags

| Flag | Meaning | Default / Required |
|---|---|---|
| `--notify on-completion\|none` | Daemon completion wakeup or explicit opt-out | Required for private agent-originated work |
| `--request-id string` | Stable tracked-work ID; reuse only for an exact retry | Generated with on-completion |
| `--message string` | Message body | Required unless `--recover-only` |
| `--session string` | Session id | Required |
| `--steer` | Add guidance to the active Chat turn, or start a normal turn when idle | Optional |
| `--client-message-id string` | Stable delivery handle for steering and safe retries | Generated automatically with `--steer` |
| `--recover-only` | Recover the outcome for an existing delivery handle without resending | Requires `--steer` and `--client-message-id` |

## Steering and recovery

`--steer` uses one atomic daemon operation. If the session has an active Chat
turn, the message is added to that turn. If the session is idle, the message
starts a normal Chat turn. The state cannot change between those decisions and
leave the message queued as a separate correction.

Every steering request has a client message id. Supply one explicitly when a
caller must retain the handle across retries:

```bash
ao send --session mer-3 --steer --client-message-id correction-42 --message "Focus only on the backend." --notify none
```

If the command reports an uncertain outcome or a transport failure, preserve
the delivery handle printed in the error. Recover the existing result without
contacting the provider again:

```bash
ao send --session mer-3 --steer --recover-only --client-message-id correction-42
```

Do not invent a new client message id after an uncertain result. Reusing the
original id lets the daemon return the durable steering receipt or normal turn
without delivering the message twice. Recovery confirms the recorded delivery
outcome, not that the agent acted on the guidance.

## Examples

```bash
# Correct a running agent mid-turn (starts a normal turn if it is idle)
ao send --session mer-3 --steer --message "Focus only on the backend; ignore frontend files." --notify on-completion
```

```bash
# Give the agent new instructions mid-task
ao send --session mer-3 --steer --message "The issue is in session_manager.go line 142, not in the CLI. Investigate there." --notify on-completion
```

```bash
# Send a separate message (queued behind a running Chat turn)
ao send --session mer-3 --message "When you finish, also update the changelog." --notify on-completion
```

## Declared message purpose

Use optional `--intent` and `--summary` when they clarify the message:

```sh
ao send --session ID --message 'Use the existing feature branch and rerun the focused tests.' --intent guidance --summary 'Continue on the existing branch' --notify none
```

Supported intents: `request`, `guidance`, `decision_request`, `answer`, `progress`,
`report`, `response_result`, `combined_result`, `task_start_request`,
`workflow_followup`, `unknown`. Omission stays unknown; the daemon does not guess
from prose. Summary is optional and limited to 280 characters. The full message
is retained. These options work with plain send, `--steer`, and either notification
choice. Passive `--progress` accepts summary and always has progress intent.
Intent is an authored claim, not proof of delivery, completed work or daemon origin.
