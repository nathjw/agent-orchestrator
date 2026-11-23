# Additional task agents

A project task has a main lead and may have independent named agents sharing its
checkout and branch. They are separate conversations, not separate worktrees or
the automatic reviewer. The lead can use its own `AO_SESSION_ID` as TASK_ID. An
orchestrator first finds the target task with `ao session ls --json`.

```bash
ao task-agent list TASK_ID
ao task-agent create TASK_ID --name 'Second review' --prompt 'Review concurrency only; report findings here'
ao session get AGENT_ID --transcript 50 --json
ao task-agent terminal-history AGENT_ID
ao send --session AGENT_ID --message 'Check cancellation as well'
ao task-agent lock AGENT_ID
ao task-agent unlock AGENT_ID
ao task-agent archive AGENT_ID
ao task-agent restore AGENT_ID
```

Create accepts `--agent`, `--model`, `--effort`, `--permissions`, and `--mode chat`
or `--mode tui`. Omitted choices use the task's project defaults. Use
`ao agent ls --refresh` to inspect installed harnesses and `ao task-agent create
--help` for the authoritative flags. The roster is JSON, including stable IDs,
names, activity, parent, lock and archive state. Chat history is returned by the
existing session transcript API; Terminal output is a bounded retained snapshot.

The agent receives only its own supplied prompt and project rules. Give enough
instructions for the assigned scope. Reading or messaging it does not copy its
conversation into the lead automatically. Coordinate when the user asks; do not
poll or create a reactive workflow by default.

Lock and archive stop an agent and retain history. Unlock and restore leave it
stopped. Respect those choices: do not change its state merely to get around a
refused message. Shared files can change concurrently, so use distinct scopes.
The main task remains the context bearer and the existing automatic reviewer is
independent of these extra tabs.
