# Additional task agents

A project task has a main lead and may have independent named agents sharing its
checkout and branch. They are separate conversations, not separate worktrees or
the automatic reviewer. The lead can use its own `AO_SESSION_ID` as TASK_ID. An
orchestrator first finds the target task with `ao session ls --json`.

```bash
ao task-agent list TASK_ID
ao task-agent create TASK_ID --name 'Second review' --prompt 'Review concurrency only; write report.md in your own supplied artifact directory, run ao artifact add report.md, and return its registered link' --notify on-completion
ao session get AGENT_ID --transcript 50 --json
ao task-agent terminal-history AGENT_ID
ao send --session AGENT_ID --steer --message 'Correction: check cancellation in the current review as well' --notify on-completion
ao task-agent lock AGENT_ID
ao task-agent unlock AGENT_ID
ao task-agent archive AGENT_ID
ao task-agent restore AGENT_ID
```

Create requires an explicit `--notify on-completion` or `--notify none` when
called by an agent on the private daemon. Opt-in needs a nonempty prompt. The
daemon sends a turn-end receipt without a child-authored completion ping. Then
continue other work or end your turn; never sleep/poll waiting for the agent.
See [work.md](work.md) for request IDs, inspection and recovery.
Use `--steer` for corrections to ongoing work. Plain send queues a separate
follow-up after the current Chat turn; it cannot correct that turn. See
[send.md](send.md) for delivery choices and harness limitations.

Create accepts `--agent`, `--model`, `--effort`, `--permissions`, and `--mode chat`
or `--mode tui`. Omitted choices use the task's project defaults. Use
`ao agent ls --refresh` to inspect installed harnesses and `ao task-agent create
--help` for the authoritative flags. The roster is JSON, including stable IDs,
names, activity, parent, lock and archive state. Chat history is returned by the
existing session transcript API; Terminal output is a bounded retained snapshot.

The agent receives its own supplied prompt, project rules and AO standing
instructions, including its exact artifact directory. For file deliverables,
specify the filename, require writing in that agent's own artifact directory,
registration with `ao artifact add FILENAME`, and a registered link in the final
response. Never assign `/tmp` handoff paths or copy the lead's directory into a
child prompt. Read returned artifacts with `ao artifact read FILENAME --session
AGENT_ID`; no directory discovery is needed. No `ao report` is needed for a task
agent, but artifact registration is still required.

Give enough instructions for the assigned scope. Reading or messaging it does not copy its
conversation into the lead automatically. Coordinate when the user asks; do not
poll or create a reactive workflow by default.

Lock and archive stop an agent and retain history. Unlock and restore leave it
stopped. Respect those choices: do not change its state merely to get around a
refused message. Shared files can change concurrently, so use distinct scopes.
The main task remains the context bearer and the existing automatic reviewer is
independent of these extra tabs.

Task agents use shared memories by default when the host/project has a configured
memory folder. Pass `--use-memories` or `--use-memories=false` on `create` to choose
explicitly, including when using `--preset`. Without the flag, a preset's saved
choice wins, then the default. Claude Code keeps its native memory behavior.
