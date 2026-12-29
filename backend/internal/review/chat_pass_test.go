package review

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestAndroidReviewerCurrentPanelPass(t *testing.T) {
	first := domain.ReviewRun{ID: "first", SessionID: "worker", ReviewID: "primary", BatchID: "pr-batch", PRURL: "one", TargetSHA: "head", Status: domain.ReviewRunRunning, CreatedAt: time.Now()}
	second := first
	second.ID, second.PRURL, second.TargetSHA = "second", "two", "other"
	draft := second
	draft.ID, draft.BatchID, draft.ParentRunID, draft.CreatedAt = "draft", "draft-batch", first.ID, first.CreatedAt.Add(time.Millisecond)
	support := draft
	support.ID, support.ReviewID, support.BatchID = "report", "support", "internal"
	store := &fakeStore{runs: []domain.ReviewRun{draft, support, second, first}}
	engine := &Engine{store: store, triggerLocks: make(map[domain.SessionID]*sync.Mutex)}
	check := func(run domain.ReviewRun, ok bool) {
		t.Helper()
		release, err := engine.AcquireReviewPass(context.Background(), run.ReviewID, run.ID)
		if !ok {
			if !errors.Is(err, ErrConflict) {
				t.Fatalf("expected conflict for %s, got %v", run.ID, err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if engine.triggerLocks[first.SessionID].TryLock() {
			t.Fatal("pass can be replaced during mutation")
		}
		release()
	}
	check(first, true)
	check(second, true)
	check(support, true)
	check(draft, false)
	store.runs[2].Status = domain.ReviewRunCancelled
	check(support, false)
	check(second, false)
	store.runs[2].Status = domain.ReviewRunDelivered
	next := first
	next.ID, next.BatchID, next.CreatedAt = WorkflowPrefix+"reservation", "workflow-batch", draft.CreatedAt.Add(time.Second)
	store.runs = append(store.runs, next)
	check(next, false)
	check(first, false)
	check(support, false)
	store.runs[4].ID = "native"
	check(first, false)
	check(store.runs[4], true)
}
