# ao spawn

Spawn a worker or orchestrator agent session in a registered project, or a standalone worker session that is not tied to a project.
Standalone sessions run in an Orchestrator-managed directory. Register a project first with `ao project add` for project-scoped sessions.

## Syntax

```
ao spawn [flags]
```

## Completion notification choice

Inside an AO session on the private local daemon, explicitly choose
`--notify on-completion` or `--notify none`. Omission fails before new work.
Opt in when a response is needed: the daemon messages the caller when this
requested turn ends, including failure/interruption. It does not wait for the
whole task or PR. Opt out for acknowledgements or information needing no reply.
Use `--request-id ID` for an exact retry of opted-in work; inspect it with
`ao work get ID` before retrying any transport failure. See [work.md](work.md).
Never run a sleep/poll loop or background waiter for another AO agent.

## Flags

| Flag | Meaning | Default / Required |
|---|---|---|
| `--notify on-completion\|none` | Daemon completion wakeup or explicit opt-out | Required for private agent-originated work |
| `--request-id string` | Stable tracked-work ID; reuse only for an exact retry | Generated with on-completion |
| `--branch string` | Branch for the session worktree | `<session-prefix>/<session-id>/root` (`ao` if unset) |
| `--claim-pr string` | Claim an existing PR. For review-only work, add `--no-takeover --review` | - |
| `--task-type implementation\|planning\|pr_review` | Saved application workflow; independent of harness permissions or interface | Implementation |
| `--kind string` | Session role: `worker` or `orchestrator` | `worker` |
| `--harness string` | Agent harness to use (see list below) | Project `worker.agent`; required if the project has none |
| `--issue string` | Issue id to associate with the session | - |
| `--model string` | Agent model override for this session only; overrides project/role config | - |
| `--effort string` | Reasoning effort override for this session only (for example `low`, `medium`, `high`); overrides project/role config | - |
| `--account string` | Claude Code or Codex account id to start on (from `ao account ls`); the account must be signed in | The agent's default account |
| `--name string` | Display name shown in the sidebar (max 100 characters) | Required |
| `--mode chat\|tui` | Initial session interface; Chat requires harness support | Daemon default, otherwise Terminal UI |
| `--output artifact\|plan\|exploration\|work_proposals` | Optional expected deliverable, especially for Planning | No preference |
| `--review` | Create a PR Review task and attach an independent target with an initial native review request | Requires `--claim-pr` |
| `--no-takeover` | Refuse if another active session owns the claimed PR (requires `--claim-pr`) | - |
| `--project string` | Project id to spawn the session in | Optional when `--standalone` is used; defaults to `AO_PROJECT_ID` or the current repo's registered project |
| `--standalone` | Spawn a projectless worker session in an Orchestrator-managed directory | Disabled when `--project` is set |
| `--prompt string` | Initial prompt for the agent | - |
| `--skip-agent-check` | Skip CLI readiness warnings; the daemon still validates launch readiness | - |
| `--tracker-provider string` | Issue tracker provider: `github` or `gitlab` | `github` |

`--agent` is an alias for `--harness`.

Available harnesses: `claude-code`, `codex`, `opencode-v2`, `deepseek-harness`. Check `ao agent ls --refresh` for readiness.

## Examples

```bash
# Spawn a worker for issue 142 in the agent-orchestrator project
ao spawn --project agent-orchestrator --issue 142 --name "fix-session-leak" --prompt "Fix the session leak described in issue 142. Branch off upstream/main." --notify on-completion
```

```bash
# Spawn a worker to continue implementation on an existing PR
ao spawn --project agent-orchestrator --name "continue-pr-88" --claim-pr 88 --prompt "Continue implementation on PR 88." --notify on-completion
```

```bash
# Create an independent review target and request one native review.
# This does not take implementation ownership or enable automatic fixing.
ao spawn --task-type pr_review --project agent-orchestrator --name "review-pr-88" --claim-pr 88 --no-takeover --review --prompt "Review PR 88 and submit only the requested provider review. The PR is not the user's; do not change it." --notify on-completion
```

```bash
# Spawn an orchestrator using the project's orchestrator configuration
ao spawn --project agent-orchestrator --kind orchestrator --name "coordinate-fix" --notify on-completion \
  --prompt "Coordinate the fix and report the worker PR."
```

```bash
# Spawn a standalone worker whose deliverable is an artifact file, not a PR
ao spawn --standalone --agent claude-code --output artifact --name "q3-report" --notify on-completion \
  --prompt "Write a one-page summary of Q3 incidents."
```

```bash
# Associate a GitLab issue with a worker
ao spawn --project my-gitlab-app --issue 42 --tracker-provider gitlab --notify on-completion \
  --name "fix-issue-42" --prompt "Fix GitLab issue 42."
```

## Saved workflows

Implementation workers default to `ao.implementation@1`. Use
`--workflow ID@VERSION` for a compatible published project workflow.
Additional task agents share their root's workflow.

Choose the task type only at creation. Planning uses the normal agent and Chat
or Terminal interface; it does not enable a harness plan mode or restrict tools.
For example:

```sh
ao spawn --project agent-orchestrator --task-type planning --output plan --name 'Plan retry handling' --prompt 'Deliver a plan for retry handling; do not implement it.' --notify on-completion
```

For PR Review, use `--task-type pr_review --claim-pr PR --no-takeover --review`.
Its review completion leaves the task open on the board with passive PR tracking.
Confirmed merge archives it by default; the inspector exposes that preference.
A new head does not schedule another review, reopen an archived task, or start
fixing CI/comments. Another review requires an explicit new request. Additional
task agents inherit their parent's workflow and cannot choose a conflicting type.
The desktop creation forms additionally expose target publication, reviewer and
archive choices; use those forms for these initial review settings.
