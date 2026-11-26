# Additional task agents

## Accepted scope

A task keeps its existing main agent and automated reviewer. Users may add named,
independent agent sessions beneath it, using the task's existing checkout. These
sessions receive their own prompt, harness, model, effort, permission mode and
interface; no main-agent transcript or reviewer brief is copied.

Standalone sessions under **Sessions** support the same **+ Agent** tabs. They
share the main session's scratch folder and use the normal session start screen,
seeded by that host's Session defaults. Chat and Terminal, rename, fork, lock,
archive/restore and retained history behave like project task tabs. Extra tabs
stay beneath their main session; their registered deliverables appear in the
standalone Artifacts library. Archiving the main session stops and archives its
agents before cleanup, and explicit permanent deletion includes their histories.

This needs an updated private daemon on each connected host, including migration
`20261126145606325_standalone_session_agents.sql`. The additive migration changes
the parent trigger to compare NULL project owners safely; existing project
ownership, active-parent and ready-workspace checks remain in force. The desktop
keeps standalone artifacts usable on older hosts that reject standalone rosters.
No API shape, local execution capability or automatic coordination is added.

Archive stops an additional agent and hides its tab without removing its history.
Restore reveals it without starting it. Lock is independent of archive, stops the
agent, cancels pending work and prevents input, automatic wake, resume and settings
or controller changes. Explicit Unlock leaves it stopped; it never replays work.
These actions are enforced by the daemon, including after restart.

The checkout is shared deliberately: concurrent agents can edit the same files.
Additional agents never own or clean up that checkout or its branch, claim the
parent's PR, run its automatic review workflow, or appear as separate board tasks.
The parent task remains the context bearer. Agents may discover and address extra
sessions explicitly; no automatic coordination is introduced.

## Implementation approach

1. Add durable parent association, archive/lock facts and terminal history, using
   a new migration and narrow store writers. Reuse ordinary session/controller
   identities and history rather than launch-scoped `/btw` conversations.
2. Extend session lifecycle at existing admission and workspace boundaries. Stop
   and fence work before completing archive/lock; fail closed if shutdown cannot
   be confirmed. Preserve terminal output before stopping its runtime. Guard
   automatic dispatch as well as HTTP/UI entry points.
3. Expose task-agent create/list/manage operations through the daemon API and CLI.
   Keep stable IDs and idempotent state transitions for future workflow tools.
4. Add named task subtabs using the existing Chat and Terminal surfaces, creation
   settings and archived history controls. Keep main/reviewer behavior intact.
5. Test storage, shared checkout ownership, admission/queue races, restart and
   read-only history behavior, then verify the real isolated Electron app. Build
   and deploy the private daemon only after validation and a database backup.

Future deterministic workflows are out of scope. Activity/idle/locked states are
lifecycle facts, not a new definition of workflow success.

## Merge guidance

Keep the association and management behavior in additive task-agent files, with
small hooks in session creation, input admission, workspace cleanup, task tabs and
list projections. Preserve upstream workflow and side-chat implementations. API
and sqlc artifacts must be regenerated together with their sources. Implementing
commits and validation/deployment evidence belong below and in CHANGES.md.

## Implementation ledger

- `5d401b7f53`: plan recorded before implementation; shared checkout and explicitly
  reversible locking accepted by the user.
- `4842b67b2a`: durable association, shared-checkout lifecycle, admission/dispatch
  fences, Chat queue cancellation, Terminal snapshots, daemon API/CLI and thin UI.
- `6512fdce73`: native review corrected the tab content to use the original
  interactive tab component and quieted the normal stopped-controller warning
  for deliberately read-only history. `57755834ec` scopes the native smoke's
  agent Archive selector separately from the sidebar.
- `c67be42633`: resolves explicit extra-agent links with a host-scoped direct
  session read, since extras are intentionally absent from sidebar/board lists.
  The native fixture includes the normal Git project fields and waits for menu
  exit before the next click.
- `70c28c4b5e`: sibling forks retain conversation context but borrow the live
  checkout, with no file seeds or branch restoration. Main-agent/orchestrator
  standing instructions and the installed CLI guide describe explicit discovery,
  creation, transcript reads and messaging. `44a3902f20` preserves the fork through
  the session service as well as Session Manager; the real-provider test caught
  this previously cleared callback.
- `aaea371fc2`: extra agents use the actual `NewChatPage` start screen, a name
  field and the normal model/effort/permissions/interface controls. Tab menus,
  harness avatars/activity spinners, shared interface handoff and a composer-free
  locked history replace the bespoke form and toolbar.

## Using the feature

Open a project task and choose **+ Agent** in its tab strip. Choose a tab name,
harness, model, effort, permissions and starting interface. Instructions can be
left empty for a fresh conversation. The project's worker settings seed the
controls; changes apply only to that extra agent.

