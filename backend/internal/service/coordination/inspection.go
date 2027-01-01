package coordination

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

// Result is an exact request's final output, never the session's latest turn.
type Result struct {
	Request   domain.CoordinationWork `json:"request"`
	Text      string                  `json:"text"`
	Truncated bool                    `json:"truncated"`
	Source    string                  `json:"source" enum:"chat_turn,native_excerpt"`
}

// Result reads the exact correlated final turn without creating model work.
func (s *Service) Result(ctx context.Context, id string) (Result, error) {
	w, err := s.Get(ctx, id)
	if err != nil {
		return Result{}, err
	}
	if w.Phase != "finished" {
		return Result{}, apierr.Conflict("WORK_RESULT_PENDING", "The requested turn has not ended; wait for its callback", nil)
	}
	text, source := w.ResultExcerpt, "native_excerpt"
	if w.TargetMode == domain.SessionModeChat && w.TargetTurnID != "" {
		_, saved, found, readErr := s.d.Store.CoordinationChatTurnByID(ctx, w.TargetSessionID, w.TargetTurnID)
		if readErr != nil {
			return Result{}, readErr
		}
		if found {
			text, source = saved, "chat_turn"
		}
	}
	bounded := domain.BoundCoordinationText(text, 16384)
	return Result{Request: w, Text: bounded, Truncated: len([]rune(strings.TrimSpace(text))) > 16384, Source: source}, nil
}

func (s *Service) inspect(ctx context.Context, w domain.CoordinationWork, includeArtifacts bool) (domain.CoordinationWork, error) {
	var payload Input
	if json.Unmarshal([]byte(w.PayloadJSON), &payload) == nil {
		w.AfterRequests = payload.AfterRequests
	}
	for _, id := range w.AfterRequests {
		member, found, err := s.d.Store.GetCoordinationWork(ctx, id)
		if err != nil {
			return w, err
		}
		dependency := domain.CoordinationDependency{RequestID: id, Phase: "unsubmitted"}
		if found {
			dependency.BlockedReason = member.BlockedReason
			dependency.Phase, dependency.Outcome, dependency.SessionID = member.Phase, member.Outcome, member.TargetSessionID
		}
		w.Dependencies = append(w.Dependencies, dependency)
	}
	join, _, joined, joinErr := s.d.Store.CoordinationJoinForMember(ctx, w.ID)
	if joinErr != nil {
		return w, joinErr
	}
	if joined {
		w.JoinedBy = join
	}
	if includeArtifacts && s.d.Artifacts != nil && w.TargetSessionID != "" && w.Phase == "finished" {
		var err error
		w.Artifacts, err = s.d.Artifacts(ctx, w.TargetSessionID)
		if err != nil {
			return w, err
		}
	}
	callback := &domain.CoordinationCallback{State: w.WakeState}
	if callback.State == "dispatching" {
		callback.State = "pending"
	}
	if w.WakeState == "accepted" {
		callback.State = "accepted"
	}
	if joined {
		callback.State = "joined"
	}
	turn, _, found, err := s.d.Store.CoordinationChatTurn(ctx, w.CallerSessionID, domain.CoordinationWakeDeliveryID(w.ID))
	if err != nil {
		return w, err
	}
	if found {
		callback.State, callback.TurnID = "queued", turn.ID
		if !turn.RequestedAt.IsZero() {
			queuedAt := turn.RequestedAt
			callback.QueuedAt = &queuedAt
		}
		callback.StartedAt, callback.CompletedAt = turn.StartedAt, turn.CompletedAt
		if turn.State == domain.TurnStateRunning {
			callback.State = "processing"
		}
		if turn.State.Terminal() {
			callback.State = "finished"
		}
	}
	w.Callback = callback
	return w, nil
}

// ProgressInput attributes a passive notice to a sender and Chat recipient.
type ProgressInput struct {
	Summary         string           `json:"summary,omitempty" maxLength:"280"`
	ID              string           `json:"id"`
	SenderSessionID domain.SessionID `json:"senderSessionId"`
	TargetSessionID domain.SessionID `json:"targetSessionId"`
	Message         string           `json:"message" maxLength:"4096"`
}

// ProgressResult confirms recording; WakesAgent is always false.
type ProgressResult struct {
	ActivityID string `json:"activityId"`
	WakesAgent bool   `json:"wakesAgent"`
}

// Progress records a timeline notice through a storage-only adapter. It never
// calls Messenger, Spawner or a Chat controller, including for hibernated agents.
func (s *Service) Progress(ctx context.Context, in ProgressInput) (ProgressResult, error) {
	if err := (domain.MessagePurpose{Summary: in.Summary}).Validate(); err != nil {
		return ProgressResult{}, apierr.Invalid("INVALID_MESSAGE_PURPOSE", err.Error(), nil)
	}
	if !domain.ValidCoordinationRequestID(in.ID) || in.SenderSessionID == "" || in.TargetSessionID == "" || strings.TrimSpace(in.Message) == "" || len(in.Message) > 4096 {
		return ProgressResult{}, apierr.Invalid("INVALID_PROGRESS", "A safe ID, sender, target and message of at most 4096 bytes are required", nil)
	}
	if s.d.InputGate != nil {
		var releases []func()
		defer func() {
			for i := len(releases) - 1; i >= 0; i-- {
				releases[i]()
			}
		}()
		ids := []domain.SessionID{in.SenderSessionID}
		if in.TargetSessionID != in.SenderSessionID {
			ids = append(ids, in.TargetSessionID)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, id := range ids {
			release, ok := s.d.InputGate.AcquireSessionInput(id)
			if !ok {
				return ProgressResult{}, apierr.Conflict("PROGRESS_SESSION_BUSY", "A session operation is in progress; no notice was recorded", nil)
			}
			releases = append(releases, release)
		}
	}
	sender, err := s.requireSession(ctx, in.SenderSessionID)
	if err != nil {
		return ProgressResult{}, err
	}
	target, err := s.requireSession(ctx, in.TargetSessionID)
	if err != nil {
		return ProgressResult{}, err
	}
	if domain.NormalizeSessionMode(target.Mode) != domain.SessionModeChat {
		return ProgressResult{}, apierr.Invalid("PROGRESS_REQUIRES_CHAT", "Progress-only notices need a Chat target; they never type into or wake a Terminal agent", nil)
	}
	if s.d.Progress == nil {
		return ProgressResult{}, apierr.Unavailable("PROGRESS_UNAVAILABLE", "Progress recording is unavailable")
	}
	id, err := s.d.Progress(ctx, in, sender, target)
	return ProgressResult{ActivityID: id}, err
}
