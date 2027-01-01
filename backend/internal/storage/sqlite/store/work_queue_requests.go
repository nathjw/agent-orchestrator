package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// HasWorkQueueHumanContinuation checks the lead's Chat history without replaying input.
func (s *Store) HasWorkQueueHumanContinuation(ctx context.Context, lead domain.SessionID, turnID string, stoppedWhileActiveAt time.Time) (bool, error) {
	row, err := s.qr.LatestWorkQueueHumanContinuation(ctx, gen.LatestWorkQueueHumanContinuationParams{LeadID: lead, TurnID: turnID})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil || !row.CompletedAt.Valid || !row.CreatedAt.After(row.CompletedAt.Time) {
		return false, err
	}
	if row.State == domain.TurnStateInterrupted {
		// Only the accepted turn spanning the queue's Stop can explain this
		// interruption. A second manual interruption must remain blocked.
		return !stoppedWhileActiveAt.IsZero() && !row.AcceptedAt.After(stoppedWhileActiveAt) &&
			row.FollowupEndedAt.Valid && !row.FollowupEndedAt.Time.Before(stoppedWhileActiveAt), nil
	}
	return true, nil
}

// WorkQueueItemForRequest includes startup receipts and work in child tabs.
func (s *Store) WorkQueueItemForRequest(ctx context.Context, id string) (domain.WorkQueueItem, bool, error) {
	r, err := findWorkQueueItemForRequest(ctx, s.preparedReads, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.WorkQueueItem{}, false, nil
	}
	if err != nil {
		return domain.WorkQueueItem{}, false, err
	}
	out, err := itemFromGen(r)
	return out, err == nil, err
}

func findWorkQueueItemForRequest(ctx context.Context, q *gen.Queries, id string) (gen.WorkQueueItem, error) {
	rest, notice := strings.CutPrefix(id, "queue-attention-")
	if !notice {
		item, err := q.FindWorkQueueItemForRequest(ctx, id)
		if err != nil || item.Outcome != "cancelled" || item.CancelRequested || id == item.DispatchID || id == domain.WorkQueueLeadRequestID(item.ID) {
			return item, err
		}
		// A released assignment is immutable. Its last update marks the
		// boundary between retained receipts and new, manually requested work.
		work, err := q.GetCoordinationWork(ctx, id)
		if err == nil && work.CreatedAt.After(item.UpdatedAt) {
			return gen.WorkQueueItem{}, sql.ErrNoRows
		}
		return item, err
	}
	row, err := q.GetCoordinationWork(ctx, id)
	if err != nil {
		return gen.WorkQueueItem{}, err
	}
	w := coordinationFromGen(row)
	if item, ok := domain.WorkQueueAttentionItem(w); ok {
		return attentionOwner(ctx, q, item, w.TargetSessionID)
	}
	// Preserve the delivery fence on older short-boundary notices. These
	// are never eligible for automatic settlement based on the prefix.
	if n := strings.LastIndexByte(rest, '-'); n > 0 && len(rest[n+1:]) < 24 && w.Operation == "send" && w.CallerSessionID == w.TargetSessionID {
		if m := w.MessageMetadata; m != nil && m.SourceKind == domain.MessageSourceQueue && m.WorkItemID != "" && strings.HasPrefix(rest, m.WorkItemID+"-") {
			return attentionOwner(ctx, q, m.WorkItemID, w.TargetSessionID)
		}
		if w.MessageMetadata == nil && w.WakeState == "pending" {
			return q.GetWorkQueueItem(ctx, rest[:n])
		}
	}
	return q.FindWorkQueueItemForRequest(ctx, id)
}

// WorkQueueSupervisor returns an existing supervisor that can receive input.
func (s *Store) WorkQueueSupervisor(ctx context.Context, item string) (domain.SessionID, error) {
	return availableQueueSupervisor(ctx, s.qr, item)
}

func availableQueueSupervisor(ctx context.Context, q *gen.Queries, item string) (domain.SessionID, error) {
	supervisor, err := q.WorkQueueSupervisor(ctx, item)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil || supervisor.ActivityState == domain.ActivityExited && !supervisor.HibernatedAt.Valid {
		return "", err
	}
	return supervisor.ID, nil
}

