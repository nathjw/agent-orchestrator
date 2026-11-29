package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type feedbackStore struct {
	*fakeStore
	runs []domain.ReviewRun
}

func (s *feedbackStore) ListReviewRunsBySession(context.Context, domain.SessionID) ([]domain.ReviewRun, error) {
	return s.runs, nil
}

type feedbackRecorder struct {
	fakeMessenger
	keys []string
	fail bool
}

func (m *feedbackRecorder) SteerFeedback(ctx context.Context, id domain.SessionID, msg, key string) error {
	m.keys = append(m.keys, key)
	if m.fail {
		return errors.New("acceptance uncertain")
	}
	return m.fakeMessenger.Send(ctx, id, msg)
}

func TestReviewBatchWaitsForPanelAndSurvivesRetry(t *testing.T) {
	st := &feedbackStore{fakeStore: newFakeStore(), runs: []domain.ReviewRun{{ID: "round", PRURL: "pr1", Status: domain.ReviewRunRunning}}}
	st.sessions["mer-1"] = working("mer-1")
	st.comments["pr1"] = []domain.PullRequestComment{
		{ID: "1", ThreadID: "first", Body: "first finding", AutoInjectReview: true},
		{ID: "2", ThreadID: "second", Body: "second finding", AutoInjectReview: true},
	}
	msg := &feedbackRecorder{}
	m := New(st, msg)
	o := ports.PRObservation{Fetched: true, URL: "pr1"}
	apply := func() {
		t.Helper()
		if err := m.ApplyPRObservation(t.Context(), "mer-1", o); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.ApplyPRObservation(t.Context(), "mer-1", o); err == nil {
		t.Fatal("pending snapshot must remain unacknowledged for retry")
	}
	if len(msg.keys) != 0 {
		t.Fatal("delivered before panel synthesis completed")
	}
	st.runs[0].Status = domain.ReviewRunComplete
	st.runs[0].Verdict = domain.VerdictChangesRequested
	st.runs[0].GithubReviewID = "provider-review"
	if err := m.ApplyPRObservation(t.Context(), "mer-1", o); err == nil {
		t.Fatal("pending snapshot must remain unacknowledged for retry")
	}
	if len(msg.keys) != 0 {
		t.Fatal("delivered before provider observed final review")
	}
	st.reviews["pr1"] = []domain.PullRequestReview{{ID: "provider-review"}}
	msg.fail = true
	if err := m.ApplyPRObservation(t.Context(), "mer-1", o); err == nil {
		t.Fatal("uncertainty swallowed")
	}
	msg.fail = false
	// Recreate the lifecycle manager as on daemon restart. Same snapshot, same
	// provider handle; the real Chat receipt path prevents redispatch.
	m = New(st, msg)
	apply()
	if len(msg.keys) != 2 || msg.keys[0] != msg.keys[1] {
		t.Fatalf("retry identity changed: %v", msg.keys)
	}
	if len(msg.msgs) != 1 || !strings.Contains(msg.msgs[0], "first finding") || !strings.Contains(msg.msgs[0], "second finding") {
		t.Fatalf("split snapshot: %v", msg.msgs)
	}
	apply()
	if len(msg.keys) != 2 {
		t.Fatal("accepted snapshot redelivered")
	}
	st.comments["pr1"][1].Body = "edited second finding"
	apply()
	if len(msg.keys) != 3 || msg.keys[2] == msg.keys[1] {
		t.Fatal("edited feedback did not get a new batch")
	}
}
