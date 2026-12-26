package chat

import (
	"context"
	"encoding/json"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// InteractionReference identifies what the person actually reviewed. A
// provider request ID alone is only unique inside its conversation.
type InteractionReference struct {
	ConversationID string `json:"conversationId"`
	ActivityID     string `json:"activityId"`
	Revision       int64  `json:"revision"`
}

type interactionReader interface {
	InteractionState(context.Context, domain.SessionRecord) (string, error)
	PendingInteraction(context.Context, string, string) (domain.ConversationActivity, error)
}

// ResolveReviewed never restores a controller. Use the same live controller
// for the identity check and the provider's single-consumer resolution.
func (s *Service) ResolveReviewed(ctx context.Context, id domain.SessionID, request string, expected InteractionReference, decision string, input *ports.ChatInputResponse) error {
	rec, err := s.requireChatSession(ctx, id)
	if err != nil {
		return err
	}
	reader, ok := s.store.(interactionReader)
	if !ok {
		return ports.ErrChatUnsupported
	}
	ctrl, err := s.Controller(id)
	if err != nil {
		return err
	}
	if expected.ConversationID == "" || expected.ConversationID != ctrl.ConversationID() {
		return ports.ErrChatRequestNotPending
	}
	state, err := reader.InteractionState(ctx, rec)
	if err != nil {
		return err
	}
	if state != "available" {
		return domain.ErrTaskAgentReadOnly
	}
	a, err := reader.PendingInteraction(ctx, expected.ConversationID, request)
	if err != nil {
		return err
	}
	if err := validateInteraction(a, expected, decision, input); err != nil {
		return err
	}
	if input != nil {
		return ctrl.ResolveInput(ctx, request, *input)
	}
	return ctrl.Resolve(ctx, request, ports.ChatDecision{ID: decision})
}

func validateInteraction(a domain.ConversationActivity, expected InteractionReference, decision string, input *ports.ChatInputResponse) error {
	if a.Status != domain.ActivityStatusPending || a.ID != expected.ActivityID || a.Revision != expected.Revision {
		return ports.ErrChatRequestNotPending
	}
	var detail struct {
		Method               string `json:"method"`
		CommandScopeComplete bool   `json:"commandScopeComplete"`
		Protocol             string `json:"protocol"`
		ToolKind             string `json:"toolKind"`
		Input                struct {
			Command string `json:"command"`
			Cwd     string `json:"cwd"`
		} `json:"input"`
		InputMode string                     `json:"inputMode"`
		Decisions []ports.ChatDecisionOption `json:"decisions"`
	}
	if json.Unmarshal(a.Detail, &detail) != nil {
		return ports.ErrChatDecisionNotOffered
	}
	if input != nil {
		if a.Kind != domain.ActivityKindUserInput || detail.InputMode != "form" || input.Action != ports.ChatInputActionAccept {
			return ports.ErrChatDecisionNotOffered
		}
		return nil
	}
	if a.Kind != domain.ActivityKindApproval {
		return ports.ErrChatRequestNotPending
	}
	codex := detail.Method == "item/commandExecution/requestApproval" && detail.CommandScopeComplete
	acp := detail.Protocol == "acp" && detail.ToolKind == "execute" && detail.Input.Command != "" && detail.Input.Cwd != ""
	if !codex && !acp {
		return ports.ErrChatDecisionNotOffered
	}
	matched := false
	for _, option := range detail.Decisions {
		if option.ID == decision {
			if matched || (option.Kind != ports.ChatDecisionAllowOnce && option.Kind != ports.ChatDecisionRejectOnce) {
				return ports.ErrChatDecisionNotOffered
			}
			matched = true
		}
	}
	if !matched {
		return ports.ErrChatDecisionNotOffered
	}
	return nil
}
