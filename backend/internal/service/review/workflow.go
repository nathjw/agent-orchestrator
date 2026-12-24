package review

import (
	"context"
	"reflect"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	core "github.com/aoagents/agent-orchestrator/backend/internal/review"
)

func (s *Service) ReserveWorkflowPass(ctx context.Context, id domain.SessionID, key, batch, url, sha, base string, approved domain.TaskReviewerSettings) (core.TriggerResult, error) {
	if !s.DispatchGate.Enter() {
		return core.TriggerResult{NotAccepted: true}, ErrConflict
	}
	defer s.DispatchGate.Leave()
	return s.engine.ReserveWorkflowPass(ctx, id, key, batch, url, sha, base, approved)
}

// WorkflowPass checks authority again before publication and before accepting
// the provider acknowledgement. Never accept a native run as a reservation.
func (s *Service) WorkflowPass(ctx context.Context, id domain.SessionID, key, url, sha string, approved domain.TaskReviewerSettings) (domain.ReviewRun, error) {
	return s.workflowPass(ctx, id, key, url, sha, approved, true)
}

// WorkflowReceiptPass verifies an existing reservation for read-only recovery.
// Withdrawing Auto Review prevents new writes but cannot undo an accepted POST.
func (s *Service) WorkflowReceiptPass(ctx context.Context, id domain.SessionID, key, url, sha string, approved domain.TaskReviewerSettings) (domain.ReviewRun, error) {
	return s.workflowPass(ctx, id, key, url, sha, approved, false)
}

func (s *Service) workflowPass(ctx context.Context, id domain.SessionID, key, url, sha string, approved domain.TaskReviewerSettings, dispatch bool) (domain.ReviewRun, error) {
	var zero domain.ReviewRun
	run, found, err := s.store.GetReviewRun(ctx, key)
	if err != nil {
		return zero, err
	}
	if !found || !strings.HasPrefix(key, core.WorkflowPrefix) || run.SessionID != id || run.PRURL != url || run.TargetSHA != sha || run.ParentRunID != "" {
		return zero, ErrConflict
	}
	roster, err := s.TaskReviewerSettings(ctx, id)
	if err != nil {
		return zero, err
	}
	if !reflect.DeepEqual(roster.Reviewers, approved.Reviewers) || len(roster.Reviewers) == 0 || roster.Reviewers[0].Harness != run.Harness || roster.Reviewers[0].Disabled {
		return zero, ErrInvalid
	}
	worker, found, err := s.store.GetSession(ctx, id)
	if err != nil {
		return zero, err
	}
	if !found || dispatch && !worker.AutoReviewEnabled || worker.ExecutionBlocked() || worker.IsTerminated {
		return zero, ErrConflict
	}
	prs, err := s.store.ListPRsBySession(ctx, id)
	if err != nil {
		return zero, err
	}
	for _, pr := range prs {
		if pr.URL == url && pr.SessionID == id && pr.HeadSHA == sha && (pr.BaseSHA == "" || pr.BaseSHA == run.WorkflowBaseSHA) && !pr.Draft && !pr.Closed && !pr.Merged {
			return run, nil
		}
	}
	return zero, ErrConflict
}

// AcceptWorkflowReview reuses publication verification, durable result and
// refresh logic. It cannot start a panel or send an input to the lead.
func (s *Service) AcceptWorkflowReview(ctx context.Context, run domain.ReviewRun, review SubmittedReview, approved domain.TaskReviewerSettings, verifier ports.SCMReviewPublicationVerifier, authorize func() error) error {
	if authorize == nil || run.ID != review.RunID || review.GithubReviewID == "" {
		return ErrInvalid
	}
	current, err := s.WorkflowReceiptPass(ctx, run.SessionID, run.ID, run.PRURL, run.TargetSHA, approved)
	if err != nil {
		return err
	}
	if current.Status != domain.ReviewRunRunning {
		if (current.Status == domain.ReviewRunComplete || current.Status == domain.ReviewRunDelivered) && current.GithubReviewID == review.GithubReviewID && current.Body == review.Body && current.Verdict == review.Verdict {
			return nil
		}
		return ErrConflict
	}
	_, err = s.submitOne(ctx, run.SessionID, review, verifier, func() error {
		if err := authorize(); err != nil {
			return err
		}
		latest, err := s.WorkflowReceiptPass(ctx, run.SessionID, run.ID, run.PRURL, run.TargetSHA, approved)
		if err != nil {
			return err
		}
		if latest.Status != domain.ReviewRunRunning {
			return ErrConflict
		}
		return nil
	})
	return err
}

// RetireWorkflowPass reconciles only an obsolete reservation. Do not fail a
// current pass or advance a replacement as a side effect of observation.
func (s *Service) RetireWorkflowPass(ctx context.Context, id domain.SessionID, key string) error {
	run, found, err := s.store.GetReviewRun(ctx, key)
	if err != nil {
		return err
	}
	if !found || run.SessionID != id || !strings.HasPrefix(key, core.WorkflowPrefix) {
		return ErrConflict
	}
	if run.Status != domain.ReviewRunRunning {
		return nil
	}
	prs, err := s.store.ListPRsBySession(ctx, id)
	if err != nil {
		return err
	}
	for _, pr := range prs {
		if pr.URL == run.PRURL && pr.HeadSHA == run.TargetSHA && (pr.BaseSHA == "" || pr.BaseSHA == run.WorkflowBaseSHA) && !pr.Closed && !pr.Merged {
			return ErrConflict
		}
	}
	_, err = s.store.UpdateReviewRunResult(ctx, key, domain.ReviewRunFailed, domain.VerdictNone, "Superseded by a changed review target", "", false)
	return err
}

// InvalidateWorkflowComparison releases a running panel after the publisher
// proved that its reserved comparison no longer matches the same PR and head.
func (s *Service) InvalidateWorkflowComparison(ctx context.Context, run domain.ReviewRun) error {
	if !strings.HasPrefix(run.ID, core.WorkflowPrefix) || run.Status != domain.ReviewRunRunning || run.ParentRunID != "" {
		return ErrConflict
	}
	updated, err := s.store.UpdateReviewRunResult(ctx, run.ID, domain.ReviewRunFailed, domain.VerdictNone, "Superseded by a changed review comparison", "", false)
	if err != nil {
		return err
	}
	if !updated {
		return ErrConflict
	}
	return nil
}
