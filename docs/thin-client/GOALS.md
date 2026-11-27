# Chat goals

Thin Chat shows the provider's current **Goal** above the composer. The collapsed
row keeps the objective and status visible; expand it for the full objective,
reported reason, token use/budget, elapsed seconds or continuation-round limit.
Only values actually supplied by the provider are shown. An ordinary completed
turn does not complete a goal. Completed goals remain visible until the provider
replaces or clears them. This is a read-only display, with no new goal creation,
resume, pause, execution, process polling or desktop IPC capability.

## Provider coverage

| Harness | Authoritative source | Coverage and limits |
| --- | --- | --- |
| Codex Chat | Generated app-server `thread/goal/updated` and `thread/goal/cleared`; best-effort `thread/goal/get` during native history recovery | Objective, active/paused/blocked/usage-limited/budget-limited/complete status, tokens used, optional token budget and elapsed seconds. Older providers without the read method retain ordinary history support. Failed or malformed reads never clear durable goal state. |
| Claude Code Chat | Pinned `claude-agent-acp` 0.70.0 `session_info_update._meta.goal`, backed by SDK `active_goal` messages | Objective, active status, evaluator reason and iterations. An explicit null removes the goal. This transport does not distinguish achievement from other reasons for clearing; AO never invents a complete or failed outcome. Existing recorded state survives UI reloads. A historical goal predating this daemon's observation needs a fresh provider update. |
| dsh Chat | Successful native `get_goal`, `create_goal`, `update_goal` ACP receipts; durable version-1 `goal/change` events during native history replay | Objective, phase, block reason and round limits. Tool receipts also report armed/disarmed continuation. Disk history cannot establish process-local activation, so replay does not invent it. The current DSH ACP bridge does not forward standalone goal-change events: mutations without a goal-tool receipt appear on native history recovery, rather than immediately. Round counts reflect the latest supplied goal snapshot. |
| OpenCode 1 / OpenCode V2 | No goal state in the supported ACP transport | OpenCode V2 has a native goal plugin and `opencode.goal` RPC, but its ACP bridge does not forward that plugin's events or expose its read. AO does not start a second server, read private plugin storage or parse assistant prose to fabricate support. A provider bridge exposing goal metadata can use the shared ACP path. |

Contract references checked 2026-11-27:

- Codex's repository-generated `codexproto.ThreadGoal*` types are the source of
  truth for its wire shapes and method names.
- [Claude SDK active-goal type](https://www.npmjs.com/package/@anthropic-ai/claude-agent-sdk/v/0.3.232)
  and the pinned [Claude ACP adapter](https://www.npmjs.com/package/@agentclientprotocol/claude-agent-acp/v/0.70.0),
  `dist/goal-extension.js` and `publishRuntimeGoal` / `publishGoal`.
- [DSH goal tools](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/goal/tool-goal/src/index.ts),
  [durable changes](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/goal/goal/src/domain.ts)
  and [ACP updates](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/acp/acp/src/updates.ts).
- [OpenCode goal contract](https://github.com/anomalyco/opencode/blob/dev/packages/schema/src/goal.ts)
  and [ACP methods](https://github.com/anomalyco/opencode/blob/dev/packages/cli/src/acp/agent.ts).

## Persistence and upstream merges

Goal snapshots and explicit clears are bounded, completed `system` activities
with `detail.event = "goal.updated"`. These are provider state, hidden from
transcript work groups. Each observation has a new sequence so a clear cannot be
overtaken by an in-place update to an older row. Existing change-log triggers
provide refresh notifications; no parallel event emission or schema migration
was added.

`ConversationSnapshotResponse.goal` is optional current state, loaded separately
from transcript pagination. Its SQL query follows the active branch's ancestry,
respects fork cutoffs and the current provider scope, and honors context resets
and provider-switch markers. Old history pages cannot resurrect a cleared goal.
The daemon's snapshot readers, HTTP DTO, OpenAPI and generated frontend schema
must travel together. Existing daemons omit the field and show no panel.

Recovered Codex goal reads are observations with their own replay identities,
including explicit null clears. Retrying one returned replay batch retains its
IDs, while a later read records a new observation even if its payload repeats.
Native edits inherit an empty stored provider scope from their nearest scope
boundary; goal ancestry uses that effective ownership and keeps visible reset
and switch markers even when their scopes differ.

Preserve the additive thin `GoalPanel`, shared snapshot mapping/metadata types,
Codex normalization/history read, ACP metadata/tool normalization and DSH native
history handling on upstream merges. A matching private daemon is needed for
provider facts; updating the desktop alone cannot recover discarded events.

## Verification

Regression coverage includes all Codex statuses and explicit clears, malformed
and cross-thread input, best-effort history recovery, Claude metadata and foreign
sessions, DSH successful/failed/unrelated receipts and native history, goal state
across turns and bounded pages, provider/context resets, branch isolation,
frontend snapshot mapping/merges and visible live status changes.

The focused native smoke uses `AO_THIN_SMOKE_GOAL_ONLY=1` with the existing
sandboxed Electron fixture. `AO_THIN_SMOKE_GOAL_BASELINE=1` verifies the missing
panel on the unchanged base. It checks expand/collapse, all Codex status labels,
usage, reload persistence, DSH-shaped round/activation data and explicit clearing.
It uses disposable credentials/data and performs no real harness turn or daemon
deployment. Native captures, complete check results and exact environment gaps
belong in the implementation session's registered report.
