# Thin-client change ledger

This file is the maintenance record for future upstream merges. Entries below
must reference the commit that implements the described trim, not merely the
documentation commit. See [the plan](PLAN.md) for the intended milestones.

## Baseline

- Upstream: `v0.15.3` / `dec37bc994`.
- Private origin: `nathjw/agent-orchestrator`; public source retained as `upstream`.
- Implementation ledger: no trims applied when this file is first committed.

Subsequent entries will include implementing commit, affected paths, removed
behavior, reused upstream boundaries, tests, known limitations, and merge notes.

## Plan and account-free host transport

- Plan commit: `7651f5b3cc` (`docs: plan remote-only desktop thin client`), pushed
  before implementation.
- Implementing trim: `19506ff5d2` (`feat: add account-free thin client host connections`).
- Paths: `frontend/src/thin-client/hosts.ts` and its tests.
- Removes dependency on `remotes-main.ts`'s AO account requirement, account host
  directory, and local-daemon identity. Does not fabricate a Cloud session.
- Reuses upstream `remote-request`, `remote-registry`, `remotes-store`, and
  password-free renderer views. Preserves per-device token exchange, exact
  host identity/version checks, credential downgrade restrictions, and retry
  after spending a one-time pairing code.
- Validation: 6 new tests, plus existing request/registry/store/IPC suites;
  72 tests passed across 5 files.
- Merge note: review upstream changes to pairing, device token rollback/revoke
  behavior, registry lifecycle, and credential storage against this adapter.
