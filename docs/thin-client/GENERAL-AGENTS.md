# Named General agent presets

Accepted goal, 2026-11-24: keep worker, orchestrator and reviewer settings;
add named reusable General agents with harness, model, effort and approvals.

## Contract

- The daemon owns the global list in its settings row. The thin desktop's
  existing role templates remain unchanged and desktop-owned.
- A project's absent `generalAgents` inherits the global list. A present array
  replaces that list for the project; `[]` deliberately disables it. Returning
  to global defaults removes the override. Existing sessions never change.
- Names are unique without case sensitivity, bounded plain text. Presets are
  settings, not sessions, workflows or automatic reviewers. No agents start
  when settings change.
- A preset requires an explicit model (or native harness mode) and approval
  policy so it cannot silently inherit another role's model/permissions. Empty
  effort explicitly selects the model/provider default rather than worker effort.
- `ao agent-preset list/get` discovers effective settings, using the explicit
  project or invoking agent's project; `--global` inspects host defaults.
- `ao spawn --preset NAME` and `ao task-agent create ... --preset NAME` resolve
  settings before posting concrete launch choices. Task-agent lookup uses its
  actual parent project's settings. Presets cannot be combined with conflicting
  agent/model/effort/approval flags. Interface and tab name remain independent.
- Concrete settings enter existing durable work requests; notification opt-in
  or opt-out, idempotency, launch validation and approval fences remain intact.
  Invalid/unavailable choices fail through the normal launch boundary.
- Concise standing instructions describe lookup and named spawn. No full
  catalog is injected into prompts, and no paid inference is needed to resolve
  a preset.

## Implementation and verification plan

1. Add the typed preset and project override, an additive settings migration,
   store/service/controller wiring, generated contracts and persistence tests.
2. Add lookup commands and preset flags to existing CLI launch requests;
   verify scope, inherited/empty overrides, concrete approval/effort settings,
   validation, error envelopes and notification correlation.
3. Reuse existing harness/model/effort/approval controls in Project defaults and
   project Agents settings. Support add/remove/rename, inheritance and clear
   validation without exposing local execution.
4. Add instructions; run affected Go/UI suites, typecheck, isolated native
   desktop checks and thin package/audit. Verify real local-model ASB behavior
   with scratch data; preserve live sessions/settings on daemon rollout.
5. Record implementing commits, merge seams, exact test gaps and deployment
   evidence in this document and the thin-client ledger; push cohesive commits.

No workflow automation, multi-review orchestration or automatic message
subscription is introduced. The existing main/reviewer workflow stays intact.

## Shipped implementation and merge seams

Plan: `59bb5715bf`. Daemon/CLI/contracts: `8c47c9b9b4`. Shared editor and
persistence: `68940ca3d3`. Accessible tuning labels and standalone coverage:
`35081484cf`. Keep these additive seams when merging upstream:

- `domain/agentpreset.go` validates names, harnesses, tuning and a maximum of
  100 entries. Case-insensitive duplicates are rejected. `ProjectConfig` uses a
  **pointer to an array**: do not simplify it to a slice with `omitempty`, which
  would erase the distinction between inheritance and an explicit empty list.
- Migration `20261123232202977_general_agent_presets.sql` adds the JSON-array
  column to `app_settings`. Preserve the shipped migration and its registry
  entry. Change queries and regenerate sqlc, rather than editing generated files.
- Settings store/service/wiring expose the list. `GET /api/v1/settings` returns
  `generalAgents`; strict, bounded `PUT /api/v1/settings/general-agents` replaces
  it with `{ "generalAgents": [...] }`. Names/configuration contain no secrets.
  This uses the existing app API/authentication boundary, with no new listener.
- Project overrides use existing project config GET/PUT boundaries; no parallel
  project store or automatically copied desktop preset list is introduced.
  Global-list changes affect inheriting projects only. Customizing copies the
  effective list as a project override; later global additions do not modify it.
