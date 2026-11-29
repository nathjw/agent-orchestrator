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

// BeginTaskTerminalInput records accepted input before bytes leave the daemon.
// The caller retains its local input lease through FinishTaskTerminalInput.
func (s *Store) BeginTaskTerminalInput(ctx context.Context, id domain.SessionID, receipt, launch, runtime string, now time.Time) error {
	_, err := taskExecutionWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		row, err := q.GetSession(ctx, id)
		if err != nil {
			return struct{}{}, err
		}
		if domain.NormalizeSessionMode(row.SessionMode) != domain.SessionModeTUI || row.RuntimeLaunchID != launch || row.RuntimeHandleID != runtime {
			return struct{}{}, domain.ErrSessionChanged
		}
		blocked, err := q.TaskAgentInputBlocked(ctx, id)
		if err != nil {
			return struct{}{}, err
		}
		if blocked {
			return struct{}{}, domain.ErrTaskAgentReadOnly
		}
		if err := q.DeleteOldTaskTerminalInputs(ctx, gen.DeleteOldTaskTerminalInputsParams{SessionID: string(id), RuntimeLaunchID: launch, RuntimeHandleID: runtime}); err != nil {
			return struct{}{}, err
		}
		return struct{}{}, q.InsertTaskTerminalInput(ctx, gen.InsertTaskTerminalInputParams{ID: receipt, SessionID: string(id), RuntimeLaunchID: launch, RuntimeHandleID: runtime, UpdatedAt: now.UTC()})
	})
	return err
}

// FinishTaskTerminalInput settles only the I/O receipt. An idle observation
// newer than this timestamp is still required before accepting completion.
// A missing receipt is an idempotent retry or an obsolete runtime generation.
func (s *Store) FinishTaskTerminalInput(ctx context.Context, receipt string, now time.Time) error {
	input, err := s.qr.GetTaskTerminalInput(ctx, receipt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = taskAcknowledgementWrite(ctx, s, domain.SessionID(input.SessionID), func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		changed, err := q.FinishTaskTerminalInput(ctx, gen.FinishTaskTerminalInputParams{ID: receipt, UpdatedAt: now.UTC()})
		if err != nil || changed == 0 {
			return struct{}{}, err
		}
		return struct{}{}, q.PruneFinishedTaskTerminalInputs(ctx, gen.PruneFinishedTaskTerminalInputsParams{SessionID: input.SessionID, RuntimeLaunchID: input.RuntimeLaunchID, RuntimeHandleID: input.RuntimeHandleID})
	})
	return err
}

func taskHasUnsettledWork(ctx context.Context, q *gen.Queries, id domain.SessionID) (bool, error) {
	unsettled, err := q.TaskHasUnsettledWork(ctx, id)
	if err != nil || !unsettled.Valid || unsettled.Bool {
		return true, err
	}
	inputs, err := q.ListTaskTerminalInputEvidence(ctx, id)
	if err != nil {
		return true, err
	}
	for _, input := range inputs {
		if !input.Finished {
			return true, fmt.Errorf("%w: terminal write for %s is unfinished; if its writer was interrupted, explicitly exit the agent before accepting completion", domain.ErrTaskUnsettled, input.SessionID)
		}
		if !input.ActivityLastAt.After(input.UpdatedAt) {
			return true, fmt.Errorf("%w: waiting for fresh idle evidence after terminal input for %s", domain.ErrTaskUnsettled, input.SessionID)
		}
	}
	return false, nil
}
