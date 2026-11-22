# Conversation and navigation improvements

Authorized 2026-11-22. Keep changes additive and preserve the remote-only desktop
and private daemon boundaries. Record implementing commits in CHANGES.md.

- Preserve live, automatically opened provider thinking; group multiple completed
  thinking activities per turn under one counted disclosure, leaving live text,
  answers, questions and errors accessible.
- Trace context usage from ACP notifications through daemon state and the UI.
  Show provider-reported measurements as available; do not invent token counts.
- Reuse the upstream session archive/restore UI. Add narrowly scoped archived
  project listing and registration restoration through the daemon service/store
  and generated API. Keep project configuration/repository associations/history,
  reject active-path conflicts, and never restart agents merely by restoring a
  project. Missing repositories remain explicitly degraded.
- Order project children: orchestrator, pinned tasks, active tasks grouped by
  existing derived state, then a collapsed Completed section (Ready/Merged).
  Search and navigation must reveal their matching/selected completed task.
- Add persisted Normal/Wide/Wider/Full chat width presets affecting both transcript
  and composer, with a control in Chat and in Appearance. No host capability added.
- Verify relevant ordinary/thin tests, API generation, affected backend suites,
  typecheck, Linux package/audit and the actual Electron app using the isolated
  ao-desktop-dev lab. Use disposable ASB data for any mutating live checks; preserve
  user state and document platform/CI gaps. Push cohesive commits and rebuild the
  usable root artifact. Keep upstream source/tests and document merge seams.
