# Project orchestrator context controls

The thin client's orchestrator **⋮** and tab context menu offer:

- **Remind orchestrator** resends the current standing instructions to the same
  conversation. Use it after `/compact` to reinforce the orchestrator's role.
  Busy Chat sessions queue the reminder until the current turn finishes.
- **Reset orchestrator…** confirms replacement of the project's current
  orchestrator with a fresh session. It uses the configured project agent and
  standard startup instructions, preserving the prior interface through the
  existing clean-spawn flow. The old session is retired and its conversation
  history is retained; the desktop opens the new session on the same host.

These actions appear only on live remote project orchestrators. Workers,
standalone sessions and archived orchestrators do not offer them. Reset stops
the current orchestrator, so its confirmation explains the context replacement.
Replacement failures remain in the dialog and can be retried. This reuses
upstream's retirement, change-preservation and worktree cleanup behavior.

`/new` and `/clear` are hidden from Chat suggestions and rejected when typed,
including arguments and case variants. The draft stays in the composer with an
explanation. The daemon also refuses these commands in Chat send/steer paths,
including structured text, so a client cannot silently change the native
conversation identity. Terminal input retains its provider-native behavior.

Queued-message edits validate the complete replacement, including retained text
blocks, before persistence. Queue draining also validates older saved entries:
blocked entries fail with the command refusal while later safe work continues.
The final provider dispatch checks replayed input as well, so a retry cannot
forward a reset command retained by an older daemon.

## Daemon contract and merge seams

`POST /api/v1/orchestrators/{id}/remind` builds instructions on the owning daemon,
using the same current-state builder as spawn and restore. This includes project
orchestrator rules and rules files, workspace repositories, coordination/CLI
guidance, timezone and session artifact paths. The renderer does not store or
reconstruct instruction text. Normal session messaging owns delivery and queueing.
Success is `204`; invalid, missing and terminated targets retain typed error
envelopes. Hosts without the new route report an error instead of substituting
client-authored instructions. Reset uses the existing orchestrator POST with
`clean: true`, including its project launch preparation and deduplication.

Compaction and reminder remain separate operations: `/compact` is an asynchronous
provider turn and does not imply that instructions have been resent. Automatic
post-compaction reminders are intentionally omitted from this change.

Preserve the additive renderer controls, shell-hosted reset dialog, shared menu
seam, daemon instruction builder and Chat lifecycle-command guard on upstream
merges. No listener, authentication, desktop execution or IPC capability changes.
