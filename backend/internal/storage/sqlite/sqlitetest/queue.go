package sqlitetest

import (
	"context"
	"database/sql"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// SeedDelivery creates a historical delivery for follow-up tests without issuing a live workflow effect.
func SeedDelivery(ctx context.Context, st *sqlite.Store, item domain.WorkQueueItem) error {
	queueNullTime := func(t *time.Time) sql.NullTime {
		if t == nil {
			return sql.NullTime{}
		}
		return sql.NullTime{Time: *t, Valid: true}
	}
	params := gen.UpdateWorkQueueItemWorkflowParams{ID: item.ID, Revision: item.Revision, State: item.State, Phase: item.Phase, Outcome: item.Outcome, Error: item.Error, LeadSessionID: string(item.LeadSessionID), OrchestratorID: string(item.OrchestratorID), Attempt: item.Attempt, DispatchID: item.DispatchID, DispatchAccepted: item.DispatchAccepted, CancelRequested: item.CancelRequested, ResumeGeneration: item.ResumeGeneration, RuntimeFailures: item.RuntimeFailures, UpdatedAt: item.UpdatedAt, StartedAt: queueNullTime(item.StartedAt), CompletedAt: queueNullTime(item.CompletedAt)}
	return st.WorkflowWrite(ctx, item.LeadSessionID, func(q *gen.Queries) error {
		n, err := q.UpdateWorkQueueItemWorkflow(ctx, params)
		if err != nil {
			return err
		}
		if n != 1 {
			return domain.ErrWorkQueueConflict
		}
		return q.ClearWorkQueuePause(ctx, item.ID)
	})
}
