package workflow

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/artifactversions"
	"github.com/aoagents/agent-orchestrator/backend/internal/autoreview"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/scm"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	core "github.com/aoagents/agent-orchestrator/backend/internal/review"
	reviews "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Sessions is implemented by session_manager.Manager. Provisioning happens
// outside this receiver. A workspace receipt cannot settle task.lead.
type Sessions interface {
	SendWorkflowBrief(context.Context, domain.SessionID, string, string) error
	ApplyTaskCommand(context.Context, taskworkflow.Request) (domain.TaskWorkflow, error)
	ResumeTaskOperation(context.Context, string) (domain.TaskWorkflow, error)
}

// Implementation is bound by the host to one admitted snapshot.
type Implementation struct {
	opening           string
	Versions          *artifactversions.Capturer
	AssignmentRequest string
	Coordinator       *Coordinator
	Run               Run
	Plan              flow.Plan
	Sessions          Sessions
	Auto              *autoreview.Collector
	Review            *reviews.Service
	Lifecycle         *lifecycle.Manager
	Merge             *workqueue.TaskMergeService
	Panel             *Panel
	// Mandatory host authority, including the policy revision and capabilities.
	Authorize     func(context.Context, Claim) error
	blockGuarded  bool
	reactionsOnly bool
	parkLead      bool
}

func (a *Implementation) Admit(c Claim) error {
	if a.Run != c.Run || a.Authorize == nil || c.Effect.Key == "" || a.blockGuarded && c.Effect.Guarded {
		return ErrStale
	}
	if a.reactionsOnly {
		switch c.Effect.Name {
		case "ao.sendCI", "ao.sendConflict":
			return nil
		}
		return ErrStale
	}
	agent := c.Effect.TaskAgent() && a.Plan.EffectRole(c.Effect).TaskAgent()
	if agent && (c.Effect.Occurrence == "" || a.Plan.Planning()) {
		return nil
	}
	if a.Plan.Planning() {
		if c.Effect.Name == "ao.present" || c.Effect.Name == "task.lead" && !a.parkLead {
			return nil
		}
		return ErrStale
	}
	route, err := a.Plan.ImplementationRoute()
	if err != nil {
		return err
	}
	if (route == "ao.reviewTarget") != (a.Panel != nil) {
		return ErrStale
	}
	switch c.Effect.Name {
	case "task.lead":
		if a.parkLead {
			return ErrStale
		}
		return nil
	case "ao.sendCI", "ao.sendConflict", "ao.sendFeedback", "ao.merge", "ao.notifySupervisor", "ao.requestCompletion":
		return nil
	case "ao.requestNativeReview":
		if a.Panel == nil {
			return nil
		}
	case "ao.reserveReview", "ao.submitReview":
		if a.Panel != nil {
			return nil
		}
	default:
		if agent {
			return nil
		}
	}
	return ErrStale
}

type admission struct {
	approved bool
	row      gen.WorkflowRun
	state    flow.RunState
	fact     flow.Fact
	item     domain.WorkQueueItem
}

