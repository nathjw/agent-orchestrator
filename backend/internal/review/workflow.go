package review

import (
	"context"
	"errors"
	"reflect"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

const WorkflowPrefix = domain.WorkflowReviewPrefix

// ErrWorkflowTargetUnavailable is returned before a pass is inserted.
var ErrWorkflowTargetUnavailable = errors.New("review target unavailable")

// WorkflowTargetReady is shared by callable selection and reservation.
func WorkflowTargetReady(pr domain.PullRequest, url, sha string) bool {
	return pr.URL == url && pr.HeadSHA == sha && sha != "" && !pr.Draft && !pr.Closed && !pr.Merged && !pr.ReviewPartial
}

// ReserveWorkflowPass installs a real running primary row (the existing
// feedback and delivery barrier) without launching a native reviewer.
func (e *Engine) ReserveWorkflowPass(ctx context.Context, id domain.SessionID, key, batch, url, sha, base string, approved domain.TaskReviewerSettings) (TriggerResult, error) {
	unlock := e.lockWorker(id)
	defer unlock()
	refused := TriggerResult{NotAccepted: true}
	worker, ok, err := e.sessions.GetSession(ctx, id)
	if err != nil {
		return refused, err
	}
	if !ok || !worker.TaskType.Eligibility().ImplementationReview || autoReviewSessionReason(worker, e.clock()) != "" || worker.TaskParentID != "" || key == "" || batch == "" || base == "" || sha == "" {
		return refused, ErrInvalid
	}
	roster, err := e.taskReviewerSettings(ctx, worker)
	if err != nil {
		return refused, err
	}
	if !reflect.DeepEqual(roster.Reviewers, approved.Reviewers) || len(roster.Reviewers) == 0 || roster.Reviewers[0].Disabled {
		return refused, ErrInvalid
	}
	harness := roster.Reviewers[0].Harness
	runs, err := e.store.ListReviewRunsBySession(ctx, id)
	if err != nil {
		return refused, err
	}
	for _, run := range runs {
		if run.ParentRunID == "" && run.Status == domain.ReviewRunRunning && (!strings.HasPrefix(run.ID, WorkflowPrefix) || run.PRURL == url) {
			return refused, ErrReviewAlreadyRunning
		}
	}
	runs = CurrentComparisons([]domain.PullRequest{{URL: url, BaseSHA: base}}, runs)
	if autoReviewHeadBlocked(runs, url, sha, harness) {
		return refused, ErrHeadAlreadyReviewed
	}
	prs, err := e.reviewPRs(ctx, id)
	if err != nil {
		return refused, err
	}
	for _, pr := range prs {
		if pr.SessionID != id || !WorkflowTargetReady(pr, url, sha) || pr.BaseSHA != "" && pr.BaseSHA != base {
			continue
		}
		plan := Plan([]domain.PullRequest{pr}, reviewRunsForHarness(runs, harness))
		if len(plan) != 1 || plan[0].Status != ReviewStateNeedsReview || e.feedbackCheck == nil {
			return refused, ErrInvalid
		}
		if err := e.feedbackCheck(ctx, pr); err != nil {
			return refused, err
		}
		// The session's primary-only setter can run during the provider check.
		// Hold its task mutation gate from the final roster read until the
		// running row protects the reservation.
		ctx, release, err := e.store.TryAcquireTaskMutation(ctx, id)
		if err != nil {
			return refused, err
		}
		defer release()
		current, err := e.TaskReviewerSettings(ctx, id)
		if err != nil {
			return refused, err
		}
		if !reflect.DeepEqual(current.Reviewers, approved.Reviewers) {
			return refused, ErrInvalid
		}
		row, found, err := e.store.GetReviewBySessionAndHarness(ctx, id, harness)
		if err != nil {
			return refused, err
		}
		if !found {
			row, err = e.upsertReview(ctx, worker, harness, "", "", "", domain.ActivityIdle, e.clock())
			if err != nil {
				return refused, err
			}
		}
		run := domain.ReviewRun{ID: WorkflowPrefix + key, ReviewID: row.ID, BatchID: batch, WorkflowBaseSHA: base, SessionID: id, Harness: harness, TriggerSource: domain.ReviewTriggerAuto, PRURL: url, TargetSHA: sha, Status: domain.ReviewRunRunning, Verdict: domain.VerdictNone, CreatedAt: e.clock()}
		// Once the insert starts, an error can also mean the acknowledgement
		// was lost. Only a lookup by the original pass key can settle it.
		if err := e.store.InsertReviewRun(ctx, run); err != nil {
			return TriggerResult{}, err
		}
		return TriggerResult{Run: run, Created: true}, nil
	}
	return refused, ErrWorkflowTargetUnavailable
}
