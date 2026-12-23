package workqueue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	prsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/pr"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// TaskMergeStore persists direct-task merge policy and reconciliation observations.
type TaskMergeStore interface {
	TaskAutoMerge(context.Context, domain.SessionID) (domain.TaskAutoMerge, error)
	SetTaskAutoMerge(context.Context, domain.SessionID, bool, int64) (domain.TaskAutoMerge, error)
	ListTaskAutoMerge(context.Context) ([]domain.TaskAutoMerge, error)
	ObserveTaskAutoMerge(context.Context, domain.TaskAutoMerge, string, string) error
	GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error)
}

// taskMergePendingError carries a final guard failure back to reconciliation.
// It is a pending status reason, not a failed attempt to persist an observation.
type taskMergePendingError struct{ error }

func (e taskMergePendingError) Unwrap() error { return e.error }

var errTaskMergeHeld = errors.New("auto merge blocked")

// TaskMergeService owns only direct-task policies. Queue ownership is resolved
// again at the mutation boundary, including completed queue follow-up cycles.
type TaskMergeService struct {
	DispatchGate *dispatch.Gate
	Store        TaskMergeStore
	Runtime      SessionRuntime
}

// Start reconciles direct-task merge policies until cancellation and signals when stopped.
func (s *TaskMergeService) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			if err := s.Reconcile(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "task auto merge", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return done
}

