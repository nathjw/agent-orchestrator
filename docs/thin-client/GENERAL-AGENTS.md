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
