package workflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Resolve only the immutable delivery for this request and source pin.
// Later session versions and unrelated Planning results have no bearing on it.
func presentation(ctx context.Context, q *gen.Queries, run Run, epoch int64, key, source string) (*domain.PlanningReference, error) {
	row, err := q.GetPlanningResultByRequest(ctx, gen.GetPlanningResultByRequestParams{TaskID: string(run.Root), RequestID: key})
	if err != nil {
		return nil, err
	}
	var refs []domain.PlanningReference
	if row.Epoch != epoch || row.PresentationOnly || json.Unmarshal([]byte(row.ReferencesJson), &refs) != nil || len(refs) != 1 {
		return nil, ErrStale
	}
	ref := refs[0]
	pin, err := q.WorkflowPinMetadata(ctx, gen.WorkflowPinMetadataParams{RunID: run.ID, Ref: source})
	if err != nil || checkPin(source, pin) != nil || ref.SessionID != run.Root || ref.ArtifactID == "" || ref.Version <= 0 ||
		ref.Kind != "artifact" || ref.Reference != "workflow-"+key+".md" || ref.Fingerprint != pin.Sha {
		return nil, ErrStale
	}
	return &ref, nil
}

func (a *Implementation) acceptance(ctx context.Context, task domain.TaskWorkflow, state flow.RunState) (flow.Fact, error) {
	identity := flow.Identity(task.TaskID, task.Epoch, task.CompletedAt)
	if port := a.Plan.PresentationPort(); port != "" && state.Context["assign"] == true {
		source, key := a.Plan.PresentationEvidence(state)
		if source == "" || key == "" {
			return flow.Fact{}, ErrStale
		}
		err := a.Coordinator.Store.WorkflowRead(ctx, func(q *gen.Queries) error {
			ref, err := presentation(ctx, q, a.Run, task.Epoch, key, source)
			if err == nil {
				identity = flow.Identity(identity, port, source, key, ref)
			}
			return err
		})
		if err != nil {
			return flow.Fact{}, err
		}
	}
	proof := flow.Evidence("ao.planAccepted", flow.Check{State: flow.Ready, Reason: "accepted"}, identity, flow.Subject{Scope: "task", Version: task.Revision, Identity: flow.Identity(task.TaskID, task.Epoch)})
	proof.Value = flow.Ref{Kind: "Acceptance", ID: proof.Key()}
	return proof, nil
}

// The lifecycle already checked acceptance and confirmed shutdown. The
// Planning lane also needs the queue's existing settled-owned-work check.
func (h *Host) planning(ctx context.Context, a *Implementation, v View, task domain.TaskWorkflow, item domain.WorkQueueItem, binding *QueueBinding, blocked bool) error {
	if task.CompletedAt == nil {
		// A refused assignment waits for a new observation. No PR
		// observations arrive to wake a Planning run.
		if binding != nil || blocked && len(v.Commands) == 0 && len(v.State.Failures) == 0 {
			if err := h.Observe(ctx, a.Run, v.Version, Observation{Source: flow.Identity("planning", binding, v.Revision), RefreshQueue: binding}); err != nil {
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
	proof, err := a.acceptance(ctx, task, v.State)
	if err != nil {
		return err
	}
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
	ref, ok := c.Effect.Inputs["file"].(flow.Ref)
	if !ok || ref.Kind != "Artifact" || a.Plan.PresentationPort() == "" {
		return result(key, ErrStale)
	}
	if c.Reconcile {
		err = db.WorkflowRead(ctx, func(q *gen.Queries) error {
			_, err := presentation(ctx, q, c.Run, task.Epoch, key, ref.ID)
			return err
		})
		if err != nil {
			return Result{Unknown: true}
		}
		return result(key, nil)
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
	_, err = db.DeliverPlanningResult(ctx, c.Root, domain.PlanningDelivery{RequestID: key, ExpectedRevision: task.Revision, Summary: "Workflow output · " + a.Plan.PresentationPort(), References: []domain.PlanningReference{{Kind: "artifact", Reference: path, Version: versions[0].Version, Fingerprint: hash(data)}}})
	if err != nil {
		return result(key, err)
	}
	return result(key, nil)
}

// settleOpening releases the reserved first Chat position and finishes
// only the original, never-dispatched spawn. Both writes share the
// transaction that records the presentation or terminal outcome.
func settleOpening(ctx context.Context, q *gen.Queries, r gen.WorkflowRun, now int64, outcome, detail string) error {
	owner, err := q.WorkflowOwner(ctx, domain.SessionID(r.Root))
	if err != nil {
		return err
	}
	if owner.RunID != r.ID {
		return ErrStale
	}
	if owner.RequestID != "" {
		request, err := q.GetCoordinationWork(ctx, owner.RequestID)
		if err != nil {
			return err
		}
		if request.Operation != "spawn" || request.TargetSessionID != r.Root {
			return ErrStale
		}
		if request.Phase != "pending" || request.AcceptedAt.Valid || request.DispatchStartedAt.Valid {
			return nil
		}
		_, err = q.FinishCoordinationWork(ctx, gen.FinishCoordinationWorkParams{ID: request.ID, Outcome: outcome, ResultExcerpt: detail, CompletedAt: sql.NullTime{Time: time.UnixMilli(now).UTC(), Valid: true}})
		if err != nil {
			return err
		}
	}
	_, err = q.TakeWorkflowChatOpening(ctx, r.Root)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}
