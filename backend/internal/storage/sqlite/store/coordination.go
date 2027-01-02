package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// ReserveCoordinationWork commits identity before any provider or spawn I/O.
func (s *Store) ReserveCoordinationWork(ctx context.Context, work domain.CoordinationWork) (domain.CoordinationWork, bool, error) {
	if !domain.ValidCoordinationRequestID(work.ID) || work.RequestHash == "" || work.CallerSessionID == "" ||
		!json.Valid([]byte(work.PayloadJSON)) || work.CreatedAt.IsZero() ||
		(work.Operation != "spawn" && work.Operation != "send" && work.Operation != "steer") {
		return domain.CoordinationWork{}, false, errors.New("invalid coordination work")
	}
	ctx, release, err := s.acquireTaskPhysicalMany(ctx, work.CallerSessionID, work.TargetSessionID)
	if err != nil {
		return domain.CoordinationWork{}, false, err
	}
	defer release()

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var row gen.CoordinationWorkRequest
	fresh := false
	err = s.inTx(ctx, "reserve coordination work", func(q *gen.Queries) error {
		if err := verifyWorkQueueRestoration(ctx, q); err != nil {
			return err
		}
		old, err := q.GetCoordinationWork(ctx, work.ID)
		if err == nil {
			row = old
			if old.RequestHash != work.RequestHash || old.CallerSessionID != string(work.CallerSessionID) || old.Operation != work.Operation {
				return domain.ErrCoordinationRequestConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		// A saved queue follow-up can be retried without a restoration
		// context. Check the immutable owner under the same write lock.
		if meta := work.MessageMetadata; meta != nil && meta.SourceKind == domain.MessageSourceQueue && meta.Intent == domain.MessageIntentWorkflowFollowup && meta.WorkItemID != "" {
			if err := checkQueueContinuation(ctx, q, meta.WorkItemID); err != nil {
				return err
			}
		}
		if err := requireTaskExecution(ctx, q, work.CallerSessionID); err != nil {
			return err
		}
		if work.TargetSessionID != "" {
			if err := requireTaskExecution(ctx, q, work.TargetSessionID); err != nil {
				return err
			}
		}
		// Bind declared members atomically with the join. Future child
		// submissions must match its lead; nested joins are intentionally absent.
		var input struct {
			AfterRequests []string `json:"afterRequests"`
		}
		if err := json.Unmarshal([]byte(work.PayloadJSON), &input); err != nil {
			return err
		}
		binding, memberErr := q.GetCoordinationJoinMember(ctx, work.ID)
		if memberErr != nil && !errors.Is(memberErr, sql.ErrNoRows) {
			return memberErr
		}
		if memberErr == nil && (domain.WorkflowAgentRequest(work.ID) || binding.LeadSessionID != string(work.CallerSessionID) || len(input.AfterRequests) > 0) {
			return domain.ErrCoordinationRequestConflict
		}
		for _, id := range input.AfterRequests {
			if !domain.ValidCoordinationRequestID(id) || domain.WorkflowAgentRequest(id) || id == work.ID {
				return domain.ErrCoordinationRequestConflict
			}
			member, err := q.GetCoordinationWork(ctx, id)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil {
				var nested struct {
					AfterRequests []string `json:"afterRequests"`
				}
				if json.Unmarshal([]byte(member.PayloadJson), &nested) != nil || member.CallerSessionID != string(work.TargetSessionID) || len(nested.AfterRequests) > 0 {
					return domain.ErrCoordinationRequestConflict
				}
			}
			if _, err := q.GetCoordinationJoinMember(ctx, id); err == nil {
				return domain.ErrCoordinationRequestConflict
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if err := q.InsertCoordinationWork(ctx, gen.InsertCoordinationWorkParams{
			ID: work.ID, RequestHash: work.RequestHash, CallerSessionID: string(work.CallerSessionID),
			MessageMetadataJson: work.MessageMetadata.JSON(), Operation: work.Operation, PayloadJson: work.PayloadJSON, TargetSessionID: string(work.TargetSessionID),
			CreatedAt: work.CreatedAt, UpdatedAt: work.CreatedAt,
		}); err != nil {
			return err
		}
		if domain.WorkflowAgentRequest(work.ID) {
			cmd, err := q.WorkflowAgentCommand(ctx, work.ID)
			if err != nil || work.WakeState != "unavailable" || work.WorkflowGeneration <= 0 || cmd.AgentGeneration != work.WorkflowGeneration || cmd.Generation != cmd.AgentGeneration || cmd.Status != "claimed" || cmd.Superseded {
				return errors.Join(domain.ErrCoordinationRequestConflict, err)
			}
			run, err := q.GetWorkflowRun(ctx, cmd.RunID)
			if err != nil || run.Root != string(work.CallerSessionID) || !run.Active {
				return errors.Join(domain.ErrCoordinationRequestConflict, err)
			}
			if cmd.AgentPrevious != "" {
				prior, err := q.GetCoordinationWork(ctx, cmd.AgentPrevious)
				if err != nil || work.Operation != "send" || prior.CallerSessionID != run.Root || prior.TargetSessionID != string(work.TargetSessionID) || prior.Phase != "finished" || prior.Outcome != "completed" || !prior.WakeSuppressed {
					return errors.Join(domain.ErrCoordinationRequestConflict, err)
				}
			} else if work.Operation != "spawn" || work.TargetSessionID != "" {
				return domain.ErrCoordinationRequestConflict
			}
			if err := q.SuppressWorkflowWake(ctx, work.ID); err != nil {
				return err
			}
		} else if work.WakeState == "unavailable" {
			if err := q.SuppressWorkQueueCallback(ctx, work.ID); err != nil {
				return err
			}
		}
		for _, id := range input.AfterRequests {
			if err := q.InsertCoordinationJoinMember(ctx, gen.InsertCoordinationJoinMemberParams{RequestID: id, JoinRequestID: work.ID, LeadSessionID: string(work.TargetSessionID)}); err != nil {
				return err
			}
		}
		row, err = q.GetCoordinationWork(ctx, work.ID)
		fresh = err == nil
		return err
	})
	return coordinationFromGen(row), fresh, err
}

// CoordinationJoinForMember reads a member's immutable join/lead binding.
func (s *Store) CoordinationJoinForMember(ctx context.Context, id string) (string, domain.SessionID, bool, error) {
	row, err := s.preparedReads.GetCoordinationJoinMember(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	return row.JoinRequestID, domain.SessionID(row.LeadSessionID), err == nil, err
}

// SetCoordinationJoinMessage saves the first synthesis frame for exact replay.
func (s *Store) SetCoordinationJoinMessage(ctx context.Context, id, message string) (string, error) {
	work, err := s.preparedReads.GetCoordinationWork(ctx, id)
	if err != nil {
		return "", err
	}
	owner := domain.SessionID(work.CallerSessionID)
	if owner == "" {
		owner = domain.SessionID(work.CallerSessionID)
	}
	return taskAcknowledgementWrite(ctx, s, owner, func(ctx context.Context, q *gen.Queries) (string, error) {
		return q.SetCoordinationJoinMessage(ctx, gen.SetCoordinationJoinMessageParams{ID: id, Message: message})
	})
}

// GetCoordinationWork reads one durable request without executing it.
func (s *Store) GetCoordinationWork(ctx context.Context, id string) (domain.CoordinationWork, bool, error) {
	row, err := s.preparedReads.GetCoordinationWork(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.CoordinationWork{}, false, nil
	}
	return coordinationFromGen(row), err == nil, err
}

// ListCoordinationWorkByCaller returns bounded request history for a caller.
func (s *Store) ListCoordinationWorkByCaller(ctx context.Context, caller domain.SessionID, limit int) ([]domain.CoordinationWork, error) {
	rows, err := s.qr.ListCoordinationWorkByCaller(ctx, gen.ListCoordinationWorkByCallerParams{CallerSessionID: string(caller), Limit: boundedCoordinationLimit(limit)})
	return coordinationRows(rows), err
}

// ListOutstandingCoordinationWork selects bounded work and pending callbacks for recovery.
func (s *Store) ListOutstandingCoordinationWork(ctx context.Context, limit int) ([]domain.CoordinationWork, error) {
	rows, err := s.preparedReads.ListOutstandingCoordinationWork(ctx, boundedCoordinationLimit(limit))
	return coordinationRows(rows), err
}

func boundedCoordinationLimit(limit int) int64 {
	if limit < 1 || limit > 1000 {
		return 100
	}
	return int64(limit)
}

// SetCoordinationTarget binds an idempotent spawn to its target session.
func (s *Store) SetCoordinationTarget(ctx context.Context, id string, target domain.SessionID, mode domain.SessionMode, now time.Time) (bool, error) {
	return taskExecutionWrite(ctx, s, target, func(ctx context.Context, q *gen.Queries) (bool, error) {
		n, err := q.SetCoordinationTarget(ctx, gen.SetCoordinationTargetParams{ID: id, TargetSessionID: string(target), TargetMode: string(mode), UpdatedAt: now})
		if err == nil && n > 0 {
			err = captureCoordinationRecipient(ctx, q, id, target)
		}
		return n > 0, err
	})
}

// BindCoordinationSpawn commits a native launch's target and prompt intent
// before Runtime.Create can execute its first prompt. Its normal client request
// identity must match the already reserved work; no hook guesses the parent.
func (s *Store) BindCoordinationSpawn(ctx context.Context, id string, rec domain.SessionRecord, launch string, now time.Time) error {
	if !domain.ValidCoordinationRequestID(id) || rec.ClientRequestID != domain.CoordinationWorkDeliveryID(id) || launch == "" || rec.ID == "" {
		return errors.New("invalid tracked native spawn identity")
	}
	ctx, release, err := s.acquireTaskPhysical(ctx, rec.ID)
	if err != nil {
		return err
	}
	defer release()

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "bind native coordination launch", func(q *gen.Queries) error {
		if err := requireTaskExecution(ctx, q, rec.ID); err != nil {
			return err
		}
		w, err := q.GetCoordinationWork(ctx, id)
		if err != nil {
			return err
		}
		if w.Operation != "spawn" || w.RequestHash != rec.ClientRequestHash || w.Phase != "pending" || (w.TargetSessionID != "" && w.TargetSessionID != string(rec.ID)) {
			return domain.ErrCoordinationRequestConflict
		}
		if _, err := q.SetCoordinationTarget(ctx, gen.SetCoordinationTargetParams{ID: id, TargetSessionID: string(rec.ID), TargetMode: string(domain.SessionModeTUI), UpdatedAt: now}); err != nil {
			return err
		}
		if err := captureCoordinationRecipient(ctx, q, id, rec.ID); err != nil {
			return err
		}
		_, err = q.BeginCoordinationDispatch(ctx, gen.BeginCoordinationDispatchParams{ID: id, TargetMode: string(domain.SessionModeTUI), TargetLaunchID: launch, DispatchStartedAt: timeToNullTime(now)})
		return err
	})
}

// BeginCoordinationDispatch records intent before provider input is written.
func (s *Store) BeginCoordinationDispatch(ctx context.Context, id string, mode domain.SessionMode, launch string, now time.Time) (bool, error) {
	work, err := s.preparedReads.GetCoordinationWork(ctx, id)
	if err != nil {
		return false, err
	}
	return taskExecutionWrite(ctx, s, domain.SessionID(work.TargetSessionID), func(ctx context.Context, q *gen.Queries) (bool, error) {
		// The queue intent and this dispatch reservation share the writer
		// transaction. A slow informational send must never delay saving Stop.
		w := coordinationFromGen(work)
		if project, notice := domain.WorkQueueStateNoticeProject(w); notice {
			current, err := q.GetWorkQueueStateNotice(ctx, string(project))
			if errors.Is(err, sql.ErrNoRows) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			if current.RequestID != id || current.TargetSessionID != work.TargetSessionID {
				return false, nil
			}
		}
		if domain.WorkQueueMissingPRReminder(w) {
			if admitted, err := admitMissingPRReminder(ctx, q, w); err != nil || !admitted {
				return false, err
			}
		}
		if item, notice := domain.WorkQueueAttentionItem(w); notice {
			if admitted, err := admitQueueAttention(ctx, q, item, w.TargetSessionID); err != nil || !admitted {
				return false, err
			}
		}
		n, err := q.BeginCoordinationDispatch(ctx, gen.BeginCoordinationDispatchParams{ID: id, TargetMode: string(mode), TargetLaunchID: launch, DispatchStartedAt: timeToNullTime(now)})
		return n > 0, err
	})
}

// AdmitQueueAttentionRecovery checks the existing Chat dispatch under the same
// writer lock as cancellation. Preserve its original intent and uncertain state.
func (s *Store) AdmitQueueAttentionRecovery(ctx context.Context, id string, target domain.SessionID) (bool, error) {
	return taskExecutionWrite(ctx, s, target, func(ctx context.Context, q *gen.Queries) (bool, error) {
		row, err := q.GetCoordinationWork(ctx, id)
		if err != nil {
			return false, err
		}
		w := coordinationFromGen(row)
		if w.TargetSessionID != target || w.Phase != "dispatching" || w.TargetMode != domain.SessionModeChat {
			return false, nil
		}
		if domain.WorkQueueMissingPRReminder(w) {
			return admitMissingPRReminder(ctx, q, w)
		}
		item, ok := domain.WorkQueueAttentionItem(w)
		if !ok {
			return false, nil
		}
		return admitQueueAttention(ctx, q, item, target)
	})
}

// A PR claim can win after the service inspected the lead. Check under
// the same writer lock as dispatch. Leave the receipt intact for the next
// sweep to observe prior Chat acceptance or retire the superseded input.
func admitMissingPRReminder(ctx context.Context, q *gen.Queries, w domain.CoordinationWork) (bool, error) {
	item, err := q.GetWorkQueueItem(ctx, w.MessageMetadata.WorkItemID)
	if err != nil || item.LeadSessionID != string(w.TargetSessionID) || item.State != "in_progress" || item.Phase != "running" {
		return false, err
	}
	if held, err := queueItemHeld(ctx, q, item); err != nil || held {
		return false, err
	}
	prs, err := q.ListPRsBySession(ctx, w.TargetSessionID)
	return err == nil && len(prs) == 0, err
}

// The orchestrator is outside the lead shutdown lease. A cancellation can
// win after Process's last hold check on either a new or recovered delivery.
func admitQueueAttention(ctx context.Context, q *gen.Queries, item string, target domain.SessionID) (bool, error) {
	supervisor, err := availableQueueSupervisor(ctx, q, item)
	if err != nil || supervisor == "" || supervisor != target {
		return false, err
	}
	i, err := q.GetWorkQueueItem(ctx, item)
	if err != nil {
		return false, err
	}
	held, err := queueItemHeld(ctx, q, i)
	return !held, err
}

// DeferCoordinationDispatch requeues only work not yet accepted by its provider.
func (s *Store) DeferCoordinationDispatch(ctx context.Context, id string, now time.Time) error {
	work, err := s.preparedReads.GetCoordinationWork(ctx, id)
	if err != nil {
		return err
	}
	owner := domain.SessionID(work.TargetSessionID)
	if owner == "" {
		owner = domain.SessionID(work.CallerSessionID)
	}
	_, err = taskAcknowledgementWrite(ctx, s, owner, func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		_, err = q.DeferCoordinationDispatch(ctx, gen.DeferCoordinationDispatchParams{ID: id, UpdatedAt: now})
		return struct{}{}, err
	})
	return err
}

// AcceptCoordinationChatTurn binds work to the Chat turn that accepted it.
func (s *Store) AcceptCoordinationChatTurn(ctx context.Context, id, turnID string, now time.Time) error {
	work, err := s.preparedReads.GetCoordinationWork(ctx, id)
	if err != nil {
		return err
	}
	owner := domain.SessionID(work.TargetSessionID)
	if owner == "" {
		owner = domain.SessionID(work.CallerSessionID)
	}
	_, err = taskAcknowledgementWrite(ctx, s, owner, func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		_, err = q.AcceptCoordinationChatTurn(ctx, gen.AcceptCoordinationChatTurnParams{ID: id, TargetTurnID: turnID, AcceptedAt: now})
		return struct{}{}, err
	})
	return err
}

// FinishCoordinationWork commits one immutable outcome and pending wakeup.
func (s *Store) FinishCoordinationWork(ctx context.Context, id, outcome, excerpt, message string, now time.Time) error {
	if !domain.ValidCoordinationOutcome(outcome) || now.IsZero() {
		return errors.New("invalid coordination outcome")
	}
	work, err := s.preparedReads.GetCoordinationWork(ctx, id)
	if err != nil {
		return err
	}
	owner := domain.SessionID(work.TargetSessionID)
	if owner == "" {
		owner = domain.SessionID(work.CallerSessionID)
	}
	_, err = taskAcknowledgementWrite(ctx, s, owner, func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		if outcome == "interrupted" || outcome == "cancelled" {
			// An execution fence alone cannot prove cancellation during a hold.
			// Native boundary hooks bypass this synthetic-observation guard:
			// their matching outcomes must survive a pre-stop hold failure.
			held, err := q.TaskHoldOwnsCoordinationWork(ctx, id)
			if err != nil || held {
				return struct{}{}, err
			}
			held, err = queueRequestHeld(ctx, q, id)
			if err != nil || held {
				return struct{}{}, err
			}
		}
		_, err = q.FinishCoordinationWork(ctx, coordinationFinishParams(id, outcome, excerpt, message, now))
		return struct{}{}, err
	})
	return err
}

func coordinationFinishParams(id, outcome, excerpt, message string, now time.Time) gen.FinishCoordinationWorkParams {
	return gen.FinishCoordinationWorkParams{ID: id, Outcome: outcome,
		ResultExcerpt: domain.BoundCoordinationText(excerpt, 1600), ErrorMessage: domain.BoundCoordinationText(message, 1000), CompletedAt: timeToNullTime(now)}
}

// SetCoordinationWakeState updates delivery without erasing an accepted receipt.
func (s *Store) SetCoordinationWakeState(ctx context.Context, id, state, message string, now time.Time) error {
	if state != "pending" && state != "accepted" && state != "unavailable" && state != "delivery_unknown" {
		return errors.New("invalid coordination wake state")
	}
	accepted := sql.NullTime{}
	if state == "accepted" {
		accepted = timeToNullTime(now)
	}
	work, err := s.preparedReads.GetCoordinationWork(ctx, id)
	if err != nil {
		return err
	}
	owner := domain.SessionID(work.CallerSessionID)
	if owner == "" {
		owner = domain.SessionID(work.CallerSessionID)
	}
	_, err = taskAcknowledgementWrite(ctx, s, owner, func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		_, err = q.SetCoordinationWakeState(ctx, gen.SetCoordinationWakeStateParams{ID: id, WakeState: state,
			WakeError: domain.BoundCoordinationText(message, 1000), WakeAcceptedAt: accepted, UpdatedAt: now})
		return struct{}{}, err
	})
	return err
}