- `cli/agent_preset.go` mirrors the wire DTOs and performs HTTP lookup only.
  `spawn.go` and `task_agent.go` forward explicit model/effort/approval choices;
  native mode-list selections use the existing spawn API's model normalization.
  An empty saved effort sets `effortOverride`, preventing worker-effort leakage.
  Task-agent lookup uses its parent session's actual project, even when the
  invoking orchestrator belongs to a different project. Standalone uses globals.
- Preset resolution occurs before durable work submission. Exact retries keep
  the same normalized payload; editing a preset between retries produces the
  existing conflict rather than silently creating different work. Inspect the
  original request with `ao work get` when recovering. No provider call resolves
  a preset, and creating/editing one starts no session.
- `GeneralAgentPresetsEditor` joins the shared settings editor's draft,
  validation and autosave. It reuses readiness, harness/model/effort pickers and
  the extracted `ProjectRolePermissions` control. Optional native-mode and label
  props preserve existing role/Cloud defaults. Switching a preset harness clears
  incompatible model/effort tuning while retaining its explicit approval choice.
- Thin `ProjectDefaults` saves General agents to its selected host, while keeping
  worker/orchestrator/reviewer templates in their original desktop storage.
  Local project settings preserve General overrides for scratch/workspace/Git
  projects. An older daemon without the settings field gets no new editor.
- Standing communication instructions and the embedded using-ao command catalog
  explain lookup, cross-checks, notification choices and safe retry behavior.
  Existing running agents keep their prompt; their CLI can use the commands
  immediately, and fresh launches receive the new concise instructions.

## Using presets

Define **Deepseek** and **Claude** under the thin desktop's **Project defaults →
General agents**. Customize a project's list under **Project settings → Agents
→ General agents** if needed. Model (or native mode) and approval choices are
explicit; effort may use the provider default. Presets do not choose an interface.

```sh
ao agent-preset list --project PROJECT_ID
ao agent-preset get Deepseek --project PROJECT_ID
ao agent-preset list --global
ao task-agent create TASK_ID --name 'Deepseek review' --preset Deepseek --prompt 'Review the change; report findings here' --notify on-completion
ao task-agent create TASK_ID --name 'Claude review' --preset Claude --prompt 'Review the change; report findings here' --notify on-completion
```

Lookup without a project flag uses `AO_PROJECT_ID`, then the invoking session's
project, then global defaults. `--preset` also works on `ao spawn`, including
`--standalone`. Keep tab names distinct. `--mode chat|tui` remains optional and
independent. Do not combine a preset with agent/model/effort/permission overrides.
Presets remain read-only through the new CLI commands; project config's existing
typed JSON API/CLI can also set overrides. The current task's own context is not
copied into an extra tab. Shared-checkout coordination rules still apply.

## Verification and delivery

The complete affected ordinary Go package suites pass: domain, settings, project,
CLI, all HTTP/API generation/parity packages, SQLite/migrations/store, daemon,
session manager, skill assets and telemetry command metadata. Focused private
profile and race checks pass, including required notification choice before I/O.
The final complete CLI rerun passes. Pinned golangci-lint 2.14.0 reports zero new
issues; final frontend typecheck passes. The broader UI run passes **990 tests
in 77 files**, including thin, local/Cloud settings and host-scoping tests; the
final accessible-label change passes its affected 15-test rerun.

Real isolated ASB tests on `68940ca3d3` use local DeepSeek only: OpenCode Chat
with Max effort and DSH Terminal with High effort apply exact saved model,
effort and approvals; one caller callback and stable child identity survive
exact retries. A real project override launches with Low/Auto, without changing
globals. An empty project list refuses fallback; clearing the override restores
inheritance. Claude settings are inspected without paid inference. The later
daemon change in `35081484cf` clarifies standalone help; its complete CLI suite
and deployed CLI lookup pass. Scratch settings are restored, owned fixture
sessions stopped/archived with history retained, and the isolated daemon stopped.

