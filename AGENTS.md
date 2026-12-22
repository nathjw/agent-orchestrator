# AGENTS.md

This is an independent hard fork of Orchestrator.inc. Maintain the thin Electron client and independently managed remote daemon. Do not preserve unused upstream code or historical compatibility merely to keep an upstream merge path.

Read [README.md](README.md), [architecture](docs/architecture.md), and the relevant guide before changing behavior. Current setup and verification commands are in [development](docs/development.md); host deployment is in [operations](docs/operations.md).

## Boundaries

- Keep daemon logic in `backend`; renderer code uses the typed daemon API with explicit host identity. The CLI calls daemon HTTP instead of opening storage or spawning runtimes directly. The bounded offline triage path is an existing exception, not a pattern for new commands.
- The client never starts, adopts, stops or updates a local daemon. A same-host daemon uses the remote connection path. Do not reintroduce Cloud accounts, telemetry, bundled local execution, upstream updates or desktop browser automation.
- Follow [security](docs/security.md): primary listener stays unauthenticated loopback; the opt-in secondary listener retains authentication and control-route fences. Preserve the exact identity-probe exception, Origin checks, sandboxing, CSP and credential isolation.
- Preserve task agents, correlated messaging, checkpoint pauses, queue ownership, PR stacks and review barriers described in [workflows](docs/workflows.md).
- Supported harnesses are listed in [harnesses](docs/harnesses.md). Do not restore retired aliases or historical labels.
- AO-owned state stays under `~/.ao`, with explicit supported overrides for scratch tests. Never test against production data or commit credentials, run files, databases, generated bundles or temporary worktrees.

## Implementation

Keep changes scoped to the task. Follow Go package boundaries and nearby test patterns. Use `context.Context` first for I/O and blocking calls. Preserve API error envelopes and request IDs; CLI usage errors exit 2 and runtime failures exit 1.

Derive display status from durable facts. Unknown runtime probes do not prove termination. Do not force-delete dirty registered worktrees. Shared-checkout task agents do not own the parent's branch or cleanup.

API changes start in controller DTOs and `apispec/specgen/build.go`; run `npm run api` and commit both OpenAPI and frontend schema output. Storage changes start in queries/migrations; run `npm run sqlc`, never edit generated accessors. Create migrations through `npm run migration:create -- <name>`. The fork baseline replaces upstream history; add migrations after it rather than editing it. SQLite triggers own change-log emission.

Prefer fakes and `httptest` over network calls in tests.

## Local verification

- Run focused regression tests for changed behavior and directly affected components. Include applicable formatting, build, vet, typecheck and generated contract checks. See [development](docs/development.md#local-verification) for examples.
- Leave race detection, full suites and platform packaging to PR CI unless explicitly requested or needed to investigate a specific failure.
- Aim for about five minutes of final pre-push checks, excluding time fixing defects. Reassess scope at that point. Investigate timeouts before retrying and narrow the check or change how it runs.
- Report what passed, failed, was unavailable or was left to CI. Publishing and deployment do not count as verification.

## Desktop verification

For real Electron verification, use a separate checkout with its own `npm ci` and scratch `AO_DATA_DIR`. Run the thin entry points, never the removed original desktop launcher. Do not symlink dependencies between checkouts or disable Electron's sandbox to make a test pass.

## Pull requests

Use a feature branch and conventional commits. Follow [.agents/skills/pr-description/SKILL.md](.agents/skills/pr-description/SKILL.md) for the PR description, verified diff counts and before/after evidence. Explain behavior changes and actual validation limits. Do not force-push shared history, merge or deploy without authorization. User-authorized draft PRs may be published incrementally while validation continues.

When authorized, publish the PR once local checks pass. If Orchestrator handles automatic review and CI notifications, ensure the PR is tracked and end the turn without polling so review can start. On a CI failure, reproduce it with the narrowest relevant check and verify the fix.