// BeginCoordinationWake records callback dispatch before provider input is written.
func (s *Store) BeginCoordinationWake(ctx context.Context, id string, now time.Time) (bool, error) {
	work, err := s.preparedReads.GetCoordinationWork(ctx, id)
	if err != nil {
		return false, err
	}
	return taskExecutionWrite(ctx, s, domain.SessionID(work.CallerSessionID), func(ctx context.Context, q *gen.Queries) (bool, error) {
		n, err := q.BeginCoordinationWake(ctx, gen.BeginCoordinationWakeParams{ID: id, UpdatedAt: now})
		return n > 0, err
	})
}

// TouchCoordinationWork keeps recovery sweeps fair when older callers are locked.
func (s *Store) TouchCoordinationWork(ctx context.Context, id string, now time.Time) error {
	work, err := s.preparedReads.GetCoordinationWork(ctx, id)
	if err != nil {
		return err
	}
	owner := domain.SessionID(work.CallerSessionID)
	if owner == "" {
		owner = domain.SessionID(work.CallerSessionID)
	}
	_, err = taskAcknowledgementWrite(ctx, s, owner, func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		return struct{}{}, q.TouchCoordinationWork(ctx, gen.TouchCoordinationWorkParams{ID: id, UpdatedAt: now})
	})
	return err
}

