# Deterministic requested-turn receipts

The private local daemon requires an explicit notification choice whenever an
agent starts work or sends instructions to another agent:

```bash
ao spawn --project PROJECT --name 'Implement fix' --prompt 'Implement the agreed fix' --notify on-completion
ao task-agent create TASK_ID --name 'Cross check' --prompt 'Review cancellation only' --notify on-completion
ao send --session AGENT_ID --message 'Check this specific issue' --notify on-completion
ao send --session AGENT_ID --message 'Thanks; no further work' --notify none
```

Opting in needs a nonempty prompt and AO_SESSION_ID identifying the caller.
Each call prints a stable request ID. Supply `--request-id ID` when retaining it
outside the command. Reusing that ID for identical work returns the same receipt;
changing the payload fails. `--notify none` preserves ordinary execution without
a completion subscription. Empty tabs can be created with this explicit opt-out.

The daemon sends one logical factual completion message when the requested
prompt/turn ends: completed, failed, interrupted, cancelled or delivery_unknown.
This does not prove the whole task, change or PR is finished. Review the result
and decide the next step. No model call generates the receipt, and the child
does not need to remember an `ao send` completion ping. Callback messages do not
subscribe to their own recipient's next turn, preventing automatic loops.

After dispatch, continue independent work or end your turn and wait for the
daemon message. Never run sleep/poll loops, a background waiter, or a long-held
tool just to detect another AO agent's completion. One-off inspection and
diagnosis are available without starting another turn:

```bash
ao work get REQUEST_ID
ao work list
ao work list --caller SESSION_ID
ao session get AGENT_ID --transcript 50 --json
ao task-agent terminal-history AGENT_ID
```

On a transport error, inspect the printed ID before retrying. Retry only the
same operation/settings with the same `--request-id`; do not invent a new ID.
An uncertain Terminal write is never automatically replayed. For opted-in
steering, the receipt follows the actual turn that absorbed the guidance. Use
`ao work get` for its recovery. The older `ao send --steer --recover-only
--client-message-id ID` command reads an untracked steering receipt only.

Chat callbacks queue behind active work and can wake a hibernated controller.
Terminal callbacks wait for safe input and preserve a human draft. Approval,
lock, archive and explicit stop boundaries remain in force; never approve,
unlock, restore or resume a session just to force delivery. Inspect `wakeState`
and `wakeError` when a receipt is waiting or its delivery is uncertain.

All supported Chat harnesses use durable AO turn records. Native Terminal
guarantees currently require the managed OpenCode 2 or DSH bridge and its
per-launch protocol acknowledgement. Explicitly relaunch an older Terminal to
load the hooks, or choose Chat / `--notify none`. Unsupported native harnesses
fail before promising an outcome they cannot identify reliably.
