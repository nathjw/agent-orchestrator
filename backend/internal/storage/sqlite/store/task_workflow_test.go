package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/automations"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	"github.com/stretchr/testify/require"
)

func taskWorkflow(t *testing.T, s *sqlite.Store, id domain.SessionID) domain.TaskWorkflow {
	t.Helper()
	task, found, err := s.GetTaskWorkflow(t.Context(), id)
	if err != nil || !found {
		t.Fatalf("workflow: found=%v err=%v", found, err)
	}
	return task
}
func advanceTask(t *testing.T, s *sqlite.Store, op domain.TaskOperation, phase domain.TaskOperationPhase) domain.TaskOperation {
	t.Helper()
	next, err := s.AdvanceTaskOperation(t.Context(), op.ID, op.Revision, phase, "", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func TestTaskOperationOwnsRootAndRetriesExactRequest(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "task")
	parent, err := s.CreateSession(t.Context(), sampleRecord("task"))
	if err != nil {
		t.Fatal(err)
	}
	child := sampleRecord("task")
	child.TaskParentID = parent.ID
	child, err = s.CreateSession(t.Context(), child)
	if err != nil {
		t.Fatal(err)
	}
	before := taskWorkflow(t, s, parent.ID)
	if got := taskWorkflow(t, s, child.ID); got.TaskID != parent.ID {
		t.Fatalf("child task: %+v", got)
	}
	if _, err = s.UpdateSessionModel(t.Context(), child.ID, "new-model"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.BeginTaskOperation(t.Context(), parent.ID, "stale", domain.TaskComplete, "accepted", before.Revision, time.Now()); !errors.Is(err, domain.ErrTaskChanged) {
		t.Fatalf("stale aggregate: %v", err)
	}
	before = taskWorkflow(t, s, parent.ID)
	op, created, err := s.BeginTaskOperation(t.Context(), child.ID, "request", domain.TaskComplete, "accepted", before.Revision, time.Now())
	if err != nil || !created {
		t.Fatalf("begin: created=%v err=%v", created, err)
	}
	retry, created, err := s.BeginTaskOperation(t.Context(), parent.ID, "request", domain.TaskComplete, "accepted", before.Revision, time.Now())
	if err != nil || created || retry.ID != op.ID {
		t.Fatalf("retry: %+v created=%v err=%v", retry, created, err)
	}
	if _, _, err = s.BeginTaskOperation(t.Context(), parent.ID, "request", domain.TaskStopAndArchive, "accepted", before.Revision, time.Now()); !errors.Is(err, domain.ErrTaskRequestConflict) {
		t.Fatalf("changed retry: %v", err)
	}
	current := taskWorkflow(t, s, parent.ID)
	if current.Operation == nil || current.Operation.ID != op.ID {
		t.Fatalf("owner: %+v", current)
	}
	if _, _, err = s.BeginTaskOperation(t.Context(), parent.ID, "other", domain.TaskComplete, "accepted", current.Revision, time.Now()); !errors.Is(err, domain.ErrTaskOperationActive) {
		t.Fatalf("competing owner: %v", err)
	}
	members, err := s.ListTaskOperationMembers(t.Context(), op.ID)
	if err != nil || len(members) != 2 {
		t.Fatalf("members=%+v err=%v", members, err)
	}
	op = advanceTask(t, s, op, domain.TaskOperationDraining)
	op = advanceTask(t, s, op, domain.TaskOperationStopping)
	op = advanceTask(t, s, op, domain.TaskOperationRecovery)
	if _, err = s.AdvanceTaskOperation(t.Context(), op.ID, op.Revision, domain.TaskOperationCancelled, "", time.Now()); err == nil {
		t.Fatal("cancel released uncertain stop")
	}
	owners, err := s.ListActiveTaskOperations(t.Context())
	if err != nil || len(owners) != 1 || owners[0].ID != op.ID {
		t.Fatalf("recoverable owners=%+v err=%v", owners, err)
	}
}

func TestTaskCompletionRequiresReceiptsForEveryGeneration(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "task")
	rec := sampleRecord("task")
	rec.Metadata.RuntimeLaunchID = "launch-1"
	rec, err := s.CreateSession(t.Context(), rec)
	if err != nil {
		t.Fatal(err)
	}
	task := taskWorkflow(t, s, rec.ID)
	op, _, err := s.BeginTaskOperation(t.Context(), rec.ID, "complete", domain.TaskComplete, "accepted", task.Revision, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	op = advanceTask(t, s, op, domain.TaskOperationDraining)
	op = advanceTask(t, s, op, domain.TaskOperationStopping)
	ownerCtx, err := s.TaskOperationContext(t.Context(), op.ID)
	if err != nil {
		t.Fatal(err)
	}
	members, err := s.ListTaskOperationMembers(t.Context(), op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ConfirmTaskMemberStopped(t.Context(), members[0], op.Revision); !errors.Is(err, domain.ErrTaskStopUnconfirmed) {
		t.Fatalf("active receipt: %v", err)
	}
	rec = reloadSessionRecord(t, s, rec.ID)
	rec.Activity.State = domain.ActivityExited
	if err = s.UpdateSession(ownerCtx, rec); err != nil {
		t.Fatal(err)
	}
	wrong := members[0]
	wrong.RuntimeLaunchID = "launch-0"
	if err = s.ConfirmTaskMemberStopped(t.Context(), wrong, op.Revision); !errors.Is(err, domain.ErrTaskStopUnconfirmed) {
		t.Fatalf("old receipt: %v", err)
	}
	if err = s.ConfirmTaskMemberStopped(t.Context(), members[0], op.Revision); err != nil {
		t.Fatal(err)
	}
	op = advanceTask(t, s, op, domain.TaskOperationCommitting)
	// Even a receipt that was valid when recorded cannot settle another launch.
	rec = reloadSessionRecord(t, s, rec.ID)
	rec.Metadata.RuntimeLaunchID = "launch-2"
	if err = s.UpdateSession(ownerCtx, rec); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CommitTaskOperation(t.Context(), op.ID, op.Revision, time.Now()); !errors.Is(err, domain.ErrTaskStopUnconfirmed) {
		t.Fatalf("changed generation committed: %v", err)
	}
	if task = taskWorkflow(t, s, rec.ID); task.Lifecycle != domain.TaskOpen || task.Operation == nil {
		t.Fatalf("failed commit released owner: %+v", task)
	}
}

func TestTaskLifecycleCompleteArchiveRestoreReopen(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "task")
	rec := sampleRecord("task")
	rec.Activity.State = domain.ActivityExited
	group := testGroup(t, s, "task", "Feature")
	rec.InitialTaskGroup = &domain.TaskGroupLaunch{Group: group}
	rec, err := s.CreateSession(t.Context(), rec)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := s.CreateSession(t.Context(), sampleRecord("task"))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetTaskGroup(t.Context(), "task", peer.ID, 0, group); err != nil {
		t.Fatal(err)
	}
	task := taskWorkflow(t, s, rec.ID)
	for _, command := range []domain.TaskCommand{domain.TaskComplete, domain.TaskArchive, domain.TaskRestore, domain.TaskReopen} {
		before := task
		op, created, err := s.BeginTaskOperation(t.Context(), rec.ID, string(command), command, "accepted", task.Revision, time.Now())
		if err != nil || !created {
			t.Fatalf("%s: created=%v err=%v", command, created, err)
		}
		op = advanceTask(t, s, op, domain.TaskOperationDraining)
		if command == domain.TaskComplete {
			op = advanceTask(t, s, op, domain.TaskOperationStopping)
			members, err := s.ListTaskOperationMembers(t.Context(), op.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, member := range members {
				if err = s.ConfirmTaskMemberStopped(t.Context(), member, op.Revision); err != nil {
					t.Fatal(err)
				}
			}
		}
		op = advanceTask(t, s, op, domain.TaskOperationCommitting)
		task, err = s.CommitTaskOperation(t.Context(), op.ID, op.Revision, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if costs, err := s.TaskGroupCosts(t.Context(), "task", group.ID); err != nil || len(costs) != 1 || len(costs[0].Tasks) == 0 || costs[0].Tasks[0].TaskID != rec.ID {
			t.Fatal(command, costs, err)
		}
		if saved, _, err := s.GetSession(t.Context(), rec.ID); err != nil || saved.TaskGroupID != group.ID {
			t.Fatal(command, saved.TaskGroupID, err)
		}
		if task.Operation != nil {
			t.Fatalf("committed owner %+v", task)
		}
		retry, created, err := s.BeginTaskOperation(t.Context(), rec.ID, string(command), command, "accepted", before.Revision, time.Now())
		if err != nil || created || retry.Phase != domain.TaskOperationSucceeded {
			t.Fatalf("committed retry: %+v %v %v", retry, created, err)
		}
		switch command {
		case domain.TaskComplete:
			if task.Lifecycle != domain.TaskCompleted || task.CompletedAt == nil {
				t.Fatalf("completion: %+v", task)
			}
		case domain.TaskArchive:
			if err := s.SetTaskGroup(t.Context(), "task", peer.ID, 1, domain.TaskGroupRef{}); err != nil {
				t.Fatal(err)
			}
			if err := s.DeleteTaskGroup(t.Context(), "task", group); !errors.Is(err, domain.ErrTaskGroupInUse) {
				t.Fatal(err)
			}
			if taskWorkflow(t, s, peer.ID).Lifecycle != domain.TaskOpen {
				t.Fatal("peer closed")
			}
			if task.Lifecycle != domain.TaskArchived {
				t.Fatalf("archive: %+v", task)
			}
		case domain.TaskRestore:
			if task.Lifecycle != domain.TaskCompleted || task.Epoch != before.Epoch+1 {
				t.Fatalf("restore: %+v", task)
			}
		case domain.TaskReopen:
			if task.Lifecycle != domain.TaskOpen || task.CompletedAt != nil || task.Epoch != before.Epoch+1 {
				t.Fatalf("reopen: %+v", task)
			}
		}
	}
}

func TestTaskOperationWaitersAndAcknowledgements(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "task")
	rec := sampleRecord("task")
	rec.Metadata.RuntimeLaunchID = "owned-launch"
	rec, err := s.CreateSession(t.Context(), rec)
	if err != nil {
		t.Fatal(err)
	}
	task := taskWorkflow(t, s, rec.ID)
	op, _, err := s.BeginTaskOperation(t.Context(), rec.ID, "hold", domain.TaskComplete, "accepted", task.Revision, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ownerCtx, err := s.TaskOperationContext(t.Context(), op.ID)
	if err != nil {
		t.Fatal(err)
	}
	// A waiting writer must honour cancellation without interfering with owner.
	waitCtx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if _, err = s.UpdateSessionModel(waitCtx, rec.ID, "blocked-model"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("competing write: %v", err)
	}
	current := reloadSessionRecord(t, s, rec.ID)
	current.Activity.State = domain.ActivityIdle
	if applied, err := s.UpdateSessionFromActivitySignal(t.Context(), current, current.Revision); err != nil || !applied {
		t.Fatalf("matching observation blocked: %v %v", applied, err)
	}
	stale := current
	stale.Metadata.RuntimeLaunchID = "stale-launch"
	if applied, err := s.UpdateSessionFromActivitySignal(t.Context(), stale, stale.Revision); err != nil || applied {
		t.Fatalf("stale observation applied: %v %v", applied, err)
	}
	waitingCtx, stopWait := context.WithTimeout(t.Context(), 5*time.Second)
	defer stopWait()
	result := make(chan error, 1)
	go func() { _, err := s.UpdateSessionModel(waitingCtx, rec.ID, "after-owner"); result <- err }()
	advanceTask(t, s, op, domain.TaskOperationCancelled)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if _, err = s.UpdateSessionModel(ownerCtx, rec.ID, "expired-owner"); !errors.Is(err, domain.ErrTaskChanged) {
		t.Fatalf("expired operation context: %v", err)
	}
	current = reloadSessionRecord(t, s, rec.ID)
	if current.Metadata.Model != "after-owner" {
		t.Fatalf("model=%q", current.Metadata.Model)
	}
}

func TestTaskOperationOwnershipSurvivesReopenOfDatabase(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	seedProject(t, s, "task")
	rec, err := s.CreateSession(t.Context(), sampleRecord("task"))
	if err != nil {
		t.Fatal(err)
	}
	task := taskWorkflow(t, s, rec.ID)
	op, _, err := s.BeginTaskOperation(t.Context(), rec.ID, "restart", domain.TaskComplete, "accepted", task.Revision, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	op = advanceTask(t, s, op, domain.TaskOperationDraining)
	op = advanceTask(t, s, op, domain.TaskOperationStopping)
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	}()
	current := taskWorkflow(t, s, rec.ID)
	if current.Operation == nil || current.Operation.ID != op.ID || current.Operation.Phase != domain.TaskOperationStopping {
		t.Fatalf("lost restart owner: %+v", current)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if _, err = s.UpdateSessionModel(ctx, rec.ID, "must-wait"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("restart admission: %v", err)
	}
	op = advanceTask(t, s, op, domain.TaskOperationRecovery)
	if _, err = s.AdvanceTaskOperation(t.Context(), op.ID, op.Revision, domain.TaskOperationCancelled, "", time.Now()); err == nil {
		t.Fatal("restart uncertainty released ownership")
	}
}

func TestTaskOperationAdmissionAcrossStoreConnections(t *testing.T) {
	dir := t.TempDir()
	owner, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := owner.Close(); err != nil {
			t.Error(err)
		}
	}()
	other, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := other.Close(); err != nil {
			t.Error(err)
		}
	}()
	seedProject(t, owner, "task")
	rec, err := owner.CreateSession(t.Context(), sampleRecord("task"))
	if err != nil {
		t.Fatal(err)
	}
	task := taskWorkflow(t, owner, rec.ID)
	op, _, err := owner.BeginTaskOperation(t.Context(), rec.ID, "connection-owner", domain.TaskComplete, "accepted", task.Revision, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	_, err = other.UpdateSessionModel(deadline, rec.ID, "must-wait")
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("other connection wrote through owner: %v", err)
	}
	waiting, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	finished := make(chan error, 1)
	go func() { _, err := other.UpdateSessionModel(waiting, rec.ID, "after-external-commit"); finished <- err }()
	advanceTask(t, owner, op, domain.TaskOperationCancelled)
	if err := <-finished; err != nil {
		t.Fatalf("external release was not observed: %v", err)
	}
	rec = reloadSessionRecord(t, owner, rec.ID)
	if rec.Metadata.Model != "after-external-commit" {
		t.Fatalf("model=%q", rec.Metadata.Model)
	}
}

func TestTaskArchiveProjectionCannotBeWrittenAsRuntimeState(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "task")
	rec, err := s.CreateSession(t.Context(), sampleRecord("task"))
	if err != nil {
		t.Fatal(err)
	}
	rec.IsTerminated = true
	rec.Activity.State = domain.ActivityExited
	if err := s.UpdateSession(t.Context(), rec); !errors.Is(err, domain.ErrTaskChanged) {
		t.Fatalf("ordinary write archived task: %v", err)
	}
	rec = reloadSessionRecord(t, s, rec.ID)
	manager := lifecycle.New(s, nil)
	if err := manager.MarkTerminated(t.Context(), rec.ID); err != nil {
		t.Fatal(err)
	}
	rec = reloadSessionRecord(t, s, rec.ID)
	if rec.IsTerminated || rec.Activity.State != domain.ActivityExited || rec.TaskLifecycle != domain.TaskOpen {
		t.Fatalf("runtime exit changed lifecycle: %+v", rec)
	}
}

// archiveTaskFixture uses the real workflow with an inert runtime adapter. The
// storage fixtures have no external processes; the adapter records their stop.
func archiveTaskFixture(t *testing.T, s *sqlite.Store, rec domain.SessionRecord) domain.SessionRecord {
	t.Helper()
	if rec.Kind == domain.KindOrchestrator || rec.TaskParentID != "" {
		rec.IsTerminated = true
		return rec
	}
	if err := s.UpdateSession(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	return transitionTaskFixture(t, s, rec, domain.TaskStopAndArchive)
}

func transitionTaskFixture(t *testing.T, s *sqlite.Store, rec domain.SessionRecord, command domain.TaskCommand) domain.SessionRecord {
	t.Helper()
	task := taskWorkflow(t, s, rec.ID)
	engine := taskworkflow.New(s, fixtureTaskEffects{s})
	if _, err := engine.Run(t.Context(), taskworkflow.Request{TaskID: rec.ID, RequestID: fmt.Sprintf("fixture-archive-%s-%d", rec.ID, task.Revision), Command: command, ExpectedRevision: task.Revision}); err != nil {
		t.Fatal(err)
	}
	return reloadSessionRecord(t, s, rec.ID)
}

type fixtureTaskEffects struct{ store *sqlite.Store }

func (fixtureTaskEffects) Prepare(context.Context, domain.TaskWorkflow, domain.TaskCommand) (func(), error) {
	return func() {}, nil
}
func (e fixtureTaskEffects) StopMember(ctx context.Context, _ domain.TaskOperation, member domain.TaskStoppedMember) error {
	_, err := e.store.MutateSessionRecord(ctx, member.SessionID, func(rec *domain.SessionRecord) (bool, error) {
		rec.Activity.State = domain.ActivityExited
		return true, nil
	})
	if err != nil {
		return err
	}
	return e.store.SetTaskAgentStopPending(ctx, member.SessionID, false)
}

func TestTaskArchivedLifecycleAllowsDeletionWithoutRewritingChildArchiveFlags(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "task")
	root, err := s.CreateSession(t.Context(), sampleRecord("task"))
	if err != nil {
		t.Fatal(err)
	}
	child := sampleRecord("task")
	child.TaskParentID = root.ID
	child, err = s.CreateSession(t.Context(), child)
	if err != nil {
		t.Fatal(err)
	}
	root = archiveTaskFixture(t, s, root)
	child = reloadSessionRecord(t, s, child.ID)
	if child.TaskAgentArchived || child.Activity.State != domain.ActivityExited {
		t.Fatalf("unexpected child projection: %+v", child)
	}
	if err := s.SetTaskAgentStopPending(t.Context(), child.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteTerminatedSession(t.Context(), root.ID); !errors.Is(err, domain.ErrTaskAgentStopPending) {
		t.Fatalf("pending child stop allowed deletion: %v", err)
	}
	if err := s.SetTaskAgentStopPending(t.Context(), child.ID, false); err != nil {
		t.Fatal(err)
	}
	if deleted, err := s.DeleteTerminatedSession(t.Context(), root.ID); err != nil || !deleted {
		t.Fatalf("delete archived task: %v %v", deleted, err)
	}
}

func TestTaskMetadataWritersWaitForOwnerAndHonorCancellation(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "task")
	rec, err := s.CreateSession(t.Context(), sampleRecord("task"))
	if err != nil {
		t.Fatal(err)
	}
	task := taskWorkflow(t, s, rec.ID)
	op, _, err := s.BeginTaskOperation(t.Context(), rec.ID, "metadata-owner", domain.TaskComplete, "accepted", task.Revision, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	writers := map[string]func(context.Context) error{
		"artifacts": func(ctx context.Context) error {
			_, _, err := s.AddSessionArtifacts(ctx, rec.ID, nil, time.Now())
			return err
		},
		"worktrees": func(ctx context.Context) error {
			return s.UpsertSessionWorktree(ctx, domain.SessionWorktreeRecord{SessionID: rec.ID, RepoName: "root"})
		},
		"imported history": func(ctx context.Context) error {
			return s.ReplaceImportedMessages(ctx, rec.ID, []domain.ImportedMessage{{Role: domain.MessageRoleUser, Text: "history"}})
		},
	}
	for name, write := range writers {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
			defer cancel()
			if err := write(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("writer bypassed owner: %v", err)
			}
		})
	}
	for name, write := range map[string]func(context.Context) error{
		"history deletion": func(ctx context.Context) error { _, err := s.DeleteTerminatedSession(ctx, rec.ID); return err },
		"branch observation": func(ctx context.Context) error {
			_, err := s.SetSessionBranchState(ctx, rec.ID, domain.SessionBranchState{Branch: "new"})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if err := write(ctx); !errors.Is(err, domain.ErrTaskOperationActive) {
				t.Fatalf("writer waited for durable owner: %v", err)
			}
		})
	}
	advanceTask(t, s, op, domain.TaskOperationCancelled)
	if _, _, err := s.AddSessionArtifacts(t.Context(), rec.ID, nil, time.Now()); err != nil {
		t.Fatalf("cancelled waiter leaked admission: %v", err)
	}
}

