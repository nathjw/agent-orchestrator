package sessionmanager

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type completedArchiveStore struct {
	*taskAgentTestStore
	prs []domain.PRFacts
}

func (s *completedArchiveStore) ListPRFactsForSession(context.Context, domain.SessionID) ([]domain.PRFacts, error) {
	return s.prs, nil
}

func completedArchiveFixture(t *testing.T) (*Manager, *completedArchiveStore, *fakeRuntime) {
	t.Helper()
	m, st, rt, _ := taskAgentLifecycleFixture(t)
	m.dataDir = t.TempDir()
	store := &completedArchiveStore{taskAgentTestStore: st, prs: []domain.PRFacts{{Merged: true}}}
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

func TestArchiveCompletedRejectsUnsafeDaemonFactsWithoutStoppingAnything(t *testing.T) {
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
		{"no merged PR", func(_ *Manager, s *completedArchiveStore) { s.prs = nil }},
		{"new open PR", func(_ *Manager, s *completedArchiveStore) { s.prs = append(s.prs, domain.PRFacts{}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, s, rt := completedArchiveFixture(t)
			tc.change(m, s)
			_, err := m.RequestArchiveCompleted(t.Context(), "mer-main", "mer")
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

func TestArchiveCompletedArchivesInactiveTaskAgentHistoryWithFencesHeld(t *testing.T) {
	for _, state := range []domain.ActivityState{domain.ActivityIdle, domain.ActivityExited, "terminated"} {
		t.Run(string(state), func(t *testing.T) {
			m, s, rt := completedArchiveFixture(t)
			child := s.sessions["mer-extra"]
			if state == "terminated" {
				child.IsTerminated = true
				child.Activity.State = ""
				m.beginStatusRecovery(child.ID)
			} else {
				child.Activity.State = state
			}
			s.sessions[child.ID] = child
			rt.onDestroy = func(_ int, _ ports.RuntimeHandle) {
				for _, id := range []domain.SessionID{"mer-main", "mer-extra"} {
					if release, ok := m.AcquireSessionInput(id); ok {
						release()
						t.Errorf("input admitted for %s during archive", id)
					}
					if err := m.beginAgentResume(t.Context(), id); !errors.Is(err, ErrResumeInProgress) {
						t.Errorf("resume admitted for %s: %v", id, err)
					}
				}
			}
			if _, err := m.RequestArchiveCompleted(t.Context(), "mer-main", "mer"); err != nil {
				t.Fatal(err)
			}
			if !s.sessions["mer-main"].IsTerminated || !s.sessions["mer-extra"].TaskAgentArchived {
				t.Fatal("inactive task/history not archived")
			}
			if m.SessionMutationInProgress("mer-main") || m.SessionMutationInProgress("mer-extra") {
				t.Fatal("completed archive retained fences")
			}
		})
	}
}

func TestArchiveCompletedRechecksActivityAfterAdmittedInputDrains(t *testing.T) {
	for _, id := range []domain.SessionID{"mer-main", "mer-extra"} {
		t.Run(string(id), func(t *testing.T) {
			m, s, rt := completedArchiveFixture(t)
			release, ok := m.AcquireSessionInput(id)
			if !ok {
				t.Fatal("input not admitted")
			}
			finished := make(chan error, 1)
			go func() { _, err := m.RequestArchiveCompleted(context.Background(), "mer-main", "mer"); finished <- err }()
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

func TestArchiveCompletedWaitsForFreshIdleAfterMessengerWrite(t *testing.T) {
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
			if _, err := m.RequestArchiveCompleted(t.Context(), "mer-main", "mer"); !errors.Is(err, ErrTaskNotSafelyCompleted) {
				t.Fatalf("archive ignored a submission awaiting its hook: %v", err)
			}
			if rt.destroyed != 0 || st.sessions["mer-main"].IsTerminated || st.sessions["mer-extra"].TaskAgentArchived {
				t.Fatal("archive stopped a task after a new pane submission")
			}
			// A later idle hook proves the submitted work is now quiescent.
			rec = st.sessions[id]
			rec.Activity.LastActivityAt = time.Now().Add(time.Millisecond)
			st.sessions[id] = rec
			if _, err := m.RequestArchiveCompleted(t.Context(), "mer-main", "mer"); err != nil {
				t.Fatalf("fresh idle proof did not release the condition: %v", err)
			}
		})
	}
}
