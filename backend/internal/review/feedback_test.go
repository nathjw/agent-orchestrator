package review

import (
	"context"
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestEveryReviewTriggerHonorsFeedbackBarrier(t *testing.T) {
	for _, source := range []domain.ReviewTriggerSource{domain.ReviewTriggerAgent, domain.ReviewTriggerManual, domain.ReviewTriggerAuto} {
		t.Run(string(source), func(t *testing.T) {
			store := &fakeStore{}
			launcher := &fakeLauncher{handle: "review-mer-1"}
			worker := liveWorker()
			worker.AutoReviewEnabled = true
			eng := newEngineForTest(store, fakeSessions{rec: worker, ok: true}, prAt("new-head"), nil, launcher)
			checks := 0
			eng.feedbackCheck = func(context.Context, domain.PullRequest) error { checks++; return ErrFeedbackOutstanding }
			_, err := eng.TriggerWithOptions(t.Context(), "mer-1", TriggerOptions{Source: source})
			if !errors.Is(err, ErrFeedbackOutstanding) || checks != 1 || launcher.spawned || launcher.notified || len(store.runs) != 0 {
				t.Fatalf("barrier bypass: checks=%d err=%v launcher=%+v runs=%v", checks, err, launcher, store.runs)
			}
			eng.feedbackCheck = func(context.Context, domain.PullRequest) error { return nil }
			result, err := eng.TriggerWithOptions(t.Context(), "mer-1", TriggerOptions{Source: source})
			if err != nil || !result.Created {
				t.Fatalf("resolved feedback did not release review: %+v %v", result, err)
			}
		})
	}
}

func TestBlockedFeedbackDoesNotPartiallyAdmitMultiPRReview(t *testing.T) {
	store := &fakeStore{}
	launcher := &fakeLauncher{handle: "review-mer-1"}
	prs := prAt("head")
	prs.prs = append(prs.prs, domain.PullRequest{URL: "https://github.com/o/r/pull/2", Number: 2, HeadSHA: "second"})
	eng := newEngineForTest(store, fakeSessions{rec: liveWorker(), ok: true}, prs, nil, launcher)
	eng.feedbackCheck = func(_ context.Context, pr domain.PullRequest) error {
		if pr.Number == 2 {
			return ErrFeedbackOutstanding
		}
		return nil
	}
	_, err := eng.TriggerWithOptions(t.Context(), "mer-1", TriggerOptions{})
	if !errors.Is(err, ErrFeedbackOutstanding) || len(store.runs) != 0 || launcher.spawned {
		t.Fatalf("partial admission: %v runs=%v spawned=%v", err, store.runs, launcher.spawned)
	}
}

func TestNewHeadCannotOvertakePrecedingReview(t *testing.T) {
	store := &fakeStore{
		review: &domain.Review{ID: "review", SessionID: "mer-1", Harness: domain.ReviewerClaudeCode, ReviewerHandleID: "handle", AgentSessionID: "native"},
		runs:   []domain.ReviewRun{{ID: "preceding", SessionID: "mer-1", PRURL: "https://github.com/o/r/pull/1", TargetSHA: "old", Status: domain.ReviewRunRunning}},
	}
	launcher := &fakeLauncher{alive: true, handle: "handle"}
	eng := newEngineForTest(store, fakeSessions{rec: liveWorker(), ok: true}, prAt("new"), nil, launcher)
	eng.feedbackCheck = func(context.Context, domain.PullRequest) error { return nil }
	_, err := eng.TriggerWithOptions(t.Context(), "mer-1", TriggerOptions{Source: domain.ReviewTriggerAgent})
	if !errors.Is(err, ErrFeedbackOutstanding) || len(store.runs) != 1 || store.runs[0].Status != domain.ReviewRunRunning || launcher.notified || launcher.spawned {
		t.Fatalf("preceding review overtaken: err=%v runs=%+v launcher=%+v", err, store.runs, launcher)
	}
}