func TestTaskClosedIgnoresLateReviewerActivity(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "task")
	rec, err := s.CreateSession(t.Context(), sampleRecord("task"))
	if err != nil {
		t.Fatal(err)
	}
	review := domain.Review{ID: "stopped-review", SessionID: rec.ID, ProjectID: "task", Harness: domain.ReviewerCodex, ReviewerLaunchID: "finished-launch", ReviewerActivityState: domain.ActivityExited, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := s.UpsertReview(t.Context(), review); err != nil {
		t.Fatal(err)
	}
	archiveTaskFixture(t, s, rec)
	if changed, err := s.UpdateReviewActivity(t.Context(), review.ID, domain.ActivityActive, "late-native-id", review.ReviewerLaunchID); err != nil || changed {
		t.Fatalf("late review observation applied: %v %v", changed, err)
	}
	current, found, err := s.GetReviewByID(t.Context(), review.ID)
	if err != nil || !found || current.ReviewerActivityState != domain.ActivityExited || current.AgentSessionID != "" {
		t.Fatalf("closed review changed: %+v %v", current, err)
	}
}

func TestListPageRecoveryBeforeRecentIdleLeads(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	seedProject(t, s, "lab")
	rec := sampleRecord("lab")
	rec.Activity.State = domain.ActivityIdle
	lead, err := s.CreateSession(ctx, rec)
	require.NoError(t, err)
	op, _, err := s.BeginTaskOperation(ctx, lead.ID, "stop", domain.TaskStopAndArchive, "", taskWorkflow(t, s, lead.ID).Revision, rec.CreatedAt)
	require.NoError(t, err)
	op = advanceTask(t, s, op, domain.TaskOperationDraining)
	op = advanceTask(t, s, op, domain.TaskOperationStopping)
	for range 40 {
		rec.UpdatedAt = rec.UpdatedAt.Add(time.Minute)
		rec.CreatedAt = rec.UpdatedAt
		rec.Activity.LastActivityAt = rec.CreatedAt
		_, err = s.CreateSession(ctx, rec)
		require.NoError(t, err)
	}

	svc := session.NewWithDeps(session.Deps{Store: s})
	active := true
	first := func() []domain.SessionID {
		page, err := svc.ListPage(ctx, session.ListFilter{ProjectID: "lab", Kind: domain.KindWorker, Active: &active, Limit: 40, TaskOrder: true})
		require.NoError(t, err)
		require.NotEmpty(t, page.NextCursor)
		ids := make([]domain.SessionID, len(page.Sessions))
		for i, row := range page.Sessions {
			ids[i] = row.ID
		}
		return ids
	}
	require.NotContains(t, first(), lead.ID)
	op = advanceTask(t, s, op, domain.TaskOperationRecovery)
	require.Equal(t, lead.ID, first()[0])
	advanceTask(t, s, op, domain.TaskOperationStopping)
	require.NotContains(t, first(), lead.ID)
}

