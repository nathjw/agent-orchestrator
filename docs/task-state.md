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

- [x] Inventory writers and characterize existing concurrency guarantees.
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

## Migration progress

The foundation adds a root-task FIFO gate, revision-checked session writes,
transactional session reducers, and durable workflow/operation/member records.
Lifecycle activity observations use generation-checked admission so the owning
operation can drain execution without deadlocking on its acknowledgements.
Operation requests are idempotent, only one active operation may own a task,
and uncertain stops retain ownership for recovery. Stop receipts name the
reserved runtime/controller generation and are revalidated at commit.

The durable lifecycle is not yet exposed or used to replace archive decisions.
The remaining migration must connect production commands and recovery, admit
all task-affecting specialist writers, fence new execution after completion,
and make `is_terminated` a projection of archival. Until that migration is
complete, the existing archive guards remain necessary.

Lock order is task admission, service lifecycle mutex, then storage writer
mutex. Waiting for a launch publication happens before task admission. Provider
I/O, runtime stops, and notification delivery must not run under the short task
lock. Durable ownership contexts are checked on every acquisition; retaining
one after operation completion does not authorize another write.