The final native Linux Electron smoke passes against scratch data and an
authenticated fixture host, including add/name/model/effort/approval saves,
project customization, explicit empty override and inheritance reset. It also
passes the existing Chat/Terminal, archive, notification, paste, fullscreen and
remote-only security flows (1,569 requests, OS sandbox enabled, no unexpected
renderer errors). One deliberate fixture conflict exercises error handling.
Evidence: `/var/tmp/ao-max-validation/ao-thin-smoke-evidence-L5bkeC`, especially
`general-agent-project.png` and `general-agent-defaults.png`.

The lab is `/var/tmp/ao-task-agents-lab` at `35081484cf` with independently
installed locked dependencies. The user's app data was never opened for UI
testing. The real local desktop process was left running; restart it to load
the rebuilt checkout package. Root and lab app archives have identical SHA-256
`6022a0f3e397539889aae8e1b85f7f666712986ae3d014322fe29b0d431c1634`.
Both audits pass (627 entries; no excluded runtime/SDK capabilities).

ASB is deployed from `35081484cfe7c97c6501577190a319185d603709`; see
[DAEMON.md](DAEMON.md) for the backup and distinct bundle/executable hashes.
All 66 sessions, eight projects, 537 messages, 127 turns and 1,666 activities
remain, along with exact session tuning, project configs, existing settings,
host identity and desktop SSH forwarding. No production test session, preset
or paid inference was created. The live global catalog starts empty for the
user to configure.

Gaps: no complete unrelated frontend/repository suite, macOS/Windows native
packaging, paid Claude model call or remote CI run. Private CI remains disabled;
no publishing, release automation or new desktop execution capability is added.


## UI wording and layout pass (2026-11-24)

`fc4f477ff1` simplifies the General editor after the owner's second-pass review.
Each entry uses the same grouped settings surface as the existing project roles,
with three rows: Name (including a quiet remove icon), Agent (harness/model/effort
controls together) and Approval. Inherited lists use compact rows with readable
approval and effort names, rather than raw enum values. Model IDs remain exact,
with long values truncated visually and available in a tooltip.

Explanations are reduced to the short purpose of each section. The interface
uses Add agent, Customize and Use project defaults. CLI usage stays in the agent
instructions and documentation. Required-field errors are short and specific.
Redundant effort-support and template-storage paragraphs are removed; inline
catalog/effort diagnostics remain when relevant. Storage, inheritance, autosave,
launch settings, approval enforcement and the daemon contracts are unchanged.

`a95067bc21` makes the existing native paste check focus its fixture window before
using the focused-window-only paste action, and scrolls inherited settings into
view for screenshot evidence. An initial full smoke reached the new controls
successfully but failed its later keyboard-paste count; no app paste guard was
relaxed. Verification of this presentation pass uses isolated native app data,
including a 900px window check; no live daemon update is needed.

Validation: 106 focused thin/settings tests pass, with a final nine-test rerun
for the action labels (overlapping coverage), and frontend typecheck passes.
The complete sandboxed native Electron smoke passes after its window-focus
precondition, including normal keyboard/context-menu Terminal paste, fullscreen,
project override/reset and the simplified settings controls. Final evidence:
`/var/tmp/ao-max-validation/ao-thin-smoke-evidence-pbweut`; no unexpected renderer
errors. A separate native check at 900px width passes with no horizontal overflow
and 157px-tall agent cards; readable High effort/Bypass permissions inheritance
is shown in `/var/tmp/ao-max-validation/ao-thin-smoke-evidence-ZwGtlP`.

The checkout and isolated lab are rebuilt/audited and have identical app.asar
SHA-256 `443771d15d6cc029aceba1517f40364ad0dbfe67ba0673a6d06696dc46ebd386`.
The lab uses independent locked dependencies and disposable data; the user's
open app/data were left intact. Restart the desktop to load the updated UI.
The daemon remains the verified `35081484cf` deployment. Native Windows/macOS,
unrelated whole-repository suites and remote CI were not rerun for this
presentation-only change.
