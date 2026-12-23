package workflow

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func acceptance(task domain.TaskWorkflow) flow.Fact {
	proof := flow.Evidence("ao.planAccepted", flow.Check{State: flow.Ready, Reason: "accepted"}, flow.Identity(task.TaskID, task.Epoch, task.CompletedAt), flow.Subject{Scope: "task", Version: task.Revision, Identity: flow.Identity(task.TaskID, task.Epoch)})
	proof.Value = flow.Ref{Kind: "Acceptance", ID: proof.Key()}
	return proof
}

// The lifecycle already checked acceptance and confirmed shutdown. The
// Planning lane also needs the queue's existing settled-owned-work check.
func (h *Host) planning(ctx context.Context, a *Implementation, v View, task domain.TaskWorkflow, item domain.WorkQueueItem, binding *QueueBinding) error {
	if task.CompletedAt == nil {
		if binding != nil {
			if err := h.Observe(ctx, a.Run, v.Version, Observation{Source: flow.Identity("queue", binding, v.Revision), RefreshQueue: binding}); err != nil {
				return err
			}
		}
		return h.dispatchReady(ctx, a)
	}
	if task.CompletionReason != "accepted" || task.Operation != nil {
		return nil
	}
	if item.Phase == "running" {
		ok, err := h.Merge.Runtime.Ready(ctx, item)
		if err != nil || !ok {
			return err
		}
	}
	proof := acceptance(task)
	obs := Observation{Source: flow.Identity("acceptance", task.Revision, v.Revision), RefreshQueue: binding, completedDelivery: item.Phase == "running"}
	obs.add(proof)
	if changed(v, obs) {
		if err := h.Observe(ctx, a.Run, v.Version, obs); err != nil {
			return err
		}
		var err error
		v, err = h.settledView(ctx, a.Run)
		if err != nil {
			return err
		}
	}
	if item.Phase == "running" {
		if err := deliver(ctx, a, item, v); err != nil {
			return err
		}
	}
	if v.State.Outcome == "" {
		done := Observation{Source: flow.Identity("planning-settled", task.Revision)}
		done.add(flow.CompletionEvidence(task, flow.Check{}))
		return h.Observe(ctx, a.Run, v.Version, done)
	}
	return nil
}

// Materialise the sealed version under a daemon-selected unique name.
// Reconciliation may only recognise the existing delivery.
func (a *Implementation) present(ctx context.Context, c Claim) Result {
	db := a.Coordinator.Store
	rec, ok, err := db.GetSession(ctx, c.Root)
	if err != nil || !ok || rec.TaskType != domain.TaskPlanning || a.Versions == nil {
		return result(c.Effect.Key, ErrStale)
	}
	task, ok, err := db.GetTaskWorkflow(ctx, c.Root)
	if err != nil || !ok {
		return result(c.Effect.Key, ErrStale)
	}
	key := c.Effect.Key
	if c.Reconcile {
		err = db.WorkflowWrite(ctx, c.Root, func(q *gen.Queries) error {
			_, err := q.GetPlanningResultByRequest(ctx, gen.GetPlanningResultByRequestParams{TaskID: string(c.Root), RequestID: key})
			return err
		})
		if err != nil {
			return Result{Unknown: true}
		}
		return result(key, nil)
	}
	ref, ok := c.Effect.Inputs["file"].(flow.Ref)
	if !ok || ref.Kind != "Artifact" {
		return result(key, ErrStale)
	}
	data, err := a.Coordinator.Artifact(ctx, c.Run, ref.ID)
	if err != nil {
		return result(key, err)
	}
	path := "workflow-" + key + ".md"
	root, err := os.OpenRoot(rec.Metadata.ArtifactDir)
	if err != nil {
		return result(key, err)
	}
	defer root.Close()
	file, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return result(key, err)
	}
	_, err = file.Write(data)
	if err = errors.Join(err, file.Close()); err != nil {
		return result(key, err)
	}
	_, _, err = db.AddSessionArtifacts(ctx, c.Root, []domain.SessionArtifactRegistration{{Path: path}}, time.Now().UTC())
	if err != nil {
		return result(key, err)
	}
	if _, err = a.Versions.Snapshot(ctx, rec, path); err != nil {
		return result(key, err)
	}
	versions, err := a.Versions.List(ctx, c.Root, path)
	if err != nil || len(versions) != 1 || versions[0].SHA256 != hash(data) {
		return result(key, ErrStale)
	}
	if _, err = a.check(ctx, c); err != nil {
		return result(key, err)
	}
	_, err = db.DeliverPlanningResult(ctx, c.Root, domain.PlanningDelivery{RequestID: key, ExpectedRevision: task.Revision, Summary: "Workflow output", References: []domain.PlanningReference{{Kind: "artifact", Reference: path, Version: versions[0].Version, Fingerprint: hash(data)}}})
	if err != nil {
		return result(key, err)
	}
	return result(key, nil)
}

func releaseOpening(ctx context.Context, q *gen.Queries, root string) error {
	_, err := q.TakeWorkflowChatOpening(ctx, root)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}
