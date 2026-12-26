package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

func taskAgentKind(kind domain.SessionKind, parent sql.NullString) domain.SessionKind {
	if parent.Valid {
		return domain.KindTaskAgent
	}
	return kind
}
func storedSessionKind(kind domain.SessionKind) domain.SessionKind {
	if kind == domain.KindTaskAgent {
		return domain.KindWorker
	}
	return kind
}

// SetTaskAgentState is a narrow writer: stale controller writes cannot unlock
// or restore an archived agent, or overwrite its parent or retained output.
func (s *Store) SetTaskAgentState(ctx context.Context, id domain.SessionID, locked, archived bool, now time.Time) error {
	return s.taskWrite(ctx, id, func(ctx context.Context, q *gen.Queries) error {
		rows, err := q.SetTaskAgentState(ctx, gen.SetTaskAgentStateParams{ID: id, Locked: locked, Archived: archived, UpdatedAt: now})
		if err == nil && rows != 1 {
			return fmt.Errorf("task agent not found")
		}
		return err
	})
}

// SetTaskAgentTerminalOutput preserves a bounded terminal history and its last captured launch.
func (s *Store) SetTaskAgentTerminalOutput(ctx context.Context, id domain.SessionID, output, generation string) error {
	return s.taskWrite(ctx, id, func(ctx context.Context, q *gen.Queries) error {
		_, err := q.SetTaskAgentTerminalOutput(ctx, gen.SetTaskAgentTerminalOutputParams{ID: id, Output: output, Generation: generation})
		return err
	})
}

// TaskAgentInputBlocked reads the durable input fence, including parent archival.
func (s *Store) TaskAgentInputBlocked(ctx context.Context, id domain.SessionID) (bool, error) {
	blocked, err := s.qr.TaskAgentInputBlocked(ctx, id)
	if err != nil || blocked {
		return blocked, err
	}
	rec, found, err := s.GetSession(ctx, id)
	return found && (rec.WorkQueueHeld || rec.TaskCostLimitReached), err
}

// prepareTaskAgentDeletion extends the existing explicit parent deletion. The
// child rows cascade, but their change-log references and branch self-links
// must be released just like those of the main session. Archive never calls it.
func (s *Store) prepareTaskAgentDeletion(ctx context.Context, tx *sql.Tx, parent domain.SessionID) error {
	children, err := func() ([]domain.SessionID, error) {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM sessions WHERE task_parent_id=?`, parent)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var ids []domain.SessionID
		for rows.Next() {
			var id domain.SessionID
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
		return ids, rows.Err()
	}()
	if err != nil {
		return err
	}
	for _, c := range children {
		if err := foldDeletedSessionAccountUsage(ctx, s.qw.WithTx(tx), c); err != nil {
			return err
		}
		for _, query := range []string{
			`UPDATE conversation_branches SET parent_branch_id=NULL, fork_after_turn_id=NULL, replaced_turn_id=NULL WHERE conversation_id IN (SELECT id FROM conversations WHERE session_id=?1)`,
			`UPDATE conversation_turns SET retry_of_turn_id=NULL WHERE conversation_id IN (SELECT id FROM conversations WHERE session_id=?1)`,
			`DELETE FROM change_log WHERE session_id=?`,
		} {
			if _, err := tx.ExecContext(ctx, query, c); err != nil {
				return err
			}
		}
	}
	if len(children) > 0 {
		_, err = tx.ExecContext(ctx, `INSERT INTO session_num_floors(id_prefix,max_num)
   SELECT COALESCE(project_id, ?), MAX(num) FROM sessions WHERE task_parent_id=? GROUP BY project_id
   ON CONFLICT(id_prefix) DO UPDATE SET max_num=MAX(max_num,excluded.max_num)`, standaloneSessionIDPrefix, parent)
	}
	return err
}

// SetTaskAgentStopPending fences input and checkout cleanup until all owned resources stop.
// It refuses competing ownership while the caller holds an agent-operation lease.
func (s *Store) SetTaskAgentStopPending(ctx context.Context, id domain.SessionID, pending bool) error {
	_, err := taskWriteUnderLease(ctx, s, id, func(ctx context.Context, q *gen.Queries) error { return verifyTaskMutation(ctx, q, id) }, func(ctx context.Context, q *gen.Queries) (int64, error) {
		return q.SetTaskAgentStopPending(ctx, gen.SetTaskAgentStopPendingParams{ID: id, Pending: pending})
	})
	return err
}

// InteractionState is a read-only projection for session details and the
// agent roster. Ordinary session lists do not need these extra reads.
func (s *Store) InteractionState(ctx context.Context, rec domain.SessionRecord) (string, error) {
	if rec.WorkQueueHeld {
		return "queue_hold", nil
	}
	if rec.TaskParentID != "" {
		owned, err := s.qr.WorkflowConversationOwned(ctx, gen.WorkflowConversationOwnedParams{
			CallerSessionID: string(rec.TaskParentID), TargetSessionID: string(rec.ID),
		})
		if err != nil || owned {
			return "workflow", err
		}
	}
	for _, id := range []domain.SessionID{rec.ID, rec.TaskParentID} {
		if id != "" {
			if paused, err := s.CooperativePauseActive(ctx, id); err != nil || paused {
				return "checkpoint", err
			}
		}
	}
	if _, active, err := s.GetActiveSessionInterfaceTransition(ctx, rec.ID); err != nil || active {
		return "transition", err
	}
	if rec.ExecutionBlocked() || rec.IsTerminated {
		return "blocked", nil
	}
	return "available", nil
}

func (s *Store) PendingInteraction(ctx context.Context, conversation, request string) (domain.ConversationActivity, error) {
	row, err := s.qr.SelectConversationActivityByRequest(ctx, gen.SelectConversationActivityByRequestParams{
		ConversationID: conversation, RequestID: request,
	})
	if err == sql.ErrNoRows {
		return domain.ConversationActivity{}, nil
	}
	return activityToDomain(row), err
}
