# Task agents

Additional agents have independent conversations but share the task's live
checkout and branch. They do not inherit the lead transcript unless explicitly
forked. The lead owns task completion, PR workflow and cleanup. Additional agents
do not replace the native code reviewer. Respect archived and locked agents.

```sh
ao task-agent list TASK_ID
ao task-agent create TASK_ID --name 'Cross check' --prompt 'Check the assigned scope; return findings' --notify on-completion
ao session get AGENT_ID --transcript 50 --json
ao task-agent terminal-history AGENT_ID
ao task-agent lock AGENT_ID
ao task-agent archive AGENT_ID
```

Use the supplied task ID, not an orchestrator's own session ID. Creation accepts
`--preset`, or explicit `--agent`, `--model`, `--effort`, `--permissions`, and
`--mode`; presets and individual setting overrides are mutually exclusive.
Assign clear scopes before concurrent edits. Read `ao guide coordination` before
messaging or joining agents. Do not routinely poll or react to other tabs.

Return assigned results in the final response. The daemon handles callbacks;
do not send routine completion pings or `ao report`. For files, use your own
artifact directory, register the file and return the registered link.

Task agents use shared memories by default when the host/project has a configured
memory folder. Pass `--use-memories` or `--use-memories=false` on `create` to choose
explicitly, including when using `--preset`. Without the flag, a preset's saved
choice wins, then the default. Claude Code keeps its native memory behavior.
