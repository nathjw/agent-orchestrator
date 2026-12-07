package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestReviewRequestRespectsTaskHoldsAndPendingBlocksCompletion(t *testing.T) {
	for _, hold := range []string{"pending", "pause", "child lock", "cost"} {
		t.Run(hold, func(t *testing.T) {
			s := newTestStore(t)
			rec, err := s.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindWorker, TaskType: domain.TaskPRReview, Mode: domain.SessionModeChat, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
			target := domain.NewReviewTarget(rec.ID, "", domain.PullRequest{URL: "https://github.com/o/r/pull/1", Number: 1, HeadSHA: "sha1"}, time.Now())
			expected := domain.ErrTaskUnsettled
			switch hold {
			case "pause":
				_, err = s.ReserveCooperativePause(t.Context(), domain.CooperativePause{ID: "pause", CallerSessionID: "requester", TargetSessionID: rec.ID, Checkpoint: "before review", Reason: "wait", CreatedAt: time.Now()})
			case "child lock":
				child, e := s.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindTaskAgent, TaskType: domain.TaskPRReview, TaskParentID: rec.ID, Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
				err = e
				if err == nil {
					err = s.SetTaskAgentState(t.Context(), child.ID, true, false, time.Now())
				}
			case "cost":
				limit := int64(0)
				_, err = s.SetTaskCostLimit(t.Context(), rec.ID, &limit)
				expected = domain.ErrTaskCostLimitReached
			}
			if err != nil {
				t.Fatal(err)
			}
			request, err := s.SaveReviewRequest(t.Context(), target, "initial", false)
			if hold != "pending" {
				if !errors.Is(err, expected) {
					t.Fatalf("hold %s: %v", hold, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			receipt, found, err := s.GetReviewRequestByKey(t.Context(), rec.ID, "initial")
			if err != nil || !found || receipt.ID != request.ID || receipt.TargetSHA != "sha1" {
				t.Fatalf("receipt: %+v %v", receipt, err)
			}
			if _, found, err := s.GetReviewRequestByKey(t.Context(), rec.ID, "missing"); err != nil || found {
				t.Fatalf("missing receipt: %v %v", found, err)
			}
			wf := taskWorkflow(t, s, rec.ID)
			if _, _, err := s.BeginTaskOperation(t.Context(), rec.ID, "finish", domain.TaskComplete, "accepted", wf.Revision, time.Now()); !errors.Is(err, domain.ErrTaskUnsettled) {
				t.Fatalf("pending request completed task: %v", err)
			}
			if err := s.FailReviewRequest(t.Context(), request.ID, "cancelled", "cancelled"); err != nil {
				t.Fatal(err)
			}
			if err := s.FailReviewRequest(t.Context(), request.ID, "failed", "late dispatch error"); err != nil {
				t.Fatal(err)
			}
			saved, found, err := s.GetReviewRequest(t.Context(), request.ID)
			if err != nil || !found || saved.Status != "cancelled" {
				t.Fatalf("cancelled request overwritten: %+v %v", saved, err)
			}
			pending, err := s.ListPendingReviewRequests(t.Context())
			if err != nil || len(pending) != 0 {
				t.Fatalf("cancelled request pending: %+v %v", pending, err)
			}
		})
	}
}
