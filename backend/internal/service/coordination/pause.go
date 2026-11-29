package coordination

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

// PauseStore keeps checkpoint facts separate from requested-turn completion.
type PauseStore interface {
	GetCooperativePause(context.Context, string) (domain.CooperativePause, bool, error)
	ReserveCooperativePause(context.Context, domain.CooperativePause) (domain.CooperativePause, error)
	TransitionCooperativePause(context.Context, domain.CooperativePause, string) error
	ListCooperativePauses(context.Context) ([]domain.CooperativePause, error)
	PublishCooperativePause(context.Context, string, string) error
	CooperativePauseHeld(context.Context, domain.SessionID) (bool, error)
	CooperativePauseTurn(context.Context, domain.SessionID) (string, error)
	CooperativePauseTurnEnded(context.Context, string) (bool, error)
	CooperativePauseConsumesCompletion(context.Context, domain.SessionID, domain.SessionID, string) (bool, error)
}

// PauseInput declares a single-line checkpoint and its requesting owner.
type PauseInput struct {
	ID              string           `json:"id" maxLength:"96"`
	CallerSessionID domain.SessionID `json:"callerSessionId"`
	TargetSessionID domain.SessionID `json:"targetSessionId"`
	Checkpoint      string           `json:"checkpoint" maxLength:"1024"`
	Reason          string           `json:"reason" maxLength:"1024"`
}

// PauseAction attributes an acknowledgement or release to its actor.
type PauseAction struct {
	CallerSessionID domain.SessionID `json:"callerSessionId"`
	Message         string           `json:"message,omitempty" maxLength:"4096"`
}

// GetPause reads checkpoint and delivery facts without waking either participant.
func (s *Service) GetPause(ctx context.Context, id string) (domain.CooperativePause, error) {
	store, ok := s.d.Store.(PauseStore)
	if !ok {
		return domain.CooperativePause{}, apierr.Unavailable("PAUSE_UNAVAILABLE", "Checkpoint pauses are unavailable")
	}
	p, found, err := store.GetCooperativePause(ctx, id)
	if err == nil && !found {
		err = apierr.NotFound("PAUSE_NOT_FOUND", "Unknown pause ID")
	}
	if err == nil {
		stage := map[string]string{"requested": "request", "acknowledged": "request", "paused": "ready", "resuming": "resume", "resumed": "resume", "cancelled": "cancel"}[p.State]
		p.DeliveryRequestID = domain.PauseDeliveryID(p.ID, stage)
		w, found, readErr := s.d.Store.GetCoordinationWork(ctx, p.DeliveryRequestID)
		if readErr != nil {
			return p, readErr
		}
		p.DeliveryPhase = "pending"
		if found {
			var input Input
			caller, target := p.CallerSessionID, p.TargetSessionID
			if stage == "ready" {
				target = caller
			}
			matchingDelivery := json.Unmarshal([]byte(w.PayloadJSON), &input) == nil && input.PauseID == p.ID && input.PauseStage == stage && w.CallerSessionID == caller && w.TargetSessionID == target
			if !matchingDelivery {
				p.DeliveryPhase = "conflict"
				p.DeliveryError = "Pause delivery identity conflicts with other work; cancel this pause and use a new ID"
				return p, nil
			}
			p.DeliveryPhase = w.Phase
			p.DeliveryOutcome = w.Outcome
			p.DeliveryError = w.ErrorMessage
		}
	}
	return p, err
}

