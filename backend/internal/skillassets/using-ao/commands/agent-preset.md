# Named General agents

```sh
ao agent-preset list
ao agent-preset get Deepseek
ao agent-preset list --project PROJECT_ID
ao agent-preset list --global
ao task-agent create TASK_ID --name 'Deepseek review' --preset Deepseek --prompt 'Review the change; report findings here' --notify on-completion
ao task-agent create TASK_ID --name 'Claude review' --preset Claude --prompt 'Review the change; report findings here' --notify on-completion
ao spawn --project PROJECT_ID --name 'Implementation' --preset Deepseek --prompt 'Implement the agreed change' --notify on-completion
```

Lookup reads the explicit project, then AO_PROJECT_ID or the invoking session's
project; without a project it reads host defaults. `--global` ignores project
overrides. Task-agent creation always uses the actual task parent's project.
Names are case insensitive. An empty project list does not fall back globally.

`--preset` applies the saved harness, model, effort and approval policy. Do not
combine it with `--agent`/`--harness`, `--model`, `--effort` or `--permissions`.
The tab name, prompt and `--mode chat|tui` remain independent. Normal harness
availability/model/effort validation still applies. Presets are configured in
Project defaults or project Agents settings; lookup does not change them.

Choose notification opt-in or opt-out as usual. After dispatch, do independent
work or end your turn and await the daemon's completion message; never run a
sleep/poll waiter. Inspect `ao work get REQUEST_ID` on transport failure. A retry
must reuse the original settings: if a preset changed, inspect the prior request
instead of silently submitting different work under its ID. Additional tabs
share a checkout; give concurrent agents compatible scopes.
