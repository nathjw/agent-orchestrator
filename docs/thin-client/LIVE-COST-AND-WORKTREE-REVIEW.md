# Live cost, worktree review and agent corrections

Status: implementation in progress. Owner-requested goal, 2026-11-24.

## Plan

1. Claude Chat: expose measured transcript cost before the first requested turn
   ends. Reuse the host's installed pricing helper and its streaming/subagent
   accounting. A transcript-derived reading must explain incomplete coverage;
   preserve Claude's final estimate when it becomes available and distinguish
   API spend from subscription value. Do not estimate tokens from visible text,
   add pricing credentials to the desktop or invoke the terminal status command.
2. Task-agent files: restore the callbacks missing from the additional-agent
   Chat surface and use the existing inspector/file viewers. Preserve the owning
   host/session and absolute file references. Test ordinary shared checkouts and
   a Git-linked worktree outside the checkout, such as `/data/<name>`. Resolve
   linked worktrees through Git's own registration and retain confinement,
   symlink checks and read-only boundaries; never allow arbitrary host paths.
3. Artifact Markdown: match Chat's body and heading scale while retaining the
   document renderer, anchors, sanitization, diagrams, math and edit workflow.
4. Agent communication: standing guidance and command reference must recommend
   `ao send --steer` for a correction to ongoing work and plain `ao send` for
   a separate follow-up after the current turn. Explain that queued messages
   cannot correct the active turn, steering support is harness-dependent, and
   `--notify` controls completion wakeups independently of delivery mode.
5. Follow-up from the owner: align the Chat input's left edge with the
   transcript at full and constrained widths, retaining the quick-jump gutter.

Keep implementation additive and record implementing commits and merge seams
here and in CHANGES.md. Run focused Go/frontend regressions, relevant complete
suites/typecheck and package audits. Review visible flows with the real thin
Electron artifact in an isolated worktree/data directory; do not use production
sessions for destructive tests or incur paid model calls for fixtures. Record
the exact native/platform and provider limitations. Build a new private daemon
bundle when needed; production activation follows the existing idle/backup
procedure and is separate from test validation.

## Initial findings

- `SessionCostMeter` already polls every five seconds during a turn. The
  installed helper deliberately defers to Claude's native total for direct or
  all-Anthropic routes, but the ACP bridge publishes that total at the result.
  Thus polling alone cannot expose first-turn spend.
- `TaskAgentSurface` creates `SessionChatSurface` without the file-opening or
  review callbacks provided by `SessionView`. Hover text is rendered even when
  the action is absent. Session workspace path resolution currently recognizes
  only the session checkout and its artifact root.
- Document Markdown uses 16px body text and headings up to 2.5em, whereas Chat
  uses 14px body text and compact headings.
- The send command reference explains steering, but common standing
  communication instructions show only a queued follow-up example.
