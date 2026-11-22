# Session and project workflow improvements

Plan authorized 2026-11-22. Continue the private remote-only desktop and local
daemon profile. Keep upstream UI, typed HTTP boundaries and tests available;
record implementing commits and merge seams in `CHANGES.md`.

## Requested behavior

1. Expose safe archive/removal for projects and workspaces. Use the existing
   remote project DELETE operation, which stops its sessions, safely reclaims
   managed worktrees and archives registration while retaining original files
   and durable history. Confirm the affected host/project and running-session
   consequences; propagate cleanup failures without force-deleting dirty work.
2. Add explicit defaults for new general sessions: harness, enabled model,
   published effort, approvals and existing host-owned interface preference.
   Keep project-role settings authoritative inside projects. Preferences that
   are specific to this desktop remain scoped by verified host ID, following
   the existing project-template approach, rather than inventing a daemon API.
3. Put a '+' beside the host's Sessions section, including when it is empty.
   It explicitly starts a general session on that host, without inheriting the
   currently selected project's ID or falling back to local execution.
4. Make the starter prompts beneath “What do you want to work on?” configurable.
   The owner clarified that the heading stays unchanged. Use a small persisted
   desktop preference and reuse the existing suggestion/composer presentation.
5. Expose upstream agent switching in Chat. Choose the target project's matching
   role configuration when valid, otherwise an enabled runnable model and its
   actual effort options. A different harness must not inherit incompatible
   tuning from the outgoing one. Apply the same selection rules in Terminal.
6. Reproduce the reported Codex → Terminal → OpenCode → Codex failure using
   disposable sessions. Preserve the transition's durable state, source recovery
   and request/error details; repair the responsible frontend/daemon seam.
7. Replace easily missed switch errors with a persistent, prominent error notice,
   an explicit retry/cancel path where supported, and expandable diagnostic
   details (message, error code, request ID and relevant failure details).

## Sequence and verification

- Inspect upstream creation/defaults, removal and provider-switch controls first.
  Prefer additive thin-client preferences/wrappers and small optional shared seams.
- Implement and commit cohesive steps; push to the private origin as work lands.
  Do not publish upstream or enable inherited workflows.
- Run meaningful focused tests, ordinary upstream tests around changed seams,
  private boundary checks, typecheck, production packaging and artifact audit.
- Use the existing `ao-desktop-dev` isolated worktree/scratch-data workflow for
  real Electron checks, never the user's production desktop profile. Use only
  disposable ASB projects/sessions for mutation/reproduction; preserve existing
  host identity, pairings and sessions. Revoke diagnostic credentials afterward.
- Deploy any necessary daemon fixes using the existing pinned bundle workflow.
  Record exact checks, evidence, cleanup and limitations in `VALIDATION.md`.

Do not introduce permanent destructive project deletion or new database lifecycle
semantics merely to expose archive/removal. Do not restore Cloud, local desktop
execution, telemetry, browser automation or upstream auto-update capabilities.

## Codex return-switch diagnosis

The live host's Codex binary is signed in, but its AO account API returns
`CODEX_ACCOUNT_SETUP_INCOMPLETE` / `account_storage_unsafe`. The explicit AO data
root is owned by the daemon user with mode `0775`; Codex correctly refuses a
credential store beneath that writable ancestor. No account directories have
been created yet. The private profile now prepares only its own state root at
`0700`, using a non-following directory handle and an ownership check before
changing its mode. Files, repositories, parent permissions and credential safety
checks stay intact. This preparation precedes account-manager initialization.
Normal upstream builds retain their original startup behavior.

A fresh consistent backup and identity/project/session baseline were captured
under `private-update-backups/session-workflows-20261122T033516Z` before rollout.

## Implemented

- `6d2cfb6506` secures the private daemon state root before Codex account setup.
  Deployed to ASB with the existing pinned local bundle workflow; the account
  endpoint became readable while retaining host identity and baseline data.
- `3ac3eba0d7` implements the requested desktop workflows. New private modules
  own session/starter preferences, switch-default selection and archive
  confirmation. Small shared seams add role filtering, launch preference
  application, Chat tab switching and structured error presentation.
  `c5bf6c6b8c` additionally blocks implicit native defaults if every concrete
  target model is disabled or unavailable. The upstream project removal hook,
  settings editor, model catalogs and provider switch API retain ownership of
  their existing behavior.
- Native Electron fixtures cover configuration, the empty Sessions shortcut,
  starter fill without send, archive cancel/confirm, valid switch payloads and
  visibly expanded refusal details. Live disposable ASB checks completed Codex
  Chat → Terminal → OpenCode 2 → Codex. A switch during the OpenCode handoff was
  correctly refused as busy; retry after idle succeeded.

See `CHANGES.md` for merge seams and `VALIDATION.md` for exact checks, cleanup
and remaining platform/CI limitations. No API schema or database changes were
required.