// Reconcile evaluates each enabled policy and persists its current merge status.
func (s *TaskMergeService) Reconcile(ctx context.Context) error {
	if !s.DispatchGate.Enter() {
		return nil
	}
	defer s.DispatchGate.Leave()
	policies, err := s.Store.ListTaskAutoMerge(ctx)
	if err != nil {
		return err
	}
	for _, p := range policies {
		state, reason, err := s.reconcileTask(ctx, p)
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

func (s *TaskMergeService) executionReady(ctx context.Context, p domain.TaskAutoMerge) (domain.SessionRecord, error) {
	rec, found, err := s.Store.GetSession(ctx, p.TaskID)
	if err != nil {
		return domain.SessionRecord{}, err
	}
	if !found || !rec.TaskType.Eligibility().AutoMerge || rec.Kind != domain.KindWorker || rec.TaskParentID != "" || rec.IsTerminated || rec.ExecutionBlocked() {
		return domain.SessionRecord{}, fmt.Errorf("%w: task is stopped, locked, archived or held", errTaskMergeHeld)
	}
	if err := s.memberReady(ctx, rec); err != nil {
		return domain.SessionRecord{}, err
	}
	if rec.ProjectID != "" {
		project, found, err := s.Runtime.Store.GetProject(ctx, string(rec.ProjectID))
		if err != nil {
			return domain.SessionRecord{}, err
		}
		if !found || !project.ArchivedAt.IsZero() {
			return domain.SessionRecord{}, fmt.Errorf("%w: project is unavailable or archived", errTaskMergeHeld)
		}
	}
	rows, err := s.Runtime.Store.ListSessions(ctx, rec.ProjectID)
	if err != nil {
		return domain.SessionRecord{}, err
	}
	ids := []domain.SessionID{rec.ID}
	for _, r := range rows {
		if r.TaskParentID == rec.ID {
			if r.TaskAgentLocked || r.TaskAgentStopPending {
				return domain.SessionRecord{}, fmt.Errorf("%w: task agent is locked or stopping", errTaskMergeHeld)
			}
			// Archived/terminated agents retain history but no longer own task work.
			// An exited, resumable controller is different: Stop remains a merge hold.
			if r.TaskAgentArchived || r.IsTerminated {
				continue
			}
			ids = append(ids, r.ID)
			if err := s.memberReady(ctx, r); err != nil {
				return domain.SessionRecord{}, err
			}
		}
	}
	pauseStore, ok := s.Runtime.Store.(interface {
		CooperativePauseActive(context.Context, domain.SessionID) (bool, error)
	})
	if !ok {
		return domain.SessionRecord{}, errors.New("checkpoint pause guard is unavailable")
	}
	for _, id := range ids {
		held, err := pauseStore.CooperativePauseActive(ctx, id)
		if err != nil {
			return domain.SessionRecord{}, err
		}
		if held {
			return domain.SessionRecord{}, fmt.Errorf("%w: checkpoint pause is active", errTaskMergeHeld)
		}
	}
	interrupted, err := s.Runtime.Store.ListInterruptedSessions(ctx, ids)
	if err != nil {
		return domain.SessionRecord{}, err
	}
	for _, held := range interrupted {
		if held {
			return domain.SessionRecord{}, fmt.Errorf("%w: task or agent was stopped; explicitly resume before merging", errTaskMergeHeld)
		}
	}
	return rec, nil
}

// memberReady combines durable Stop/activity facts with this daemon's current
// runtime recovery result. A saved idle child is not evidence of a settled
// controller after restart. Repeat these reads in the final merge guard.
func (s *TaskMergeService) memberReady(ctx context.Context, rec domain.SessionRecord) error {
	if err := mergeMemberActivity(rec); err != nil {
		return err
	}
	current, err := s.Runtime.Sessions.Get(ctx, rec.ID)
	if err != nil {
		return err
	}
	if !workflow.DirectRuntime(rec.ID, current.ID, current.StatusReadiness).OK() {
		return fmt.Errorf("waiting for runtime ownership verification for %s", rec.ID)
	}
	return mergeMemberActivity(current.SessionRecord)
}
func mergeMemberActivity(rec domain.SessionRecord) error {
	check := workflow.DirectMember(rec)
	if check.OK() {
		return nil
	}
	switch check.Reason {
	case "member_stopped":
		return fmt.Errorf("%w: agent %s is stopped, locked, archived or held; resume it before merging", errTaskMergeHeld, rec.ID)
	default:
		return fmt.Errorf("waiting for agent %s to settle", rec.ID)
	}
}

func (s *TaskMergeService) permitted(ctx context.Context, p domain.TaskAutoMerge) (domain.Session, error) {
	if s.Runtime.FeedbackReady == nil {
		return domain.Session{}, errors.New("complete review feedback guard is unavailable")
	}
	rec, err := s.executionReady(ctx, p)
	if err != nil {
		return domain.Session{}, err
	}
	i := domain.WorkQueueItem{ProjectID: rec.ProjectID, LeadSessionID: rec.ID, Revision: p.Revision, Settings: domain.WorkQueueSettings{AutoMerge: true}}
	ready, err := s.Runtime.MergeReady(ctx, i)
	if err != nil {
		return domain.Session{}, err
	}
	task, err := s.Runtime.Sessions.Get(ctx, rec.ID)
	if err != nil {
		return task, err
	}
	check := workflow.DirectAdmission(ready, task)
	if !check.OK() {
		switch check.Reason {
		case "no_pr":
			return task, errors.New("waiting for a tracked PR")
		case "display_status":
			return task, fmt.Errorf("waiting for merge guards: %s", task.DisplayStatus)
		case "runtime_unverified":
			return task, errors.New("waiting for runtime ownership verification")
		default:
			return task, errors.New("waiting for settled task work, current-head review and passing checks")
		}
	}
	if _, err := s.executionReady(ctx, p); err != nil {
		return task, err
	}
	// Read permission last: slow review/provider reads cannot retain an old opt-in.
	current, err := s.Store.TaskAutoMerge(ctx, p.TaskID)
	if err != nil {
		return task, err
	}
	if !workflow.Consent(p.Revision, current).OK() {
		return task, errors.New("auto merge was disabled or its policy owner changed")
	}
	return task, nil
}
func (s *TaskMergeService) reconcileTask(ctx context.Context, p domain.TaskAutoMerge) (string, string, error) {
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

func (s *TaskMergeService) directGuard(ctx context.Context, p domain.TaskAutoMerge, pr domain.PRFacts) error {
	if _, err := s.permitted(ctx, p); err != nil {
		return err
	}
	tracked, found, err := s.Runtime.Store.GetPR(ctx, pr.URL)
	if err != nil {
		return err
	}
	if !found || tracked.SessionID != p.TaskID || tracked.HeadSHA != pr.HeadSHA {
		return prsvc.ErrPRHeadChanged
	}
	rec, found, err := s.Store.GetSession(ctx, p.TaskID)
	if err != nil {
		return err
	}
	if !found || rec.ExecutionBlocked() {
		return errTaskMergeHeld
	}
	return ctx.Err()
}
