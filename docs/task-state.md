# Task state and mutation ownership

## Contract

A worker task is the consistency boundary for its lead session, additional agents,
execution obligations, and owned resources. Agent activity, delivery outcome,
task lifecycle, and resource cleanup are separate facts. Display status remains
a projection of those facts.

The task lifecycle is open, completed, or archived. Completion means delivery
has been accepted under the task's completion policy, admitted work has settled,
owned execution is confirmed stopped, and new execution requires reopening.
A merged PR, an idle agent, a completed turn, and a worker's done report are
evidence; none independently establishes this invariant. Uncertain runtime or
delivery evidence cannot establish completion.

All mutations resolve the root task and enter the same context-aware mutation
coordinator. Competing mutations wait and revalidate after admission. Reads see
committed state without waiting for external effects. Different tasks progress
independently. Narrow database writes use revision and generation conditions.

Long operations persist their ownership and phase before performing effects.
They release physical locks during provider, process, filesystem, and Git I/O.
Matching acknowledgements and cancellation commands may advance the owning
operation while unrelated mutations wait. Restart recovery resumes recorded
intent; a timeout is not evidence that an external effect failed or a process
stopped. Exact request retries return the recorded outcome.

Archiving a completed task uses its lifecycle guarantee. Explicitly archiving
an open task first stops its work. History and artifacts survive archival.
Workspace cleanup is independent, generation-scoped, and preserves dirty
worktrees. Restore reveals a task without launching execution; resume is a
separate command. New human work can reopen and submit atomically. Automation
must retain queue, pause, lock, and correlation ownership when requesting a new
work epoch.

## Implementation sequence

- [x] Inventory writers and characterize existing concurrency guarantees.
- [ ] Introduce task mutation ownership and eliminate stale general updates.
- [x] Persist task lifecycle, operation progress, and generation-scoped effects.
- [ ] Route agent/input/review/queue/recovery mutations through admission.
- [x] Implement verified completion, acceptance, and explicit reopening.
- [x] Expose authoritative lifecycle/operations and simplify archive callers.
- [ ] Remove obsolete paths and complete restart, race, API, and UI validation.

Keep the specialist Chat, interface-handoff, queue, coordination, checkpoint
pause, and review state machines. Their task-affecting transitions use the
coordinator; their provider-specific behavior stays in the existing adapters.
SQLite triggers continue to own change-log emission.

## Verification

Exercise competing archive/send, child-create/archive, stop/late-event,
restore/cleanup, and metadata/lifecycle writes with controlled barriers. Verify
cancelled waiters release admission, unrelated tasks remain independent, and
unknown probes preserve uncertainty. Inject failure before and after each
external effect and durable commit. Verify exact retries and stale-generation
rejection. A completed task must have no path that can start work without first
committing its reopen transition.

## Migration progress

The foundation adds a root-task FIFO gate, revision-checked session writes,
transactional session reducers, and durable workflow/operation/member records.
Lifecycle activity observations use generation-checked admission so the owning
operation can drain execution without deadlocking on its acknowledgements.
Operation requests are idempotent, only one active operation may own a task,
and uncertain stops retain ownership for recovery. Stop receipts name the
reserved runtime/controller generation and are revalidated at commit.

The production command adapter now stops lead and child execution, side chats,
reviewers, previews, shells, and non-spared containers before committing stop
receipts. Confirmed completion freezes execution. Archive of completed tasks
commits without another runtime inventory. Explicit stop-and-archive settles
owned pauses and callback obligations after shutdown. Restore reveals history;
explicit resume reopens a completed task and recreates a missing workspace.
Runtime exit leaves worker lifecycle open; general session updates cannot change
the archive projection. Stop retries retain the exact terminal handle until their
receipt is durable. Review-panel, callback-dispatch and preparation claims also
validate task admission in the writer transaction.
Cleanup commits against its captured generation. Startup recovery resumes
recorded intent after persistent-host reconciliation.

The API exposes task lifecycle and operation identity on sessions, plus
`GET/POST /sessions/{id}/workflow` and `POST /sessions/{id}/workflow/recover`.
Commands carry a request ID and expected aggregate revision. Completion accepts
`accepted` for explicit acceptance or `prs_settled` for the daemon's completion
sweep; both still require quiescence and confirmed shutdown. The CLI exposes
`ao session workflow <id> [command]`. The task menu offers acceptance and recovery;
bulk archive selects durable completed tasks and uses the conditional archive
endpoint. It does not inspect every agent or infer completion from display state.

The migration remains a draft. Remaining work includes the final inventory of
legacy termination/projection and specialist mutation paths, comprehensive
startup/concurrency coverage, desktop evidence, full validation, automated review,
and fixes before merging. The foundation and command integration must not be
treated as proof that every writer has been migrated.

Lock order is task admission, service lifecycle mutex, then storage writer
mutex. Waiting for a launch publication happens before task admission. Provider
I/O, runtime stops, and notification delivery must not run under the short task
lock. Durable ownership contexts are checked on every acquisition; retaining
one after operation completion does not authorize another write.

Project orchestrator conversations retain their dedicated controller ownership
and restoration workflow. They use the same mutation gate and revision checks,
but do not acquire the worker-task completed lifecycle.
