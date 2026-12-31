package workqueue

import (
	"context"
	"fmt"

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
