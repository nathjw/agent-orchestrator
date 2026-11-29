package sessionmanager

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type completedArchiveStore struct{ *taskAgentTestStore }

// Exercise the same prepare step used by completion, without external effects.
func prepareCompletionFixture(ctx context.Context, m *Manager, id domain.SessionID) (func(), error) {
	if err := m.beginAgentOperation(ctx, id, agentOperationKill); err != nil {
		return nil, err
	}
	rec, _, err := m.store.GetSession(ctx, id)
	if err != nil {
		m.endAgentOperation(id, agentOperationKill)
		return nil, err
	}
	release, err := m.fenceQuiescentTask(ctx, rec, "mer")
	if err != nil {
		m.endAgentOperation(id, agentOperationKill)
		return nil, err
	}
	return sync.OnceFunc(func() { release(); m.endAgentOperation(id, agentOperationKill) }), nil
}
func checkCompletionFixture(ctx context.Context, m *Manager, id domain.SessionID) (bool, error) {
	release, err := prepareCompletionFixture(ctx, m, id)
	if release != nil {
		release()
	}
	return err == nil, err
}

func completedArchiveFixture(t *testing.T) (*Manager, *completedArchiveStore, *fakeRuntime) {
	t.Helper()
	m, st, rt, _ := taskAgentLifecycleFixture(t)
	m.dataDir = t.TempDir()
	store := &completedArchiveStore{taskAgentTestStore: st}
	m.store = store
	parent := st.sessions["mer-main"]
	parent.Harness = domain.HarnessCodex
	parent.Activity.State = domain.ActivityIdle
	parent.Metadata.RuntimeHandleID = "lead-runtime"
	st.sessions[parent.ID] = parent
	for _, id := range []domain.SessionID{"mer-main", "mer-extra"} {
		rec := st.sessions[id]
		rec.FirstSignalAt = time.Now()
		st.sessions[id] = rec
		m.markFreshSessionStatusReady(id)
	}
	return m, store, rt
}

func TestCompletionRejectsUnsafeDaemonFactsWithoutStoppingAnything(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Manager, *completedArchiveStore)
	}{
		{"active lead despite idle client", func(_ *Manager, s *completedArchiveStore) {
			r := s.sessions["mer-main"]
			r.Activity.State = domain.ActivityActive
			s.sessions[r.ID] = r
			delete(s.sessions, "mer-extra")
		}},
		{"lead without launch signal", func(_ *Manager, s *completedArchiveStore) {
			r := s.sessions["mer-main"]
			r.FirstSignalAt = time.Time{}
			s.sessions[r.ID] = r
		}},
		{"child without launch signal", func(_ *Manager, s *completedArchiveStore) {
			r := s.sessions["mer-extra"]
			r.FirstSignalAt = time.Time{}
			s.sessions[r.ID] = r
		}},
		{"unknown lead", func(_ *Manager, s *completedArchiveStore) {
			r := s.sessions["mer-main"]
			r.Activity.State = ""
			s.sessions[r.ID] = r
		}},
		{"checking lead", func(m *Manager, _ *completedArchiveStore) { m.beginStatusRecovery("mer-main") }},
		{"unavailable lead", func(m *Manager, s *completedArchiveStore) {
			r := s.sessions["mer-main"]
			m.statusRecoveries[r.ID] = statusRecovery{failed: &r}
		}},
		{"active child", func(_ *Manager, s *completedArchiveStore) {
			r := s.sessions["mer-extra"]
			r.Activity.State = domain.ActivityActive
			s.sessions[r.ID] = r
		}},
		{"unverified child", func(m *Manager, _ *completedArchiveStore) { m.beginStatusRecovery("mer-extra") }},
		{"unknown child", func(_ *Manager, s *completedArchiveStore) {
			r := s.sessions["mer-extra"]
			r.Activity.State = ""
			s.sessions[r.ID] = r
		}},
		{"pending child stop", func(_ *Manager, s *completedArchiveStore) {
			r := s.sessions["mer-extra"]
			r.TaskAgentStopPending = true
			s.sessions[r.ID] = r
		}},
		{"moved project", func(_ *Manager, s *completedArchiveStore) {
			r := s.sessions["mer-main"]
			r.ProjectID = "elsewhere"
			s.sessions[r.ID] = r
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, s, rt := completedArchiveFixture(t)
			tc.change(m, s)
			_, err := checkCompletionFixture(t.Context(), m, "mer-main")
			if !errors.Is(err, ErrTaskNotSafelyCompleted) {
				t.Fatalf("archive = %v", err)
			}
			if rt.destroyed != 0 || s.sessions["mer-main"].IsTerminated || s.sessions["mer-extra"].TaskAgentArchived {
				t.Fatal("unsafe task was stopped or archived")
			}
			if m.SessionMutationInProgress("mer-main") || m.SessionMutationInProgress("mer-extra") {
				t.Fatal("rejection retained operation fences")
			}
		})
	}
}

