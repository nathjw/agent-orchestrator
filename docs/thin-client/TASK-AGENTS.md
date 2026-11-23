# Additional task agents

## Accepted scope

A task keeps its existing main agent and automated reviewer. Users may add named,
independent agent sessions beneath it, using the task's existing checkout. These
sessions receive their own prompt, harness, model, effort, permission mode and
interface; no main-agent transcript or reviewer brief is copied.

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

- Plan: recorded before implementation; shared checkout and explicitly reversible
  locking accepted by the user. Implementation and validation are in progress.
