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

`ao work-queue list` includes lane IDs and their saved `paused` state.
Use `ao work-queue lane pause LANE` or `ao work-queue lane resume LANE`
(with `--project PROJECT`, defaulting to `AO_PROJECT_ID`) to hold or release
new admissions. Pausing preserves running work and other lanes; resuming still
requires the project queue to be started. Lane pauses survive Stop/Start and restarts.

The daemon starts admitted items directly with their saved prompt/settings and
subscribes to completion. Its `NO ACTION NEEDED` startup notice identifies the
existing lead and is informational only. Do not run a launch command, message the
lead with startup instructions, or spawn a replacement.
A completed turn is not a completed item: commit, push, open/track the PR with
`ao session claim-pr PR --no-takeover`, and address CI/configured review feedback.
The daemon advances the lane at Ready, or after merging when Auto merge is saved.
Direct human local-only, read-only and Stop restrictions still win.

Use `ao work-queue inspect ITEM`, `ao artifact read PATH --session SESSION` and
`ao work-queue message ITEM --request-id ID --message TEXT --delivery steer|queue`
to inspect and guide the existing lead. Every follow-up subscribes to completion.
Steer corrects active Chat work; queue waits and supports Terminal leads. Report
permanent blockers without repeatedly requesting the failed action. Do not poll,
sleep, rediscover APIs or spawn replacement leads. The CLI uses its protected
local transport inside the sandbox. Legacy work_queue_* MCP tools are removed;
translate old arguments to the corresponding CLI command without replaying work.
`ao agent-preset list` in a queue-owned agent returns its frozen task-agent profiles.

## Cooperative checkpoint pauses

For an explicit checkpoint handoff between Chat sessions:

```bash
ao work pause request --session LEAD --checkpoint 'After focused checks, before publication' --reason 'Wait for the requested decision' --request-id TASK-publication
# The lead runs this only when it reaches the checkpoint, then ends its turn:
ao work pause ack TASK-publication
# After the daemon confirms acknowledgement AND the ended turn:
ao work pause resume TASK-publication --message 'Continue publication'
```

The requester gets one paused notice. Do not send acknowledgement pings, poll,
or mark the task done. Ordinary completion callbacks for the acknowledged turn
are replaced by the correlated pause notice. Automated follow-ups stay queued;
human input and Stop controls remain available. Resume uses the same lead and
context. It does not override queue Stop, cancellation, locks or archive.

`ao work pause get ID` reads the workflow and exact delivery phase/outcome/error.
A failed or uncertain instruction generates one normal failure receipt to its
requester; it never proves the lead paused. Retry only identical requests with
the same ID. A conflicting ID reuse, second active pause, wrong actor, early
resume or late acknowledgement fails explicitly. The requester can withdraw an
obsolete request with `ao work pause cancel ID`. Cancellation clears only this
checkpoint hold and sends a correlated withdrawal instruction.

This currently requires Chat participants and the target harness's existing
steering support when it is working. Unsupported steering is reported, never
silently queued. The checkpoint tool does not schedule resources or infer pause
state from prose or an ended turn.

A resume that definitively failed before acceptance can be withdrawn with `pause cancel`. Pending, uncertain or already-started resume delivery cannot be withdrawn through this protocol; inspect its exact receipt and use ordinary task controls.