// Recheck even after a successful claim. In particular, another observation
// can retire a head or introduce a blocking obligation during provider I/O.
func (a *Implementation) check(ctx context.Context, c Claim) (b admission, err error) {
	if err = a.Admit(c); err != nil {
		return
	}
	if err = a.Authorize(ctx, c); err != nil {
		return
	}
	e := c.Effect
	db := a.Coordinator.Store
	err = db.WorkflowWrite(ctx, c.Root, func(q *gen.Queries) error {
		r, err := current(ctx, q, c.Run)
		if err != nil {
			return err
		}
		if r.Policy != c.Policy || r.Epoch != c.Epoch || r.Snapshot != a.Plan.Digest() || e.Guarded && r.Blocked {
			return ErrStale
		}
		cmd, err := q.WorkflowCommand(ctx, e.Key)
		if err != nil {
			return err
		}
		if cmd.Generation != c.Generation || cmd.Superseded || cmd.RunID != c.ID || cmd.Status != "claimed" && !c.Reconcile {
			return ErrStale
		}
		s, err := checkpoint(r)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(s.Pending[e.Path], e) {
			return ErrStale
		}
		if err := allowed(ctx, q, r, s, e, a.Coordinator.now()); err != nil {
			return err
		}
		if candidate, ok := e.Inputs["plan"].(flow.Ref); ok && e.Name == "task.lead" {
			b.approved, err = approvedPlan(ctx, q, s, candidate)
			if err != nil {
				return err
			}
		}
		b.row, b.state, b.fact = r, s, s.Facts[e.Occurrence].Fact
		if e.Occurrence != "" && b.fact.Key() != e.Occurrence {
			return ErrStale
		}
		if e.Name == "ao.merge" && !c.Reconcile {
			prior, err := possibleMergeWrites(ctx, q, r.Root, e.Key)
			if err != nil {
				return err
			}
			target := originalTarget(e)
			if target.url == "" || prior[target] || target.url != b.fact.Check.PRURL || target.head != b.fact.Check.HeadSHA {
				return ErrStale
			}
		}
		if e.Guarded {
			open, err := q.OpenWorkflowCommands(ctx, c.ID)
			if err != nil {
				return err
			}
			if len(open) != 1 {
				return ErrStale
			}
		}
		for _, key := range e.Gates {
			row, err := q.WorkflowCommand(ctx, key)
			if err != nil {
				return err
			}
			gate, err := request(row)
			if err != nil {
				return err
			}
			decision := decisionReceipt(row, gate, s)
			if decision == nil || decision.Choice != "approve" || gate.Occurrence != e.Occurrence || gate.SourceEvidence != e.SourceEvidence || !reflect.DeepEqual(gate.Subjects, e.Subjects) {
				return ErrStale
			}
		}
		return nil
	})
	if err != nil {
		return
	}
	if b.row.Item != "" {
		var found bool
		b.item, found, err = db.GetWorkQueueItem(ctx, b.row.Item)
		delivered := b.item.State == "completed" && b.item.Outcome == "completed"
		if err == nil && (!found || b.item.CancelRequested || b.item.LeadSessionID != c.Root || !delivered && b.item.Revision != b.row.ItemRevision || b.item.PRCycle != b.row.Cycle || delivered && (e.Name == "task.lead" || e.Name == "ao.merge" || e.Name == "ao.notifySupervisor")) {
			err = ErrStale
		}
	} else {
		b.item = domain.WorkQueueItem{LeadSessionID: c.Root, Revision: c.Policy, Settings: domain.WorkQueueSettings{AutoMerge: true}}
	}
	return
}

// refused is only for failures known to precede the selected effect.
func refused(err error) Result {
	return Result{NotAccepted: true, Failure: err.Error()}
}

func result(key string, err error) Result {
	if err == nil {
		return Result{Value: flow.Ref{Kind: "Receipt", ID: key}}
	}
	if errors.Is(err, ErrStale) {
		return Result{Failure: err.Error()}
	}
	return Result{Unknown: true, Failure: err.Error()}
}

