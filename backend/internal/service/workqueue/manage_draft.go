package workqueue

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

// AgentDraftEdit changes draft fields or requests a standalone transition.
// Dependencies and attachments are replacement lists. A nil slice preserves
// dependencies, a nil attachment pointer preserves files, and [] clears either.
type AgentDraftEdit struct {
	Transition    *string            `json:"transition,omitempty" nullable:"false" enum:"mark-pending,return-to-draft" description:"Change eligibility before pickup. Supply only revision and transition."`
	WorkflowRef   *string            `json:"workflowRef,omitempty" nullable:"false" description:"Compatible built-in or published project revision (ID@VERSION). Omit to preserve or send an empty string for Default."`
	Revision      int64              `json:"revision"`
	Title         *string            `json:"title,omitempty" maxLength:"120"`
	Description   *string            `json:"description,omitempty" maxLength:"102400"`
	Category      *string            `json:"category,omitempty" enum:"feature,bug,chore,other"`
	LaneID        *string            `json:"laneId,omitempty"`
	DependencyIDs []string           `json:"dependencyIds,omitzero" maxItems:"1000" description:"Replace all prerequisite item IDs. Omit to preserve or send [] to clear."`
	Attachments   *[]AttachmentInput `json:"attachments,omitempty" maxItems:"8"`
}

func (in AgentDraftEdit) hasEdits() bool {
	return in.WorkflowRef != nil || in.Title != nil || in.Description != nil || in.Category != nil || in.LaneID != nil || in.DependencyIDs != nil || in.Attachments != nil
}

// AgentDraftEditResult reports the committed item and applied field names.
type AgentDraftEditResult struct {
	Item          domain.WorkQueueItem `json:"item"`
	ChangedFields []string             `json:"changedFields"`
}

// AgentDraftDeleteResult identifies a successful revision-fenced removal.
type AgentDraftDeleteResult struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
	Deleted  bool   `json:"deleted"`
}

func (s *Service) draftActor(ctx context.Context, project domain.ProjectID, actor domain.SessionID) error {
	if !caller.AgentScopeMatches(ctx, string(actor), string(project)) {
		return apierr.Forbidden("WORK_QUEUE_AGENT_REQUIRED", "A scoped agent CLI connection in this project is required")
	}
	a, found, err := s.d.Store.GetSession(ctx, actor)
	if err != nil {
		return err
	}
	if !found || a.AutomationInvocation || a.ProjectID != project || a.IsTerminated || a.TaskAgentLocked || a.TaskAgentArchived {
		return apierr.Forbidden("WORK_QUEUE_AGENT_REQUIRED", "A live unlocked agent in this project is required")
	}
	_, err = s.project(ctx, project, true)
	return err
}

// ReadDraft returns the full brief and revision on either side of a draft transition.
func (s *Service) ReadDraft(ctx context.Context, project domain.ProjectID, id string, actor domain.SessionID) (domain.WorkQueueItem, error) {
	if err := s.draftActor(ctx, project, actor); err != nil {
		return domain.WorkQueueItem{}, err
	}
	item, err := s.Item(ctx, project, id)
	if err != nil {
		return item, err
	}
	if item.State != "pending" || item.StartedAt != nil || item.LeadSessionID != "" {
		return item, changed(domain.ErrWorkQueueConflict)
	}
	return item, nil
}

func notDraft() error {
	return apierr.Conflict("WORK_QUEUE_NOT_DRAFT", "Return pending work to draft before editing or deleting it", nil)
}

