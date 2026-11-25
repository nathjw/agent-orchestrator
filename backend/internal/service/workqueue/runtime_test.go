package workqueue

import (
	"context"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type readySessions struct {
	queueSessions
	task domain.Session
}

func (s readySessions) Get(context.Context, domain.SessionID) (domain.Session, error) {
	return s.task, nil
}

type readyStore struct {
	runtimeStore
	requests []domain.CoordinationWork
	agents   []domain.SessionRecord
	reviews  []domain.CurrentHeadReviewRun
	settled  bool
}

func (s readyStore) ListWorkQueueOwnedRequests(context.Context, string) ([]domain.CoordinationWork, error) {
	return s.requests, nil
}
func (s readyStore) ListSessions(context.Context, domain.ProjectID) ([]domain.SessionRecord, error) {
	return s.agents, nil
}
func (s readyStore) ListCurrentHeadReviewRunsForSession(context.Context, domain.SessionID) ([]domain.CurrentHeadReviewRun, error) {
	return s.reviews, nil
}
func (s readyStore) ConversationForSession(context.Context, domain.SessionID) (domain.ConversationRecord, error) {
	return domain.ConversationRecord{ID: "conv"}, nil
}
func (s readyStore) LatestVisibleUserTurnSettled(context.Context, string, domain.SessionID) (bool, error) {
	return s.settled, nil
}
func TestReadyRequiresTaskPRReviewAndSettledOwnedWork(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*readySessions, *readyStore)
		want   bool
	}{
		{"approved current head", func(*readySessions, *readyStore) {}, true},
		{"no PR is not ready", func(s *readySessions, _ *readyStore) { s.task.PRs = nil }, false},
		{"building", func(s *readySessions, _ *readyStore) { s.task.KanbanColumn = domain.KanbanBuilding }, false},
		{"review not yet reported", func(_ *readySessions, s *readyStore) { s.reviews = nil }, false},
		{"different reviewer", func(_ *readySessions, s *readyStore) { s.reviews[0].Harness = domain.ReviewerCodex }, false},
		{"changes requested", func(_ *readySessions, s *readyStore) { s.reviews[0].Verdict = domain.VerdictChangesRequested }, false},
		{"child request active", func(_ *readySessions, s *readyStore) { s.requests[0].Phase = "running" }, false},
		{"callback not accepted", func(_ *readySessions, s *readyStore) { s.requests[0].WakeState = "pending" }, false},
		{"native checkpoint unresolved", func(s *readySessions, _ *readyStore) { s.task.Metadata.ConversationCheckpointUnsettled = true }, false},
		{"extra agent still working", func(_ *readySessions, s *readyStore) {
			s.agents = append(s.agents, domain.SessionRecord{ID: "child", TaskParentID: "lead", Activity: domain.Activity{State: domain.ActivityActive}})
		}, false},
		{"queued chat input", func(_ *readySessions, s *readyStore) { s.agents[0].Mode = domain.SessionModeChat; s.settled = false }, false},
		{"auto review disabled", func(s *readySessions, st *readyStore) { s.task.AutoReviewEnabled = false; st.reviews = nil }, true},
		{"already merged still waits for children", func(s *readySessions, st *readyStore) {
			s.task.Status = domain.StatusMerged
			st.requests[0].Phase = "running"
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sessions := readySessions{task: domain.Session{SessionRecord: domain.SessionRecord{ID: "lead", AutoReviewEnabled: true, ReviewerHarness: domain.ReviewerClaudeCode}, KanbanColumn: domain.KanbanReady, PRs: []domain.PRFacts{{URL: "https://github.com/example/repo/pull/1"}}}}
			st := readyStore{requests: []domain.CoordinationWork{{ID: "request", Phase: "finished", Outcome: "completed", WakeState: "accepted"}}, agents: []domain.SessionRecord{{ID: "lead", Mode: domain.SessionModeTUI}}, reviews: []domain.CurrentHeadReviewRun{{PRURL: sessions.task.PRs[0].URL, Harness: domain.ReviewerClaudeCode, Status: domain.ReviewRunDelivered, Verdict: domain.VerdictApproved}}, settled: true}
			tc.change(&sessions, &st)
			runtime := SessionRuntime{Sessions: sessions, Store: st}
			got, err := runtime.Ready(t.Context(), domain.WorkQueueItem{ID: "item", ProjectID: "p", LeadSessionID: "lead"})
			if err != nil || got != tc.want {
				t.Fatal(got, err)
			}
		})
	}
}