func (a *Implementation) Execute(ctx context.Context, c Claim) Result {
	if c.Reconcile {
		return Result{Unknown: true}
	}
	b, err := a.check(ctx, c)
	if err != nil {
		if c.Effect.Name == "ao.merge" {
			return mergeResult(c, workqueue.ErrMergeNotSubmitted)
		}
		if c.Effect.Name == "ao.submitReview" {
			return panelPreflightFailure(c, err)
		}
		return refused(err)
	}
	e := c.Effect
	// Only review-target readers participate in a reserved panel. Other
	// handlers retain the event and subject checks performed above.
	if e.TaskAgent() && b.fact.Name != "ao.reviewTarget" {
		return a.launchAgent(ctx, c, "")
	}
	switch e.Name {
	case "ao.present":
		return a.present(ctx, c)
	case "task.lead":
		return a.assign(ctx, c, b.item, b.approved)
	case "ao.requestNativeReview":
		if a.Auto == nil || a.Review == nil {
			return result(e.Key, ErrStale)
		}
		s, err := a.Auto.Collect(ctx, c.Root)
		if err != nil {
			return refused(err)
		}
		evidence := s.ReviewEvidence(b.state.Subjects, false)[0]
		if !s.Decision.ShouldTrigger() || evidence.Key() != e.Occurrence || evidence.Check.Evidence != e.SourceEvidence {
			return refused(ErrStale)
		}
		batch := core.AutoBatch{EffectKey: e.Key, PanelBatchID: e.SourceEvidence, Heads: map[string]string{}, ReconcileOnly: len(s.Decision.Targets) == 0}
		for _, t := range s.Decision.Targets {
			batch.Heads[t.URL] = t.SHA
		}
		out, err := a.Review.TriggerBatch(ctx, c.Root, s.Harness, batch)
		if err != nil && out.NotAccepted {
			return refused(err)
		}
		if err == nil && out.SkipReason != "" && !batch.ReconcileOnly {
			return Result{NotAccepted: true, Failure: out.SkipReason}
		}
		return result(e.Key, err)
	case "ao.sendCI", "ao.sendConflict", "ao.sendFeedback":
		if a.Lifecycle == nil {
			return result(e.Key, ErrStale)
		}
		db := a.Coordinator.Store
		pr, found, err := db.GetPR(ctx, b.fact.Check.PRURL)
		if err != nil {
			return refused(err)
		}
		if !found {
			return refused(ErrStale)
		}
		checks, err := db.ListChecks(ctx, pr.URL)
		if err != nil {
			return refused(err)
		}
		err = a.Lifecycle.SendReaction(ctx, c.Root, scm.RecordedObservation(pr, checks), b.fact)
		if errors.Is(err, lifecycle.ErrReactionDeferred) {
			return refused(err)
		}
		return result(e.Key, err)
	case "ao.merge":
		if a.Merge == nil {
			return result(e.Key, ErrStale)
		}
		err := a.Merge.MergeOne(ctx, b.item, b.row.Generation, b.fact.Check, func(ctx context.Context) error { _, err := a.check(ctx, c); return err })
		return mergeResult(c, err)
	case "ao.notifySupervisor":
		if b.item.ID == "" || a.Merge == nil {
			return result(e.Key, ErrStale)
		}
		err := a.queueRuntime(b.state.Subjects).NotifyBoundary(ctx, b.item, b.row.Generation, b.fact.Occurrence, e.Key)
		if errors.Is(err, workqueue.ErrNoticeNotScheduled) {
			return refused(err)
		}
		return result(e.Key, err)
	case "ao.requestCompletion":
		if a.Sessions == nil {
			return result(e.Key, ErrStale)
		}
		task, ok, err := a.Coordinator.Store.GetTaskWorkflow(ctx, c.Root)
		if err != nil {
			return refused(err)
		}
		if !ok || task.Epoch != c.Epoch || flow.CompletionEvidence(task, b.fact.Check).Key() != e.Occurrence {
			return result(e.Key, ErrStale)
		}
		_, err = a.Sessions.ApplyTaskCommand(ctx, taskworkflow.Request{TaskID: c.Root, RequestID: e.Key, ExpectedRevision: task.Revision, Command: domain.TaskComplete, Reason: "prs_settled"})
		if err != nil {
			return a.completionReceipt(ctx, c, err)
		}
		return result(e.Key, nil)
	default:
		return a.panel(ctx, c, b)
	}
}

// A sleeping Chat session wakes on input. Other exited runtimes need
// explicit resume before the direct opening can be admitted.
func openingAwaitsResume(rec domain.SessionRecord) bool {
	return rec.Activity.State == domain.ActivityExited && (rec.Mode != domain.SessionModeChat || rec.HibernatedAt == nil)
}

