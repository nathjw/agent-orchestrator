# Task state and mutation ownership

## Contract

A task is the consistency boundary for its lead session, additional agents,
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

- [ ] Inventory writers and characterize existing concurrency guarantees.
- [ ] Introduce task mutation ownership and eliminate stale general updates.
- [ ] Persist task lifecycle, operation progress, and generation-scoped effects.
- [ ] Route agent/input/review/queue/recovery mutations through admission.
- [ ] Implement verified completion, acceptance, and explicit reopening.
- [ ] Expose authoritative lifecycle/capabilities and simplify archive callers.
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
