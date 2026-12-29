package chat

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// InteractionReference identifies what the person actually reviewed. The
// adapter can reuse a request ID even within a single conversation.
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
	ctrl, release, err := s.admitController(ctx, id, false)
	if errors.Is(err, errAsleep) {
		return ports.ErrChatRequestNotPending
	}
	if err != nil {
		return err
	}
	defer release()
	rec, err := s.requireChatSession(ctx, id)
	if err != nil {
		return err
	}
	reader, ok := s.store.(interactionReader)
	if !ok {
		return ports.ErrChatUnsupported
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
	return resolveInteraction(ctx, ctrl, reader, request, expected, decision, input)
}

// ResolveReviewedForReview pins the callback to a live review controller.
// A provider can reuse a request ID across rounds, even in the same thread.
func (s *Service) ResolveReviewedForReview(ctx context.Context, reviewID, request string, expected InteractionReference, decision string, input *ports.ChatInputResponse) error {
	ctrl, err := s.ControllerForOwner(domain.ReviewConversationOwner(reviewID))
	if err != nil {
		return err
	}
	reader, ok := s.store.(interactionReader)
	if !ok {
		return ports.ErrChatUnsupported
	}
	if expected.ConversationID == "" || expected.ConversationID != ctrl.ConversationID() {
		return ports.ErrChatRequestNotPending
	}
	return resolveInteraction(ctx, ctrl, reader, request, expected, decision, input)
}

func resolveInteraction(ctx context.Context, ctrl *Controller, reader interactionReader, request string, expected InteractionReference, decision string, input *ports.ChatInputResponse) error {
	a, err := reader.PendingInteraction(ctx, expected.ConversationID, request)
	if err != nil {
		return err
	}
	token, err := validateInteraction(a, expected, decision, input)
	if err != nil {
		return err
	}
	if input != nil {
		response := *input
		response.InteractionToken = token
		return ctrl.ResolveInput(ctx, request, response)
	}
	return ctrl.Resolve(ctx, request, ports.ChatDecision{ID: decision, InteractionToken: token})
}

func validateInteraction(a domain.ConversationActivity, expected InteractionReference, decision string, input *ports.ChatInputResponse) (string, error) {
	if a.Status != domain.ActivityStatusPending || a.ID != expected.ActivityID || a.Revision != expected.Revision {
		return "", ports.ErrChatRequestNotPending
	}
	var detail struct {
		InteractionToken     string `json:"interactionToken"`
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
		return "", ports.ErrChatDecisionNotOffered
	}
	// Only the token from this durable revision may consume the callback.
	if detail.InteractionToken == "" {
		return "", ports.ErrChatRequestNotPending
	}
	if input != nil {
		if a.Kind != domain.ActivityKindUserInput || detail.InputMode != "form" || input.Action != ports.ChatInputActionAccept {
			return "", ports.ErrChatDecisionNotOffered
		}
		return detail.InteractionToken, nil
	}
	if a.Kind != domain.ActivityKindApproval {
		return "", ports.ErrChatRequestNotPending
	}
	codex := detail.Method == "item/commandExecution/requestApproval" && detail.CommandScopeComplete
	acp := detail.Protocol == "acp" && detail.ToolKind == "execute" && detail.Input.Command != "" && detail.Input.Cwd != ""
	if !codex && !acp {
		return "", ports.ErrChatDecisionNotOffered
	}
	matched := false
	for _, option := range detail.Decisions {
		if option.ID == decision {
			if matched || (option.Kind != ports.ChatDecisionAllowOnce && option.Kind != ports.ChatDecisionRejectOnce) {
				return "", ports.ErrChatDecisionNotOffered
			}
			matched = true
		}
	}
	if !matched {
		return "", ports.ErrChatDecisionNotOffered
	}
	return detail.InteractionToken, nil
}
