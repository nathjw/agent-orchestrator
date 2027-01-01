package workqueue

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

// AgentDraftInput accepts a workflow reference but no settings, state or attribution.
type AgentDraftInput struct {
	WorkflowRef     *string            `json:"workflowRef,omitempty" nullable:"false" minLength:"1" description:"Compatible built-in or published project revision (ID@VERSION). Omit for project defaults."`
	ClientRequestID string             `json:"clientRequestId" maxLength:"64"`
	Title           string             `json:"title" minLength:"1" maxLength:"120"`
	Description     string             `json:"description" maxLength:"102400"`
	Attachments     *[]AttachmentInput `json:"attachments,omitempty" maxItems:"8"`
	Category        *string            `json:"category,omitempty" enum:"feature,bug,chore,other"`
	DependencyIDs   []string           `json:"dependencyIds,omitempty" maxItems:"1000"`
	LaneID          string             `json:"laneId,omitempty"`
}

// Raise saves a draft from a live project agent, optionally proposing a workflow.
func (s *Service) Raise(ctx context.Context, project domain.ProjectID, actorID domain.SessionID, in AgentDraftInput) (domain.WorkQueueItem, error) {
	if caller.HasAutomationScope(ctx) {
		return s.raiseAutomationDraft(ctx, project, actorID, in)
	}
	if (in.WorkflowRef != nil || caller.HasAgentScope(ctx)) && !caller.AgentScopeMatches(ctx, string(actorID), string(project)) {
		return domain.WorkQueueItem{}, apierr.Forbidden("WORK_QUEUE_AGENT_REQUIRED", "A scoped agent CLI connection in this project is required")
	}
	actor, found, err := s.d.Store.GetSession(ctx, actorID)
	if err != nil {
		return domain.WorkQueueItem{}, err
	}
	if actorID == "" || !found || actor.AutomationInvocation || project == "" || actor.ProjectID != project || actor.IsTerminated || actor.TaskAgentLocked || actor.TaskAgentArchived {
		return domain.WorkQueueItem{}, apierr.Forbidden("WORK_QUEUE_AGENT_REQUIRED", "A live agent in this project is required to raise a draft")
	}

	if in.WorkflowRef != nil && !domain.ValidWorkflowRevision(*in.WorkflowRef) {
		return domain.WorkQueueItem{}, invalid(fmt.Errorf("provide a workflow revision such as ao.implementation@1 or omit workflowRef for project defaults"))
	}
	name := actor.DisplayName
	if name == "" {
		name = string(actor.ID)
	}
	draft := true
	return s.create(ctx, project, ItemInput{
		ClientRequestID: in.ClientRequestID, Title: in.Title, Prompt: in.Description,
		Attachments: in.Attachments, Category: in.Category, LaneID: in.LaneID,
		DependencyIDs: in.DependencyIDs, Draft: &draft,
	}, &domain.WorkQueueAgent{SessionID: actor.ID, Name: name}, in.WorkflowRef)
}

// Keep the scheduled path independent of project defaults, file handling,
// workflow discovery and mutable item reads (even on an exact replay).
func (s *Service) raiseAutomationDraft(ctx context.Context, project domain.ProjectID, actorID domain.SessionID, in AgentDraftInput) (domain.WorkQueueItem, error) {
	denied := apierr.Forbidden("AUTOMATION_DRAFT_DENIED", "A live draft grant for this destination and lane is required")
	store, ok := s.d.Store.(interface {
		CreateAutomationDraft(context.Context, domain.WorkQueueItem, string, string) (domain.WorkQueueItem, error)
	})
	if !ok || s.d.HostID == "" || project == "" || in.LaneID == "" || actorID == "" || string(actorID) != caller.AgentSession(ctx) ||
		in.WorkflowRef != nil || in.Attachments != nil || in.DependencyIDs != nil {
		return domain.WorkQueueItem{}, denied
	}
	actor, found, err := s.d.Store.GetSession(ctx, actorID)
	if err != nil {
		return domain.WorkQueueItem{}, err
	}
	if !found || !actor.AutomationInvocation || actor.AutomationRunID == nil || actor.IsTerminated || actor.TaskAgentLocked || actor.TaskAgentArchived || actor.TaskAgentStopPending ||
		!caller.AutomationScopeMatches(ctx, string(actor.ID), string(actor.ProjectID), actor.CreatedAt.UTC().Format(time.RFC3339Nano), string(*actor.AutomationRunID)) {
		return domain.WorkQueueItem{}, denied
	}
	category := "other"
	if in.Category != nil {
		category = *in.Category
	}
	if !domain.ValidCoordinationRequestID(in.ClientRequestID) || len(in.ClientRequestID) > 64 || strings.TrimSpace(in.Title) == "" || domain.ValidateWorkQueueTitle(in.Title) != nil || domain.ValidateWorkQueuePrompt(in.Description) != nil || domain.ValidateWorkQueueCategory(category) != nil {
		return domain.WorkQueueItem{}, invalid(fmt.Errorf("provide a valid draft request ID, title, description and category"))
	}
	name := actor.DisplayName
	if name == "" {
		name = string(actorID)
	}
	title := strings.TrimSpace(in.Title)
	payload, _ := json.Marshal([]string{string(project), in.LaneID, title, in.Description, category})
	item, err := store.CreateAutomationDraft(ctx, domain.WorkQueueItem{
		ID: "wq-" + s.d.NewID(), ProjectID: project, LaneID: in.LaneID, Draft: true, Title: title, Prompt: in.Description, Category: category,
		RaisedByAgent: &domain.WorkQueueAgent{SessionID: actorID, RunID: *actor.AutomationRunID, Name: name},
		CreationHash:  fmt.Sprintf("%x", sha256.Sum256(payload)), CreatedAt: s.d.Now().UTC(),
	}, s.d.HostID, in.ClientRequestID)
	if errors.Is(err, domain.ErrAutomationDraftDenied) {
		return domain.WorkQueueItem{}, denied
	}
	if errors.Is(err, domain.ErrAutomationDraftLimit) {
		return domain.WorkQueueItem{}, apierr.Conflict("AUTOMATION_DRAFT_LIMIT", "Draft limit reached", nil)
	}
	if err != nil {
		return domain.WorkQueueItem{}, changed(err)
	}
	return item, nil
}
