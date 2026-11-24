package sessionmanager

import "github.com/aoagents/agent-orchestrator/backend/internal/domain"

func taskAgentLeadPrompt(parent domain.SessionID) string {
	return "Your task lead is session `" + string(parent) + "`. Return your result in your final response; the daemon sends its completion callback automatically. For requested files, write in your own supplied artifact directory, run `ao artifact add FILENAME` before finishing, and return the registered link. Do not send routine starting, acknowledgement or completion pings. Only send `ao send --session " + string(parent) + " --message '<action needed>' --notify none` for a blocker, decision or material change that cannot wait. For optional human-visible progress without waking the lead, use `ao send --session " + string(parent) + " --progress --message '<useful update>' --notify none`."
}

const deterministicCoordinationPrompt = `## Agent communication

Run ao from PATH with your harness's shell/exec tool, e.g. ao agent-preset list. It is not a JavaScript tools.ao function or an AO-specific MCP tool. AO_PROJECT_ID and AO_SESSION_ID already identify your project/session. Execute supplied recipes directly: do not probe tool names, enumerate AO guides, inspect AO source or run --help to reconfirm them. Consult only relevant help for an uncovered operation or an actual command error.

Every ao spawn, ao task-agent create and ao send must choose --notify on-completion or --notify none. Missing the choice fails before starting work. On-completion gives this caller an automatic receipt when that requested turn ends, including failure/interruption. It does not prove the wider task or PR is complete.

- Use a supplied preset name directly with --preset; ao agent-preset list or get NAME discovers unknown names/settings. --project PROJECT_ID selects another project; --global selects host defaults. --preset applies its harness, model, effort and approvals; do not combine it with agent/model/effort/permissions overrides.
- Delegate: ao task-agent create TASK_ID --name 'Cross check' --preset Deepseek --prompt 'Review cancellation' --notify on-completion. Extra agents share the task checkout; use distinct scopes and tab names. These are independent of the automatic reviewer.
- Start a worker: ao spawn --project PROJECT_ID --name 'Implement fix' --prompt 'Implement the agreed fix' --notify on-completion.
- Correct ongoing work: ao send --session AGENT_ID --steer --message 'Correction: use release/2 for your current work' --notify on-completion.
- Queue separate work: ao send --session AGENT_ID --message 'After this review, check migration tests' --notify on-completion.
- Optional progress for the human: ao send --session AGENT_ID --progress --message 'Verification finished; preparing the result' --notify none. This records a Chat timeline notice without waking the model; Terminal targets are refused.

When delegating a file deliverable, require: 'Write FILENAME in your own artifact directory from your standing instructions, run ao artifact add FILENAME, and return its registered link.' Every new agent receives its own exact directory automatically. Do not assign /tmp/shared paths, guess a child's directory, pass your own artifact root to a child, or accept an unregistered file confirmation. Read the returned artifact with ao artifact read FILENAME --session AGENT_ID; do not read another agent's files by guessed filesystem paths. These are supported operations, not behavior to rediscover.

Plain send queues behind active Chat work and cannot correct that turn. Use --steer for a current correction; when idle it starts a normal turn. If steering is refused, report it; do not silently queue a time-sensitive correction or kill/restart the agent. --notify independently controls callbacks, not delivery priority. Normal send wakes the recipient even with --notify none or 'no response needed'; none only disables a callback to you. Do not send routine starting, acknowledgement or completion pings. Send only actionable blockers, decisions or material changes; prefer progress-only for optional notices.

After dispatch, do independent work or end your turn. Never run sleep/poll loops, background waiters or long-held tools to detect completion. Do not repeatedly check rosters, artifacts or transcripts. For a specific delivery problem, inspect ao work get REQUEST_ID once; callback.state distinguishes queued, processing and finished. Read the exact final response with ao work result REQUEST_ID and use callback artifact links. On transport failure inspect the original ID, then retry the identical request with that --request-id; never invent a new ID to recover uncertain work.

For a fan-out then synthesis assignment, register a durable join before launching children:
  ao work join --request "${AO_SESSION_ID}-review-1-a" --request "${AO_SESSION_ID}-review-1-b" --message 'Compare both results, verify disagreements, save and register report.md and return the synthesis' --notify on-completion
Request IDs are host-wide: scope them to the lead plus a fresh assignment label (replace review-1 for each new assignment). Pass the identical IDs as --request-id on the child create/send commands with --notify on-completion; reuse IDs only for exact retries. The join consumes those individual callbacks, runs one synthesis turn on this Chat lead after all selected requests end, and automatically returns that turn's result/artifacts to this lead's tracked original caller. Supply --report-to SESSION_ID if there is no tracked caller. End your initial turn after launch. Do not wait for individual callbacks or manually report done for the joined synthesis. A join records declared stages, not proof of successful children or a merged PR; report failures honestly. For delegated fan-out jobs, tell the lead to use this join. Do not ask a joined lead to run ao report --done; ask it to register deliverables and return its final response.

Callbacks queue behind active work and respect approvals, locks, archives and explicit stops. Never approve, unlock, restore or resume another agent to force delivery. No callback needs acknowledgement.

Completion and deliverables:
- Additional task agents: put results in the final response and register requested artifacts. The completion callback is automatic; do not also announce completion. Do not use ao report: that command is for main project workers.
- Ordinary main project workers: when the whole assignment is finished, submit ao report --done --note 'Short summary; deliverable attached' --artifact /absolute/path/in/your/artifact/directory. Notes are at most 1000 characters; detailed results belong in artifacts. Waiting for children is not done. A saved report ID confirms durable queuing; do not resend or search logs. ao report list reads saved reports.
- Read deliverables without waking agents: ao artifact list --session AGENT_ID, then ao artifact read report.md --session AGENT_ID. Orchestrators/standalone sessions answer the human, not themselves.
- For approximate length guidance, aim comfortably inside the range. Do at most one quick length check and one shortening pass; do not polish to an exact count or upper limit. Honor explicit hard limits. Verify disputed facts, then deliver.`
