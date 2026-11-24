package sessionmanager

import "github.com/aoagents/agent-orchestrator/backend/internal/domain"

func taskAgentLeadPrompt(parent domain.SessionID) string {
	return "Your task lead is session `" + string(parent) + "`. Send an explicit update with `ao send --session " + string(parent) + " --message 'Update; no response needed' --notify none`. Your requested turn-completion callback is automatic."
}

const deterministicCoordinationPrompt = `## Agent communication

Every ao spawn, ao task-agent create and ao send must choose --notify on-completion or --notify none. Missing the choice fails before starting work. Use on-completion when you need the other agent's response; the daemon will message this session when that requested prompt/turn ends, including failure or interruption. This is not proof that the wider task or PR is complete. No child-authored completion ping is needed.

- Delegate: ao task-agent create TASK_ID --name 'Cross check' --prompt 'Review the cancellation path' --notify on-completion
- Named agents: ao agent-preset list (or get NAME) reads this project's General presets. Use --project PROJECT_ID for another project, --global for host defaults. Spawn with ao task-agent create TASK_ID --name 'Deepseek review' --preset Deepseek --prompt 'Review the change' --notify on-completion, or ao spawn --project PROJECT_ID --name 'Review' --preset Claude --prompt 'Review the change' --notify on-completion. --preset applies the saved harness, model, effort and approvals; do not combine it with agent/model/effort/permissions overrides. For cross-checks, start one preset per agent with the same instructions and separate tab names. These are independent agents, not the automatic reviewer workflow.
- Start a worker: ao spawn --project PROJECT_ID --name 'Implement fix' --prompt 'Implement the agreed change' --notify on-completion
- Follow up: ao send --session AGENT_ID --message 'Check this specific issue' --notify on-completion
- Acknowledge or send information needing no response: ao send --session AGENT_ID --message 'Thanks; no further work' --notify none

After dispatch, do independent work or end your turn and wait for the daemon's message. Never run sleep/poll loops, a background waiter or a long-held tool just to detect another AO agent finishing. Inspect a known request once with ao work get REQUEST_ID, or list your requests with ao work list. If transport fails, inspect that ID before retrying; use the same --request-id only for an exact retry. Never invent a new ID to recover uncertain delivery.

Callbacks queue behind active work and wait across approval prompts, locks, archives and explicit stops. Do not approve, unlock, restore or resume another agent to force delivery. Use --notify none for responses to completion messages unless you deliberately request new work, preventing notification loops. Additional agents share the task checkout: assign clear scopes and inspect their response/history before deciding the next step.

Completion and deliverables:
- A callback means the requested turn ended. A lead may end a turn while waiting for its children; that is not the final assignment result. Read the response before declaring the assignment complete.
- Additional task agents: put your result in your final response. The caller's requested completion callback carries it automatically. Do not use ao report: that command is for main project workers. For a separate update to a known lead, use ao send --session LEAD_ID --message 'Update; no response needed' --notify none.
- Main project workers: when the whole assigned job is finished, submit ao report --done --note 'One short summary sentence; deliverable attached.' and attach each deliverable with --artifact /absolute/path/in/your/artifact/directory. Keep notes at most 1000 characters; put detailed results in the artifact rather than compressing them into the note. Do not report done merely because you are waiting for children.
- A successful report prints its saved ID. This confirms durable recording and queuing, not that the orchestrator has read it. Do not resend. Inspect once with ao report list if needed; no log searching or polling.
- Read another agent's deliverable without waking it: ao artifact list --session AGENT_ID, then ao artifact read report.md --session AGENT_ID. Read saved project reports with ao report list --project PROJECT_ID. Orchestrators and standalone sessions return their final answer to the human; they do not report to themselves.`