func attentionOwner(ctx context.Context, q *gen.Queries, item string, target domain.SessionID) (gen.WorkQueueItem, error) {
	i, err := q.GetWorkQueueItem(ctx, item)
	if err != nil || i.OrchestratorID == string(target) {
		return i, err
	}
	supervisor, err := q.WorkQueueSupervisor(ctx, item)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return gen.WorkQueueItem{}, err
	}
	if supervisor.ID == target {
		return i, nil
	}
	// Retain the item's Stop and cancellation fences for an earlier
	// replacement's receipts. Dispatch checks the live supervisor separately.
	if i.OrchestratorID == "" || supervisor.ID == domain.SessionID(i.OrchestratorID) {
		return gen.WorkQueueItem{}, sql.ErrNoRows
	}
	rec, err := q.GetSession(ctx, target)
	if err != nil {
		return gen.WorkQueueItem{}, err
	}
	if !rec.IsTerminated || rec.Kind != domain.KindOrchestrator || rec.ProjectID == nil || string(*rec.ProjectID) != i.ProjectID {
		return gen.WorkQueueItem{}, sql.ErrNoRows
	}
	return i, nil
}

// ListWorkSettlementSessions reads just the task family and pending
// callback callers, preserving the project session order for settlement.
func (s *Store) ListWorkSettlementSessions(ctx context.Context, project domain.ProjectID, lead domain.SessionID, callers []domain.SessionID) ([]workflow.SettlementSession, error) {
	ids := "[]"
	if len(callers) > 0 {
		encoded, err := json.Marshal(callers)
		if err != nil {
			return nil, err
		}
		ids = string(encoded)
	}
	rows, err := s.preparedReads.ListWorkSettlementSessions(ctx, gen.ListWorkSettlementSessionsParams{
		ProjectID: optionalProjectID(project), LeadID: lead, CallerIds: ids,
	})
	if err != nil {
		return nil, err
	}
	out := make([]workflow.SettlementSession, len(rows))
	for i, row := range rows {
		out[i] = workflow.SettlementSession{
			ID: row.ID, ProjectID: projectIDValue(row.ProjectID), Kind: taskAgentKind(row.Kind, row.TaskParentID),
			TaskParentID: domain.SessionID(row.TaskParentID.String), IsTerminated: row.IsTerminated,
			TaskAgentLocked: row.TaskAgentLocked, TaskAgentArchived: row.TaskAgentArchived,
			Mode: domain.NormalizeSessionMode(row.SessionMode), Activity: row.ActivityState,
			Checkpoint: row.ConversationCheckpointUnsettled,
		}
	}
	return out, nil
}

// ListWorkQueueOwnedRequests includes joins targeted at the lead by its caller.
func (s *Store) ListWorkQueueOwnedRequests(ctx context.Context, item string) ([]domain.CoordinationWork, error) {
	r, err := s.qr.ListWorkQueueOwnedRequests(ctx, item)
	return coordinationRows(r), err
}

// ListFailedWorkQueueInputs finds terminal inputs without completion callbacks.
// Retired failures have a wake diagnostic and must not re-block human recovery.
func (s *Store) ListFailedWorkQueueInputs(ctx context.Context, item string) ([]domain.CoordinationWork, error) {
	r, err := s.qr.ListFailedWorkQueueInputs(ctx, item)
	return coordinationRows(r), err
}

