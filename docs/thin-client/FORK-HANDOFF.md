# OpenCode and DSH session forks and interface handoff

Status: investigation and implementation in progress. This is the plan and
evidence index for the owner's fork/handoff goal. Add implementing commits,
provider versions, experiment results and merge seams as work lands.

## Outcome and constraints

- Fix OpenCode forks that reject the destination working directory.
- Preserve conversation context when switching OpenCode between Chat and
  Terminal; use native export/import relocation if direct resume is insufficient.
- Establish and implement DSH cloning and bidirectional interface handoff where
  the installed provider can preserve history reliably.
- Retain the original session and its working directory. A fork gets an
  independent identity bound to its own workspace. Never relax directory
  ownership validation or resume a child against its parent's checkout.
- Reuse the existing daemon fork/handoff contracts, source-dispatch fence,
  durable transition journal, replay verification and rollback. One controller
  owns a conversation at a time. Native identity/history must be proved before
  reporting a successful migration; a new empty prompt is insufficient.
- Keep provider processing on ASB and keep credentials/transcripts out of
  logs. Do not add desktop execution or widen the thin client's network/IPC
  boundary. Prefer provider APIs/commands over direct database mutation.

## Work sequence

1. Inspect the installed provider commands, ACP capabilities, native history
   storage and AO's existing adapters. Reproduce faults in disposable workspaces
   and homes/data stores; never experiment on the user's real conversations.
2. Test native fork, cross-workspace resume and Chat/Terminal round trips. Seed
   synthetic markers and verify context, source immutability, target cwd and
   continuation after restart. Clearly distinguish native support from any
   adapter migration and record limits on historical-turn forks.
3. Implement the smallest provider-specific hooks at the existing daemon
   boundaries. Add meaningful tests for ownership, isolation, history,
   cancellation/retries and failed handoff recovery. Preserve unrelated upstream
   provider code and capability checks.
4. Exercise the full daemon API on ASB with local DeepSeek. Build/deploy the
   private daemon and rebuild the thin client only as required. Verify retained
   real instance identity/session IDs and record exact commits/artifact hashes
   in CHANGES.md, DAEMON.md and VALIDATION.md.

## Initial evidence

- Installed ASB providers: OpenCode `v2.1.4`, DSH `0.2.2-rc.5`.
- OpenCode 2 uses an AO-isolated XDG data home in both ACP and Terminal.
  Its CLI exposes `session export` and `session import`; older OpenCode 1 uses
  different commands and must remain isolated from the major-two store.
- The shared ACP fork currently sends the destination cwd when asking to fork
  the source. AO already has a `ChatWorkspaceForker` contract for providers whose
  conversations are tied to a working directory. This is the candidate seam,
  pending a live cross-workspace reproduction and verification.
- The OpenCode 2 and DSH Terminal adapters do not yet declare the
  `AgentInterfaceHandoff` identity contract. Restore argv alone does not prove
  compatible native history. Provider experiments will determine which identity,
  replay and storage hooks are needed.
