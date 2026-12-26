package workflow

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func agentRequest(run Run, key string) string { return "wf-agent-" + flow.Identity(run, key) }

// Missing or inconsistent ownership revokes delivery. A failed database
// read leaves the request outstanding for ordinary recovery.
func agentProofError(err error) error {
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return errRevoked
}

// A continuation names a settled command, never a session supplied by the
// caller. Location.Node keeps the call site and branch, stripping only the
// dynamic handler occurrence and repeat counters.
func priorAgent(ctx context.Context, q *gen.Queries, run Run, p flow.Plan, e flow.Effect, previous string) (domain.SessionID, error) {
	cmd, err := q.WorkflowAgentCommand(ctx, previous)
	if err != nil || cmd.RunID != run.ID || cmd.Superseded || cmd.Status != "settled" || cmd.ResultTurn == "" || cmd.AgentGeneration == 0 {
		return "", agentProofError(err)
	}
	old, err := request(cmd)
	if err != nil || old.Session != "fresh" || old.Workflow != e.Workflow || old.Name != e.Name || old.Key == e.Key {
		return "", errRevoked
	}
	if node := p.Location(old.Path).Node; node == "" || node != p.Location(e.Path).Node {
		return "", errRevoked
	}
	if cmd.ReviewPass != "" {
		a, _ := old.Inputs["pr"].(flow.Record)
		b, _ := e.Inputs["pr"].(flow.Record)
		if a["url"] == nil || a["url"] != b["url"] || a["repository"] != b["repository"] {
			return "", errRevoked
		}
	}
	w, err := q.GetCoordinationWork(ctx, previous)
	if err != nil || w.Phase != "finished" || w.Outcome != "completed" || w.TargetTurnID != cmd.ResultTurn {
		return "", agentProofError(err)
	}
	if _, err := ownedAgent(ctx, q, run, cmd, w); err != nil {
		return "", err
	}
	state, err := agentTurn(ctx, q, w)
	if err != nil || state != domain.TurnStateCompleted {
		return "", agentProofError(err)
	}
	id := domain.SessionID(w.TargetSessionID)
	return id, checkAgentConversation(ctx, q, id, w.TargetTurnID, p.EffectRole(e))
}

func agentTurn(ctx context.Context, q *gen.Queries, w gen.CoordinationWorkRequest) (domain.TurnState, error) {
	return q.WorkflowChatTurn(ctx, gen.WorkflowChatTurnParams{SessionID: domain.SessionID(w.TargetSessionID), TurnID: w.TargetTurnID, ClientMessageID: domain.CoordinationWorkDeliveryID(w.ID), SenderSessionID: w.CallerSessionID})
}

// The immutable creation request proves ownership. It never selects which
// assignment is running. Check the predecessor as well as the original spawn.
func ownedAgent(ctx context.Context, q *gen.Queries, run Run, cmd gen.WorkflowCommand, w gen.CoordinationWorkRequest) (gen.GetSessionRow, error) {
	id := domain.SessionID(w.TargetSessionID)
	row, err := q.GetSession(ctx, id)
	if err != nil {
		return row, agentProofError(err)
	}
	// SQLite stores task agents as workers with a non-null task parent.
	if row.Kind != domain.KindWorker || row.TaskParentID.String != string(run.Root) || !row.ClientRequestCommitted ||
		w.CallerSessionID != string(run.Root) || !w.WakeSuppressed || w.BlockedReason != "" ||
		w.ID != cmd.AgentRequest || cmd.RunID != run.ID || w.ID != agentRequest(run, cmd.EffectKey) {
		return row, errRevoked
	}
	origin := w
	if cmd.AgentPrevious != "" {
		if w.Operation != "send" {
			return row, errRevoked
		}
		prior, err := q.GetCoordinationWork(ctx, cmd.AgentPrevious)
		if err != nil || prior.TargetSessionID != w.TargetSessionID || prior.CallerSessionID != w.CallerSessionID ||
			!prior.WakeSuppressed || prior.Phase != "finished" || prior.Outcome != "completed" {
			return row, agentProofError(err)
		}
		key, ok := domain.CoordinationWorkID(row.ClientRequestID)
		if !ok {
			return row, errRevoked
		}
		first, err := q.WorkflowAgentCommand(ctx, key)
		if err != nil || first.RunID != run.ID || first.AgentPrevious != "" || first.ResultTurn == "" || first.Status != "settled" || first.Superseded {
			return row, agentProofError(err)
		}
		origin, err = q.GetCoordinationWork(ctx, key)
		if err != nil || origin.TargetSessionID != w.TargetSessionID || origin.CallerSessionID != w.CallerSessionID ||
			!origin.WakeSuppressed || origin.TargetTurnID != first.ResultTurn || origin.Outcome != "completed" {
			return row, agentProofError(err)
		}
	}
	if origin.Operation != "spawn" || row.ClientRequestID != domain.CoordinationWorkDeliveryID(origin.ID) || row.ClientRequestHash != origin.RequestHash {
		return row, errRevoked
	}
	return row, nil
}