// UncertainWorkQueueInput retains uncertainty even after callback retirement.
func (s *Store) UncertainWorkQueueInput(ctx context.Context, item string) (string, error) {
	id, err := s.qr.UncertainWorkQueueInput(ctx, item)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// WorkQueueContinuation reads an immutable replacement link.
func (s *Store) WorkQueueContinuation(ctx context.Context, id string) (string, bool, error) {
	r, err := s.qr.GetWorkQueueContinuation(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return r, err == nil, err
}

func checkQueueContinuation(ctx context.Context, q *gen.Queries, item string) error {
	row, err := q.GetWorkQueueItem(ctx, item)
	if errors.Is(err, sql.ErrNoRows) {
		// Informational notifications may reference a non-admitted item.
		return nil
	}
	if err != nil {
		return err
	}
	current, err := itemFromGen(row)
	if err != nil {
		return err
	}
	if current.ObsoleteAgents || current.Settings.UnboundImplementation() {
		return domain.ErrWorkQueueConflict
	}
	return nil
}

// ReserveWorkQueueContinuation atomically saves its link and suppressed callback.
func (s *Store) ReserveWorkQueueContinuation(ctx context.Context, original, item string, generation int64, w domain.CoordinationWork) (string, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	id := w.ID
	err := s.inTx(ctx, "continue paused queue work", func(q *gen.Queries) error {
		if err := verifyWorkQueueRestoration(ctx, q); err != nil {
			return err
		}
		if err := checkQueueContinuation(ctx, q, item); err != nil {
			return err
		}
		old, err := q.GetWorkQueueContinuation(ctx, original)
		if err == nil {
			id = old
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		prior, err := q.GetCoordinationWork(ctx, original)
		if err != nil {
			return err
		}
		if prior.BlockedReason != "" || prior.Phase == "finished" {
			return domain.ErrWorkQueueConflict
		}
		if err := q.InsertCoordinationWork(ctx, gen.InsertCoordinationWorkParams{ID: w.ID, RequestHash: w.RequestHash, CallerSessionID: string(w.CallerSessionID), TargetSessionID: string(w.TargetSessionID), MessageMetadataJson: w.MessageMetadata.JSON(), Operation: w.Operation, PayloadJson: w.PayloadJSON, CreatedAt: w.CreatedAt, UpdatedAt: w.CreatedAt}); err != nil {
			return err
		}
		if err := q.SuppressWorkQueueCallback(ctx, w.ID); err != nil {
			return err
		}
		return q.InsertWorkQueueContinuation(ctx, gen.InsertWorkQueueContinuationParams{OriginalRequestID: original, ReplacementRequestID: w.ID, ItemID: item, Generation: generation, CreatedAt: w.CreatedAt})
	})
	return id, err
}

// ForwardWorkQueueContinuation carries the replacement's exact turn into its original receipt.
func (s *Store) ForwardWorkQueueContinuation(ctx context.Context, id string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "forward resumed request", func(q *gen.Queries) error {
		replacement, err := q.GetWorkQueueContinuation(ctx, id)
		if err != nil {
			return err
		}
		r, err := q.GetCoordinationWork(ctx, replacement)
		if err != nil || r.Phase != "finished" {
			return err
		}
		_, err = q.ForwardWorkQueueContinuation(ctx, gen.ForwardWorkQueueContinuationParams{OriginalID: id, Outcome: r.Outcome, ResultExcerpt: r.ResultExcerpt, ErrorMessage: r.ErrorMessage, TargetTurnID: r.TargetTurnID, TargetLaunchID: r.TargetLaunchID, TargetNativeID: r.TargetNativeID, TargetProviderTurnID: r.TargetProviderTurnID, TargetMode: r.TargetMode, AcceptedAt: r.AcceptedAt, CompletedAt: r.CompletedAt, UpdatedAt: r.UpdatedAt})
		return err
	})
}

func queueRequestHeld(ctx context.Context, q *gen.Queries, id string) (bool, error) {
	item, err := findWorkQueueItemForRequest(ctx, q, id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return queueItemHeld(ctx, q, item)
}

func queueItemHeld(ctx context.Context, q *gen.Queries, item gen.WorkQueueItem) (bool, error) {
	queue, err := q.GetProjectWorkQueue(ctx, item.ProjectID)
	if err != nil {
		return false, err
	}
	if !queue.Running || item.CancelRequested || item.Outcome == "cancelled" || item.Phase == "paused" || item.Phase == "stopping" || strings.HasPrefix(item.Error, "Manual intervention required: ") {
		return true, nil
	}
	if item.State == "completed" {
		_, err := q.GetWorkQueuePause(ctx, item.ID)
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
	}
	return false, nil
}

// CancelWorkQueueRequests consumes pending outcomes only after confirmed process shutdown.
func (s *Store) CancelWorkQueueRequests(ctx context.Context, item string, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "cancel queue receipts", func(q *gen.Queries) error {
		rows, err := q.ListWorkQueueOwnedRequests(ctx, item)
		if err != nil {
			return err
		}
		for _, w := range rows {
			if _, err = q.FinishCoordinationWork(ctx, coordinationFinishParams(w.ID, "cancelled", "", "Work item cancelled", now)); err != nil {
				return err
			}
			if err := q.SuppressWorkQueueCallback(ctx, w.ID); err != nil {
				return err
			}
		}
		// Orchestrator self-sends are not lead work. They must never enter
		// the shutdown, resume, readiness or progress-boundary lists.
		notices, err := q.ListUnfinishedQueueAttention(ctx, sql.NullString{String: item, Valid: true})
		if err != nil {
			return err
		}
		for _, row := range notices {
			if err := reconcileQueueAttention(ctx, q, row, item, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// SaveWorkQueuePause preserves the first pre-stop snapshot for one intent generation.
func (s *Store) SaveWorkQueuePause(ctx context.Context, item string, generation int64, p domain.WorkQueuePause) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.qw.SaveWorkQueuePause(ctx, gen.SaveWorkQueuePauseParams{ItemID: item, Generation: generation, SnapshotJson: string(data)})
}

// GetWorkQueuePause reads the last confirmed stop's retained controllers.
func (s *Store) GetWorkQueuePause(ctx context.Context, item string) (domain.WorkQueuePause, bool, error) {
	var out domain.WorkQueuePause
	data, err := s.qr.GetWorkQueuePause(ctx, item)
	if errors.Is(err, sql.ErrNoRows) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	err = json.Unmarshal([]byte(data), &out)
	return out, err == nil, err
}

// AdvanceWorkQueueEpoch fences recovery inputs while preserving scheduling intent.
func (s *Store) AdvanceWorkQueueEpoch(ctx context.Context, project domain.ProjectID, now time.Time) (domain.ProjectWorkQueue, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var out domain.ProjectWorkQueue
	err := s.inTx(ctx, "advance queue epoch", func(q *gen.Queries) error {
		if err := q.CarryImplementationShutdownPauses(ctx, string(project)); err != nil {
			return err
		}
		row, err := q.AdvanceWorkQueueEpoch(ctx, gen.AdvanceWorkQueueEpochParams{ProjectID: string(project), UpdatedAt: now})
		out = workQueueFromGen(row)
		return err
	})
	return out, err
}

// ClearWorkQueuePause consumes a snapshot only after restoration has succeeded.
func (s *Store) ClearWorkQueuePause(ctx context.Context, item string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "clear queue pause", func(q *gen.Queries) error {
		if err := verifyWorkQueueRestoration(ctx, q); err != nil {
			return err
		}
		return q.ClearWorkQueuePause(ctx, item)
	})
}

// MarkWorkQueuePauseStopped records confirmed shutdown, without replacing owners.
func (s *Store) MarkWorkQueuePauseStopped(ctx context.Context, item string, generation int64) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.qw.MarkWorkQueuePauseStopped(ctx, gen.MarkWorkQueuePauseStoppedParams{ItemID: item, Generation: generation})
	return err
}

// MarkWorkQueuePauseResuming invalidates shutdown before any owner can restart.
// A stale/missing snapshot cannot authorize restoration, and retries do not
// rewrite an already-invalidated snapshot or emit duplicate change events.
func (s *Store) MarkWorkQueuePauseResuming(ctx context.Context, item string, generation int64) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "admit queue restoration", func(q *gen.Queries) error {
		if err := verifyWorkQueueRestoration(ctx, q); err != nil {
			return err
		}
		n, err := q.MarkWorkQueuePauseResuming(ctx, gen.MarkWorkQueuePauseResumingParams{ItemID: item, Generation: generation})
		return queueChanged(n, err)
	})
}

// CompleteWorkQueueFollowupCancellation retains confirmed cancellation rather
// than falsifying unsettled checkpoint facts or losing completion on restart.
func (s *Store) CompleteWorkQueueFollowupCancellation(ctx context.Context, item domain.WorkQueueItem, generation int64, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "complete follow-up cancellation", func(q *gen.Queries) error {
		n, err := q.CompleteWorkQueueFollowupCancellation(ctx, gen.CompleteWorkQueueFollowupCancellationParams{ItemID: item.ID, Generation: generation, Revision: item.Revision, LeadSessionID: string(item.LeadSessionID)})
		if err := queueChanged(n, err); err != nil {
			return err
		}
		message := item.Error
		if strings.HasPrefix(message, "Follow-up ") {
			message = ""
		}
		if message != item.Error || item.RuntimeFailures != 0 {
			n, err = q.SetWorkQueueFollowupError(ctx, gen.SetWorkQueueFollowupErrorParams{ID: item.ID, Revision: item.Revision, LeadSessionID: string(item.LeadSessionID), Error: message, RuntimeFailures: 0, Now: now})
			return queueChanged(n, err)
		}
		return nil
	})
}

// InvalidateWorkQueueFollowupCancellation fences a later live owned controller
// before shutdown is retried. Checkpoint-only residue and foreign/stale proofs
// cannot invalidate confirmed cancellation or create duplicate change events.
func (s *Store) InvalidateWorkQueueFollowupCancellation(ctx context.Context, item domain.WorkQueueItem, generation int64) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n, err := s.qw.InvalidateWorkQueueFollowupCancellation(ctx, gen.InvalidateWorkQueueFollowupCancellationParams{ItemID: item.ID, Generation: generation, Revision: item.Revision, LeadSessionID: string(item.LeadSessionID)})
	return n > 0, err
}

