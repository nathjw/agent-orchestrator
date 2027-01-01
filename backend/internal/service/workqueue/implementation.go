package workqueue

import (
	"context"
	"errors"
	"strconv"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	prsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/pr"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Delivery reads both admission and assignment evidence without selecting an
// operation. An empty item ID denotes a direct owner.
func (r SessionRuntime) Delivery(ctx context.Context, item domain.WorkQueueItem) (workflow.Delivery, error) {
	checks := &leadChecks{SessionRuntime: r}
	if _, err := checks.MergeReady(ctx, item); err != nil {
		return workflow.Delivery{}, err
	}
	if checks.delivery == nil {
		return workflow.Delivery{}, prsvc.ErrPRPreconditions
	}
	return *checks.delivery, nil
}

func (p Progress) recipient(item domain.WorkQueueItem) domain.SessionID {
	if p.State == recoverMissingPR {
		return item.LeadSessionID
	}
	if p.Supervisor != "" {
		return p.Supervisor
	}
	return item.OrchestratorID
}

func AttentionEvidence(item domain.WorkQueueItem, p Progress) workflow.Fact {
	check := workflow.Check{State: workflow.Blocked, Reason: p.State}
	if p.State == "manual_intervention" {
		p.Boundary = workflow.Identity(item.ID, p.Reason)
		check.State, check.Reason, check.Evidence = workflow.Ready, p.Reason, p.Boundary
	}
	if (p.State == "needs_attention" || p.State == recoverMissingPR) && p.Boundary != "" {
		check.State = workflow.Ready
		check.Reason = p.Reason
		check.Evidence = p.Boundary
	}
	return workflow.Evidence("ao.queueAttention", check, workflow.Identity(item.ID, p.recipient(item), p.Boundary), workflow.Subject{Scope: "item", Version: item.Revision, Identity: item.ID})
}

// ErrNoticeNotScheduled indicates that no coordination input was attempted.
var ErrNoticeNotScheduled = errors.New("supervisor notice not scheduled")

func (r SessionRuntime) NotifyBoundary(ctx context.Context, item domain.WorkQueueItem, generation int64, boundary, effectKey string) error {
	progress, err := r.Progress(ctx, item)
	if err != nil {
		return errors.Join(ErrNoticeNotScheduled, err)
	}
	fact := AttentionEvidence(item, progress)
	if !fact.Check.OK() || fact.Occurrence != boundary {
		return errors.Join(ErrNoticeNotScheduled, domain.ErrWorkQueueConflict)
	}
	if err := r.queueCurrent(ctx, item, generation); err != nil {
		return errors.Join(ErrNoticeNotScheduled, err)
	}
	if progress.State == "manual_intervention" {
		writer, ok := r.Store.(interface {
			BlockWorkflowQueueItem(context.Context, domain.WorkQueueItem, string, string, bool) error
		})
		if !ok {
			return ErrNoticeNotScheduled
		}
		if err := writer.BlockWorkflowQueueItem(ctx, item, effectKey, progress.Reason, progress.requireNoPR); err != nil {
			return errors.Join(ErrNoticeNotScheduled, err)
		}
		return nil
	}
	if progress.State == recoverMissingPR {
		return r.requestMissingPR(ctx, item, progress)
	}
	err = r.notifyAttention(ctx, item, progress)

	if errors.Is(err, errRecoveryPending) {
		// A persisted queue input is the receipt for notification scheduling.
		item.OrchestratorID = progress.recipient(item)
		if r.AttentionScheduled(ctx, item, progress.Boundary) {
			return nil
		}
	}
	return err
}

func (r SessionRuntime) AttentionScheduled(ctx context.Context, item domain.WorkQueueItem, boundary string) bool {
	return item.OrchestratorID != "" && r.AttentionRecipient(ctx, item, boundary) == item.OrchestratorID
}

// AttentionRecipient returns the immutable scheduling receipt's recipient.
// A saved notice does not prove the recipient processed it.
func (r SessionRuntime) AttentionRecipient(ctx context.Context, item domain.WorkQueueItem, boundary string) domain.SessionID {
	if boundary == missingPRRequestID(item) {
		w, found, err := r.Work(ctx, boundary)
		if err == nil && found && isMissingPRRequest(w, item) {
			return item.LeadSessionID
		}
		return ""
	}
	_, w, found, err := r.attentionRequest(ctx, item, boundary)
	if err != nil || !found || legacyReviewNotice(w) {
		return ""
	}
	id, ok := domain.WorkQueueAttentionItem(w)
	if !ok || id != item.ID {
		return ""
	}
	if m := w.MessageMetadata; m != nil {
		if m.Subject != nil && m.Subject.SessionID != item.LeadSessionID {
			return ""
		}
		if m.Recipient != nil && m.Recipient.SessionID != w.TargetSessionID {
			return ""
		}
	}
	return w.TargetSessionID
}

func (r SessionRuntime) queueCurrent(ctx context.Context, item domain.WorkQueueItem, generation int64) error {
	q, found, err := r.Store.GetWorkQueue(ctx, item.ProjectID)
	if err != nil {
		return err
	}
	if !found || !workflow.QueueGeneration(generation, q).OK() {
		return domain.ErrWorkQueueConflict
	}
	current, found, err := r.Store.GetWorkQueueItem(ctx, item.ID)
	if err != nil {
		return err
	}
	if !found || current.ID != item.ID || current.ProjectID != item.ProjectID || current.Settings.AutoMerge != item.Settings.AutoMerge || current.LeadSessionID != item.LeadSessionID || current.State != "in_progress" || current.Phase != "running" || current.CancelRequested || current.PRCycle != item.PRCycle || current.Revision != item.Revision {
		return domain.ErrWorkQueueConflict
	}
	if blocked, err := budgetBlocked(ctx, r.Store, item.ID); err != nil {
		return err
	} else if blocked {
		return prsvc.ErrPRPreconditions
	}
	return nil
}

// ErrMergeNotSubmitted covers both admission vetoes and proven pre-send failures.
var ErrMergeNotSubmitted = ports.ErrSCMMergeNotSubmitted

// MergeOne is shared by direct and queued workflow claims. The extra guard
// resolves current workflow ownership and any QA decisions for this exact
// occurrence. Successful submission is never evidence of delivery.
func (s *TaskMergeService) MergeOne(ctx context.Context, item domain.WorkQueueItem, generation int64, target workflow.Check, authorize func(context.Context) error) (err error) {
	admitted := false
	defer func() {
		if err != nil && !admitted {
			err = errors.Join(ErrMergeNotSubmitted, err)
		}
	}()
	r := s.Runtime
	if !target.OK() || target.HeadSHA == "" || target.PRURL == "" || authorize == nil || r.FeedbackReady == nil || r.Merger == nil || !item.Settings.AutoMerge || !item.Settings.TaskType.Eligibility().AutoMerge {
		return prsvc.ErrPRPreconditions
	}
	if !s.DispatchGate.Enter() {
		return prsvc.ErrPRPreconditions
	}
	defer s.DispatchGate.Leave()
	pr, ok, err := r.Store.GetPR(ctx, target.PRURL)
	if err != nil {
		return err
	}
	if !ok || pr.URL != target.PRURL || pr.SessionID != item.LeadSessionID || pr.HeadSHA != target.HeadSHA || pr.Merged || pr.Closed || pr.Draft {
		return prsvc.ErrPRHeadChanged
	}
	pinned := domain.PRFacts{URL: target.PRURL, HeadSHA: target.HeadSHA, Number: pr.Number}
	guard := func(ctx context.Context) error {
		task, err := r.Sessions.Get(ctx, item.LeadSessionID)
		if err != nil {
			return err
		}
		if task.ID != item.LeadSessionID || task.StatusReadiness != "ready" || task.TaskAgentLocked || task.TaskAgentStopPending || task.WorkQueueHeld {
			return prsvc.ErrPRPreconditions
		}
		match := false
		for _, p := range task.PRs {
			if p.Closed && !p.Merged {
				return prsvc.ErrPRPreconditions
			}
			if p.URL == pinned.URL && p.HeadSHA == pinned.HeadSHA && !p.Merged && !p.Draft {
				match = true
			}
		}
		if !match {
			return prsvc.ErrPRHeadChanged
		}
		if item.ID == "" {
			if err := s.directGuard(ctx, domain.TaskAutoMerge{TaskID: item.LeadSessionID, Revision: item.Revision, Enabled: true, Owner: "task"}, pinned); err != nil {
				return err
			}
		} else {
			if err := r.queueGuard(ctx, item, generation, pinned); err != nil {
				return err
			}
			if err := r.reviewMembersReadyForMerge(ctx, item); err != nil {
				return err
			}
		}
		if err := authorize(ctx); err != nil {
			return err
		}
		latest, found, err := r.Store.GetPR(ctx, pinned.URL)
		if err != nil {
			return err
		}
		if !found || latest.URL != pinned.URL || latest.Number != pinned.Number || latest.TargetBranch != pr.TargetBranch || latest.SessionID != item.LeadSessionID || latest.HeadSHA != pinned.HeadSHA || latest.Merged || latest.Draft || latest.Closed || latest.ReviewPartial {
			return prsvc.ErrPRHeadChanged
		}
		if target.BaseSHA != "" && latest.BaseSHA != target.BaseSHA {
			return prsvc.ErrPRPreconditions
		}
		if item.ID != "" {
			// Workflow authorization can also span a reviewer edit.
			if err := r.checkQueueReviewer(ctx, item, item.Settings.AutoReview || task.AutoReviewEnabled, item.Settings.PrimaryReviewer(task.SessionRecord)); err != nil {
				return err
			}
			return r.queueCurrent(ctx, item, generation)
		}
		policy, err := s.Store.TaskAutoMerge(ctx, item.LeadSessionID)
		if err != nil {
			return err
		}
		if !workflow.Consent(item.Revision, policy).OK() {
			return prsvc.ErrPRPreconditions
		}
		return ctx.Err()
	}
	if err := guard(ctx); err != nil {
		return err
	}
	_, err = r.Merger.Merge(ctx, prsvc.MergeRequest{
		PRID: strconv.Itoa(pr.Number), PRURL: target.PRURL,
		ExpectedHeadSHA: target.HeadSHA, ExpectedBaseSHA: target.BaseSHA,
		AllowNoChecks: true, RequireStackCheck: true,
		BeforeMerge: func(ctx context.Context) error {
			if err := guard(ctx); err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			admitted = true
			return nil
		},
	})
	return err
}
func (r SessionRuntime) reviewMembersReadyForMerge(ctx context.Context, item domain.WorkQueueItem) error {
	members, err := r.Store.ListSessions(ctx, item.ProjectID)
	if err != nil {
		return err
	}
	for _, m := range members {
		if m.TaskParentID != item.LeadSessionID || m.TaskAgentArchived {
			continue
		}
		if !workflow.DirectMember(m).OK() {
			return prsvc.ErrPRPreconditions
		}
		child, err := r.Sessions.Get(ctx, m.ID)
		if err != nil {
			return err
		}
		if !workflow.DirectRuntime(m.ID, child.ID, child.StatusReadiness).OK() {
			return prsvc.ErrPRPreconditions
		}
	}
	return nil
}
