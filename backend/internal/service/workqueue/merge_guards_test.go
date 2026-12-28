package workqueue

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	prsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/pr"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Test-only drivers retain the final-guard regression cases without a second
// provider dispatch entry point in the daemon.
func (s *TaskMergeService) exerciseMergeGuards(ctx context.Context) error {
	if !s.DispatchGate.Enter() {
		return nil
	}
	defer s.DispatchGate.Leave()
	policies, err := s.Store.ListTaskAutoMerge(ctx)
	if err != nil {
		return err
	}
	for _, p := range policies {
		state, reason, err := s.exerciseTaskGuards(ctx, p)
		if err != nil {
			state, reason = "blocked", err.Error()
			var pending taskMergePendingError
			if errors.As(err, &pending) {
				state = "pending"
			}
		}
		if e := s.Store.ObserveTaskAutoMerge(ctx, p, state, reason); e != nil {
			return e
		}
	}
	return nil
}

func (s *TaskMergeService) exerciseTaskGuards(ctx context.Context, p domain.TaskAutoMerge) (string, string, error) {
	rec, _, err := s.Store.GetSession(ctx, p.TaskID)
	if err != nil {
		return "", "", err
	}
	current, err := s.Store.TaskAutoMerge(ctx, p.TaskID)
	if err != nil {
		return "", "", err
	}
	if !workflow.Consent(p.Revision, current).OK() {
		return "blocked", "Managed by the work queue or setting changed", nil
	}
	// Completion is an observation of tracked PR facts, not admission to new
	// execution. Closing or stopping the task after merge cannot undo it.
	task, err := s.Runtime.Sessions.Get(ctx, p.TaskID)
	if err != nil {
		return "", "", err
	}
	if workflow.AllMerged(task.PRs) {
		return "merged", "All tracked PRs merged; future attached PRs remain opted in", nil
	}
	// Publish observed status through the same revision fence. Only the
	// workflow may select or dispatch an automatic merge for this owner.
	if rec.WorkflowRef != "" {
		return "pending", "Waiting for workflow merge guards", nil
	}
	// Any unmerged PR (including a later follow-up) still needs every guard.
	task, err = s.permitted(ctx, p)
	if err != nil {
		if errors.Is(err, errTaskMergeHeld) {
			return "blocked", err.Error(), nil
		}
		return "pending", err.Error(), nil
	}
	if workflow.AllMerged(task.PRs) {
		return "merged", "All tracked PRs merged; future attached PRs remain opted in", nil
	}
	if s.Runtime.Merger == nil {
		return "", "", errors.New("auto merge is unavailable on this host")
	}
	reason := "Waiting for provider requirements and stack ordering"
	for _, pr := range task.PRs {
		if !workflow.MergeEligibility(pr, current.Enabled).OK() {
			continue
		}
		guard := func(ctx context.Context) error {
			return s.directGuard(ctx, p, pr)
		}
		if err := guard(ctx); err != nil {
			return "", "", taskMergePendingError{err}
		}
		_, err := s.Runtime.Merger.Merge(ctx, prsvc.MergeRequest{PRID: strconv.Itoa(pr.Number), PRURL: pr.URL, ExpectedHeadSHA: pr.HeadSHA, AllowNoChecks: true, BeforeMerge: guard})
		if err != nil {
			reason = fmt.Sprintf("PR #%d: %s", pr.Number, err)
			continue
		}
		reason = "Merge confirmed; checking remaining PRs"
	}
	// Provider-confirmed durable facts, rather than successful intent, define done.
	task, err = s.Runtime.Sessions.Get(ctx, p.TaskID)
	if err != nil {
		return "", "", err
	}
	if workflow.AllMerged(task.PRs) {
		return "merged", "All tracked PRs merged; future attached PRs remain opted in", nil
	}
	return "pending", reason, nil
}

// Merge applies the item's explicit permission through the ordinary guarded PR
// service. Completion remains a separate read of provider-confirmed facts.
func (r SessionRuntime) Merge(ctx context.Context, i domain.WorkQueueItem, generation int64) error {
	if i.Settings.WorkflowRef != "" {
		return domain.ErrWorkQueueConflict
	}
	if !i.Settings.AutoMerge || !i.Settings.TaskType.Eligibility().AutoMerge {
		return nil
	}
	ready, err := r.MergeReady(ctx, i)
	if err != nil || !ready {
		return err
	}
	task, err := r.Sessions.Get(ctx, i.LeadSessionID)
	if err != nil {
		return err
	}
	if workflow.AllMerged(task.PRs) {
		return nil
	}
	if r.Merger == nil {
		return errors.New("auto merge is unavailable on this host")
	}
	for _, pr := range task.PRs {
		if !workflow.MergeEligibility(pr, i.Settings.AutoMerge).OK() {
			continue
		}
		// Capture this reviewed head; never retry an advanced head with old approval.
		guard := func(ctx context.Context) error {
			return r.queueGuard(ctx, i, generation, pr)
		}
		if err := guard(ctx); err != nil {
			if errors.Is(err, prsvc.ErrPRHeadChanged) || errors.Is(err, prsvc.ErrPRPreconditions) {
				return nil
			}
			return err
		}
		_, err := r.Merger.Merge(ctx, prsvc.MergeRequest{PRID: strconv.Itoa(pr.Number), PRURL: pr.URL, ExpectedHeadSHA: pr.HeadSHA, AllowNoChecks: true, BeforeMerge: guard})
		if err != nil {
			if errors.Is(err, prsvc.ErrPRHeadChanged) || errors.Is(err, prsvc.ErrPRPreconditions) || errors.Is(err, prsvc.ErrPRNotMergeable) || errors.Is(err, prsvc.ErrPRStacked) {
				continue
			}
			return fmt.Errorf("auto merge for PR #%d: %w", pr.Number, err)
		}
	}
	return nil
}

// Coalesced chat/tool events must not repeatedly fetch GitHub while a ready
// item awaits fresh checks. No delay is armed while agents/reviews still work.
// Provider-confirmed completion is always read, even during this short backoff.
func (s *Service) merge(ctx context.Context, i domain.WorkQueueItem, generation int64, checks itemChecks) (bool, error) {
	s.mergeMu.Lock()
	after := s.mergeAfter[i.ID]
	s.mergeMu.Unlock()
	if s.d.Now().Before(after) {
		return false, nil
	}
	ready, err := checks.MergeReady(ctx, i)
	if err != nil || !ready {
		return false, err
	}
	s.mergeMu.Lock()
	s.mergeAfter[i.ID] = s.d.Now().Add(30 * time.Second)
	s.mergeMu.Unlock()
	return true, s.d.Runtime.(interface {
		Merge(context.Context, domain.WorkQueueItem, int64) error
	}).Merge(ctx, i, generation)
}
