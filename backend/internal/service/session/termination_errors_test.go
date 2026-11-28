package session

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
)

func TestOrchestratorReplacementPreservesRetirementErrors(t *testing.T) {
	for _, tc := range []struct {
		name       string
		retireErr  error
		terminated bool
	}{
		{name: "successful retirement", terminated: true},
		{name: "cleanup fails after termination", retireErr: errors.New("cleanup failed"), terminated: true},
		{name: "retirement fails before termination", retireErr: errors.New("retirement failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newFakeStore()
			st.projects["mer"] = domain.ProjectRecord{ID: "mer"}
			st.sessions["mer-1"] = domain.SessionRecord{
				ID: "mer-1", ProjectID: "mer", Kind: domain.KindOrchestrator,
				Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityActive},
			}
			fc := &fakeCommander{retireFunc: func(_ context.Context, id domain.SessionID) error {
				if tc.terminated {
					rec := st.sessions[id]
					rec.IsTerminated = true
					st.sessions[id] = rec
				}
				return tc.retireErr
			}}
			svc := &Service{manager: fc, store: st}
			_, err := svc.SpawnOrchestrator(context.Background(), "mer", true, "", "")
			if (err != nil) != (tc.retireErr != nil) {
				t.Fatalf("SpawnOrchestrator error = %v, retirement error = %v", err, tc.retireErr)
			}
		})
	}
}

// postTerminationFailure terminates the row and then fails, like a kill whose
// pre-remove cleanup command fails after recordTermination.
type postTerminationFailure struct {
	*fakeCommander
	st        *fakeStore
	terminate bool
	failure   error
}

func (c *postTerminationFailure) end(id domain.SessionID) error {
	if c.terminate {
		rec := c.st.sessions[id]
		rec.IsTerminated = true
		c.st.sessions[id] = rec
	}
	return c.failure
}

func (c *postTerminationFailure) Kill(_ context.Context, id domain.SessionID) (bool, error) {
	return false, c.end(id)
}

func (c *postTerminationFailure) RequestKill(_ context.Context, id domain.SessionID) (sessionmanager.KillResult, error) {
	return sessionmanager.KillResult{}, c.end(id)
}

func TestKillPreservesCleanupErrors(t *testing.T) {
	for _, op := range []string{"Kill", "RequestKill"} {
		for _, tc := range []struct {
			name       string
			terminated bool
			failure    error
		}{
			{name: "cleanup fails after termination", terminated: true, failure: errors.New("pre-remove cleanup failed")},
			{name: "kill fails before termination", failure: errors.New("runtime unreachable")},
		} {
			t.Run(op+"/"+tc.name, func(t *testing.T) {
				st := newFakeStore()
				st.sessions["mer-1"] = domain.SessionRecord{
					ID: "mer-1", ProjectID: "mer", Kind: domain.KindWorker, Harness: domain.HarnessCodex,
					CreatedAt: time.Now().Add(-time.Minute), Activity: domain.Activity{State: domain.ActivityActive},
				}
				cmd := &postTerminationFailure{fakeCommander: &fakeCommander{}, st: st, terminate: tc.terminated, failure: tc.failure}
				svc := NewWithDeps(Deps{Manager: cmd, Store: st})

				var err error
				if op == "Kill" {
					_, err = svc.Kill(context.Background(), "mer-1")
				} else {
					_, err = svc.RequestKill(context.Background(), "mer-1")
				}
				if err == nil {
					t.Fatal("kill error was swallowed; the caller must still see it")
				}
			})
		}
	}
}
