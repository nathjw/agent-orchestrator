package sessionmanager

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

type heldTaskStopAdmissionStore struct {
	*sqlite.Store
	once    sync.Once
	entered chan struct{}
	proceed chan struct{}
}

func (s *heldTaskStopAdmissionStore) TryAcquireTaskMutation(ctx context.Context, id domain.SessionID) (context.Context, func(), error) {
	s.once.Do(func() {
		close(s.entered)
		select {
		case <-s.proceed:
		case <-ctx.Done():
		}
	})
	return s.Store.TryAcquireTaskMutation(ctx, id)
}

func TestTaskStopRejectsRecoveryOwnerAndReleasesLocalLease(t *testing.T) {
	for _, action := range []string{"exit", "lock", "unlock", "archive", "restore"} {
		t.Run(action, func(t *testing.T) {
			m, store, _, _, root := workflowReviewFixture(t)
			now := time.Now().UTC()
			_, err := store.MutateSessionRecord(t.Context(), root.ID, func(rec *domain.SessionRecord) (bool, error) {
				rec.Activity.State = domain.ActivityIdle
				rec.Metadata.RuntimeHandleID = "root-terminal"
				rec.Metadata.RuntimeLaunchID = "root-launch"
				return true, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			child, err := store.CreateSession(t.Context(), domain.SessionRecord{ProjectID: root.ProjectID, TaskParentID: root.ID, Kind: domain.KindTaskAgent, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityExited, LastActivityAt: now}, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			m.statusRecoveries[child.ID] = statusRecovery{}
			task, _, err := store.GetTaskWorkflow(t.Context(), root.ID)
			if err != nil {
				t.Fatal(err)
			}
			op, _, err := store.BeginTaskOperation(t.Context(), root.ID, "recover-stop", domain.TaskComplete, "accepted", task.Revision, now)
			if err != nil {
				t.Fatal(err)
			}
			for _, phase := range []domain.TaskOperationPhase{domain.TaskOperationDraining, domain.TaskOperationStopping, domain.TaskOperationRecovery} {
				op, err = store.AdvanceTaskOperation(t.Context(), op.ID, op.Revision, phase, "preview shutdown uncertain", now)
				if err != nil {
					t.Fatal(err)
				}
			}
			// The narrow writers must reject competing callers even if they bypass the
			// manager preflight. A deadline bounds failures of this regression itself.
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if _, err := store.SetSessionRuntimeReleased(ctx, root.ID, "root-launch"); !errors.Is(err, domain.ErrTaskOperationActive) {
				t.Fatalf("runtime-release conflict: %v", err)
			}
			if err := store.SetTaskAgentStopPending(ctx, child.ID, true); !errors.Is(err, domain.ErrTaskOperationActive) {
				t.Fatalf("child-stop conflict: %v", err)
			}
			ownerCtx, err := store.TaskOperationContext(ctx, op.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.SetTaskAgentStopPending(ownerCtx, child.ID, true); err != nil {
				t.Fatalf("matching owner cannot fence child: %v", err)
			}
			held := &heldTaskStopAdmissionStore{Store: store, entered: make(chan struct{}), proceed: make(chan struct{})}
			m.store = held
			stopped := make(chan error, 1)
			go func() {
				var err error
				if action == "exit" {
					_, err = m.ExitAgent(ctx, root.ID)
				} else {
					_, err = m.ManageTaskAgent(ctx, child.ID, action, "")
				}
				stopped <- err
			}()
			select {
			case <-held.entered:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			// The competing service now holds the same local lease that recovery needs.
			recovered := make(chan error, 1)
			go func() { _, err := m.ResumeTaskOperation(ctx, op.ID); recovered <- err }()
			close(held.proceed)
			select {
			case err := <-stopped:
				if !errors.Is(err, domain.ErrTaskOperationActive) {
					t.Fatalf("%s conflict: %v", action, err)
				}
			case <-ctx.Done():
				t.Fatal("stop retained the local lease waiting for recovery")
			}
			if err := <-recovered; err != nil {
				t.Fatalf("recovery cannot finish after %s: %v", action, err)
			}
			task, _, err = store.GetTaskWorkflow(ctx, root.ID)
			if err != nil || task.Lifecycle != domain.TaskCompleted || task.Operation != nil {
				t.Fatalf("recovery result: %+v %v", task, err)
			}
			after, _, err := store.GetSession(ctx, child.ID)
			if err != nil || after.TaskAgentStopPending || after.TaskAgentLocked || after.TaskAgentArchived {
				t.Fatalf("conflicting action changed child state: %+v %v", after, err)
			}
		})
	}
}