Each additional tab has a **⋯** menu for Rename, Fork agent, Switch to Chat or
Terminal, Resume, Lock/Unlock and Archive/Restore. The harness icon becomes a
spinner while working. Fork creates another tab beneath the same task, retaining
the latest settled conversation and settings. It shares the current checkout;
it never restores files from an earlier turn into other agents' workspace.
Older-turn forks are therefore unavailable for these tabs. The
**Archived** toggle reveals archived tabs. Unlock and Restore do not start an
agent; use the explicit Resume action afterwards. A terminated session uses the
existing explicit restore-and-launch path when Resume is requested. Failed
starts retain their diagnostic history; they do not block archiving the parent.
Links to additional sessions open their parent task with the relevant tab selected.

Archive of a parent task stops and archives its extras before cleanup. A stop
that fails retains the input fence and pins the checkout until confirmed; retry
with **Retry stop** or explicitly unlock after shutdown is confirmed. A durable
stop-pending flag also protects against a native exit notification arriving before
shell-terminal teardown completes. Permanent deletion of a task
includes its attached histories. Automatic archive expiry excludes tasks with
additional histories, so a locked tab is not silently deleted by that policy.

Terminal history is a bounded screen/scrollback snapshot taken before shutdown:
up to 10,000 lines from the runtime, accumulated across launches and capped at
2 MiB per additional agent. It is stored in SQLite and readable after daemon
replacement. Chat history continues to use the existing durable conversation
store. A terminated runtime that was already lost cannot supply a new snapshot.

The checkout is shared: locking one tab stops its agent; other agents can still
edit the task's files. It does not freeze the repository or create a separate
filesystem security boundary.

Examples from the sandbox's existing authenticated/loopback CLI environment:

```bash
ao task-agent create TASK_ID --name 'Cross check' --agent opencode-v2 \
  --mode chat --effort max --permissions bypass-permissions \
  --prompt 'Review concurrency only; report findings here'
ao task-agent list TASK_ID
ao session get EXTRA_ID --transcript 50 --json
ao send --session EXTRA_ID --message 'Check the cancellation path too'
ao task-agent lock EXTRA_ID
ao task-agent unlock EXTRA_ID
ao task-agent archive EXTRA_ID
ao task-agent restore EXTRA_ID
ao task-agent terminal-history EXTRA_ID
```

The main agent and orchestrator can use these commands when asked. No roster,
transcript, review result or completion prompt is injected automatically.

## Upstream merge seams

- Persistence is additive: `task_agents.sql`, its migration and store methods;
  session insertion/read projections carry the association. The existing SQLite
  kind constraint stays intact: storage uses the worker subtype and the domain
  reads it as `task_agent`. Narrow writers preserve flags against stale controller
  updates. Existing session triggers emit CDC.
- `session_manager/task_agents.go` owns management, parent validation, retained
  Terminal output and stop recovery. Small hooks in spawn, restore, cleanup and
  input admission establish non-ownership and fence execution.
- Interface/account transitions use the same exclusive admission while claiming
  their existing transition, preventing a lock racing a controller replacement.
- Chat's final controller dispatch and start checks consult durable flags, as do
  the session API mutation guard and Terminal input lease. Shutdown cancels queued
  work before Unlock can expose the session again. Scoped shell terminals are
  closed during management; shell/cue launch resolution checks the same durable
  gate, including the parent task's archive state.
- Root list projections, PR discovery and PR claims exclude extras. Project
  teardown stops extras before dispatching parent kills. Explicit deletion clears
  child history references and preserves account usage and session number floors.
- `frontend/src/thin-client/renderer/TaskAgents.tsx` owns the UI. `SessionView`
  contributes the existing tab strip and surfaces; `TaskComposer` adds an optional
  parent target, bypassing speculative worktree creation. Existing creation and
  main/reviewer behavior remains the default when no parent target is present.
- `NewChatPage` accepts an optional embedded task-agent target and name, with
  its own host/parent-scoped draft. It uses the ordinary creation controller,
  readiness checks and idempotent retries. `ChatWorkspace` has optional welcome
  fields and composer hiding; ordinary callers keep their existing behavior.
- `TabMenuSpec` accepts explicit custom entries without running unrelated
  main-session hooks. Extras use the normal `SessionPaneTab`, fork-options and
  `useSessionInterfaceSwitch`; preserve their host scope and transition fences.
- Both session-service and Session Manager spawn admission must preserve the
  native fork callbacks. Manager validates that source and destination share a
  parent and holds the source input lease through copying. Shared forks skip
  seed capture/application, inherited-change cleanup and starting-file restore.
- `effortOverride` on spawn distinguishes an explicit empty/provider-default
  effort from omission; nonempty effort retains the existing API behavior.

No workflow engine, automatic extra-agent reviewer, local desktop process
launcher or Cloud capability is introduced.
