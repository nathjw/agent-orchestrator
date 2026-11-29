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
coordinator. Commands may wait and revalidate after admission. Shared observers
and callers retaining service leases reject an active durable owner and retry
later; they must not wait for recovery while holding another resource. Reads see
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
separate command. New human work explicitly reopens a completed task before submission. Automation
must retain queue, pause, lock, and correlation ownership when requesting a new
work epoch.

## Implementation sequence

- [x] Inventory writers and characterize existing concurrency guarantees.
- [x] Introduce task mutation ownership and eliminate stale general updates.
- [x] Persist task lifecycle, operation progress, and generation-scoped effects.
- [x] Route agent/input/review/queue/recovery mutations through admission.
- [x] Implement verified completion, acceptance, and explicit reopening.
- [x] Expose authoritative lifecycle/operations and simplify archive callers.
- [x] Remove obsolete archive eligibility paths and exercise restart, race, API, and UI behavior.

Keep the specialist Chat, interface-handoff, queue, coordination, checkpoint
pause, and review state machines. Their task-affecting transitions use the
coordinator; their provider-specific behavior stays in the existing adapters.
SQLite triggers continue to own change-log emission.

Reopening records a delivery cutoff. Automatic completion requires a merge after
that cutoff, using the same typed-time predicate for candidate selection and
command validation. Refreshing or discovering an older merged PR does not accept
new work. Automatic merge archival runs the same aggregate completion command
before archiving; it never substitutes an unconditional stop for acceptance.
Explicit acceptance remains available. Automatic merge archival has a 30-second
deadline covering lookup, workflow admission and shutdown; post-archive workspace
cleanup proceeds in the background so it cannot hold up the serial SCM poll.
Background SCM observations
return a retryable ownership conflict instead of waiting for an uncertain task
stop, allowing unrelated tasks to keep refreshing. Branch-state reconciliation
and runtime reaping follow the same skip-and-retry policy, retaining generation
and transaction-time ownership checks. History deletion returns an ownership
conflict and preserves queue holds.

Completion counts outstanding checkpoint delivery callbacks before taking
ownership, even when their wake receipt is initially unavailable. A later
delivery failure cannot turn that ignored obligation into a callback blocked
by its own completion operation. Stopped or missing Chat controllers may pass
the intake/queue fence, but completion still requires confirmed provider
shutdown; unavailable host evidence retains recovery ownership.

Explicit stop drains admitted provisioning and its rollback before claiming
durable task ownership, so rollback writes cannot deadlock on that owner. A
versioned command whose preparation changes the aggregate revision must be
retried with fresh facts. Confirmed stop receipts close their execution generation
to late activity/provider callbacks while remaining members stop. Already-reaped
children skip unavailable terminal-history capture but still require shutdown
confirmation. A successful spawn rollback clears obsolete launch identity only
after both runtime and workspace destruction are confirmed.

Terminal sends and raw terminal frames persist a generation-scoped input receipt
before bytes leave the daemon. Automatic terminal protocol reports (focus,
device, cursor and colour replies) do not represent work and do not create these
receipts; mixed report/typed data remains input. Returning from the write records a timestamp but
does not certify completion; a newer idle observation is required. Unfinished
receipts survive restart. If the writer was interrupted, an explicit agent exit
or a new runtime generation supplies the missing boundary. The upgrade marks
older live TUI sessions as unverified because their writes were not journaled;
existing completed tasks and stopped sessions retain their established state.
Finished receipts compact to one watermark per generation, while concurrent
unfinished writes remain individually tracked.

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
owned pauses and callback obligations after shutdown. This includes outbound
checkpoint callbacks whose delivery to another task is still unfinished. A
persisted suppression flag prevents late failures or dispatcher retries from
reviving those callbacks, including after restore/reopen; the other task's
admitted delivery and outcome remain intact. Callback-free queue inputs retain
their failure/retirement reason, so archival cannot bypass normal queue recovery.
Normal completion still waits for
unsuppressed callback obligations. Restore reveals history;
explicit resume reopens a completed task and recreates a missing workspace.
The inspector keeps this manual Resume action available for completed history;
opening that history does not automatically resume it.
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
endpoint. Explicit root history deletion also reaches its existing archive,
shared-history and cleanup checks. It does not inspect every agent or infer completion from display state.

