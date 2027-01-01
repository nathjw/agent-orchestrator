---
name: using-ao
description: "Use the Orchestrator `ao` CLI to manage workers, sessions, projects, Cues, messages, and daemon control. Also covers importing existing agent sessions."
trigger: "Using the `ao` CLI, importing existing agent sessions, or managing Orchestrator sessions, projects, Cues, messages."
---

# Orchestrator CLI Catalog

`ao` is an executable on PATH, called through your harness's shell/exec tool,
for example `ao agent-preset list`. It is not a JavaScript `tools.ao` function
or an AO-specific MCP tool. `AO_PROJECT_ID` and `AO_SESSION_ID` identify your
current scope. Execute supplied recipes directly. Do not enumerate guides,
inspect AO source or run help to reconfirm a supplied recipe. Read only the
relevant guide or `ao <command> --help` for an uncovered operation or an actual
command error. `ao status` diagnoses daemon
health; use `ao session ls --project "$AO_PROJECT_ID"` to find current workers.

| Command | What it does | When to use | Details |
|---|---|---|---|
| `guide` | Read a focused workflow guide | Before an unfamiliar workflow; no topic lists the catalog | [commands/guide.md](commands/guide.md) |
| `spawn` | Spawn a project worker, orchestrator, or projectless standalone worker | Starting a new task or issue | [commands/spawn.md](commands/spawn.md) |
| `session` | Manage agent sessions (list, kill, rename, restore, history, etc.) | Inspecting or controlling running/terminated sessions, or reading the full conversation after taking over from another agent | [commands/session.md](commands/session.md) |
| `task-agent` | List, create, name, lock or archive independent agents sharing a task checkout | Coordinating extra implementation or review tabs at the user's request | [commands/task-agent.md](commands/task-agent.md) |
| `account` | List Claude Code and Codex subscription accounts, set the default, show or move a session's account | Starting work on a specific account, or moving a session off an account that hit its limit | [commands/account.md](commands/account.md) |
| `agent` | Inspect installed harnesses and launch readiness | Choosing or diagnosing an agent harness | `ao agent ls --refresh` |
| `agent-preset` | Discover named General agent settings and their global/project source | Spawning a named model/effort/approval configuration with `--preset` | [commands/agent-preset.md](commands/agent-preset.md) |
| `pr` | Merge a PR or resolve its review threads | Completing a reviewed change | `ao pr merge` / `ao pr resolve-comments` |
| `project` | Register, inspect, configure, or remove projects | Setting up or managing repos Orchestrator knows about | [commands/project.md](commands/project.md) |
| `automation` | Manage durable recurring session automations | Creating, editing, disabling, deleting, and inspecting scheduled runs | [commands/automation.md](commands/automation.md) |
| `cue` | Create or list reusable project Cues | Saving a repetitive command or agent task at the user's request | [commands/cue.md](commands/cue.md) |
| `orchestrator` | List orchestrator sessions | Viewing which sessions are orchestrators | [commands/orchestrator.md](commands/orchestrator.md) |
| `review` | Start, list, cancel, or submit Orchestrator's native reviewer for a worker's PR (default: this session) | Reviewing implementation PRs owned by workers. For someone else's PR, use a worker that claims it with automatic fixing off | [commands/review.md](commands/review.md) |
| `send` | Send a message to a running agent session | Messaging a live agent; use `--steer` to correct it mid-turn | [commands/send.md](commands/send.md) |
| `workflows` | Prepare project drafts or explain a recorded run | Before human publication or when diagnosing a wait | [commands/workflows.md](commands/workflows.md) |
| `work-queue` | Propose and edit drafts, mark pending or return to draft | Managing authorized work before pickup | [commands/work-queue.md](commands/work-queue.md) |
| `work` | Inspect durable requested-turn outcomes and callback delivery | Checking a known receipt or recovering transport failure, without resending | [commands/work.md](commands/work.md) |
| `report` | Persist an explicitly requested worker report | Only when the user or delegated task requests a report | [commands/report.md](commands/report.md) |
| `artifact` | Register, present and name primary/supporting results | Returning durable files or deliberately showing evidence | [commands/artifact.md](commands/artifact.md) |
| `pane` | Split this session's tabs in the desktop window and run commands in its terminal tabs (Developer Mode preview) | Putting a terminal, file or reviewer beside the chat, or running a command in a terminal the user can see | [commands/pane.md](commands/pane.md) |
| `render` | Record a self-contained HTML preview; optionally save/register it | Answering with a chart, table, diagram, or mockup | [commands/render.md](commands/render.md) |
| `remote-host` | Link this machine to the user's Orchestrator account, or turn its remote access on or off | Setting up a VM or other headless machine so the user's desktops and phones can use it | [commands/remote-host.md](commands/remote-host.md) |
| `stop` | Stop the Orchestrator daemon | Shutting down Orchestrator | [commands/stop.md](commands/stop.md) |
| `status` | Show daemon status | Verifying the daemon is up and healthy | [commands/status.md](commands/status.md) |
| `triage` | Collect diagnostics and draft a problem report, even offline | Reporting a bug | [commands/triage.md](commands/triage.md) |
| `doctor` | Run local health checks | Diagnosing Orchestrator setup problems | [commands/doctor.md](commands/doctor.md) |
| `import` | Import projects and chats in the desktop | Bringing agent conversations into AO | [commands/import.md](commands/import.md) |
| `version` | Print version information | Checking installed version | - |
| `completion` | Generate shell completion scripts | Setting up tab completion | - |