// CoordinationNativeProtocol checks protocol acknowledgement for this exact runtime launch.
func (s *Store) CoordinationNativeProtocol(ctx context.Context, id domain.SessionID, launch string) (bool, error) {
	if launch == "" {
		return false, nil
	}
	return s.qr.CoordinationNativeProtocol(ctx, gen.CoordinationNativeProtocolParams{SessionID: string(id), RuntimeLaunchID: launch})
}

// CoordinationChatTurn reads the exact accepted message, never the session's
// newest turn: queued prompts and unrelated later work must not complete it.
func (s *Store) CoordinationChatTurn(ctx context.Context, id domain.SessionID, messageID string) (domain.ConversationTurn, string, bool, error) {
	row, err := s.preparedReads.CoordinationChatTurn(ctx, gen.CoordinationChatTurnParams{SessionID: id, ClientMessageID: messageID, TurnID: ""})
	return coordinationChatTurnResult(row, err)
}

// WorkflowAgentDrainPending identifies undispatched intake on controller restart.
func (s *Store) WorkflowAgentDrainPending(ctx context.Context, conversationID string) (bool, error) {
	return s.qr.WorkflowAgentDrainPending(ctx, conversationID)
}

// CoordinationChatTurnByID follows a steer's recorded target through batching.
func (s *Store) CoordinationChatTurnByID(ctx context.Context, id domain.SessionID, turnID string) (domain.ConversationTurn, string, bool, error) {
	row, err := s.preparedReads.CoordinationChatTurn(ctx, gen.CoordinationChatTurnParams{SessionID: id, ClientMessageID: "", TurnID: turnID})
	return coordinationChatTurnResult(row, err)
}