func (a *Implementation) assign(ctx context.Context, c Claim, item domain.WorkQueueItem, approved bool) Result {
	key := c.Effect.Key
	rec, found, err := a.Coordinator.Store.GetSession(ctx, c.Root)
	if err != nil || !found || rec.Kind != domain.KindWorker || rec.IsTerminated || rec.ExecutionBlocked() || rec.ProvisionState.IsProvisioning() || rec.ProvisionState == domain.SessionProvisionFailed || rec.TaskParentID != "" {
		return result(key, ErrStale)
	}
	extra := ""
	if c.Effect.Prompt != "" && c.Effect.Prompt != "Carry out the brief within the saved task instructions and authorised scope." {
		extra = "\n\nWorkflow instructions\n" + c.Effect.Prompt
	}
	if plan, ok := c.Effect.Inputs["plan"].(flow.Ref); ok {
		data, err := a.Coordinator.Artifact(ctx, c.Run, plan.ID)
		if err != nil {
			return result(key, err)
		}
		label := "Provided plan "
		if approved {
			label = "Approved plan "
		}
		extra += "\n\n" + label + plan.ID + "\n" + string(data)
	}
	if item.ID != "" {
		if a.Merge == nil || a.Merge.Runtime.Coordination == nil {
			return result(key, ErrStale)
		}
		if err := a.Merge.Runtime.Coordination.AssignWithInputs(ctx, domain.WorkQueueLeadRequestID(item.ID), item.OrchestratorID, c.Root, extra); err != nil {
			return result(key, err)
		}
		return a.inspectAssignment(ctx, c, item.ID)
	}
	if a.AssignmentRequest != "" {
		if err := a.Merge.Runtime.Coordination.AssignWithInputs(ctx, a.AssignmentRequest, "", c.Root, extra); err != nil && !errors.Is(err, domain.ErrCoordinationRequestConflict) {
			return result(key, err)
		}
		return a.inspectAssignment(ctx, c, "")
	}
	// Recheck after claim in case the runtime stopped during admission.
	if openingAwaitsResume(rec) {
		return refused(sessionmanager.ErrAgentExited)
	}
	brief, _ := c.Effect.Inputs["brief"].(string)
	// Only the direct lead receives the rendered opening, including workspace
	// paths. A caller may have bound different text to a nested lead.
	if a.opening != "" && a.opening != brief {
		_, paths, err := a.Coordinator.Store.WorkflowInputs(ctx, c.Root)
		if err != nil {
			return result(key, err)
		}
		if sessionmanager.WorkflowPrompt(a.opening, paths) == brief {
			brief = a.opening
		}
	}
	if a.Sessions == nil || strings.TrimSpace(brief) == "" {
		return result(key, ErrStale)
	}
	// The normal composer has already staged the selected files in this checkout.
	brief += extra
	err = a.Sessions.SendWorkflowBrief(ctx, c.Root, brief, key)
	if errors.Is(err, ports.ErrWorkflowOpeningDeferred) || errors.Is(err, sessionmanager.ErrComposerBusy) || errors.Is(err, sessionmanager.ErrAwaitingDecision) {
		return refused(err)
	}
	return result(key, err)
}

// A hold can interrupt the initial request before the first host tick,
// or between reservation and dispatch. Neither permits replay on resume.
func heldBeforeDispatch(item domain.WorkQueueItem, w domain.CoordinationWork) bool {
	return item.RootHoldOperationID != "" && w.ID == domain.WorkQueueLeadRequestID(item.ID) && w.Operation == "spawn" && w.TargetSessionID == item.LeadSessionID && w.Phase == "finished" && w.Outcome == "interrupted" && w.DispatchStartedAt == nil && w.AcceptedAt == nil
}

