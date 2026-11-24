# Live cost, worktree review and agent corrections

Status: implemented, validated and deployed. Owner-requested goal, 2026-11-24.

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

## Implementation and merge seams

- `0433b55d1c`: the daemon detects a running durable Chat turn and asks its
  existing Claude pricing bridge for a live reading. If the installed helper
  defers to a native total, the bridge reuses that helper's transcript scanner,
  model/rate lookup, cache tiers and funding annotations. It prices measured
  usage, including native subagents, without copying rates or guessing tokens.
  The result has `source: transcript`, is explicitly partial and refreshes on
  the existing five-second poll. A final native USD total takes over for routes
  that normally defer once the turn settles. Missing/incompatible helper
  functions fail to a redacted warning and the ordinary native fallback.
- Live cost is limited by transcript persistence: current generation may not
  yet be recorded, and unrecorded harness/web overhead is excluded. Empty or
  wholly unpriced usage is unknown, not a measured zero. The external helper's
  private functions are a version-sensitive integration: retain the guarded
  fallback and run `TestSessionCostRealHelperBeforeFirstTurnCompletes` against
  the installed module when updating it. Terminal status-line behavior remains
  untouched. [SESSION-COST.md](SESSION-COST.md) has the original boundary.
- `2885260ed1`: additional task-agent Chat and retained history now supply the
  file/review callbacks. They open the owning host's existing lead inspector
  because these agents share its checkout. Opening a normal centre file clears
  the selected agent overlay so the file is visible. Review carries a path hint;
  individual file actions retain their original absolute identities.
- The private `workspace_linked.go` service resolves external references only
  through `git worktree list --porcelain -z`, validates a live common Git
  directory, and applies filesystem-order symlink confinement on every read.
  Its optional read endpoint, `/workspace/linked-worktree?path=...`, returns the
  chosen branch's changed-file manifest. The existing file/revision routes
  serve that checkout's content and diff. Paths remain distinct from files with
  the same name in the main checkout; the session's stored workspace and branch
  never change. Read-only is enforced by both the server and file viewer, and
  absolute write requests are rejected before fingerprint/edit processing.
- `LinkedWorktreeReview.tsx` is an additive thin-only inspector view reusing
  `FileContentPane`. It includes committed, uncommitted and untracked changes
  against the session/default base, with a return to **Session checkout**.
  Another clone, unregistered/removed worktree, missing owning checkout,
  unrelated host path or symlink escape is refused. This does not add a host
  file browser, edit capability, checkout switch or desktop filesystem access.
  Normal upstream builds keep the original absolute-path boundary.
- `ad2b2c8eea`: expanded thin artifacts use 14px body text, 15px first headings,
  14px second/third headings and 12px lower headings, matching Chat. Styling is
  scoped to `ArtifactFileView`, preserving upstream document/thumbnail styling,
  semantic headings/anchors, math, diagrams and the artifact edit workflow.
  Private standing instructions and the embedded send/task-agent references
  explicitly distinguish immediate corrections (`--steer`) from queued separate
  work, include examples and explain unsupported steering and independent
  completion notifications. Fresh launches/restores receive the instructions;
  already-running native agents retain their loaded context.
- `37cfdfb225`: the composer dock now reserves the same right-hand quick-jump
  gutter as the transcript. Both columns therefore share their centre and
  edges at Normal, Wide, Wider and Full width. The Appearance picker and
  quick-jump rail are retained. `3462f3c305` and `5c4bf7fc5d` add native workflow
  and geometry verification; `c063420f99` retains the original unsaved-default
  assertion as well as all four alignment checks, waits for the inspector to
  settle and uses accessible activation in the focused fixture window.

No migration, dependency version, agent runtime patch, listener/authentication,
local desktop execution or telemetry changes are needed. The new daemon bundle
reuses the security-refreshed ACP/tmux runtime from `42bc9826e9`.

## Delivery

The root desktop is rebuilt and audited; restart it with `./run-thin-client.sh`.
Production ASB runs daemon source `3462f3c305` after an idle check and consistent
backup. Every baseline record, session tuning, project configuration, app
settings, artifact hash and host identity is preserved. Running-executable
identity, readiness, authenticated-listener rejection and the existing desktop
SSH forward pass. [DAEMON.md](DAEMON.md#live-cost-and-linked-worktree-rollout-2026-11-24)
records provenance and the backup. [VALIDATION.md](VALIDATION.md#live-claude-cost-worktree-review-and-chat-polish-2026-11-24)
records test/native evidence and exact limitations.
