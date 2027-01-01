package workflow

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func (o *Observation) add(facts ...flow.Fact) {
	for _, f := range facts {
		o.Facts = append(o.Facts, f)
		o.Subjects = append(o.Subjects, f.Subjects...)
	}
}

// Claims runs independently of the lead and the review idle gate. A cycle
// owns the opened signal, while changes to any head retire dependent work.
func (a *Implementation) Claims(ctx context.Context, prev flow.RunState, source string) (Observation, error) {
	o := Observation{Source: source, Hold: prev.Hold}
	prs, err := a.Coordinator.Store.ListPRsBySession(ctx, a.Run.Root)
	if err != nil {
		return o, err
	}
	cycle := flow.Revision(prev.Subjects, "cycle", a.Run.ID)
	present := map[string]bool{}
	for _, pr := range prs {
		if pr.URL == "" || pr.SessionID != a.Run.Root {
			return Observation{}, ErrStale
		}
		target := flow.Target{URL: pr.URL, HeadSHA: pr.HeadSHA, Terminal: pr.Merged || pr.Closed}
		if a.Plan.Observes("ao.prOpened") && !target.Terminal && pr.HeadSHA != "" && pr.BaseSHA != "" {
			o.add(flow.Opened(cycle, pr.URL, pr.HeadSHA, pr.BaseSHA))
		}
		head := target.Subject(prev.Subjects)
		present[head.Scope] = true
		o.Subjects = append(o.Subjects, head)
	}
	for _, scope := range slices.Sorted(maps.Keys(prev.Subjects)) {
		if strings.HasPrefix(scope, "pr/") && !present[scope] {
			o.Subjects = append(o.Subjects, flow.Revision(prev.Subjects, scope, "removed"))
		}
	}
	return o, nil
}

// CaptureSCM is for the durable receiver only. Commit independent inputs
// before returning a pending feedback error. The observer alone acknowledges
// its hashes. No timeout or absent review can synthesize a clear.
func (a *Implementation) CaptureSCM(ctx context.Context, source string, sample ports.SCMObservation) error {
	v, err := a.Coordinator.View(ctx, a.Run)
	if err != nil {
		return err
	}
	subs, facts, pending := a.Lifecycle.SCMFacts(ctx, a.Run.Root, sample, v.State.Subjects)
	if len(subs) == 0 {
		return pending
	}
	o := Observation{Source: source, Hold: v.State.Hold, Subjects: subs, Facts: facts}
	if a.Plan.Observes("ao.prOpened") && !sample.PR.Merged && !sample.PR.Closed && sample.PR.BaseSHA != "" && sample.PR.HeadSHA != "" {
		o.add(flow.Opened(flow.Revision(v.State.Subjects, "cycle", a.Run.ID), sample.PR.URL, sample.PR.HeadSHA, sample.PR.BaseSHA))
	}
	if err := a.Coordinator.Observe(ctx, a.Run, v.Version, o); err != nil {
		return err
	}
	return pending
}

// Use the same reaction ownership when proposing and admitting a notice.
// A workflow without the corresponding watch retains queue supervision.
func (a *Implementation) queueRuntime(subjects map[string]flow.Subject) workqueue.SessionRuntime {
	r := a.Merge.Runtime
	r.WorkflowConflicts = a.Plan.Observes("ao.stackConflict")
	if a.Plan.Observes("ao.ciFailure") {
		r.CIRetryDecision = func(ctx context.Context, facts domain.PRFacts) (string, error) {
			decision, evidence := lifecycle.CIRetryDecision(subjects, facts)
			if decision == "" {
				return "", nil
			}
			// The observer commits checks before the workflow checkpoint.
			// A rerun can leave both the head and aggregate CI unchanged.
			pr, found, err := a.Coordinator.Store.GetPR(ctx, facts.URL)
			if err != nil || !found || pr.SessionID != a.Run.Root || pr.HeadSHA != facts.HeadSHA || pr.CICheckEvidence != evidence ||
				!pr.AutoInjectCI || pr.Closed || pr.Merged || pr.Draft || pr.CI != domain.CIFailing {
				return "", err
			}
			return decision, nil
		}
	}
	return r
}