func activeAgent(ctx context.Context, q *gen.Queries, run Run, cmd gen.WorkflowCommand, w gen.CoordinationWorkRequest) error {
	row, err := ownedAgent(ctx, q, run, cmd, w)
	if err != nil {
		return err
	}
	parent, err := q.GetSession(ctx, run.Root)
	if err != nil {
		return err
	}
	if row.SessionMode != domain.SessionModeChat || row.WorkspacePath != parent.WorkspacePath ||
		row.ProjectID == nil || parent.ProjectID == nil || *row.ProjectID != *parent.ProjectID ||
		row.ActivityState == domain.ActivityExited && !row.HibernatedAt.Valid {
		return errRevoked
	}
	if caller.HasAgentScope(ctx) && (!caller.AgentScopeMatches(ctx, string(row.ID), string(*row.ProjectID)) ||
		row.CreatedAt.IsZero() || !caller.AgentEpochMatches(ctx, row.CreatedAt.UTC().Format(time.RFC3339Nano))) {
		return ErrStale
	}
	if row.IsTerminated || row.TaskAgentLocked || row.TaskAgentArchived || row.TaskAgentStopPending {
		return errRevoked
	}
	if err = store.AdmitWorkflow(ctx, q, row.ID); err != nil {
		return err
	}
	held, err := store.WorkflowLeadHeld(ctx, q, row.ID)
	if err != nil {
		return err
	}
	if held {
		return ErrStale
	}
	return nil
}

func checkAgentSettings(ctx context.Context, q *gen.Queries, id domain.SessionID, role flow.Role) error {
	row, err := q.GetSession(ctx, id)
	if err != nil || role.Agent == nil || string(row.Harness) != role.Harness || row.Model != role.Agent.Model || row.Effort != role.Agent.Effort {
		return agentProofError(err)
	}
	if provider, ok := domain.AgentAccountProviderFor(row.Harness); ok {
		account, err := q.GetSessionAgentAccount(ctx, gen.GetSessionAgentAccountParams{SessionID: string(id), Provider: string(provider)})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if account != role.Agent.AccountID {
			return errRevoked
		}
	}
	return nil
}

// Session metadata records the launch defaults. Chat may have different
// next-turn choices, even when the model hasn't changed.
func checkAgentConversation(ctx context.Context, q *gen.Queries, id domain.SessionID, turn string, role flow.Role) error {
	conv, err := q.SelectConversationBySession(ctx, &id)
	if err != nil || role.Agent == nil || conv.Model.String != role.Agent.Model || conv.ReasoningEffort.String != role.Agent.Effort {
		return agentProofError(err)
	}
	visible, err := q.WorkflowTurnInHistory(ctx, gen.WorkflowTurnInHistoryParams{ConversationID: conv.ID, TurnID: turn})
	if err != nil || !visible {
		return agentProofError(err)
	}
	return nil
}

func checkAgentTarget(ctx context.Context, q *gen.Queries, run Run, cmd gen.WorkflowCommand, p flow.Plan, e flow.Effect, w gen.CoordinationWorkRequest) error {
	id := domain.SessionID(w.TargetSessionID)
	if cmd.AgentPrevious != "" {
		previous, err := priorAgent(ctx, q, run, p, e, cmd.AgentPrevious)
		if err != nil || w.Operation != "send" || previous != id {
			return agentProofError(err)
		}
	} else if w.Operation != "spawn" {
		return errRevoked
	}
	if id == "" {
		return nil // The first spawn has not yet created its child.
	}
	if err := activeAgent(ctx, q, run, cmd, w); err != nil {
		return err
	}
	return checkAgentSettings(ctx, q, id, p.EffectRole(e))
}

// AdmitAgentTurn runs in Chat's writer transaction at queue claim and again
// when recording the exact input and settings for the provider. A definitive
// revocation consumes the queued turn. Lookup failures leave it unclaimed.
func (c *Coordinator) AdmitAgentTurn(ctx context.Context, q *gen.Queries, requestID, turn string, settings *ports.ChatTurnSettings) (bool, error) {
	err := c.checkAgentTurn(ctx, q, requestID, turn, settings)
	if errors.Is(err, coordination.ErrAssignmentRevoked) || errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if errors.Is(err, ErrStale) {
		return false, domain.ErrWorkflowTurnDeferred
	}
	return err == nil, err
}

func (c *Coordinator) checkAgentTurn(ctx context.Context, q *gen.Queries, requestID, turn string, settings *ports.ChatTurnSettings) error {
	w, err := q.GetCoordinationWork(ctx, requestID)
	if err != nil || w.Phase != "running" || w.TargetMode != "chat" || w.TargetTurnID != turn || w.Outcome != "" {
		return agentProofError(err)
	}
	state, err := agentTurn(ctx, q, w)
	if err != nil || state != domain.TurnStateQueued {
		return agentProofError(err)
	}
	root := domain.SessionID(w.CallerSessionID)
	cmd, e, err := c.assignment(ctx, q, root, requestID)
	if err != nil {
		return err
	}
	r, err := q.GetWorkflowRun(ctx, cmd.RunID)
	if err != nil {
		return err
	}
	p, err := plan(ctx, q, r.Snapshot)
	if err != nil {
		return err
	}
	if err := checkAgentTarget(ctx, q, Run{Root: root, ID: cmd.RunID}, cmd, p, e, w); err != nil {
		return err
	}
	role := p.EffectRole(e)
	if err := checkAgentConversation(ctx, q, domain.SessionID(w.TargetSessionID), turn, role); err != nil {
		return err
	}
	if settings != nil && (settings.Model != role.Agent.Model || settings.Effort != role.Agent.Effort) {
		return errRevoked
	}
	// The lead can pause after Chat acknowledged the message. Gate only
	// first provider input, never reads or settlement of a dispatched turn.
	held, err := store.WorkflowLeadHeld(ctx, q, root)
	if err != nil {
		return err
	}
	if held {
		return domain.ErrWorkflowTurnDeferred
	}
	return nil
}
