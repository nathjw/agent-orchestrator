package workqueue

import (
	"context"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	prsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/pr"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Supply one selected head to the production claim boundary. Both positive
// and negative cases check the number of actual provider writes.
func (s *TaskMergeService) exerciseMergeGuards(ctx context.Context, st *directMergeStore) {
	p := st.policy
	item := domain.WorkQueueItem{LeadSessionID: p.TaskID, Revision: p.Revision, Settings: domain.WorkQueueSettings{AutoMerge: p.Enabled}}
	target := workflow.Check{State: workflow.Ready, PRURL: st.pr.URL, HeadSHA: st.pr.HeadSHA}
	st.reason = ""
	if err := s.MergeOne(ctx, item, 0, target, func(context.Context) error { return nil }); err != nil {
		st.reason = err.Error()
	}
}

func (r SessionRuntime) exerciseQueueGuard(ctx context.Context, i domain.WorkQueueItem, generation int64) error {
	r.FeedbackReady = func(context.Context, domain.SessionID, string) (bool, error) { return true, nil }
	err := exerciseHead(ctx, &TaskMergeService{Runtime: r}, i, generation)
	if errors.Is(err, prsvc.ErrPRHeadChanged) || errors.Is(err, prsvc.ErrPRPreconditions) || errors.Is(err, prsvc.ErrPRNotMergeable) || errors.Is(err, prsvc.ErrPRStacked) {
		return nil
	}
	return err
}

func exerciseHead(ctx context.Context, s *TaskMergeService, item domain.WorkQueueItem, generation int64) error {
	task, err := s.Runtime.Sessions.Get(ctx, item.LeadSessionID)
	if err != nil {
		return err
	}
	for _, pr := range task.PRs {
		if !pr.Merged {
			target := workflow.Check{State: workflow.Ready, PRURL: pr.URL, HeadSHA: pr.HeadSHA}
			return s.MergeOne(ctx, item, generation, target, func(context.Context) error { return nil })
		}
	}
	return nil
}
