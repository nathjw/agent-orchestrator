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
func (s *Service) TrackQueueInput(ctx context.Context, id string, target domain.SessionID, message string, metadata ...*domain.MessageMetadata) (domain.CoordinationWork, error) {
	if !domain.ValidCoordinationRequestID(id) || target == "" || message == "" || len(message) > 4096 {
		return domain.CoordinationWork{}, fmt.Errorf("invalid queue startup input")
	}
	input := Input{RequestID: id, CallerSessionID: target, TargetSessionID: target, Operation: "send", Message: message}
	w := internalQueueWork(input, s.d.Now().UTC())
	if len(metadata) > 0 {
		w.MessageMetadata = metadata[0]
	}
	if w.MessageMetadata == nil {
		w.MessageMetadata = domain.NewMessageMetadata(domain.MessageSourceQueue, domain.CoordinationWorkDeliveryID(id), domain.MessagePurpose{Intent: domain.MessageIntentUnknown}, domain.DaemonMessageIdentity())
	}
	w.MessageMetadata.RequestID = id
	if rec, found, err := s.d.Store.GetSession(ctx, target); err == nil && found {
		identity := domain.SessionMessageIdentity(rec)
		w.MessageMetadata.Recipient = &identity
	}
	out, _, err := s.d.Store.ReserveCoordinationWork(ctx, w)
	s.Wake()
	return out, err
}

func internalQueueWork(input Input, nowTime time.Time) domain.CoordinationWork {
	payload, _ := json.Marshal(input)
	hash := sha256.Sum256(payload)
	metadata := domain.NewMessageMetadata(domain.MessageSourceQueue, domain.CoordinationWorkDeliveryID(input.RequestID), domain.MessagePurpose{Intent: domain.MessageIntentWorkflowFollowup}, domain.DaemonMessageIdentity())
	metadata.RequestID = input.RequestID
	return domain.CoordinationWork{MessageMetadata: metadata, ID: input.RequestID, RequestHash: hex.EncodeToString(hash[:]), PayloadJSON: string(payload), CallerSessionID: input.CallerSessionID, TargetSessionID: input.TargetSessionID, Operation: input.Operation, WakeState: "unavailable", CreatedAt: nowTime}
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
	continuation := internalQueueWork(input, s.d.Now().UTC())
	continuation.MessageMetadata.WorkItemID = item
	continuation.MessageMetadata.ReplyTo = domain.CoordinationWorkDeliveryID(w.ID)
	_, err := st.ReserveWorkQueueContinuation(ctx, w.ID, item, generation, continuation)
	s.Wake()
	return err == nil, err
}

// A linked request takes its result from the saved continuation, even if
// both are now blocked. Reading that receipt never submits new work.
func (s *Service) forwardContinuation(ctx context.Context, w domain.CoordinationWork) (bool, error) {
	st, ok := s.d.Store.(queueContinuationStore)
	if !ok || w.Phase == "finished" {
		return false, nil
	}
	if _, linked, err := st.WorkQueueContinuation(ctx, w.ID); err != nil || !linked {
		return false, err
	}
	return true, st.ForwardWorkQueueContinuation(ctx, w.ID)
}

// QueueRequestInFlight reports a process-local spawn/input-delivery lease, not
// receipt-only observation or provider liveness.
// Paused queue intent prevents a new lease from passing admission after this check.
// Register the blocked project under the same lock as release so a Stop
// cannot miss the last delivery finishing between the probe and registration.
func (s *Service) QueueRequestInFlight(id string, project domain.ProjectID) bool {
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	waiters, busy := s.dispatchFlight[id]
	if !busy {
		return false
	}
	if waiters == nil {
		waiters = make(map[domain.ProjectID]struct{})
		s.dispatchFlight[id] = waiters
	}
	waiters[project] = struct{}{}
	return true
}

// SQLite reports durable changes. Only a queue waiting on this in-memory
// lease needs a separate wake, even if the dispatch made no durable change.
func (s *Service) releaseDispatch(id string) {
	s.dispatchMu.Lock()
	waiters := s.dispatchFlight[id]
	delete(s.dispatchFlight, id)
	s.dispatchMu.Unlock()
	if s.d.OnDispatchReleased != nil {
		for project := range waiters {
			s.d.OnDispatchReleased(project)
		}
	}
}
