package daemon

import (
	"context"
	"errors"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	coordinationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
)

type coordinationSession interface {
	SendSemanticWithOptions(context.Context, domain.SessionID, string, string, ports.MessageDeliveryOptions) error
	AcquireSessionInput(domain.SessionID) (func(), bool)
}

type coordinationDelivery struct {
	sessions coordinationSession
	chat     *chatsvc.Service
	store    interface {
		ConversationForSession(context.Context, domain.SessionID) (domain.ConversationRecord, error)
		TurnByProviderID(context.Context, string, string) (domain.ConversationTurn, error)
	}
}

func (d coordinationDelivery) Submit(ctx context.Context, id domain.SessionID, message, key string, caller domain.SessionID) error {
	err := d.sessions.SendSemanticWithOptions(ctx, id, message, key, ports.MessageDeliveryOptions{SenderSessionID: string(caller)})
	return coordinationDeliveryError(err)
}

func (d coordinationDelivery) Steer(ctx context.Context, id domain.SessionID, message, key string, caller domain.SessionID, recoverOnly bool) (string, error) {
	result, err := d.chat.SteerOrSend(ctx, id, ports.ChatUserMessage{Text: message, ClientMessageID: key, SenderSessionID: string(caller)}, recoverOnly)
	if err != nil {
		return "", coordinationDeliveryError(err)
	}
	if !result.Steered {
		return result.Turn.ID, nil
	}
	conversation, err := d.store.ConversationForSession(ctx, id)
	if err != nil {
		return "", fmt.Errorf("%w: find steered conversation: %w", coordinationsvc.ErrDeliveryUncertain, err)
	}
	turn, err := d.store.TurnByProviderID(ctx, conversation.ID, result.Steer.ProviderTurnID)
	if err != nil {
		return "", fmt.Errorf("%w: find steered turn: %w", coordinationsvc.ErrDeliveryUncertain, err)
	}
	return turn.ID, nil
}

func coordinationDeliveryError(err error) error {
	if errors.Is(err, sessionmanager.ErrComposerBusy) || errors.Is(err, sessionmanager.ErrStartupPending) || errors.Is(err, sessionmanager.ErrOperationInProgress) || errors.Is(err, sessionmanager.ErrAwaitingDecision) {
		return fmt.Errorf("%w: %w", coordinationsvc.ErrDeliveryDeferred, err)
	}
	if errors.Is(err, sessionmanager.ErrDeliveryUnconfirmed) || errors.Is(err, sessionmanager.ErrSemanticAcceptanceUnsupported) ||
		errors.Is(err, chatsvc.ErrSteerDeliveryUncertain) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return fmt.Errorf("%w: %w", coordinationsvc.ErrDeliveryUncertain, err)
	}
	return err
}