// EditDraft keeps content edits separate from execution eligibility changes.
func (s *Service) EditDraft(ctx context.Context, project domain.ProjectID, id string, actor domain.SessionID, in AgentDraftEdit) (out AgentDraftEditResult, err error) {
	unlock := s.lockAttachmentOwner(id)
	defer unlock()
	if caller.HasAutomationScope(ctx) {
		return s.markAutomationPending(ctx, project, id, actor, in)
	}
	item, err := s.ReadDraft(ctx, project, id, actor)
	if err != nil {
		return out, err
	}
	if in.Revision < 1 {
		return out, invalid(fmt.Errorf("a positive revision is required"))
	}
	if item.Revision != in.Revision {
		return out, changed(domain.ErrWorkQueueConflict)
	}
	if in.Transition != nil {
		if in.hasEdits() {
			return out, invalid(fmt.Errorf("submit a draft transition separately from edits"))
		}
		return s.transitionDraft(ctx, item, actor, *in.Transition)
	}
	if !item.Draft {
		return out, notDraft()
	}
	if in.WorkflowRef != nil {
		item.Settings.WorkflowRef = *in.WorkflowRef
		if err := item.Settings.Validate(); err != nil {
			return out, invalid(err)
		}
		out.ChangedFields = append(out.ChangedFields, "workflowRef")
	}
	if in.Title != nil {
		if strings.TrimSpace(*in.Title) == "" {
			return out, invalid(fmt.Errorf("title must not be empty"))
		}
		if err := domain.ValidateWorkQueueTitle(*in.Title); err != nil {
			return out, invalid(err)
		}
		item.Title = strings.TrimSpace(*in.Title)
		out.ChangedFields = append(out.ChangedFields, "title")
	}
	if in.Description != nil {
		if err := domain.ValidateWorkQueuePrompt(*in.Description); err != nil {
			return out, invalid(err)
		}
		item.Prompt = *in.Description
		out.ChangedFields = append(out.ChangedFields, "description")
	}
	if in.Category != nil {
		if strings.TrimSpace(*in.Category) == "" {
			return out, invalid(fmt.Errorf("category must not be empty"))
		}
		if err := domain.ValidateWorkQueueCategory(*in.Category); err != nil {
			return out, invalid(err)
		}
		item.Category = *in.Category
		out.ChangedFields = append(out.ChangedFields, "category")
	}
	if in.LaneID != nil {
		if err := s.lane(ctx, project, *in.LaneID); err != nil {
			return out, err
		}
		item.LaneID = *in.LaneID
		out.ChangedFields = append(out.ChangedFields, "laneId")
	}
	if in.DependencyIDs != nil {
		item.DependencyIDs = in.DependencyIDs
		out.ChangedFields = append(out.ChangedFields, "dependencyIds")
	}
	if in.Attachments != nil {
		out.ChangedFields = append(out.ChangedFields, "attachments")
	}
	if len(out.ChangedFields) == 0 {
		return out, invalid(fmt.Errorf("provide at least one draft field to edit"))
	}
	defer func() { err = errors.Join(err, s.pruneAttachments(ctx, project, id)) }()
	item.Attachments, err = s.saveAttachments(ctx, id, item.Attachments, in.Attachments)
	if err != nil {
		return out, err
	}
	item.UpdatedAt = s.d.Now().UTC()
	if err := s.d.Store.EditWorkQueueDraft(ctx, &item, actor); err != nil {
		return out, changed(err)
	}
	// Return this committed revision, not a later human edit observed by a reread.
	item.Revision++
	out.Item = item
	return out, nil
}

var pendingDenied = apierr.Forbidden("AUTOMATION_PENDING_DENIED", "A current grant and an unchanged draft from this run are required")

type pendingStore interface {
	RecordChangedDraftRefusal(context.Context, string, domain.ProjectID, string) error
	AutomationPendingReceipt(context.Context, string, domain.ProjectID, string) (domain.AutomationDraftReceipt, error)
	TransitionAutomationDraft(context.Context, *domain.WorkQueueItem, domain.SessionID, string) error
}

// Authenticate the immutable creation receipt before loading anything
// mutable. A replay can acknowledge success even after pickup or deletion.
func (s *Service) markAutomationPending(ctx context.Context, project domain.ProjectID, id string, actor domain.SessionID, in AgentDraftEdit) (AgentDraftEditResult, error) {
	var out AgentDraftEditResult
	store, ok := s.d.Store.(pendingStore)
	if !ok || s.d.HostID == "" || actor == "" || string(actor) != caller.AgentSession(ctx) || in.hasEdits() ||
		in.Transition == nil || *in.Transition != "mark-pending" || in.Revision != domain.AutomationDraftCreationRevision {
		return out, pendingDenied
	}
	receipt, err := store.AutomationPendingReceipt(ctx, s.d.HostID, project, id)
	if errors.Is(err, domain.ErrAutomationDraftDenied) {
		return out, pendingDenied
	}
	if err != nil {
		return out, err
	}
	if receipt.MarkedPendingAt != nil {
		return pendingResult(&receipt), nil
	}
	item, found, err := s.d.Store.GetWorkQueueItem(ctx, id)
	if err != nil {
		return out, err
	}
	if found && item.ProjectID == project && item.Draft && item.Revision > in.Revision {
		return out, s.changedAutomationDraft(ctx, project, id)
	}
	if !found || item.ProjectID != project || item.Revision != in.Revision || !item.Draft {
		return out, changed(domain.ErrWorkQueueConflict)
	}
	return s.transitionDraft(ctx, item, actor, *in.Transition)
}