func (a *Implementation) inspectAssignment(ctx context.Context, c Claim, item string) Result {
	db, key := a.Coordinator.Store, c.Effect.Key
	request := a.AssignmentRequest
	if item != "" {
		request = domain.WorkQueueLeadRequestID(item)
	}
	if request != "" {
		if c.Reconcile && a.Merge != nil && a.Merge.Runtime.Coordination != nil {
			if err := a.Merge.Runtime.Coordination.ReconcileBound(ctx, request, c.Root); err != nil {
				return Result{Unknown: true}
			}
		}
		w, ok, err := db.GetCoordinationWork(ctx, request)
		if err == nil && ok && w.Operation == "spawn" && w.TargetSessionID == c.Root {
			if w.AcceptedAt != nil {
				return result(w.ID, nil)
			}
			if w.Phase == "finished" && w.Outcome == "interrupted" && w.DispatchStartedAt != nil && w.TargetMode == domain.SessionModeChat {
				// Chat can commit the provider receipt before coordination
				// acknowledges it. Leave the interrupted request unchanged.
				if accepted, err := db.WorkflowChatInputAccepted(ctx, c.Root, w.ID); err != nil {
					return Result{Unknown: true}
				} else if accepted {
					return result(w.ID, nil)
				}
				// Only the original unconsumed reservation can prove withdrawal.
				out := result("interrupted/"+w.ID, nil)
				out.confirm = func(ctx context.Context, q *gen.Queries) (bool, error) {
					n, err := q.WithdrawInterruptedWorkflowOpening(ctx, gen.WithdrawInterruptedWorkflowOpeningParams{
						Root: string(c.Root), Epoch: c.Epoch, RequestID: w.ID,
					})
					return n == 1, err
				}
				return out
			}
			if c.Reconcile && w.Phase == "dispatching" && w.TargetMode == domain.SessionModeChat {
				// An expired claim alone says nothing about acceptance. The
				// original reservation must still exist in the writer transaction.
				out := refused(ports.ErrWorkflowOpeningDeferred)
				out.confirm = func(ctx context.Context, q *gen.Queries) (bool, error) {
					n, err := q.RequeueWorkflowChatOpening(ctx, gen.RequeueWorkflowChatOpeningParams{
						Root: string(c.Root), RequestID: request, EffectKey: key, Generation: c.Generation, Now: time.UnixMilli(a.Coordinator.now()).UTC(),
					})
					return n == 1, err
				}
				return out
			}
			if item != "" && w.Outcome == "interrupted" {
				saved, found, err := db.GetWorkQueueItem(ctx, item)
				if err == nil && found && heldBeforeDispatch(saved, w) {
					return result(saved.RootHoldOperationID, nil)
				}
			}
			// A terminal outcome before dispatch can settle the assignment
			// while the child continues monitoring later work.
			if w.Phase == "finished" && w.DispatchStartedAt == nil {
				switch w.Outcome {
				case "cancelled":
					if item != "" {
						return Result{Failure: "lead assignment cancelled before dispatch"}
					}
					return result("cancelled/"+w.ID, nil)
				case "interrupted":
					if item == "" {
						return result("interrupted/"+w.ID, nil)
					}
				case "failed":
					return result("failed/"+w.ID, nil)
				}
			}
			// A pending request never entered dispatch or was explicitly deferred.
			if w.Phase == "pending" {
				return Result{NotAccepted: true, Failure: "lead assignment deferred"}
			}
		}
	} else if pending, err := db.WorkflowOpeningUnadmitted(ctx, c.Root, c.Epoch); err == nil && pending {
		// Inspect by claim epoch even if restore changed the current runtime.
		// The coordinator records retired receipts without scheduling a retry.
		return refused(ports.ErrWorkflowOpeningDeferred)
	} else if rec, ok, err := db.GetSession(ctx, c.Root); err == nil && ok {
		if domain.NormalizeSessionMode(rec.Mode) == domain.SessionModeChat {
			if conv, err := db.ConversationForSession(ctx, c.Root); err == nil {
				if _, ok, err := db.ConversationMessageByClientID(ctx, conv.ID, key); ok && err == nil {
					return result(key, nil)
				}
			}
		} else if ok, err := db.SemanticDeliveryAccepted(ctx, c.Root, rec.Metadata.RuntimeLaunchID, key); ok && err == nil {
			return result(key, nil)
		}
	}
	return Result{Unknown: true}
}