func coordinationChatTurnResult(row gen.CoordinationChatTurnRow, err error) (domain.ConversationTurn, string, bool, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ConversationTurn{}, "", false, nil
	}
	excerpt, _ := row.ResultExcerpt.(string)
	return domain.ConversationTurn{ID: row.ID, State: row.State, ErrorMessage: row.ErrorMessage,
		RequestedAt: row.RequestedAt, StartedAt: nullTimeToTimePtr(row.StartedAt), CompletedAt: nullTimeToTimePtr(row.CompletedAt)}, excerpt, err == nil, err
}

// UpdateSessionFromActivitySignalAndRecordCoordination commits the native work
// boundary only if the existing revision/controller/launch projection wins.
// A crash cannot leave the activity accepted but its completion receipt lost.
func (s *Store) UpdateSessionFromActivitySignalAndRecordCoordination(ctx context.Context, rec domain.SessionRecord, revision int64, acceptedDeliveryID string, signal ports.ActivitySignal) (bool, error) {
	ctx, releaseMutation, mutationErr := s.AcquireTaskObservation(ctx, rec.ID, rec.Metadata.RuntimeLaunchID, rec.Metadata.ControllerGeneration)
	if errors.Is(mutationErr, domain.ErrSessionChanged) || errors.Is(mutationErr, domain.ErrTaskExecutionClosed) {
		return false, nil
	}
	if mutationErr != nil {
		return false, mutationErr
	}
	defer releaseMutation()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	params := activitySignalProjectionParams(rec, revision)
	params.AcceptedDeliveryID = acceptedDeliveryID
	applied := false
	err := s.inTx(ctx, "project activity and coordinated work", func(q *gen.Queries) error {
		if err := requireTaskObservation(ctx, q, rec.ID); err != nil {
			return err
		}
		n, err := q.UpdateSessionFromActivitySignal(ctx, params)
		if err != nil || n == 0 {
			return err
		}
		applied = true
		if err := acceptNativeOutgoing(ctx, q, rec.ID, rec.Metadata.RuntimeLaunchID, acceptedDeliveryID, rec.UpdatedAt); err != nil {
			return err
		}
		if domain.NormalizeSessionMode(rec.Mode) != domain.SessionModeTUI || rec.Metadata.RuntimeLaunchID == "" || signal.SubagentID != "" {
			return nil
		}
		at := signal.Timestamp
		if at.IsZero() {
			at = rec.UpdatedAt
		}
		if signal.CoordinationProtocol == 1 {
			if err := q.RecordCoordinationNativeProtocol(ctx, gen.RecordCoordinationNativeProtocolParams{
				SessionID: string(rec.ID), RuntimeLaunchID: rec.Metadata.RuntimeLaunchID, ObservedAt: at,
			}); err != nil {
				return err
			}
		}
		return recordCoordinationBoundary(ctx, q, rec, signal, at)
	})
	if errors.Is(err, domain.ErrTaskExecutionClosed) {
		return false, nil
	}
	return applied && err == nil, err
}

