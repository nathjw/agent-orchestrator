package workflow

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func inspectionEvidence(cmd gen.WorkflowCommand) string {
	return flow.Identity(cmd.RunID, cmd.EffectKey, cmd.RequestHash, cmd.Generation, cmd.Superseded)
}

// Queue an immediately due lookup. The expired checking state can only
// enter Inspect, including after a crash between commit and the host wake.
// The receiver alone can establish non-acceptance and the reducer owns retry.
func (c *Coordinator) recheck(ctx context.Context, id Run, in GateInput) error {
	if caller.HasAgentScope(ctx) || caller.From(ctx) != "" || strings.TrimSpace(in.RequestID) == "" || in.Notes != "" {
		return ErrStale
	}
	return c.Store.WorkflowWrite(ctx, id.Root, func(q *gen.Queries) error {
		r, err := current(ctx, q, id)
		if err != nil {
			return err
		}
		owner, err := q.WorkflowOwner(ctx, id.Root)
		if err != nil {
			return err
		}
		if owner.ObsoleteAgents {
			return ErrStale
		}
		cmd, err := q.WorkflowCommand(ctx, in.Key)
		if err != nil || cmd.RunID != id.ID || cmd.Revision != in.Revision || r.Executor != "engine" {
			return ErrStale
		}
		old, err := q.GetWorkflowRecheck(ctx, gen.GetWorkflowRecheckParams{RunID: id.ID, RequestID: in.RequestID})
		if err == nil {
			if old.EffectKey != in.Key || old.Evidence != in.Evidence {
				return ErrStale
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if cmd.Status != "inspection" || inspectionEvidence(cmd) != in.Evidence {
			return ErrStale
		}
		if _, err = request(cmd); err != nil {
			return err
		}
		if _, err = q.ClaimWorkflowCommand(ctx, gen.ClaimWorkflowCommandParams{EffectKey: in.Key, Status: "inspection", Generation: cmd.Generation, NextStatus: "checking"}); err != nil {
			return err
		}
		return q.RecordWorkflowRecheck(ctx, gen.RecordWorkflowRecheckParams{RunID: id.ID, RequestID: in.RequestID, EffectKey: in.Key, Evidence: in.Evidence, Actor: "daemon-control", RequestedAt: c.now()})
	})
}