func (a *Implementation) Inspect(ctx context.Context, c Claim) Result {
	if c.Run != a.Run || !c.Reconcile {
		return Result{Unknown: true}
	}
	// Receipt recovery is read-only, including behind stop and spend fences.
	if c.Effect.TaskAgent() {
		if _, err := a.inspectionRun(ctx, c); err != nil {
			return Result{Unknown: true}
		}
		return a.agentResult(ctx, c.Effect, "")
	}
	switch c.Effect.Name {
	case "ao.reserveReview":
		if receipt, finished := a.inspectReservation(ctx, c); finished {
			return receipt
		}
	case "ao.submitReview":
		if receipt, finished := a.inspectFinishedPublication(ctx, c); finished {
			return receipt
		}
	case "task.lead", "ao.merge", "ao.requestNativeReview", "ao.notifySupervisor", "ao.sendCI", "ao.sendConflict", "ao.sendFeedback":
		run, err := a.inspectionRun(ctx, c)
		if err != nil {
			return Result{Unknown: true}
		}
		// Only inspect the original immutable command and target. Queue
		// recovery can change admission without changing a prior acceptance.
		switch c.Effect.Name {
		case "task.lead":
			return a.inspectAssignment(ctx, c, run.Item)
		case "ao.notifySupervisor":
			return a.inspectSupervisor(ctx, c, run.Item)
		case "ao.sendCI", "ao.sendConflict", "ao.sendFeedback":
			if a.Lifecycle != nil && a.Lifecycle.ReactionCommandAccepted(ctx, c.Root, c.Effect) {
				return result(c.Effect.Key, nil)
			}
			return Result{Unknown: true}
		default:
			return a.inspectTargets(ctx, c)
		}
	}
	if c.Effect.Final {
		return a.completionReceipt(ctx, c, nil)
	}
	b, err := a.check(ctx, c)
	if err != nil {
		return Result{Unknown: true}
	}
	if c.Effect.Name == "ao.present" {
		return a.present(ctx, c)
	}
	switch c.Effect.Name {
	case "ao.submitReview", "ao.reserveReview":
		return a.panel(ctx, c, b)
	}
	return Result{Unknown: true}
}

// A lifecycle error can mean a refusal, a retained operation, or a
// confirmed failure after stopping members. Only inspection may resume.
func (a *Implementation) completionReceipt(ctx context.Context, c Claim, attemptErr error) Result {
	key := c.Effect.Key
	op, found, err := a.Coordinator.Store.GetTaskOperationByRequest(ctx, key)
	if err != nil {
		return Result{Unknown: true, Failure: err.Error()}
	}
	if !found {
		if errors.Is(attemptErr, sessionmanager.ErrTaskNotSafelyCompleted) ||
			errors.Is(attemptErr, domain.ErrTaskUnsettled) || errors.Is(attemptErr, domain.ErrTaskDeliveryUnaccepted) ||
			errors.Is(attemptErr, domain.ErrTaskChanged) || errors.Is(attemptErr, domain.ErrTaskOperationActive) {
			return refused(attemptErr)
		}
		return Result{Unknown: true}
	}
	if op.TaskID != c.Root || op.RequestID != key || op.Epoch != c.Epoch || op.Command != domain.TaskComplete || op.Reason != "prs_settled" {
		return Result{Unknown: true}
	}
	if op.Phase == domain.TaskOperationSucceeded {
		return result(key, nil)
	}
	if op.Phase.Terminal() {
		message := op.Error
		if message == "" {
			message = "task completion " + string(op.Phase)
		}
		// A confirmed stale closure released lifecycle ownership. Keep the
		// failure receipt but allow fresh settlement evidence to try again.
		return Result{Failure: message, NotAccepted: op.Phase == domain.TaskOperationFailed && op.Error == domain.ErrTaskUnsettled.Error()}
	}
	if c.Reconcile && attemptErr == nil && a.Sessions != nil {
		_, err = a.Sessions.ResumeTaskOperation(ctx, op.ID)
		if err != nil {
			return a.completionReceipt(ctx, c, err)
		}
		return result(key, nil)
	}
	return Result{Unknown: true}
}

// Verify the immutable request even after dispatch authority has ended.
// Inspection can confirm an existing receipt but cannot schedule new work.
func (a *Implementation) inspectionRun(ctx context.Context, c Claim) (gen.WorkflowRun, error) {
	var run gen.WorkflowRun
	err := a.Coordinator.Store.WorkflowWrite(ctx, c.Root, func(q *gen.Queries) error {
		var err error
		run, err = q.GetWorkflowRun(ctx, c.ID)
		if err != nil {
			return err
		}
		cmd, err := q.WorkflowCommand(ctx, c.Effect.Key)
		if err != nil {
			return err
		}
		if run.Root != string(c.Root) || run.Snapshot != a.Plan.Digest() || cmd.RunID != c.ID || cmd.Generation != c.Generation || cmd.Status != "checking" && cmd.Status != "inspection" {
			return ErrStale
		}
		e, err := request(cmd)
		if err != nil || !reflect.DeepEqual(e, c.Effect) {
			return ErrStale
		}
		return nil
	})
	return run, err
}