// RequestPause records an explicit cooperative stop point before any steering.
func (s *Service) RequestPause(ctx context.Context, in PauseInput) (domain.CooperativePause, error) {
	if !domain.ValidCoordinationRequestID(in.ID) || in.CallerSessionID == "" || in.TargetSessionID == "" || in.CallerSessionID == in.TargetSessionID || strings.TrimSpace(in.Checkpoint) == "" || strings.TrimSpace(in.Reason) == "" || len(in.Checkpoint) > 1024 || len(in.Reason) > 1024 || strings.ContainsAny(in.Checkpoint+in.Reason, "\r\n") {
		return domain.CooperativePause{}, apierr.Invalid("INVALID_PAUSE", "Supply a safe pause ID, caller, target, checkpoint and reason (at most 1024 bytes each)", nil)
	}
	store, ok := s.d.Store.(PauseStore)
	if !ok {
		return domain.CooperativePause{}, apierr.Unavailable("PAUSE_UNAVAILABLE", "Checkpoint pauses are unavailable")
	}
	// Exact retries remain reads, even after a stop or a release.
	if old, found, err := store.GetCooperativePause(ctx, in.ID); err != nil {
		return old, err
	} else if found {
		if old.CallerSessionID != in.CallerSessionID || old.TargetSessionID != in.TargetSessionID || old.Checkpoint != in.Checkpoint || old.Reason != in.Reason {
			return old, apierr.Conflict("PAUSE_ID_CONFLICT", "Pause ID belongs to different work", nil)
		}
		return old, nil
	}
	caller, err := s.requireSession(ctx, in.CallerSessionID)
	if err != nil {
		return domain.CooperativePause{}, err
	}
	target, err := s.requireSession(ctx, in.TargetSessionID)
	if err != nil {
		return domain.CooperativePause{}, err
	}
	if caller.ProjectID != target.ProjectID || (caller.ProjectID == "" && target.TaskParentID != caller.ID) {
		return domain.CooperativePause{}, apierr.Forbidden("PAUSE_SCOPE", "Pause participants must belong to the same project or task")
	}
	if domain.NormalizeSessionMode(caller.Mode) != domain.SessionModeChat || domain.NormalizeSessionMode(target.Mode) != domain.SessionModeChat {
		return domain.CooperativePause{}, apierr.Invalid("PAUSE_REQUIRES_CHAT", "Cooperative pauses currently require Chat participants", nil)
	}
	p, err := store.ReserveCooperativePause(ctx, domain.CooperativePause{ID: in.ID, CallerSessionID: in.CallerSessionID, TargetSessionID: in.TargetSessionID, Checkpoint: in.Checkpoint, Reason: in.Reason, CreatedAt: s.d.Now().UTC()})
	if err == nil {
		s.Wake()
	}
	return p, err
}

// ActOnPause acknowledges only the named lead's current turn. Release belongs
// to the original requester. A stale or early release never starts new work.
func (s *Service) ActOnPause(ctx context.Context, id, action string, in PauseAction) (domain.CooperativePause, error) {
	p, err := s.GetPause(ctx, id)
	if err != nil {
		return p, err
	}
	actor := p.CallerSessionID
	if action == "ack" {
		actor = p.TargetSessionID
	}
	if in.CallerSessionID == "" || in.CallerSessionID != actor {
		return p, apierr.Forbidden("PAUSE_ACTOR", "Only the pause requester can release it; only its lead can acknowledge it")
	}
	if _, err := s.requireSession(ctx, actor); err != nil {
		return p, err
	}
	if len(in.Message) > 4096 || (action != "resume" && in.Message != "") {
		return p, apierr.Invalid("INVALID_PAUSE_ACTION", "Only resume accepts a message (at most 4096 bytes)", nil)
	}
	store, ok := s.d.Store.(PauseStore)
	if !ok {
		return p, apierr.Unavailable("PAUSE_UNAVAILABLE", "Checkpoint pauses are unavailable")
	}
	if s.d.PauseBoundary == nil {
		return p, apierr.Unavailable("PAUSE_UNAVAILABLE", "Checkpoint input boundary is unavailable")
	}
	err = s.d.PauseBoundary(ctx, p.TargetSessionID, func() error {
		var err error
		p, err = s.GetPause(ctx, id)
		if err != nil {
			return err
		}
		previous := p.State
		switch action {
		case "ack":
			if p.State == "acknowledged" || p.State == "paused" {
				return nil
			}
			if p.State != "requested" {
				return apierr.Conflict("PAUSE_STALE_ACK", "This pause is no longer awaiting acknowledgement", nil)
			}
			p.AcknowledgedTurnID, err = store.CooperativePauseTurn(ctx, p.TargetSessionID)
			if err != nil {
				return err
			}
			if p.AcknowledgedTurnID == "" {
				return apierr.Conflict("PAUSE_NO_ACTIVE_TURN", "Acknowledge from the lead's active Chat turn at the requested checkpoint", nil)
			}
			p.State = "acknowledged"
		case "resume":
			if p.State == "resuming" || p.State == "resumed" {
				if p.ResumeMessage != in.Message {
					return apierr.Conflict("PAUSE_RESUME_CONFLICT", "This pause was released with different instructions", nil)
				}
				return nil
			}
			if p.State != "paused" {
				return apierr.Conflict("PAUSE_NOT_READY", "Wait for the acknowledged turn to end and the paused notice", nil)
			}
			if _, err := s.requireSession(ctx, p.TargetSessionID); err != nil {
				return err
			}
			p.State = "resuming"
			p.ResumeMessage = in.Message
		case "cancel":
			if p.State == "cancelled" {
				return nil
			}
			if p.State == "resuming" {
				work, found, err := s.d.Store.GetCoordinationWork(ctx, domain.PauseDeliveryID(p.ID, "resume"))
				if err != nil {
					return err
				}
				if !found || work.Phase != "finished" || (work.Outcome != "failed" && work.Outcome != "cancelled" && work.Outcome != "interrupted") {
					return apierr.Conflict("PAUSE_RESUME_PENDING", "Resume delivery is pending or uncertain; inspect it before cancelling", nil)
				}
				if work.TargetTurnID != "" {
					turn, _, found, err := s.d.Store.CoordinationChatTurnByID(ctx, p.TargetSessionID, work.TargetTurnID)
					if err != nil {
						return err
					}
					if !found || turn.StartedAt != nil || turn.ProviderTurnID != "" {
						return apierr.Conflict("PAUSE_ALREADY_RELEASED", "The resume turn already started; use ordinary task controls", nil)
					}
				}
			}
			if p.State == "resumed" {
				return apierr.Conflict("PAUSE_ALREADY_RELEASED", "This pause was already released", nil)
			}
			p.State = "cancelled"
		default:
			return apierr.Invalid("INVALID_PAUSE_ACTION", "Choose ack, resume or cancel", nil)
		}
		p.UpdatedAt = s.d.Now().UTC()
		return store.TransitionCooperativePause(ctx, p, previous)
	})
	if err == nil {
		s.Wake()
	}
	return p, err
}

