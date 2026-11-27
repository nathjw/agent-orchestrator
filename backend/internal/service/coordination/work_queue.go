package coordination

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type queueContinuationStore interface {
	WorkQueueContinuation(context.Context, string) (string, bool, error)
	ReserveWorkQueueContinuation(context.Context, string, string, int64, domain.CoordinationWork) (string, error)
	ForwardWorkQueueContinuation(context.Context, string) error
}

// TrackQueueInput records daemon-owned input without a completion callback.
// Unlike public self-send, it never holds the target's input lease while sending.
func (s *Service) TrackQueueInput(ctx context.Context, id string, target domain.SessionID, message string) (domain.CoordinationWork, error) {
	if !domain.ValidCoordinationRequestID(id) || target == "" || message == "" || len(message) > 4096 {
		return domain.CoordinationWork{}, fmt.Errorf("invalid queue startup input")
	}
	input := Input{RequestID: id, CallerSessionID: target, TargetSessionID: target, Operation: "send", Message: message}
	w := internalQueueWork(input, s.d.Now().UTC())
	out, _, err := s.d.Store.ReserveCoordinationWork(ctx, w)
	s.Wake()
	return out, err
}

func internalQueueWork(input Input, nowTime time.Time) domain.CoordinationWork {
	payload, _ := json.Marshal(input)
	hash := sha256.Sum256(payload)
	return domain.CoordinationWork{ID: input.RequestID, RequestHash: hex.EncodeToString(hash[:]), PayloadJSON: string(payload), CallerSessionID: input.CallerSessionID, TargetSessionID: input.TargetSessionID, Operation: input.Operation, WakeState: "unavailable", CreatedAt: nowTime}
}

// ContinueQueueWork replaces only a proven interrupted requested turn. The saved
// original receipt remains unfinished, so its caller and any join still wait.
func (s *Service) ContinueQueueWork(ctx context.Context, item string, generation int64, w domain.CoordinationWork) (bool, error) {
	st, ok := s.d.Store.(queueContinuationStore)
	if !ok {
		return false, fmt.Errorf("queue continuations unavailable")
	}
	if _, linked, err := st.WorkQueueContinuation(ctx, w.ID); err != nil || linked || w.Phase != "running" {
		return false, err
	}
	interrupted := false
	if w.TargetTurnID != "" {
		turn, _, found, err := s.d.Store.CoordinationChatTurnByID(ctx, w.TargetSessionID, w.TargetTurnID)
		if err != nil {
			return false, err
		}
		interrupted = found && (turn.State == domain.TurnStateInterrupted || turn.State == domain.TurnStateCancelled || turn.State == domain.TurnStateFailed)
	} else if w.TargetMode == domain.SessionModeTUI {
		target, found, err := s.d.Store.GetSession(ctx, w.TargetSessionID)
		if err != nil {
			return false, err
		}
		interrupted = found && (target.Activity.State == domain.ActivityExited || target.Metadata.RuntimeLaunchID != w.TargetLaunchID)
	}
	if !interrupted {
		return false, nil
	}
	hash := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%d", item, w.ID, generation)))
	id := "queue-resume-" + hex.EncodeToString(hash[:20])
	input := Input{RequestID: id, CallerSessionID: w.CallerSessionID, TargetSessionID: w.TargetSessionID, Operation: "send", Message: "[AO work queue resumed] Continue your existing assignment from its saved state. The queue was paused and its running turn was interrupted. Preserve existing work and finish the assignment; do not repeat completed work. Normal AO completion reporting remains active."}
	_, err := st.ReserveWorkQueueContinuation(ctx, w.ID, item, generation, internalQueueWork(input, s.d.Now().UTC()))
	s.Wake()
	return err == nil, err
}

// QueueRequestInFlight reports a process-local spawn/input-delivery lease, not
// receipt-only observation or provider liveness.
// Paused queue intent prevents a new lease from passing admission after this check.
func (s *Service) QueueRequestInFlight(id string) bool {
	_, busy := s.dispatchFlight.Load(id)
	return busy
}
