# Deterministic requested-turn receipts

The private local daemon requires an explicit notification choice whenever an
agent starts work or sends instructions to another agent:

```bash
ao spawn --project PROJECT --name 'Implement fix' --prompt 'Implement the agreed fix' --notify on-completion
ao task-agent create TASK_ID --name 'Cross check' --prompt 'Review cancellation only' --notify on-completion
ao send --session AGENT_ID --message 'Check this specific issue' --notify on-completion
ao send --session AGENT_ID --progress --message 'Verification complete; preparing the result' --notify none
```

Opting in needs a nonempty prompt and AO_SESSION_ID identifying the caller.
Each call prints a stable request ID. Supply `--request-id ID` when retaining it
outside the command. Reusing that ID for identical work returns the same receipt;
changing the payload fails. `--notify none` preserves ordinary execution without
a completion subscription. **Normal send still wakes the recipient**, even with
`--notify none` or “no response needed”. Omit routine starting, acknowledgement
and completion pings. `--progress --notify none` instead records a Chat timeline
notice without sending model input or resuming a controller. Terminal targets
are refused. Empty tabs can be created with explicit notification opt-out.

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
ao work result REQUEST_ID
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
`callback.state` distinguishes queued, processing and finished; acceptance into
the queue does not mean the model has processed the callback. Completion receipts
include registered artifact links. `ao work result` reads the exact correlated
turn, bounded to 16,384 characters for Chat; Terminal retains its bounded excerpt.

## One synthesis after several children

Register a join **before launching** its declared requests so even fast children
cannot create duplicate lead wakeups. IDs are host-wide: prefix them with the
lead session ID and a fresh assignment label. Replace `review-1` for each new
assignment; reuse the same IDs only for exact retries:

```bash
ao work join --request "${AO_SESSION_ID}-review-1-a" --request "${AO_SESSION_ID}-review-1-b" --message 'Read both child results and registered artifact links, compare the reviews, save and register report.md in your own artifact directory, and return the synthesis' --notify on-completion
ao task-agent create "$AO_SESSION_ID" --name 'First review' --preset Deepseek --prompt 'Review the change; write report.md in your own supplied artifact directory, run ao artifact add report.md, and return its registered link' --notify on-completion --request-id "${AO_SESSION_ID}-review-1-a"
ao task-agent create "$AO_SESSION_ID" --name 'Second review' --preset Claude --prompt 'Review the change; write report.md in your own supplied artifact directory, run ao artifact add report.md, and return its registered link' --notify on-completion --request-id "${AO_SESSION_ID}-review-1-b"
```

Then end your turn. The daemon collects both outcomes, queues one synthesis on
this Chat lead, and automatically sends that exact turn's result and registered
artifacts to the lead's tracked original caller. Use `--report-to SESSION_ID`
when there is no tracked caller. Do not also run `ao report --done` or send a
completion ping for the joined synthesis. Failed/interrupted children are
included honestly; a completed synthesis does not assert that they succeeded.
When delegating this workflow to another lead, ask it to register deliverables
and return its final response; do not add a manual done-report instruction.
Every agent is given its own artifact root. Use the exact result and registered
links, then `ao artifact read FILENAME --session AGENT_ID` to read a child file.
Do not assign shared `/tmp` files or guess a child's filesystem directory.

Joins accept 1–16 owned child request IDs. They may be registered after launch,
but already delivered callbacks cannot be withdrawn. A member can belong to one
join; nested/cyclic joins are refused. A join's stable ID supports exact retries
and `ao work get/result` inspection. Missing not-yet-submitted members remain
visible as `unsubmitted`, never guessed complete. The dispatch frame is saved
before provider I/O and reused unchanged after restart/transport retry. Locks,
archives, explicit stops and approval/input fences retain their normal force.

All supported Chat harnesses use durable AO turn records. Native Terminal
guarantees currently require the managed OpenCode 2 or DSH bridge and its
per-launch protocol acknowledgement. Explicitly relaunch an older Terminal to
load the hooks, or choose Chat / `--notify none`. Unsupported native harnesses
fail before promising an outcome they cannot identify reliably.


## Project work queues

When the daemon sends an `[AO project work queue]` message, use its exact
`work_queue_launch` tool arguments (Codex Chat) or pinned CLI command once, then
end the startup turn. It starts one lead with saved prompt/lane/agent settings
and a completion subscription. An ended lead turn is not a finished queue item.
Do not rediscover APIs, rewrite the brief, spawn a separate lead or poll for it.
The daemon advances the lane when the task is ready to merge after automatic
review, or after merging when Auto merge is enabled. A queued implementation
must commit, push and open its PR, then address feedback; direct human local-only,
read-only and Stop restrictions still win. Call `work_queue_claim_pr` with itemId
and PR URL to attach it to the saved lead, even after creating another branch;
it refuses another session's PR. No PR after settled work produces a
Needs attention notice. Inspect with `work_queue_inspect`, read its registered
reports with `work_queue_read_artifact`, and guide the same lead with
`work_queue_message` using a stable requestId and delivery `steer` (active
Chat correction) or `queue` (wait; also supports Terminal leads). Every follow-up subscribes to completion. These
tools work outside a shell sandbox; do not retry failing shell CLI discovery.
For unsandboxed shells, `ao work-queue inspect ITEM` and
`ao work-queue message ITEM --request-id ID --message TEXT --delivery steer|queue`
use the same boundaries. Report a permanent blocker rather than repeatedly
requesting the same failed action. Stop pauses its owned agents; Start resumes
them. No status ping or completion command is needed. `ao agent-preset list` in a queue-owned lead or
task-agent tab returns that item's frozen task-agent profiles.