func (s *Service) processPauses(ctx context.Context) error {
	store, ok := s.d.Store.(PauseStore)
	if !ok || s.d.PauseBoundary == nil {
		return nil
	}
	rows, err := store.ListCooperativePauses(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, p := range rows {
		if p.State == "acknowledged" {
			ended, err := store.CooperativePauseTurnEnded(ctx, p.AcknowledgedTurnID)
			if err != nil {
				failures = append(failures, fmt.Errorf("pause %s: %w", p.ID, err))
				continue
			}
			if !ended {
				continue
			}
			turn, err := store.CooperativePauseTurn(ctx, p.TargetSessionID)
			if err != nil {
				failures = append(failures, fmt.Errorf("pause %s: %w", p.ID, err))
				continue
			}
			if turn != "" {
				continue
			}
			p.State = "paused"
			p.UpdatedAt = s.d.Now().UTC()
			if err := store.TransitionCooperativePause(ctx, p, "acknowledged"); err != nil {
				failures = append(failures, fmt.Errorf("pause %s: %w", p.ID, err))
				continue
			}
		}
		if p.State == "resuming" {
			w, found, err := s.d.Store.GetCoordinationWork(ctx, domain.PauseDeliveryID(p.ID, "resume"))
			if err != nil {
				failures = append(failures, fmt.Errorf("pause %s: %w", p.ID, err))
				continue
			}
			resumeStarted := false
			if found && w.TargetTurnID != "" {
				turn, _, exists, err := s.d.Store.CoordinationChatTurnByID(ctx, p.TargetSessionID, w.TargetTurnID)
				if err != nil {
					failures = append(failures, fmt.Errorf("pause %s: %w", p.ID, err))
					continue
				}
				// Queue claims mark running before provider I/O. Only durable
				// provider acceptance can release the checkpoint hold.
				resumeStarted = exists && (turn.StartedAt != nil || turn.ProviderTurnID != "")
			}
			if resumeStarted {
				p.State = "resumed"
				p.UpdatedAt = s.d.Now().UTC()
				if err := store.TransitionCooperativePause(ctx, p, "resuming"); err != nil {
					failures = append(failures, fmt.Errorf("pause %s: %w", p.ID, err))
					continue
				}
			}
		}
		if p.PublishedState == p.State {
			continue
		}
		stage, operation, target, caller := "", "send", p.TargetSessionID, p.CallerSessionID
		var message string
		switch p.State {
		case "requested":
			stage = "request"
			operation = "steer"
			message = fmt.Sprintf("[AO pause requested: %s]\nCheckpoint: %s\nReason: %s\nLead: %s\nAt this checkpoint run `ao work pause ack %s`, then end your turn with one brief paused response. Do not report completion or send an acknowledgement message. Wait for the correlated resume; do not poll.", p.ID, p.Checkpoint, p.Reason, p.TargetSessionID, p.ID)
		case "paused":
			stage = "ready"
			// This is the requester's notification, not work delegated by the
			// lead. Keep it outside the lead's queue ownership and Stop scope.
			target = p.CallerSessionID
			message = fmt.Sprintf("[AO paused: %s]\nCheckpoint: %s\nReason: %s\nLead: %s\nThe lead acknowledged this checkpoint and its turn has ended. Resume once with `ao work pause resume %s` when it can continue. No acknowledgement is needed.", p.ID, p.Checkpoint, p.Reason, p.TargetSessionID, p.ID)
		case "resuming":
			stage = "resume"
			message = fmt.Sprintf("[AO resume: %s]\nCheckpoint: %s\nReason: %s\nLead: %s\nContinue from this checkpoint. %s", p.ID, p.Checkpoint, p.Reason, p.TargetSessionID, p.ResumeMessage)
		case "cancelled":
			stage = "cancel"
			operation = "steer"
			message = fmt.Sprintf("[AO pause cancelled: %s]\nCheckpoint: %s\nReason: %s\nLead: %s\nThis pause request is withdrawn. Continue the existing task subject to human Stop and queue controls.", p.ID, p.Checkpoint, p.Reason, p.TargetSessionID)
		}
		if stage != "" {
			if err := s.reservePauseDelivery(ctx, p, stage, operation, target, caller, message); err != nil {
				failures = append(failures, fmt.Errorf("pause %s: %w", p.ID, err))
				continue
			}
		}
		if s.d.PauseNotice != nil {
			if err := s.d.PauseNotice(ctx, p); err != nil {
				failures = append(failures, fmt.Errorf("pause %s: %w", p.ID, err))
				continue
			}
		}
		if err := store.PublishCooperativePause(ctx, p.ID, p.State); err != nil {
			failures = append(failures, fmt.Errorf("pause %s: %w", p.ID, err))
		}
	}
	return errors.Join(failures...)
}

func (s *Service) reservePauseDelivery(ctx context.Context, p domain.CooperativePause, stage, operation string, target, caller domain.SessionID, message string) error {
	id := domain.PauseDeliveryID(p.ID, stage)
	in := Input{RequestID: id, CallerSessionID: caller, TargetSessionID: target, Operation: operation, Message: message, NotificationPolicy: "on-completion", PauseID: p.ID, PauseStage: stage}
	payload, err := json.Marshal(in)
	if err != nil {
		return err
	}
	hash := sha256.Sum256(payload)
	metadata := domain.NewMessageMetadata(domain.MessageSourcePause, domain.CoordinationWorkDeliveryID(id), domain.MessagePurpose{Intent: domain.MessageIntentWorkflowFollowup}, domain.DaemonMessageIdentity())
	metadata.RequestID = id
	metadata.Pause = &domain.MessagePauseContext{ID: p.ID, State: p.State, Checkpoint: p.Checkpoint, Reason: p.Reason, Continuation: p.ResumeMessage}
	if rec, found, _ := s.d.Store.GetSession(ctx, target); found {
		identity := domain.SessionMessageIdentity(rec)
		metadata.Recipient = &identity
	}
	if rec, found, _ := s.d.Store.GetSession(ctx, p.TargetSessionID); found {
		identity := domain.SessionMessageIdentity(rec)
		metadata.Subject = &identity
	}
	_, _, err = s.d.Store.ReserveCoordinationWork(ctx, domain.CoordinationWork{MessageMetadata: metadata, ID: id, RequestHash: hex.EncodeToString(hash[:]), CallerSessionID: caller, TargetSessionID: target, Operation: operation, PayloadJSON: string(payload), WakeState: "unavailable", CreatedAt: s.d.Now().UTC()})
	return err
}