func TestAutomationTaskCompletionPaging(t *testing.T) {
	ctx := t.Context()
	st := newTestStore(t)
	seedProject(t, st, "src")
	seedProject(t, st, "other")
	now := time.Now().UTC()
	engine := taskworkflow.New(st, fixtureTaskEffects{st})
	create := func(project string) domain.SessionID {
		t.Helper()
		seed := sampleRecord(project)
		seed.Activity.State = domain.ActivityIdle
		seed.Metadata.Prompt = "private prompt"
		rec, err := st.CreateSession(ctx, seed)
		require.NoError(t, err)
		return rec.ID
	}
	complete := func(project string) domain.SessionID {
		t.Helper()
		id := create(project)
		_, err := engine.Run(ctx, taskworkflow.Request{TaskID: id, Command: domain.TaskComplete, RequestID: string(id), ExpectedRevision: taskWorkflow(t, st, id).Revision, Reason: "accepted"})
		require.NoError(t, err)
		return id
	}
	id := create("src")
	op, _, err := st.BeginTaskOperation(ctx, id, "cancel", domain.TaskComplete, "accepted", taskWorkflow(t, st, id).Revision, now)
	require.NoError(t, err)
	advanceTask(t, st, op, domain.TaskOperationCancelled)
	head, err := st.TaskCompletionHead(ctx, "src")
	require.NoError(t, err)
	require.Zero(t, head)
	complete("src") // Never deliver pre-subscription history.
	reader := automations.TaskCompletions{Store: st, Scope: "src"}
	spec := reader.Describe()
	_, err = st.CreateAutomation(ctx, domain.Automation{
		ID: "a", Target: domain.AutomationStandalone, Kind: domain.KindWorker, Harness: domain.HarnessCodex,
		DisplayName: "Task summary", Prompt: "Summarize", ApprovalMode: domain.PermissionModeDefault,
		Enabled: true, CreatedAt: now, UpdatedAt: now,
		Trigger: &domain.AutomationTrigger{Kind: "event", Source: spec.ID, Scope: spec.Scope, Permission: spec.Permission, Match: "all"},
	})
	require.NoError(t, err)
	first := complete("src")
	complete("other")
	second := complete("src")
	match := func(_ domain.AutomationID, _ domain.AutomationTrigger, e domain.AutomationEvent) (string, domain.AutomationRunID) {
		return "matched", domain.AutomationRunID("run-" + e.ID)
	}
	for i, id := range []domain.SessionID{first, second} {
		pos, active, err := st.AutomationSourcePosition(ctx, spec.Stream())
		require.NoError(t, err)
		require.True(t, active)
		page, err := reader.Poll(ctx, pos.Cursor, 1)
		require.NoError(t, err)
		require.Equal(t, i == 0, page.More)
		require.Len(t, page.Events, 1)
		require.Equal(t, string(id)+":1", page.Events[0].ID)
		data, err := json.Marshal(page.Events)
		require.NoError(t, err)
		require.NotContains(t, string(data), "private prompt")
		for range 2 { // Replay the committed page with its old generation.
			require.NoError(t, st.CommitAutomationPage(ctx, spec, pos, page, "", now))
		}
		require.NoError(t, st.MatchAutomationEvents(ctx, now, 10, 1, match))
	}
	// The second completion waits until the scheduler claims the first.
	checks, err := st.ListAutomationChecks(ctx, "a", 100, 100)
	require.NoError(t, err)
	require.Len(t, checks, 1)
	require.Equal(t, string(first)+":1", checks[0].EventID)
	run, claimed, err := st.ClaimNextAutomationRun(ctx, now, now.Add(time.Minute))
	require.NoError(t, err)
	require.True(t, claimed)
	require.Equal(t, checks[0].EventID, run.Event.ID)
	require.NoError(t, st.MatchAutomationEvents(ctx, now, 10, 1, match))
	checks, err = st.ListAutomationChecks(ctx, "a", 100, 100)
	require.NoError(t, err)
	require.Len(t, checks, 2)
	require.Equal(t, string(second)+":1", checks[0].EventID)
	require.NotEmpty(t, checks[0].RunID)
}

