package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// The provider accepts only a thread ID. Reserve the unique dispatch for
// this exact attempt, branch and worker turn before crossing that boundary.
func compactionID(r gen.AutomationRun, e gen.AutomationCheckpointTurnRow) string {
	return domain.CheckpointDigest(fmt.Sprintf("%q:%d:%q:%q:%q:%q", r.ID, r.AttemptCount, r.ChatTurnID, e.ConversationID, e.ActiveBranchID, r.ConversationBinding))
}

func compactionTurn(ctx context.Context, q *gen.Queries, r gen.AutomationRun, e gen.AutomationCheckpointTurnRow) (gen.AutomationCompactionTurnRow, error) {
	var t gen.AutomationCompactionTurnRow
	if e.ExtraTurns != 1 || r.SessionID == nil {
		return t, domain.ErrCheckpointMissing
	}
	t, err := q.AutomationCompactionTurn(ctx, gen.AutomationCompactionTurnParams{ConversationID: e.ConversationID, BranchID: e.ActiveBranchID, HandledBySessionID: *r.SessionID, ID: r.ChatTurnID})
	if errors.Is(err, sql.ErrNoRows) || err == nil && (t.HasMessages || t.ProviderTurnID == e.ProviderTurnID) {
		return t, domain.ErrCheckpointMissing
	}
	if err == nil {
		v, readErr := q.GetRunVersion(ctx, r.ID)
		if readErr != nil {
			return t, readErr
		}
		if v.Harness == string(domain.HarnessCodex) {
			t.ProviderTurnID = domain.CodexNativeTurnID(t.ProviderTurnID)
		}
	}
	return t, err
}

func verifyCompaction(ctx context.Context, q *gen.Queries, r gen.AutomationRun, e gen.AutomationCheckpointTurnRow, op *domain.CheckpointCompaction) error {
	// A detached host can finish without delivering any local turn events.
	if op.Recovered && e.ExtraTurns == 0 {
		return nil
	}
	t, err := compactionTurn(ctx, q, r, e)
	if err != nil {
		return err
	}
	if t.ProviderTurnID != op.ProviderTurnID {
		return domain.ErrCheckpointMissing
	}
	if op.Recovered && (t.State == domain.TurnStateRecovered || t.State == domain.TurnStateInterrupted || t.State == domain.TurnStateCompleted) {
		return nil
	}
	if !t.Marked || !e.CompactedAt.Valid || t.State != domain.TurnStateCompleted {
		return domain.ErrCheckpointMissing
	}
	return nil
}

// AdvanceAutomationCompaction returns dispatch=true only to the transaction
// that reserved the operation. Reconciliation, including after an ambiguous
// RPC, can only observe progress or persist evidence for that operation.
func (s *Store) AdvanceAutomationCompaction(ctx context.Context, run domain.AutomationRun, now time.Time, result *domain.CheckpointCompaction) (domain.CheckpointCompaction, domain.CompactionTarget, bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var receipt domain.CheckpointCompaction
	var target domain.CompactionTarget
	var dispatch bool
	err := s.inTx(ctx, "reconcile checkpoint compaction", func(q *gen.Queries) error {
		r, err := q.GetAutomationRun(ctx, run.ID)
		if err != nil {
			return err
		}
		m := automationRunFromGen(r).Checkpoint
		if r.Status != domain.AutomationRunRunning || r.StopRequested || r.AttemptCount != run.AttemptCount || m == nil || m.Compaction == nil || r.ChatTurnID != run.ChatTurnID {
			return domain.ErrAutomationChanged
		}
		op := m.Compaction
		receipt = *op
		if op.Status == "failed" || op.Status == "compacted" {
			return nil
		}
		save := func(status string) error {
			op.Status = status
			receipt = *op
			n, err := q.RecordAutomationStage(ctx, gen.RecordAutomationStageParams{
				ID: r.ID, AttemptCount: r.AttemptCount, Stage: status, UpdatedAt: now, FinalStatus: "",
			})
			if err != nil {
				return err
			}
			if n != 1 {
				return domain.ErrAutomationChanged
			}
			return saveManifest(ctx, q, r.ID, m)
		}
		a, err := q.GetAutomation(ctx, r.AutomationID)
		if err != nil {
			return err
		}
		if a.CheckpointGeneration != m.Generation {
			return save("failed")
		}
		e, err := q.AutomationCheckpointTurn(ctx, r.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return save("failed")
		}
		if err != nil {
			return err
		}
		_, src, err := candidateConversation(ctx, q, r, e)
		if errors.Is(err, domain.ErrCheckpointMissing) {
			return save("failed")
		}
		if err != nil {
			return err
		}
		target = domain.CompactionTarget{OperationID: compactionID(r, e), ConversationID: e.ConversationID, BranchID: e.ActiveBranchID, Source: src}
		if op.Status == "requested" {
			if result != nil || e.IsTerminated || e.ExtraTurns != 0 || e.CompactedAt.Valid {
				return save("failed")
			}
			op.OperationID, op.StartedAt = target.OperationID, &now
			dispatch = true
			return save("compacting")
		}
		if op.OperationID != target.OperationID || op.Status != "compacting" || op.StartedAt == nil {
			return save("failed")
		}
		if result != nil {
			if result.OperationID != op.OperationID {
				return domain.ErrAutomationChanged
			}
			if result.Status == "failed" {
				return save("failed")
			}
			if result.ProviderTurnID == "" || result.Status != "compacted" {
				return domain.ErrAutomationChanged
			}
			op.ProviderTurnID, op.Recovered = result.ProviderTurnID, result.Recovered
			if !op.Recovered {
				if err := verifyCompaction(ctx, q, r, e, op); err != nil {
					return err
				}
			}
			return save("compacted")
		}
		if e.ExtraTurns != 0 {
			t, err := compactionTurn(ctx, q, r, e)
			if errors.Is(err, domain.ErrCheckpointMissing) {
				return save("failed")
			}
			if err != nil {
				return err
			}
			if t.State == domain.TurnStateCompleted && t.Marked && e.CompactedAt.Valid {
				target.CompletedTurnID = t.ProviderTurnID
			}
			if t.State == domain.TurnStateFailed || t.State == domain.TurnStateCancelled {
				return save("failed")
			}
		}
		return nil
	})
	return receipt, target, dispatch, err
}