func (s *Service) changedAutomationDraft(ctx context.Context, project domain.ProjectID, id string) error {
	err := s.d.Store.(pendingStore).RecordChangedDraftRefusal(ctx, s.d.HostID, project, id)
	if errors.Is(err, domain.ErrAutomationDraftDenied) {
		return pendingDenied
	}
	if err != nil {
		return err
	}
	return changed(domain.ErrWorkQueueConflict)
}

func pendingResult(receipt *domain.AutomationDraftReceipt) AgentDraftEditResult {
	return AgentDraftEditResult{Item: domain.WorkQueueItem{DraftReceipt: receipt}, ChangedFields: []string{"draft"}}
}

func (s *Service) transitionDraft(ctx context.Context, item domain.WorkQueueItem, actor domain.SessionID, transition string) (AgentDraftEditResult, error) {
	var out AgentDraftEditResult
	if transition != "mark-pending" && transition != "return-to-draft" {
		return out, invalid(fmt.Errorf("choose mark-pending or return-to-draft"))
	}
	draft := transition == "return-to-draft"
	if item.Draft == draft {
		return out, changed(domain.ErrWorkQueueConflict)
	}
	item.Draft = draft
	if !draft {
		if err := item.Settings.ValidatePrompt(item.Prompt, false); err != nil {
			return out, invalid(err)
		}
		if err := s.validateReviewTarget(ctx, item.ProjectID, item.Settings); err != nil {
			return out, invalid(err)
		}
	}
	item.UpdatedAt = s.d.Now().UTC()
	if caller.HasAutomationScope(ctx) {
		if err := s.d.Store.(pendingStore).TransitionAutomationDraft(ctx, &item, actor, s.d.HostID); err != nil {
			if errors.Is(err, domain.ErrWorkQueueConflict) {
				return out, s.changedAutomationDraft(ctx, item.ProjectID, item.ID)
			}
			if errors.Is(err, domain.ErrAutomationDraftDenied) {
				return out, pendingDenied
			}
			return out, changed(err)
		}
		s.WakeProject(item.ProjectID)
		return pendingResult(item.DraftReceipt), nil
	}
	if err := s.d.Store.TransitionWorkQueueDraft(ctx, &item, actor); err != nil {
		return out, changed(err)
	}
	item.Revision++
	s.WakeProject(item.ProjectID)
	return AgentDraftEditResult{Item: item, ChangedFields: []string{"draft"}}, nil
}

// DeleteDraft removes an authorized unadmitted draft at the supplied revision.
func (s *Service) DeleteDraft(ctx context.Context, project domain.ProjectID, id string, actor domain.SessionID, revision int64) (out AgentDraftDeleteResult, err error) {
	unlock := s.lockAttachmentOwner(id)
	defer unlock()
	item, err := s.ReadDraft(ctx, project, id, actor)
	if err != nil {
		return out, err
	}
	if revision < 1 {
		return out, invalid(fmt.Errorf("a positive revision is required"))
	}
	if item.Revision != revision {
		return out, changed(domain.ErrWorkQueueConflict)
	}
	if !item.Draft {
		return out, notDraft()
	}
	if err := s.d.Store.DeleteWorkQueueDraft(ctx, project, id, revision, actor, s.d.Now().UTC()); err != nil {
		return out, changed(err)
	}
	out = AgentDraftDeleteResult{ID: id, Revision: revision, Deleted: true}
	return out, s.pruneAttachments(ctx, project, id)
}
