package session

import (
	"context"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
)

// StopAgentsRequest selects agents on the owning daemon.
type StopAgentsRequest = sessionmanager.StopAgentsSelection

// StoppedAgent is the safe result for one selected agent.
type StoppedAgent struct {
	SessionID domain.SessionID `json:"sessionId"`
	State     string           `json:"state" enum:"stopped,already_stopped,failed"`
	// State stays failed for existing callers when either shutdown failed.
	AgentState     string `json:"agentState,omitempty" enum:"stopped,already_stopped,failed"`
	ReviewerFailed bool   `json:"reviewerFailed,omitempty"`
	ErrorCode      string `json:"errorCode,omitempty"`
	Error          string `json:"error,omitempty"`
}

// StopAgentsResult includes successful, already stopped and failed selections.
type StopAgentsResult struct {
	Agents []StoppedAgent `json:"agents"`
}

// StopAgents delegates process-only shutdown without deleting session history.
func (s *Service) StopAgents(ctx context.Context, selection StopAgentsRequest) (StopAgentsResult, error) {
	manager, ok := s.manager.(interface {
		StopAgents(context.Context, sessionmanager.StopAgentsSelection) ([]sessionmanager.StopAgentResult, error)
	})
	if !ok {
		return StopAgentsResult{}, apierr.Conflict("AGENT_STOP_UNSUPPORTED", "This daemon cannot stop groups of agents", nil)
	}
	results, err := manager.StopAgents(ctx, selection)
	if err != nil {
		if errors.Is(err, sessionmanager.ErrInvalidStopScope) {
			return StopAgentsResult{}, apierr.Invalid("INVALID_STOP_SCOPE", err.Error(), nil)
		}
		return StopAgentsResult{}, toAPIError(err)
	}
	out := StopAgentsResult{Agents: []StoppedAgent{}}
	for _, result := range results {
		a := StoppedAgent{SessionID: result.SessionID, State: "stopped", ReviewerFailed: result.ReviewerErr != nil}
		if result.AlreadyStopped {
			a.State = "already_stopped"
		}
		if result.Err != nil {
			a.State = "failed"
		}
		if a.ReviewerFailed {
			a.AgentState = a.State
			a.State = "failed"
		}
		if failure := errors.Join(result.Err, result.ReviewerErr); failure != nil {
			var apiErr *apierr.Error
			if errors.As(toAPIError(failure), &apiErr) {
				a.ErrorCode, a.Error = apiErr.Code, apiErr.Message
			} else {
				a.ErrorCode, a.Error = "AGENT_STOP_FAILED", "Could not confirm that this agent stopped"
			}
			if s.logger != nil {
				s.logger.Warn("stop agent failed", "sessionId", result.SessionID, "error", failure)
			}
		}
		out.Agents = append(out.Agents, a)
	}
	return out, nil
}
