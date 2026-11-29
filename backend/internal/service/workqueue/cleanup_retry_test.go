package workqueue

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	notificationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/notification"
)

type cleanupRetryRuntime struct {
	Runtime
	stopError      error
	stops, resumes int
}

// State-notice delivery has dedicated integration coverage; this fixture
// isolates retirement of the original workflow-attention receipt.
func (*cleanupRetryRuntime) NotifyQueueState(context.Context, domain.WorkQueueStateNotice) error {
	return nil
}

func (r *cleanupRetryRuntime) Stop(context.Context, domain.WorkQueueItem, int64) error {
	r.stops++
	return r.stopError
}

func (r *cleanupRetryRuntime) Resume(ctx context.Context, i domain.WorkQueueItem, generation int64) error {
	r.resumes++
	return r.Runtime.Resume(ctx, i, generation)
}

func TestCleanupRetryPreservesRetiredAttentionFence(t *testing.T) {
	for _, outcome := range []domain.TurnState{domain.TurnStateFailed, domain.TurnStateRecovered} {
		for _, failures := range []int64{1, runtimeRetryLimit} {
			t.Run(fmt.Sprintf("%s/stop-failures-%d", outcome, failures), func(t *testing.T) {
				s, st, actual, coordinator, delivery, i := attentionDeliveryFixture(t)
				now := time.Now().UTC()
				s.d.Now = func() time.Time { return now }
				next := add(t, s, "after-fenced-attention", i.LaneID)
				sweep(t, s, 1)
				w := attentionReceipt(t, st)
				if err := coordinator.Process(t.Context(), w.ID); err != nil {
					t.Fatal(err)
				}
				if err := st.SettleTurn(t.Context(), delivery.conversation, "attention-provider-turn", outcome, "attention provider failed", now); err != nil {
					t.Fatal(err)
				}
				if err := coordinator.RunOnce(t.Context()); err != nil {
					t.Fatal(err)
				}
				sweep(t, s, 1)
				blocked := read(t, s, i.ID)
				reason := blocked.Error
				if blocked.Phase != "blocked" || !strings.HasPrefix(reason, manualInterventionPrefix) {
					t.Fatal("attention receipt did not install the original fence", blocked)
				}
				// This orchestrator-only receipt is retired and absent from the
				// lead's Resume inputs; the original manual reason must survive.
				owned, err := st.ListWorkQueueOwnedRequests(t.Context(), i.ID)
				if err != nil {
					t.Fatal(err)
				}
				for _, input := range owned {
					if input.ID == w.ID {
						t.Fatal("fixture attention unexpectedly belongs to lead Resume", input)
					}
				}
				if inputs, err := st.ListFailedWorkQueueInputs(t.Context(), i.ID); err != nil || len(inputs) != 0 {
					t.Fatal("retired receipt should not be rediscovered as a new failure", inputs, err)
				}
				rt := &cleanupRetryRuntime{Runtime: actual, stopError: errors.New("provider stop unavailable")}
				s.d.Runtime = rt
				if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
					t.Fatal(err)
				}
				for attempt := int64(1); attempt <= failures; attempt++ {
					if attempt > 1 {
						now = now.Add(time.Duration(attempt-1) * 30 * time.Second)
					}
					sweep(t, s, 1)
				}
				stopping := read(t, s, i.ID)
				if stopping.Phase != "stopping" || stopping.CancelRequested || stopping.RuntimeFailures != failures || !strings.HasPrefix(stopping.Error, reason+stopFailureDetail) || rt.stops != int(failures) {
					t.Fatal("Stop did not retain the original failure and cleanup budget", stopping, rt.stops)
				}
				s = New(s.d) // Cleanup Retry must rely on the persisted reason.
				if err := s.Retry(t.Context(), "p", i.ID, stopping.Revision); err != nil {
					t.Fatal(err)
				}
				rearmed := read(t, s, i.ID)
				if rearmed.Phase != "stopping" || rearmed.RuntimeFailures != 0 || rearmed.Error != reason || rearmed.CancelRequested {
					t.Fatal("cleanup Retry erased the pre-existing manual fence", rearmed)
				}
				rt.stopError = nil
				sweep(t, s, 1)
				paused := read(t, s, i.ID)
				if paused.Phase != "paused" || paused.Error != reason || paused.RuntimeFailures != 0 || rt.resumes != 0 {
					t.Fatal("successful cleanup acknowledged the underlying failure", paused, rt.resumes)
				}
				start(t, s)
				sweep(t, s, 5)
				blocked = read(t, s, i.ID)
				if blocked.Phase != "blocked" || blocked.Error != reason || rt.resumes != 0 || delivery.calls != 1 || read(t, s, next.ID).State != "pending" {
					t.Fatal("Start bypassed the original manual block", blocked, rt.resumes, delivery.calls)
				}
				seq, err := st.LatestSeq(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				sweep(t, s, 5)
				if err := coordinator.RunOnce(t.Context()); err != nil {
					t.Fatal(err)
				}
				if after, err := st.LatestSeq(t.Context()); err != nil || after != seq || read(t, s, i.ID).Revision != blocked.Revision || delivery.calls != 1 {
					t.Fatal("retired receipt churned state or replayed attention", after, seq, err)
				}
				page, err := notificationsvc.New(notificationsvc.Deps{Store: st}).List(t.Context(), notificationsvc.ListFilter{Status: notificationsvc.ListAll})
				expectedNotices := 2 // Original failure and the explicitly retried attempt.
				if failures == runtimeRetryLimit {
					expectedNotices++ // Cleanup exhaustion is separately visible.
				}
				if err != nil || len(page.Notifications) != expectedNotices {
					t.Fatal("manual notices were lost or repeated across cleanup", page, err)
				}
				if outcome == domain.TurnStateRecovered {
					var conflict *apierr.Error
					if err := s.Retry(t.Context(), "p", i.ID, blocked.Revision); !errors.As(err, &conflict) || conflict.Code != "WORK_QUEUE_DELIVERY_UNKNOWN" || read(t, s, i.ID).Revision != blocked.Revision {
						t.Fatal("ordinary Retry bypassed cancellation-only uncertainty", err)
					}
					if err := s.Cancel(t.Context(), "p", i.ID, blocked.Revision); err != nil {
						t.Fatal("manual cancellation was prevented", err)
					}
				} else if err := s.Retry(t.Context(), "p", i.ID, blocked.Revision); err != nil {
					t.Fatal("explicit workflow Retry could not acknowledge a known failure", err)
				}
			})
		}
	}
}

func TestCleanupRetryPreservesManualReasonBeforeStopFailure(t *testing.T) {
	s, st, rt := fixture(t)
	i := add(t, s, "starting-stop-fence", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 2)
	i = read(t, s, i.ID)
	reason := manualInterventionPrefix + "review exhausted its retry budget"
	i.Phase, i.Error = "stopping", reason
	if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	if err := s.Retry(t.Context(), "p", i.ID, read(t, s, i.ID).Revision); err != nil {
		t.Fatal(err)
	}
	if current := read(t, s, i.ID); current.Error != reason || current.RuntimeFailures != 0 {
		t.Fatal("cleanup Retry erased a manual reason before Stop returned", current)
	}
	sweep(t, s, 1)
	if current := read(t, s, i.ID); current.Phase != "paused" || current.Error != reason || rt.resumes != 0 {
		t.Fatal("cleanup completion bypassed the original manual fence", current)
	}
}