// Candidates projects review, delivery, supervision and closure from
// the specialist services. A failed reader
// returns its error alongside the independent observations that succeeded.
func (a *Implementation) Candidates(ctx context.Context, v View, source string) (Observation, error) {
	o := Observation{Source: source, Hold: v.State.Hold}
	db := a.Coordinator.Store
	task, found, err := db.GetTaskWorkflow(ctx, a.Run.Root)
	if err != nil {
		return o, err
	}
	if !found || task.Epoch != v.Epoch {
		return o, ErrStale
	}
	if o.Hold == "task_unavailable" {
		o.Hold = ""
	}
	if task.CompletedAt != nil && task.Operation == nil {
		f := flow.CompletionEvidence(task, flow.Check{})
		if f.Name == "ao.taskCompleted" {
			o.add(f)
			return o, nil
		}
	}
	if task.Lifecycle != domain.TaskOpen || task.Operation != nil {
		o.Hold = "task_unavailable"
		return o, nil
	}
	route, err := a.Plan.ImplementationRoute()
	if err != nil {
		return o, err
	}
	var failures []error
	if a.Auto != nil {
		snapshot, err := a.Auto.Collect(ctx, a.Run.Root)
		if err != nil {
			failures = append(failures, err)
		} else {
			o.add(snapshot.ReviewEvidence(v.State.Subjects, route == "ao.reviewTarget")...)
		}
	}
	if a.Merge != nil {
		policy, err := db.TaskAutoMerge(ctx, a.Run.Root)
		if err != nil {
			return o, err
		}
		item := domain.WorkQueueItem{LeadSessionID: a.Run.Root, Revision: policy.Revision, Settings: domain.WorkQueueSettings{AutoMerge: policy.Enabled}}
		if policy.Owner == "queue" {
			item, found, err = db.WorkQueueItemForSession(ctx, a.Run.Root)
			if err != nil || !found {
				return o, errors.Join(ErrStale, err)
			}
		} else {
			// Direct delivery enumerates the same project members as
			// TaskMergeService.permitted, including active task agents.
			root, found, err := db.GetSession(ctx, a.Run.Root)
			if err != nil || !found || root.TaskParentID != "" {
				return o, errors.Join(ErrStale, err)
			}
			item.ProjectID = root.ProjectID
		}
		runtime := a.queueRuntime(v.State.Subjects)
		if a.Lifecycle != nil {
			runtime.FeedbackReady = a.Lifecycle.RecordedFeedbackReady
		}
		delivery, err := runtime.Delivery(ctx, item)
		if err != nil {
			failures = append(failures, err)
		} else {
			facts := flow.DeliveryEvidence(v.State.Subjects, delivery)
			for i := range facts {
				if facts[i].Name == "ao.mergeEligible" && facts[i].Check.OK() {
					if err := a.guardMergeRetry(ctx, v.State, &facts[i]); err != nil {
						return o, err
					}
				}
			}
			o.add(facts...)
		}
		if err == nil && item.ID != "" && item.Phase == "running" && !delivery.Assignment.OK() && !pendingWork(v.State) && len(v.State.Failures) == 0 {
			progress, err := runtime.Progress(ctx, item)
			if err != nil {
				failures = append(failures, err)
			} else {
				o.add(workqueue.AttentionEvidence(item, progress))
			}
		}
	}
	eligible, err := db.WorkflowCompletionEligible(ctx, a.Run.Root)
	if err != nil {
		failures = append(failures, err)
	} else {
		check := flow.Check{State: flow.Blocked, Reason: "unsettled"}
		if eligible {
			check = flow.Check{State: flow.Ready, Reason: "prs_settled"}
		}
		o.add(flow.CompletionEvidence(task, check))
	}
	return o, errors.Join(failures...)
}

// Deliver re-derives the approved proof from current evidence and then lets
// the queue transaction recheck ownership and consume exactly one signal.
// The task can keep monitoring or have independently confirmed shutdown.
func (a *Implementation) Deliver(ctx context.Context, itemID, key string) error {
	db := a.Coordinator.Store
	item, found, err := db.GetWorkQueueItem(ctx, itemID)
	if err != nil {
		return err
	}
	if !found || item.LeadSessionID != a.Run.Root || item.CancelRequested || item.Phase != "running" || a.Merge == nil {
		return ErrStale
	}
	v, err := a.Coordinator.View(ctx, a.Run)
	if err != nil {
		return err
	}
	seq, err := db.LatestSeq(ctx)
	if err != nil {
		return err
	}
	var proof flow.Fact
	if a.Plan.Planning() {
		task, found, err := db.GetTaskWorkflow(ctx, a.Run.Root)
		if err != nil || !found || task.CompletionReason != "accepted" || task.CompletedAt == nil {
			return ErrStale
		}
		if ok, err := a.Merge.Runtime.Ready(ctx, item); err != nil || !ok {
			return errors.Join(err, ErrStale)
		}
		proof, err = a.acceptance(ctx, task, v.State)
		if err != nil {
			return err
		}
	} else {
		delivery, err := a.Merge.Runtime.Delivery(ctx, item)
		if err != nil {
			return err
		}
		if !delivery.Assignment.OK() {
			return ErrStale
		}
		proofs := flow.DeliveryEvidence(v.State.Subjects, delivery)
		proof = proofs[len(proofs)-1]
	}
	name, kind := a.Plan.GuardedSignal()
	for _, row := range v.Signals {
		if row.SignalKey != key || !row.Offered || row.Name != name {
			continue
		}
		var sig flow.Signal
		if err := decode(row.Evidence, &sig); err != nil {
			return err
		}
		ref, ok := sig.Value.(flow.Ref)
		if !ok || ref.Kind != kind || sig.Occurrence != proof.Key() || ref.ID != proof.Key() {
			return ErrStale
		}
		now := time.UnixMilli(a.Coordinator.now()).UTC()
		item.State, item.Phase, item.Outcome = "completed", "completed", "completed"
		item.CompletedAt, item.UpdatedAt, item.Error = &now, now, ""
		if item.Settings.WorkflowRef != "" {
			return db.DeliverLiveOffer(ctx, item, key, seq)
		}
		return db.DeliverWorkflowOffer(ctx, item, key)
	}
	return ErrStale
}
