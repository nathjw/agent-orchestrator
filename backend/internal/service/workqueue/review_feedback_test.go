package workqueue

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type feedbackRuntimeStore struct {
	runtimeStore
	pr        domain.PullRequest
	comments  []domain.PullRequestComment
	summaries []domain.PullRequestReview
	signature string
}

func (s feedbackRuntimeStore) GetPR(context.Context, string) (domain.PullRequest, bool, error) {
	return s.pr, true, nil
}
func (s feedbackRuntimeStore) ListPRComments(context.Context, string) ([]domain.PullRequestComment, error) {
	return s.comments, nil
}
func (s feedbackRuntimeStore) ListPRReviews(context.Context, string) ([]domain.PullRequestReview, error) {
	return s.summaries, nil
}
func (s feedbackRuntimeStore) GetPRLastNudgeSignature(context.Context, string) (string, error) {
	return s.signature, nil
}

func eligibleFeedbackStore(base runtimeStore) feedbackRuntimeStore {
	return feedbackRuntimeStore{runtimeStore: base, pr: domain.PullRequest{URL: "pr", Review: domain.ReviewChangesRequest}, comments: []domain.PullRequestComment{{ID: "finding", Body: "fix", AutoInjectReview: true}}}
}

func TestFeedbackAttentionReconcilesLaterSchedulerSweeps(t *testing.T) {
	for _, next := range []Progress{
		{State: "active"}, {State: "waiting"},
		{State: "needs_attention", Boundary: "CI", Reason: workflowAttentionPrefix + "CI failed"},
		{State: "manual_intervention", Reason: manualInterventionPrefix + "review retries exhausted"},
	} {
		t.Run(next.State+next.Boundary, func(t *testing.T) {
			s, _, rt := fixture(t)
			i := add(t, s, "item", view(t, s).Lanes[0].ID)
			start(t, s)
			sweep(t, s, 3)
			i = read(t, s, i.ID)
			if _, err := s.Launch(t.Context(), i.ID, i.Attempt, "orchestrator"); err != nil {
				t.Fatal(err)
			}
			rt.progress = map[string]Progress{i.ID: {State: "needs_attention", Boundary: "feedback", Reason: reviewFeedbackAttention}}
			sweep(t, s, 1)
			if got := read(t, s, i.ID); got.Phase != "blocked" || got.Error != reviewFeedbackAttention || len(rt.notices) != 0 {
				t.Fatalf("first sweep: %+v notices=%v", got, rt.notices)
			}
			sweep(t, s, 3)
			if len(rt.notices) != 1 {
				t.Fatalf("subsequent sweep missed or duplicated notice: %v", rt.notices)
			}
			rt.progress[i.ID] = next
			sweep(t, s, 3)
			got := read(t, s, i.ID)
			if next.State == "active" || next.State == "waiting" {
				if got.Phase != "running" || got.Error != "" {
					t.Fatalf("resumed work stayed blocked: %+v", got)
				}
			} else if got.Error != next.Reason {
				t.Fatalf("stale feedback reason survived: %+v", got)
			}
		})
	}
}

func TestReviewAttentionUsesStoredEligibilityAndDeliveryBlockers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*feedbackRuntimeStore)
		want   string
	}{
		{"eligible", func(*feedbackRuntimeStore) {}, "needs_attention"},
		{"comment disabled", func(s *feedbackRuntimeStore) { s.comments[0].AutoInjectReview = false }, "manual_intervention"},
		{"summary disabled", func(s *feedbackRuntimeStore) {
			s.summaries = []domain.PullRequestReview{{ID: "summary", State: domain.ReviewChangesRequest, Body: "fix"}}
		}, "manual_intervention"},
		{"mixed findings", func(s *feedbackRuntimeStore) {
			s.comments = append(s.comments, domain.PullRequestComment{ID: "disabled", Body: "also fix"})
		}, "manual_intervention"},
		{"durable receipt blocker", func(s *feedbackRuntimeStore) {
			item := domain.ReviewFeedbackItem{Kind: "comment", ID: "finding", Body: "old content"}
			raw, _ := json.Marshal(struct {
				Feedback domain.ReviewFeedbackDeliveryState `json:"feedback"`
			}{domain.ReviewFeedbackDeliveryState{Blocked: map[string]string{item.Identity(): "running turn cannot take guidance"}}})
			s.signature = string(raw)
		}, "manual_intervention"},
		{"resolved disabled finding", func(s *feedbackRuntimeStore) {
			s.comments = append(s.comments, domain.PullRequestComment{ID: "resolved", Body: "fixed", Resolved: true})
		}, "needs_attention"},
		{"author reply excluded", func(s *feedbackRuntimeStore) {
			s.pr.Author = "author"
			s.comments[0].ThreadID = "thread"
			s.comments = append(s.comments, domain.PullRequestComment{ID: "reply", ThreadID: "thread", Author: "author", Body: "fixed"})
		}, "needs_attention"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := domain.CoordinationWork{ID: "queue-lead-item", Phase: "finished", Outcome: "completed", WakeState: "accepted"}
			base := progressStore{readyStore: readyStore{settled: true, requests: []domain.CoordinationWork{root}, agents: []domain.SessionRecord{{ID: "lead", Mode: domain.SessionModeChat}}}, work: root, latest: domain.ConversationTurn{ID: "turn", State: domain.TurnStateCompleted}}
			st := eligibleFeedbackStore(base)
			tc.change(&st)
			task := domain.Session{SessionRecord: domain.SessionRecord{ID: "lead", Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle}}, StatusReadiness: "ready", PRs: []domain.PRFacts{{URL: "pr", ReviewComments: true}}}
			rt := SessionRuntime{Store: st, Sessions: readySessions{task: task}}
			got, err := rt.Progress(t.Context(), domain.WorkQueueItem{ID: "item", LeadSessionID: "lead"})
			if err != nil || got.State != tc.want {
				t.Fatalf("progress=%+v err=%v", got, err)
			}
			if tc.want == "manual_intervention" {
				if !strings.HasPrefix(got.Reason, manualInterventionPrefix) {
					t.Fatal(got)
				}
				// Recheck even if the earlier classification was eligible: policy and
				// receipts can change between Progress and NotifyAttention.
				if err := rt.NotifyAttention(t.Context(), domain.WorkQueueItem{ID: "item", LeadSessionID: "lead"}, Progress{Reason: reviewFeedbackAttention}); err == nil || !strings.HasPrefix(err.Error(), manualInterventionPrefix) {
					t.Fatalf("unsafe no-action notice: %v", err)
				}
			}
		})
	}
}
