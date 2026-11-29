package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	coordinationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
)

type coordinationRecords interface {
	ConversationForSession(context.Context, domain.SessionID) (domain.ConversationRecord, error)
	UpsertActivity(context.Context, string, string, domain.ConversationActivity, time.Time) error
	GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error)
	ListSessionArtifactsForSessions(context.Context, []domain.SessionID) (map[domain.SessionID][]domain.SessionArtifactRecord, error)
}

func recordPauseNotice(store coordinationRecords) func(context.Context, domain.CooperativePause) error {
	return func(ctx context.Context, p domain.CooperativePause) error {
		// The recipient sees the protocol delivery; the sender gets a passive
		// receipt. Neither side needs to write a second acknowledgement.
		target, sender := p.CallerSessionID, p.TargetSessionID
		if p.State == "paused" {
			target, sender = p.TargetSessionID, p.CallerSessionID
		}
		if p.State == "resuming" {
			return nil
		}
		rec, found, err := store.GetSession(ctx, sender)
		if err != nil || !found {
			return err
		}
		// Delivery direction changes for the paused receipt; its subject is
		// always the lead whose checkpoint state the daemon is describing.
		lead, found, err := store.GetSession(ctx, p.TargetSessionID)
		if err != nil || !found {
			return err
		}
		conversation, err := store.ConversationForSession(ctx, target)
		if err != nil {
			return err
		}
		key := "ao-pause:" + p.ID + ":" + p.State
		metadata := domain.NewMessageMetadata(domain.MessageSourcePause, key, domain.MessagePurpose{Intent: domain.MessageIntentWorkflowFollowup}, domain.DaemonMessageIdentity())
		metadata.Pause = &domain.MessagePauseContext{ID: p.ID, State: p.State, Checkpoint: p.Checkpoint, Reason: p.Reason, Continuation: p.ResumeMessage}
		subject := domain.SessionMessageIdentity(lead)
		metadata.Subject = &subject
		if recipient, found, _ := store.GetSession(ctx, target); found {
			identity := domain.SessionMessageIdentity(recipient)
			metadata.Recipient = &identity
		}
		detail, err := json.Marshal(map[string]any{"messageMetadata": metadata, "event": "agent.pause", "pauseId": p.ID, "pauseState": p.State, "checkpoint": p.Checkpoint, "pauseReason": p.Reason, "pauseLeadSessionId": string(p.TargetSessionID), "pauseLeadProjectId": string(lead.ProjectID), "senderSessionId": string(sender), "senderProjectId": string(rec.ProjectID), "senderDisplayName": rec.DisplayName})
		if err != nil {
			return err
		}
		return store.UpsertActivity(ctx, conversation.ID, "", domain.ConversationActivity{ID: key, ProviderItemID: key, Kind: domain.ActivityKindSystem, Status: domain.ActivityStatusCompleted, Summary: "Checkpoint pause: " + p.State, Detail: detail}, p.UpdatedAt)
	}
}

func recordCoordinationProgress(store coordinationRecords) func(context.Context, coordinationsvc.ProgressInput, domain.SessionRecord, domain.SessionRecord) (string, error) {
	return func(ctx context.Context, in coordinationsvc.ProgressInput, sender, target domain.SessionRecord) (string, error) {
		conversation, err := store.ConversationForSession(ctx, target.ID)
		if err != nil {
			return "", err
		}
		if conversation.SessionID != target.ID {
			return "", errors.New("progress target no longer owns this conversation")
		}
		key := "ao-progress:" + string(sender.ID) + ":" + in.ID
		metadata := domain.NewMessageMetadata(domain.MessageSourceProgress, key, domain.MessagePurpose{Intent: domain.MessageIntentProgress, Summary: in.Summary}, domain.SessionMessageIdentity(sender))
		metadata.Sender = &metadata.Emitter
		recipient := domain.SessionMessageIdentity(target)
		metadata.Recipient = &recipient
		detail, err := json.Marshal(map[string]any{"messageMetadata": metadata, "event": "agent.progress", "text": in.Message, "senderSessionId": string(sender.ID), "senderProjectId": string(sender.ProjectID), "senderDisplayName": sender.DisplayName})
		if err != nil {
			return "", err
		}
		err = store.UpsertActivity(ctx, conversation.ID, "", domain.ConversationActivity{
			ID: key, ProviderItemID: key, Kind: domain.ActivityKindSystem, Status: domain.ActivityStatusCompleted,
			Summary: "Agent progress", Detail: detail,
		}, time.Now().UTC())
		return key, err
	}
}

func coordinationArtifacts(store coordinationRecords) func(context.Context, domain.SessionID) ([]domain.CoordinationArtifact, error) {
	return func(ctx context.Context, id domain.SessionID) ([]domain.CoordinationArtifact, error) {
		rec, found, err := store.GetSession(ctx, id)
		if err != nil || !found {
			return nil, err
		}
		rows, err := store.ListSessionArtifactsForSessions(ctx, []domain.SessionID{id})
		if err != nil {
			return nil, err
		}
		var result []domain.CoordinationArtifact
		for _, artifact := range rows[id] {
			if artifact.RegisteredAt == nil || artifact.Path == "" || strings.Contains(artifact.Path, "\\") || strings.HasPrefix(artifact.Path, "/") || path.Clean(artifact.Path) != artifact.Path || artifact.Path == ".." || strings.HasPrefix(artifact.Path, "../") {
				continue
			}
			parts := strings.Split(artifact.Path, "/")
			for i := range parts {
				parts[i] = url.PathEscape(parts[i])
			}
			href := "ao://sessions/" + url.PathEscape(string(rec.ProjectID)) + "/" + url.PathEscape(string(id)) + "/artifacts/" + strings.Join(parts, "/")
			result = append(result, domain.CoordinationArtifact{Path: artifact.Path, Href: href})
			if len(result) == 20 {
				break
			}
		}
		return result, nil
	}
}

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

func (d coordinationDelivery) Submit(ctx context.Context, id domain.SessionID, message, key string, caller domain.SessionID, metadata *domain.MessageMetadata) error {
	err := d.sessions.SendSemanticWithOptions(ctx, id, message, key, ports.MessageDeliveryOptions{SenderSessionID: string(caller), MessageMetadata: metadata})
	return coordinationDeliveryError(err)
}

func (d coordinationDelivery) Steer(ctx context.Context, id domain.SessionID, message, key string, caller domain.SessionID, recoverOnly bool, metadata *domain.MessageMetadata) (string, error) {
	result, err := d.chat.SteerOrSend(ctx, id, ports.ChatUserMessage{Text: message, ClientMessageID: key, SenderSessionID: string(caller), MessageMetadata: metadata}, recoverOnly)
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
	if errors.Is(err, chatsvc.ErrCooperativePauseHeld) || errors.Is(err, chatsvc.ErrNoController) || errors.Is(err, sessionmanager.ErrComposerBusy) || errors.Is(err, sessionmanager.ErrStartupPending) || errors.Is(err, sessionmanager.ErrOperationInProgress) || errors.Is(err, sessionmanager.ErrAwaitingDecision) {
		return fmt.Errorf("%w: %w", coordinationsvc.ErrDeliveryDeferred, err)
	}
	if errors.Is(err, sessionmanager.ErrDeliveryUnconfirmed) || errors.Is(err, sessionmanager.ErrSemanticAcceptanceUnsupported) ||
		errors.Is(err, chatsvc.ErrSteerDeliveryUncertain) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return fmt.Errorf("%w: %w", coordinationsvc.ErrDeliveryUncertain, err)
	}
	return err
}
