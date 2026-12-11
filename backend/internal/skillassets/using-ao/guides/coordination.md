# Coordination

Use Orchestrator sessions for authorized delegation; do not bypass ownership with
runtime subagents. First inspect existing workers to avoid duplicating work.
Use a requested preset directly (`--preset NAME`); inspect unknown presets with
`ao agent-preset list` or `get NAME`. Never silently substitute a requested model.

Every `ao spawn`, `ao task-agent create` and `ao send` requires an explicit
`--notify on-completion` or `--notify none`. Normal send wakes the recipient even
with `none`. Omit routine starting, acknowledgement and completion pings.

```sh
ao session ls --project "$AO_PROJECT_ID"
ao spawn --project "$AO_PROJECT_ID" --name 'Implement fix' --prompt 'Implement the agreed fix' --notify on-completion
ao send --session AGENT_ID --steer --message 'Correction for the current task' --notify on-completion
ao send --session AGENT_ID --message 'Separate follow-up task' --notify on-completion
ao send --session AGENT_ID --progress --message 'Useful progress for the human' --notify none
```

Names must be at most 100 characters. Plain send queues behind current Chat work;
`--steer` corrects active work. If steering is refused, report it; do not silently
queue a time-sensitive correction. Progress-only records a notice without waking
an agent and is unavailable for Terminal targets.

The daemon sends completion callbacks automatically. A callback proves the
requested turn ended, including failure/interruption; it does not prove the task
or PR is complete. After dispatch, do independent work or end your turn. Never
sleep, poll or start background waiters to detect completion. Never unlock,
restore, approve or resume an agent to force delivery.

For a specific delivery problem, inspect the original request once with
`ao work get REQUEST_ID`, and read its result with `ao work result REQUEST_ID`.
On transport uncertainty retry the identical request with the same ID, not new
work under a new ID. Persistent application failures require human intervention.

## Several children, one synthesis

Register the join before launching children. Scope request IDs to the lead and
a fresh assignment; reuse only for exact retries:

```sh
ao work join --request "${AO_SESSION_ID}-analysis-a" --request "${AO_SESSION_ID}-analysis-b" --message 'Compare both results and return the synthesis' --notify on-completion
ao task-agent create "$AO_SESSION_ID" --name 'First analysis' --prompt 'Analyze the first scope; return your result' --request-id "${AO_SESSION_ID}-analysis-a" --notify on-completion
ao task-agent create "$AO_SESSION_ID" --name 'Second analysis' --prompt 'Analyze the second scope; return your result' --request-id "${AO_SESSION_ID}-analysis-b" --notify on-completion
```

Then end the turn. The join consumes individual callbacks and continues this lead
once all requests end. Its synthesis result returns to the tracked caller; use
`--report-to SESSION_ID` when no tracked caller exists. Do not add a done report or
completion ping. Report child failures honestly; a join is not proof of success.

For delegated files, specify a filename and require writing in the child's own
supplied artifact directory, registration with `ao artifact add FILENAME`, and a
registered link in its final response. Read via `ao artifact read FILENAME
--session AGENT_ID`; never guess another agent's filesystem path or use shared
/tmp handoffs. Task agents share live files: assign distinct editing scopes.