func TestAutomationTaskCompletionDeletedDraftRaiser(t *testing.T) {
	ctx := t.Context()
	st, p := queueFixture(t)
	now := time.Now().UTC()
	seed := sampleRecord(string(p))
	seed.AutomationLaunchCompleted = true
	owner, err := st.CreateSession(ctx, seed)
	require.NoError(t, err)
	raiser, err := st.CreateSession(ctx, sampleRecord(string(p)))
	require.NoError(t, err)
	require.NoError(t, st.RecordSessionFork(ctx, domain.SessionFork{ForkSessionID: raiser.ID, SourceSessionID: owner.ID, RootSessionID: owner.ID, ForkNumber: 1, CreatedAt: now}))
	settings := queueSettings()
	settings.TaskType = domain.TaskPlanning
	item, err := st.CreateWorkQueueItem(ctx, domain.WorkQueueItem{
		ID: "raised", CreationHash: "hash", ProjectID: p, LaneID: "lane-a", Prompt: "Review", Settings: settings, CreatedAt: now,
		Draft: true, RaisedByAgent: &domain.WorkQueueAgent{SessionID: raiser.ID, Name: "worker"},
	})
	require.NoError(t, err)
	archiveTaskFixture(t, st, raiser)
	deleted, err := st.DeleteTerminatedSession(ctx, raiser.ID)
	require.NoError(t, err)
	require.True(t, deleted)
	item.Draft = false
	item.UpdatedAt = now
	require.NoError(t, st.EditWorkQueueItem(ctx, item))
	supervisor, err := st.CreateSession(ctx, domain.SessionRecord{Kind: domain.KindOrchestrator, ProjectID: p, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	key := "queue-lead-" + item.ID
	_, _, err = st.ReserveCoordinationWork(ctx, domain.CoordinationWork{ID: key, CallerSessionID: supervisor.ID, Operation: "spawn", RequestHash: "launch", PayloadJSON: "{}", CreatedAt: now})
	require.NoError(t, err)
	lead, err := st.CreateSession(ctx, domain.SessionRecord{ProjectID: p, Kind: domain.KindWorker, TaskType: domain.TaskPlanning, ClientRequestID: domain.CoordinationWorkDeliveryID(key), ClientRequestHash: "launch", CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	engine := taskworkflow.New(st, fixtureTaskEffects{st})
	_, err = engine.Run(ctx, taskworkflow.Request{TaskID: lead.ID, Command: domain.TaskComplete, Reason: "accepted", RequestID: "accept", ExpectedRevision: taskWorkflow(t, st, lead.ID).Revision})
	require.NoError(t, err)
	events, err := st.TaskCompletionEvents(ctx, string(p), 0, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.Equal(t, lead.ID, events[0].TaskID)
	require.True(t, events[0].AutomationOrigin)
}