func recordCoordinationBoundary(ctx context.Context, q *gen.Queries, rec domain.SessionRecord, signal ports.ActivitySignal, at time.Time) error {
	if signal.Event == "user-prompt-submit" {
		if id, ok := domain.CoordinationWakeID(signal.CoordinationID); ok {
			_, err := q.AcceptCoordinationNativeWake(ctx, gen.AcceptCoordinationNativeWakeParams{ID: id, CallerSessionID: string(rec.ID), AcceptedAt: timeToNullTime(at)})
			return err
		}
		if id, ok := domain.CoordinationWorkID(signal.CoordinationID); ok {
			_, err := q.AcceptCoordinationNativeTurn(ctx, gen.AcceptCoordinationNativeTurnParams{ID: id,
				TargetSessionID: string(rec.ID), TargetLaunchID: rec.Metadata.RuntimeLaunchID, TargetNativeID: rec.Metadata.AgentSessionID,
				TargetProviderTurnID: signal.ProviderTurnID, AcceptedAt: at})
			return err
		}
		return nil
	}
	outcome := map[string]string{"stop": "completed", "stop-failure": "failed", "interrupt": "interrupted"}[signal.Event]
	if outcome == "" {
		return nil
	}
	deliveryID := signal.CoordinationID
	if deliveryID == "" && rec.Metadata.ConversationCheckpointState == domain.ConversationCheckpointCoordination {
		deliveryID = rec.Metadata.ConversationCheckpointTurnID
	}
	id, ok := domain.CoordinationWorkID(deliveryID)
	if !ok {
		return nil
	}
	w, err := q.GetCoordinationWork(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if w.Phase != "running" || w.TargetSessionID != string(rec.ID) || w.TargetLaunchID != rec.Metadata.RuntimeLaunchID ||
		(w.TargetNativeID != "" && w.TargetNativeID != rec.Metadata.AgentSessionID) || !w.AcceptedAt.Valid || at.Before(w.AcceptedAt.Time) ||
		(w.TargetProviderTurnID != "" && w.TargetProviderTurnID != signal.ProviderTurnID) {
		return nil
	}
	if deliveryID != signal.CoordinationID && w.TargetProviderTurnID == "" {
		// A promptless stop without a native turn id cannot identify this work.
		return nil
	}
	message := ""
	if outcome != "completed" {
		message = "Native turn " + outcome
		// A matching native end is conclusive for notices. Interrupted
		// lead work still needs to wait for a possible queue continuation.
		_, notice := domain.WorkQueueAttentionItem(coordinationFromGen(w))
		held, err := queueRequestHeld(ctx, q, id)
		if err != nil || held && !notice {
			return err
		}
	}
	_, err = q.FinishCoordinationWork(ctx, coordinationFinishParams(id, outcome, signal.FinalAssistantMessage, message, at))
	return err
}

func coordinationFromGen(row gen.CoordinationWorkRequest) domain.CoordinationWork {
	return domain.CoordinationWork{BlockedReason: row.BlockedReason, ID: row.ID, RequestHash: row.RequestHash, CallerSessionID: domain.SessionID(row.CallerSessionID),
		MessageMetadata: domain.ParseMessageMetadata(row.MessageMetadataJson), Operation: row.Operation, PayloadJSON: row.PayloadJson, DispatchMessage: row.DispatchMessage, TargetSessionID: domain.SessionID(row.TargetSessionID),
		TargetMode: domain.SessionMode(row.TargetMode), Phase: row.Phase, TargetTurnID: row.TargetTurnID,
		TargetLaunchID: row.TargetLaunchID, TargetNativeID: row.TargetNativeID, TargetProviderTurnID: row.TargetProviderTurnID,
		Outcome: row.Outcome, ResultExcerpt: row.ResultExcerpt, ErrorMessage: row.ErrorMessage, WakeState: row.WakeState, WakeError: row.WakeError,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, AcceptedAt: nullTimeToTimePtr(row.AcceptedAt), DispatchStartedAt: nullTimeToTimePtr(row.DispatchStartedAt),
		CompletedAt: nullTimeToTimePtr(row.CompletedAt), WakeAcceptedAt: nullTimeToTimePtr(row.WakeAcceptedAt)}
}

func coordinationRows(rows []gen.CoordinationWorkRequest) []domain.CoordinationWork {
	result := make([]domain.CoordinationWork, 0, len(rows))
	for _, row := range rows {
		result = append(result, coordinationFromGen(row))
	}
	return result
}

// Capture the recipient when an initially unbound spawn acquires its identity.
// Never rewrite a snapshot already captured, or backfill legacy work.
func captureCoordinationRecipient(ctx context.Context, q *gen.Queries, id string, target domain.SessionID) error {
	work, err := q.GetCoordinationWork(ctx, id)
	if err != nil {
		return err
	}
	m := domain.ParseMessageMetadata(work.MessageMetadataJson)
	if m == nil || m.Recipient != nil {
		return nil
	}
	rec, err := q.GetSession(ctx, target)
	if err != nil {
		return err
	}
	identity := domain.MessageIdentity{Kind: "session", SessionID: target, DisplayName: rec.DisplayName}
	if rec.ProjectID != nil {
		identity.ProjectID = *rec.ProjectID
	}
	m.Recipient = &identity
	return q.SetCoordinationMessageMetadata(ctx, gen.SetCoordinationMessageMetadataParams{ID: id, MessageMetadataJson: m.JSON()})
}
