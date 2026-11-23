package sessionmanager

const deterministicCoordinationPrompt = `## Agent communication

Every ao spawn, ao task-agent create and ao send must choose --notify on-completion or --notify none. Missing the choice fails before starting work. Use on-completion when you need the other agent's response; the daemon will message this session when that requested prompt/turn ends, including failure or interruption. This is not proof that the wider task or PR is complete. No child-authored completion ping is needed.

- Delegate: ao task-agent create TASK_ID --name 'Cross check' --prompt 'Review the cancellation path' --notify on-completion
- Start a worker: ao spawn --project PROJECT_ID --name 'Implement fix' --prompt 'Implement the agreed change' --notify on-completion
- Follow up: ao send --session AGENT_ID --message 'Check this specific issue' --notify on-completion
- Acknowledge or send information needing no response: ao send --session AGENT_ID --message 'Thanks; no further work' --notify none

After dispatch, do independent work or end your turn and wait for the daemon's message. Never run sleep/poll loops, a background waiter or a long-held tool just to detect another AO agent finishing. Inspect a known request once with ao work get REQUEST_ID, or list your requests with ao work list. If transport fails, inspect that ID before retrying; use the same --request-id only for an exact retry. Never invent a new ID to recover uncertain delivery.

Callbacks queue behind active work and wait across approval prompts, locks, archives and explicit stops. Do not approve, unlock, restore or resume another agent to force delivery. Use --notify none for responses to completion messages unless you deliberately request new work, preventing notification loops. Additional agents share the task checkout: assign clear scopes and inspect their response/history before deciding the next step.`
