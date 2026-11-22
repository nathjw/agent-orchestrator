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
  reject active-path conflicts, and leave existing sessions archived when restoring
  a project. Preserved automation may run again once registration is active.
  Missing repositories remain explicitly degraded.
- Order project children: orchestrator, pinned tasks, active tasks grouped by
  existing derived state, then a collapsed Completed section (Ready/Merged).
  Search and navigation must reveal their matching/selected completed task.
- Add persisted Normal/Wide/Wider/Full chat width presets affecting both transcript
  and composer, with a control only in Appearance. Unset preferences default to
  Full width. No host capability added.
- Verify relevant ordinary/thin tests, API generation, affected backend suites,
  typecheck, Linux package/audit and the actual Electron app using the isolated
  ao-desktop-dev lab. Use disposable ASB data for any mutating live checks; preserve
  user state and document platform/CI gaps. Push cohesive commits and rebuild the
  usable root artifact. Keep upstream source/tests and document merge seams.

## Implementation

- `b76780ef5b`: archived project listing and registration restoration, atomic
  active-path conflict protection, preservation tests, and generated contracts.
- `9b38975e98`: thin Archive page using the upstream session archive/restore
  browser, ordered project children, persistent chat width presets, compact
  finished thinking and an honest first-usage pending state.
- Native checks cover the actual composer box as well as its outer layout;
  the inner input-width fix is `1f3bd358bc`, recorded in CHANGES.md.

Live ASB project/session restore preserved exact stored config and conversation
history. Project restore alone left the session archived. Two bounded local-model
turns showed no reasoning before completion despite fast snapshot polling; the
UI supports live incoming deltas, but the upstream buffering layer was not
isolated. No inference configuration was changed to conceal that limitation.

See CHANGES.md and VALIDATION.md for merge seams, evidence, cleanup and platform
qualifications.

## Navigation/control follow-up

`1a61920b1e` reserves a 48px collapsed navigation column with stacked Expand,
Back and Forward buttons. The original expanded titlebar stays mounted but hidden
while collapsed, preserving history state without drawing over the main pane.
A dedicated transcript gutter keeps the upstream quick-jump rail clear at full
width; content resizing also refreshes its existing overlap check. Width selection
now belongs only to Appearance, and an unset/invalid preference defaults to Full.
Context meters expose measured counts and thin session projection uses the
Orchestrator role label without changing backend records. Native checks exercise
history round trips, rail geometry, pointer/keyboard jumps and actual readouts.