func (a *Implementation) inspectSupervisor(ctx context.Context, c Claim, itemID string) Result {
	db := a.Coordinator.Store
	item, found, err := db.GetWorkQueueItem(ctx, itemID)
	if err != nil || !found || item.ID != itemID || item.LeadSessionID != c.Root || item.OrchestratorID == "" {
		return Result{Unknown: true}
	}
	// Match the original item revision and recipient even if the queue has
	// advanced while the notification was in flight.
	boundary := c.Effect.SourceEvidence
	for _, sub := range c.Effect.Subjects {
		if sub.Scope != "item" || sub.Identity != itemID {
			continue
		}
		if blocked, err := db.WorkflowQueueBlocked(ctx, c.Effect.Key, itemID, sub.Version); err == nil && blocked {
			return result(c.Effect.Key, nil)
		}
		item.Revision = sub.Version
		runtime := workqueue.SessionRuntime{Store: db}
		recipient := runtime.AttentionRecipient(ctx, item, boundary)
		f := workqueue.AttentionEvidence(item, workqueue.Progress{Boundary: boundary, Supervisor: recipient})
		if recipient != "" && f.Key() == c.Effect.Occurrence {
			return result(c.Effect.Key, nil)
		}
	}
	return Result{Unknown: true}
}

func (a *Implementation) inspectTargets(ctx context.Context, c Claim) Result {
	db := a.Coordinator.Store
	heads := map[string]string{}
	for _, sub := range c.Effect.Subjects {
		if target, ok := strings.CutPrefix(sub.Scope, "pr/"); ok {
			if heads[target] != "" || target == "" || sub.Identity == "" {
				return Result{Unknown: true}
			}
			heads[target] = sub.Identity
		}
	}
	if c.Effect.Name == "ao.requestNativeReview" {
		if batch := c.Effect.SourceEvidence; batch != "" && len(heads) == 0 {
			runs, err := db.ListReviewRunsByBatch(ctx, c.Root, batch)
			if err == nil && slices.ContainsFunc(runs, func(r domain.ReviewRun) bool {
				return r.SessionID == c.Root && r.BatchID == batch && core.PanelSynthesisRecorded(r)
			}) {
				return result(c.Effect.Key, nil)
			}
			return Result{Unknown: true}
		}
		batch := core.WorkflowBatchID(c.Effect.Key)
		runs, err := db.ListReviewRunsByBatch(ctx, c.Root, batch)
		if err == nil && nativeBatchAccepted(runs, c.Root, batch, heads) {
			return result(c.Effect.Key, nil)
		}
		return Result{Unknown: true}
	}
	if len(heads) == 1 {
		for url, sha := range heads {
			pr, found, err := db.GetPR(ctx, url)
			if err == nil && found && pr.SessionID == c.Root && pr.URL == url && pr.Merged && pr.HeadSHA == sha {
				r := result(c.Effect.Key, nil)
				r.confirm = func(ctx context.Context, q *gen.Queries) (bool, error) {
					current, err := q.GetPR(ctx, url)
					if errors.Is(err, sql.ErrNoRows) {
						return false, nil
					}
					return current.URL == url && current.SessionID == c.Root && current.HeadSha == sha && (current.IsMerged != 0 || current.PRState == domain.PRStateMerged), err
				}
				return r
			}
		}
	}
	return Result{Unknown: true}
}

// Acceptance belongs to the primary runs. Supporting readers have their
// own batches. No partial insert, unrelated pass or verdict proves launch.
func nativeBatchAccepted(runs []domain.ReviewRun, root domain.SessionID, batch string, heads map[string]string) bool {
	if len(heads) == 0 || len(runs) != len(heads) {
		return false
	}
	got := make(map[string]string, len(runs))
	for _, run := range runs {
		if run.SessionID != root || run.BatchID != batch || run.ParentRunID != "" || run.TriggerSource != domain.ReviewTriggerAuto {
			return false
		}
		got[run.PRURL] = run.TargetSHA
	}
	return maps.Equal(got, heads)
}
