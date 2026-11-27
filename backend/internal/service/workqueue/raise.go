package workqueue

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

// AgentDraftInput deliberately excludes execution settings, state and attribution.
type AgentDraftInput struct {
	ClientRequestID string             `json:"clientRequestId" maxLength:"64"`
	Title           string             `json:"title,omitempty" maxLength:"120"`
	Description     string             `json:"description" maxLength:"102400"`
	Attachments     *[]AttachmentInput `json:"attachments,omitempty" maxItems:"8"`
	Category        *string            `json:"category,omitempty" enum:"feature,bug,chore,other"`
	LaneID          string             `json:"laneId,omitempty"`
}

// Raise saves a draft from a live project agent, using only project defaults.
func (s *Service) Raise(ctx context.Context, project domain.ProjectID, caller domain.SessionID, in AgentDraftInput) (domain.WorkQueueItem, error) {
	actor, found, err := s.d.Store.GetSession(ctx, caller)
	if err != nil {
		return domain.WorkQueueItem{}, err
	}
	if caller == "" || !found || project == "" || actor.ProjectID != project || actor.IsTerminated || actor.TaskAgentLocked || actor.TaskAgentArchived {
		return domain.WorkQueueItem{}, apierr.Forbidden("WORK_QUEUE_AGENT_REQUIRED", "A live agent in this project is required to raise a draft")
	}

	name := actor.DisplayName
	if name == "" {
		name = string(actor.ID)
	}
	draft := true
	return s.create(ctx, project, ItemInput{ClientRequestID: in.ClientRequestID, Title: in.Title, Prompt: in.Description, Attachments: in.Attachments, Category: in.Category, LaneID: in.LaneID, Draft: &draft}, &domain.WorkQueueAgent{SessionID: actor.ID, Name: name})
}

func agentSessionID(agent *domain.WorkQueueAgent) domain.SessionID {
	if agent == nil {
		return ""
	}
	return agent.SessionID
}
