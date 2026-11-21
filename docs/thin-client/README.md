# Private desktop thin client

This is the entry point for maintaining the private remote-only desktop variant.
Read this directory before changing or merging the thin client.

- [Implementation plan](PLAN.md): intended behavior, implementation boundaries,
  and validation milestones.
- [Change ledger](CHANGES.md): what was trimmed, why, the implementing commits,
  and what to preserve when merging upstream.

## Repository and baseline

- Private repository: <https://github.com/nathjw/agent-orchestrator>.
- `origin`: the private repository. `upstream`: OrchestratorInc/agent-orchestrator.
- Initial upstream baseline: tag `v0.15.3`, commit `dec37bc994`.
- The local `thin-client` branch tracks private `origin/main`. The pre-existing
  local `main` branch is retained without rewriting it.
- GitHub does not permit a private fork of a public repository. This is an
  independent private copy retaining upstream ancestry, so Git merges still work.
- The Go daemon on the ASB host remains an unmodified upstream installation.
  Backend code, generated API contracts, and database migrations are not forked
  as part of this work.

GitHub Actions are initially disabled in the private repository. Inherited
release/publish/deploy workflows must not be enabled or executed. Local builds
are the first distribution path; any future automation must explicitly select
the thin-client checks and build without publishing upstream artifacts.

## Updating upstream

1. Start from a clean thin-client checkout. Read the plan and change ledger.
2. Fetch the desired upstream release/tag. Create an integration branch from the
   private branch, then **merge** the desired tag; retain ancestry and trimming
   commits rather than copying a source snapshot or rebasing published history.
3. Review changed shared seams, remote transport/authentication, API schema,
   component props, and build configuration against the ledger. Preserve the
   thin entry point and its disabled capabilities even if upstream adds a new
   local/cloud execution route.
4. Run the documented local checks. Confirm a desktop with no local AO daemon,
   Git checkout, harness installation, or AO account can connect to a manually
   paired upstream host. Confirm unavailable/offline hosts cannot fall back to
   local execution.
5. Append the merged upstream version, any conflict resolutions, validation,
   and implementing commit references to the ledger. Push only to `origin`.

Retain upstream source files that are excluded from the thin build rather than
mass deleting them. Smaller application bundles and smaller upstream diffs are
different goals: excluding execution code from the artifact achieves both.