func TestCompletionPreparationFencesInactiveAgentsWithoutStoppingThem(t *testing.T) {
	for _, state := range []domain.ActivityState{domain.ActivityIdle, domain.ActivityExited} {
		t.Run(string(state), func(t *testing.T) {
			m, s, rt := completedArchiveFixture(t)
			child := s.sessions["mer-extra"]
			child.Activity.State = state
			s.sessions[child.ID] = child
			release, err := prepareCompletionFixture(t.Context(), m, "mer-main")
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			for _, id := range []domain.SessionID{"mer-main", "mer-extra"} {
				if end, ok := m.AcquireSessionInput(id); ok {
					end()
					t.Errorf("input admitted for %s", id)
				}
			}
			if rt.destroyed != 0 || s.sessions["mer-main"].IsTerminated || s.sessions["mer-extra"].TaskAgentArchived {
				t.Fatal("preparation stopped or archived execution")
			}
			release()
			if m.SessionMutationInProgress("mer-main") || m.SessionMutationInProgress("mer-extra") {
				t.Fatal("preparation retained fences")
			}
		})
	}
}

func TestCompletionRechecksActivityAfterAdmittedInputDrains(t *testing.T) {
	for _, id := range []domain.SessionID{"mer-main", "mer-extra"} {
		t.Run(string(id), func(t *testing.T) {
			m, s, rt := completedArchiveFixture(t)
			release, ok := m.AcquireSessionInput(id)
			if !ok {
				t.Fatal("input not admitted")
			}
			finished := make(chan error, 1)
			go func() { _, err := checkCompletionFixture(context.Background(), m, "mer-main"); finished <- err }()
			deadline := time.Now().Add(time.Second)
			for !m.SessionMutationInProgress(id) && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if !m.SessionMutationInProgress(id) {
				release()
				t.Fatal("archive did not fence input")
			}
			r := s.sessions[id]
			r.Activity.State = domain.ActivityActive
			s.sessions[id] = r
			release()
			if err := <-finished; !errors.Is(err, ErrTaskNotSafelyCompleted) {
				t.Fatalf("archive ignored resumed activity: %v", err)
			}
			if rt.destroyed != 0 || s.sessions["mer-main"].IsTerminated || s.sessions["mer-extra"].TaskAgentArchived {
				t.Fatal("resumed task was stopped")
			}
		})
	}
}

func TestCompletionWaitsForFreshIdleAfterMessengerWrite(t *testing.T) {
	for _, id := range []domain.SessionID{"mer-main", "mer-extra"} {
		t.Run(string(id), func(t *testing.T) {
			m, st, rt := completedArchiveFixture(t)
			rec := st.sessions[id]
			rec.Activity.LastActivityAt = time.Now().Add(-time.Minute)
			st.sessions[id] = rec
			// The shared messenger performs its pane write and releases admission;
			// the asynchronous prompt-submit hook has deliberately not arrived.
			if _, err := m.messenger.Deliver(t.Context(), id, "new work before its activity hook"); err != nil {
				t.Fatal(err)
			}
			if st.sessions[id].Activity.State != domain.ActivityIdle {
				t.Fatal("test must retain the old idle observation")
			}
			if _, err := checkCompletionFixture(t.Context(), m, "mer-main"); !errors.Is(err, ErrTaskNotSafelyCompleted) {
				t.Fatalf("archive ignored a submission awaiting its hook: %v", err)
			}
			if rt.destroyed != 0 || st.sessions["mer-main"].IsTerminated || st.sessions["mer-extra"].TaskAgentArchived {
				t.Fatal("archive stopped a task after a new pane submission")
			}
			// A later idle hook proves the submitted work is now quiescent.
			rec = st.sessions[id]
			rec.Activity.LastActivityAt = time.Now().Add(time.Millisecond)
			st.sessions[id] = rec
			if _, err := checkCompletionFixture(t.Context(), m, "mer-main"); err != nil {
				t.Fatalf("fresh idle proof did not release the condition: %v", err)
			}
		})
	}
}