// ReconcileWorkQueueAttention rereads the receipt under the writer lock so a
// stale sweep cannot cancel a newly accepted input or overwrite a prior repair.
func (s *Store) ReconcileWorkQueueAttention(ctx context.Context, id string, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "observe held queue attention", func(q *gen.Queries) error {
		row, err := q.GetCoordinationWork(ctx, id)
		if err != nil || row.Phase == "finished" {
			return err
		}
		return reconcileQueueAttention(ctx, q, row, "", now)
	})
}

func reconcileQueueAttention(ctx context.Context, q *gen.Queries, row gen.CoordinationWorkRequest, cancelling string, now time.Time) error {
	w := coordinationFromGen(row)
	item, ok := domain.WorkQueueAttentionItem(w)
	if !ok || cancelling != "" && item != cancelling {
		return nil
	}
	i, err := attentionOwner(ctx, q, item, w.TargetSessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil || w.TargetMode == domain.SessionModeTUI && w.Phase != "pending" {
		return err
	}
	// Use exactly the accepted turn, or the delivery key if acceptance
	// raced the hold. CoordinationChatTurn follows batch promotions.
	args := gen.CoordinationChatTurnParams{SessionID: w.TargetSessionID, TurnID: w.TargetTurnID}
	if w.TargetTurnID == "" {
		args.ClientMessageID = domain.CoordinationWorkDeliveryID(w.ID)
	}
	turn, excerpt, found, err := coordinationChatTurnResult(q.CoordinationChatTurn(ctx, args))
	if err != nil {
		return err
	}
	var outcome, message string
	if found {
		if w.Phase != "running" {
			if _, err := q.AcceptCoordinationChatTurn(ctx, gen.AcceptCoordinationChatTurnParams{ID: w.ID, TargetTurnID: turn.ID, AcceptedAt: now}); err != nil {
				return err
			}
		}
		outcome, message = domain.CoordinationChatOutcome(turn)
	} else if w.Phase == "pending" && w.AcceptedAt == nil && w.TargetTurnID == "" && (cancelling != "" || i.CancelRequested || i.Outcome == "cancelled") {
		outcome, message = "cancelled", "Work item cancelled"
	}
	// No evidence for a dispatching/running request is inconclusive. The
	// orchestrator was never covered by the lead's shutdown confirmation.
	if outcome == "" {
		return nil
	}
	_, err = q.FinishCoordinationWork(ctx, coordinationFinishParams(w.ID, outcome, excerpt, message, now))
	return err
}
