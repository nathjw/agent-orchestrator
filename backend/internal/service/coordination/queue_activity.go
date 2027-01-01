package coordination

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Only trusted queue producers can opt into passive recording. A public
// request with a similar ID, intent or message keeps its delivery contract.
func queueProgress(w domain.CoordinationWork) bool {
	m := w.MessageMetadata
	if w.Operation != "send" || w.CallerSessionID != w.TargetSessionID || w.WakeState != "unavailable" ||
		m == nil || m.SourceKind != domain.MessageSourceQueue || m.Intent != domain.MessageIntentProgress || m.RequestID != w.ID {
		return false
	}
	_, state := domain.WorkQueueStateNoticeProject(w)
	return state || m.WorkItemID != "" && w.ID == "queue-started-"+m.WorkItemID
}

func passiveQueueResult(w domain.CoordinationWork) bool {
	m := w.MessageMetadata
	if w.Outcome != "completed" || len(w.AfterRequests) != 0 || m == nil || m.SourceKind != domain.MessageSourceQueue ||
		m.WorkItemID == "" || m.RequestID != w.ID || w.TargetSessionID == "" || w.CallerSessionID == w.TargetSessionID {
		return false
	}
	switch m.Intent {
	case domain.MessageIntentTaskStartRequest:
		return w.Operation == "spawn" && w.ID == domain.WorkQueueLeadRequestID(m.WorkItemID)
	case domain.MessageIntentWorkflowFollowup:
		return (w.Operation == "send" || w.Operation == "steer") && strings.HasPrefix(w.ID, "queue-followup-"+m.WorkItemID+"-")
	}
	return false
}

// Keep the durable outbox and its Stop/supersession check. An older daemon
// may already have sent a dispatching notice. Observe that receipt first.
func (s *Service) recordQueueProgress(ctx context.Context, w domain.CoordinationWork) error {
	if w.Phase == "dispatching" {
		if found, err := s.observeChat(ctx, w); err != nil || found {
			return err
		}
		// Passive reservations carry no native controller launch ID.
		if w.TargetMode == domain.SessionModeTUI && w.TargetLaunchID != "" {
			return s.finish(ctx, w, "delivery_unknown", "", "No confirmation for the previous Terminal notice")
		}
	}
	var input Input
	if err := json.Unmarshal([]byte(w.PayloadJSON), &input); err != nil {
		return err
	}
	rec, found, err := s.d.Store.GetSession(ctx, w.TargetSessionID)
	if err != nil {
		return err
	}
	if !found || rec.IsTerminated {
		return s.finish(ctx, w, "cancelled", "", "Queue notice recipient retired")
	}
	if w.Phase == "pending" {
		started, err := s.d.Store.BeginCoordinationDispatch(ctx, w.ID, domain.NormalizeSessionMode(rec.Mode), "", s.d.Now().UTC())
		if err != nil || !started {
			return err
		}
	}
	if err := s.queueActivity(ctx, rec, w.MessageMetadata, "Queue update", input.Message); err != nil {
		return err
	}
	return s.finish(ctx, w, "completed", "", "")
}

// The requested turn has ended. Its exact output stays on the work receipt.
// Mark the callback unavailable rather than claiming a model accepted it.
func (s *Service) recordQueueResult(ctx context.Context, w domain.CoordinationWork, caller domain.SessionRecord) error {
	m := s.resultMetadata(ctx, w)
	m.WorkItemID = w.MessageMetadata.WorkItemID
	text := fmt.Sprintf("Lead %s finished a turn for %s.", w.TargetSessionID, m.WorkItemID)
	if err := s.queueActivity(ctx, caller, m, "Queue turn finished", text); err != nil {
		return err
	}
	return s.d.Store.SetCoordinationWakeState(ctx, w.ID, "unavailable", "Queue result retained without waking the supervisor", s.d.Now().UTC())
}

// Terminal sessions have no Chat timeline. Their coordination receipts
// remain available without writing to a terminal or starting a controller.
func (s *Service) queueActivity(ctx context.Context, recipient domain.SessionRecord, m *domain.MessageMetadata, summary, text string) error {
	if recipient.IsTerminated || domain.NormalizeSessionMode(recipient.Mode) != domain.SessionModeChat {
		return nil
	}
	conv, err := s.d.Store.ConversationForSession(ctx, recipient.ID)
	if errors.Is(err, domain.ErrNoConversation) {
		return nil
	}
	if err != nil || conv.SessionID != recipient.ID {
		return err
	}
	detail, err := json.Marshal(map[string]any{"event": "agent.progress", "messageMetadata": m, "text": text})
	if err != nil {
		return err
	}
	key := "ao-queue:" + m.ID
	if m.ID == "" {
		key += domain.CoordinationWorkDeliveryID(m.RequestID)
	}
	return s.d.Store.UpsertActivity(ctx, conv.ID, "", domain.ConversationActivity{
		ID: key, ProviderItemID: key, Kind: domain.ActivityKindSystem, Status: domain.ActivityStatusCompleted,
		Summary: summary, Detail: detail,
	}, s.d.Now().UTC())
}