## Mutation boundaries

| Writer | Admission and durable check |
| --- | --- |
| Session metadata, artifacts, import/workspace facts | Root gate; transaction-time operation ownership; fresh reducer or revision CAS |
| Child creation, input, controller/provider replacement, native review and preview starts | Execution admission rejects completed/archived roots and active operations; generation checks retain specialist ownership |
| Chat delivery reservations, coordination dispatch and interface handoff | Existing specialist CAS plus task execution checks in the claim transaction |
| Runtime reaper observations | Nonwaiting durable-owner admission, then matching launch/revision checks; busy tasks retry next tick |
| Provider observations | Root gate and matching launch/controller generation; closed tasks ignore late projections |
| SCM/branch-state observations and history deletion | Short root gate and transaction-time ownership; reject durable owners without waiting, preserve independent deletion checks |
| Review, pause and coordination settlement receipts | Short physical gate and existing receipt CAS; may drain admitted work while an operation owns the task |
| PR ownership transfer | Ordered gates for both task roots, then identity and operation checks in one transaction |
| History deletion | Root gate and operation checks in each bounded transaction; final archive/shared-history check |
| Search index, usage/account aggregates and retained conversation history | Derived/history stores keep their existing transactions; they cannot start execution or publish task lifecycle |

Ordered multi-root admission is explicit; nested callers cannot expand their
claimed set. Store views share the same gate instead of copying its mutex.
Side-provider descriptors persist their parent task, so shutdown also finds
providers left behind by an earlier daemon. A missing descriptor or unknown
probe does not establish shutdown unless its process and ownership lock are
confirmed absent. Preview starts recheck task admission after acquiring their
resource operation lock. Task stop uses a separate confirmed preview shutdown
path: launch intent is journaled before project code executes, then replaced
with its PID and identity. Failed journal writes refuse launch or trigger
confirmed rollback; clearing stop evidence also requires a successful write. A
crash before the PID update leaves durable uncertain intent. The pre-launch
kernel boot identity permits recovery after a positively identified later boot;
same-boot restart or unavailable boot evidence never proves absence. Retained
process-group obligations survive root exit, ordinary stop, status expiry and
daemon restart. Within the same boot, a successful Unix process inventory must
show no live group members before completion can commit. Failed probes or unreadable
ownership records retain recovery ownership. Confirmation never signals an
orphan through a possibly recycled root PID. Windows preview launches are refused
before process creation because descendant shutdown cannot yet be confirmed on
that platform; a rejected launch creates no obligation and cannot trap archival.
Previously recorded uncertain obligations remain protected.

Task container shutdown uses strict enumeration and post-removal confirmation.
A missing Docker executable is distinct from an unreachable endpoint: connection
failures, timeouts and retained containers require recovery before completion or
workspace cleanup. Opportunistic reaping retains its best-effort policy.
Artifact output repair and version capture defer tasks with durable ownership
instead of waiting under their shared reconciliation locks. Session Get/List
responses keep successfully observed artifact files while that metadata repair
is deferred; pending recovery does not make readable artifacts disappear. Request replay checks
the original task and command fingerprint before preparation can cancel work.

The previous bulk-archive eligibility walker has been removed. The conditional
archive endpoint checks the durable completed lifecycle. HTTP input fences admit
explicit root lifecycle commands while continuing to reject input and child
reopening that would bypass their lock or queue ownership.

Validation includes controlled mutation races, independent store connections,
restart/uncertain-stop retries, persistent side-provider shutdown, late provider
projections, API admission and actual isolated Electron acceptance, bulk archive,
and history restore. Full frontend and affected backend suites accompany these
checks. Host-specific full-suite limitations and review results belong in the PR
rather than being presented as passing checks here.

Lock order is task admission, service lifecycle mutex, then storage writer
mutex. Waiting for a launch publication happens before task admission. Provider
I/O, runtime stops, and notification delivery must not run under the short task
lock. Durable ownership contexts are checked on every acquisition; retaining
one after operation completion does not authorize another write.

Project orchestrator conversations retain their dedicated controller ownership
and restoration workflow. They use the same mutation gate and revision checks,
but do not acquire the worker-task completed lifecycle.
