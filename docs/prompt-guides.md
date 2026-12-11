# Standing prompts and on-demand guides

Orchestrator supplies the agent's current role, task workflow, authority boundaries,
resolved review policy and session paths at launch and restore. Recipes are served
on demand through `ao guide TOPIC`. The original project rules, issue/task context,
workspace repository lists and requested-output instructions are not truncated.
Native-reviewer and conversation-handoff prompts retain their separate builders.

```mermaid
flowchart TD
  task[Saved task and current session] --> manager[session_manager builds standing prompt]
  project[Project rules and repository context] --> manager
  policy[Saved workflow, review and queue policy] --> manager
  manager --> core[Role + authority + selected policy + paths + guide triggers]
  core --> agent[Agent]
  agent -->|ao guide topic| cli[CLI: daemon HTTP client]
  cli -->|GET /api/v1/guides/topic| api[GuidesController]
  api --> assets[Embedded allowlisted guide assets]
  assets -->|content + SHA-256 revision| agent
  assets -->|same bytes installed at boot| fallback[Absolute local guide fallback]
  agent -->|read if CLI unavailable| fallback
  cli -. observed command activity .-> chat[Chat: persistent named guide request]
```

## Measured size

The same deterministic fixture at base `9be6dfaeed` and after this change produces
the following UTF-8 byte counts. It includes a short project-rule sentinel, stable
scratch paths, remote repository and automatic review, but no arbitrary user
rules or workspace inventory. Tokens are the rough `ceil(bytes / 4)` heuristic;
actual tokenization depends on the harness/model.

| Route | Before bytes | After bytes | Approx. after tokens |
| --- | ---: | ---: | ---: |
| Implementation | 33,280 | 7,352 | 1,838 |
| Planning | 30,706 | 5,269 | 1,318 |
| PR Review | 30,375 | 5,327 | 1,332 |
| Orchestrator | 27,032 | 5,869 | 1,468 |
| Additional task agent | 17,227 | 4,357 | 1,090 |
| Standalone | 16,240 | 3,936 | 984 |
| Queue implementation | 35,137 | 9,209 | 2,303 |

The queue's initial task message includes its saved workflow as well as the brief.
This deliberate duplication keeps user-configured publishing authority in the
durable task context used by approval checks; standing instructions alone are
insufficient. Saved queue provenance still controls the standing workflow, and
follow-up queue corrections retain their workflow reminders. Accepted launch
requests retain their original payload on retry; this does not replay existing
tasks or override an approval denial.
The internal queue launch envelope reserves 4 KiB for workflow and attachment
references beyond the 100 KiB brief limit. Public spawn and message limits stay
unchanged; caller-supplied purpose cannot grant this allowance.

## Guide ownership and reading triggers

The catalog in `backend/internal/skillassets/guides.go` defines the stable topics.
Every body is embedded from `using-ao/guides/` and installed from the same source.
The daemon accepts exact catalog keys only; it never treats a topic as a file path.

| Topic | Read before |
| --- | --- |
| `pr-workflow` | Continuing a PR, choosing a branch or publishing authorized work |
| `coordination` | Delegating, messaging or joining requested results |
| `checkpoints` | Requesting, acknowledging or resuming a cooperative pause |
| `task-agents` | Managing independent agents sharing a checkout |
| `review` | Requesting/inspecting review under the supplied policy |
| `queue` | Proposing drafts or supervising existing queue work |
| `planning` | Explicitly delivering a Planning task for acceptance |
| `artifacts` | Returning a requested file deliverable |
| `rendering` | Rendering or presenting an HTML result |
| `reporting` | Submitting an explicitly requested worker report |
| `links` | Constructing canonical session/artifact links |
| `containers` | Starting a task-owned or deliberately shared container |

`ao guide` returns metadata only. `ao guide TOPIC --json` returns the body and
content revision; text output includes the same revision. Read only the needed
topic, and re-read after relevant policy/version changes or a contract error.
Existing command reference files cover exact flags and unmapped operations.
Guides never grant publishing, review, merge or execution authority.

The API remains behind the ordinary listener authentication and Origin fences.
Scoped task-agent transports permit guide GETs only; native reviewer transports
retain their narrower existing submission/inspection surface.

Chat recognizes ordinary guide commands, including supported shell wrappers, and
keeps the named request outside collapsed routine work. Existing status/error
badges and command/output disclosures apply. It does not infer reads buried in
arbitrary scripts or imply successful delivery when the command reports failure.

See [development](development.md#prompt-and-guide-verification) for budgets,
spawn/restore policy checks and the real Electron comparison fixture.