Choose prose, files or deliberate previews using the [result decision table](commands/artifact.md#choose-the-result). Resource limits and the retained thin-client layout are in [render](commands/render.md). Reports do not present artifacts.

## Focused guides

Use `ao guide TOPIC` before an unfamiliar workflow. `ao guide` lists topic names
and when to read them; `--json` includes a content revision. Read only the relevant
topic, not all guides at startup. The daemon serves the same content installed in
`guides/TOPIC.md`; read that file if the command is unavailable. Guides explain
procedure and never grant publishing or execution authority. Reuse guides across
turns. Refresh after policy/version changes, unexpected behavior or context loss.

## Agent communication

On the private local daemon, every `ao spawn`, `ao task-agent create` and
`ao send` issued inside an AO session must explicitly choose
`--notify on-completion` or `--notify none`. Omission fails before new work.
Completion means the requested prompt/turn ended, including failure or
interruption, not that the wider task or PR is finished. The daemon sends the
receipt; the child does not need to remember a completion ping. After delegation,
do independent work or end your turn and wait to be messaged. Never use sleep,
poll loops, a background waiter or a long-held tool just to wait for another AO
agent. Read [commands/work.md](commands/work.md) for receipts and safe recovery.

Use `ao send --steer` for a typo, wrong target or changed requirement affecting
ongoing work. Plain `ao send` queues behind the active Chat turn and cannot
correct it; reserve it for separate follow-up work or non-urgent updates.
Steering support is harness-dependent; do not silently queue an urgent
correction when rejected. `--notify` controls wakeups, not delivery priority.
See [commands/send.md](commands/send.md) for examples and recovery.

For delegated files, give the filename and require the agent to write in its own
supplied artifact directory, run `ao artifact add FILENAME`, and return the
registered link before finishing. Do not assign `/tmp` handoff files or another
agent's directory. Every agent receives its own exact root and registration
recipe. Read returned files with `ao artifact read FILENAME --session AGENT_ID`.

## Conventions

- For importing existing agent conversations from outside Orchestrator, read [commands/import.md](commands/import.md). This includes Claude Code and Codex terminal sessions.
- Most read commands accept `--json` for machine-readable output.
- `-p / --project` scopes session subcommand lookups to one project.
- Session and project ids are shown by `ao session ls` and `ao project ls`.
- To refer to a session in Orchestrator Chat or the Orchestrator terminal, use the canonical in-app
  link `ao://sessions/{project-id}/{session-id}`. Read
  [commands/session.md](commands/session.md) for identity, encoding, and safety
  rules before constructing one.
- When the user asks to save a repeatable task as a Cue, use `ao cue list --json` to check existing definitions, then `ao cue create`. An agent Cue stores a reusable instruction; a command Cue stores an exact shell command. This agent-facing command can create and read Cues, but cannot edit or delete them. Direct the user to project settings for changes to existing Cues.
- When the user asks to bring a repository's Conductor settings (scripts, run actions, environment variables, prompt) into Orchestrator, read [commands/conductor.md](commands/conductor.md) first.
- `--agent` is an alias for `--harness` on `ao spawn`.
- Every command accepts `-h / --help` for the full flag list.

Use [references.md](references.md) only when a natural-language request does
not map clearly to a command above.
