package workflow

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/github"
	"github.com/aoagents/agent-orchestrator/backend/internal/artifactversions"
	"github.com/aoagents/agent-orchestrator/backend/internal/autoreview"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/scm"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reviews "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/google/uuid"
)

// Host only visits explicitly admitted owners. It never installs a receiver
// on simulation runs. A late wake always resolves the current epoch and cycle.
type Host struct {
	// The live host joins outstanding reads on shutdown. Single-step
	// callers without a scheduler wait for the current slice instead.
	scheduleReader func(func() error)

	GitHub   *github.Provider
	Versions *artifactversions.Capturer
	*Coordinator
	Sessions       Sessions
	DrainChatQueue func(context.Context, domain.SessionID) error
	Auto           *autoreview.Collector
	Review         *reviews.Service
	Lifecycle      *lifecycle.Manager
	Merge          *workqueue.TaskMergeService
}

func (h *Host) Start(ctx context.Context, log *slog.Logger) <-chan struct{} {
	done := make(chan struct{})
	h.Lifecycle.SetWorkflowObserver(h.capture)
	go func() {
		defer close(done)
		defer h.Lifecycle.SetWorkflowObserver(nil)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		var workers sync.WaitGroup
		defer workers.Wait()
		live := *h
		readers := make(chan struct{}, 32)
		live.scheduleReader = func(work func() error) {
			readers <- struct{}{}
			workers.Go(func() {
				defer func() { <-readers }()
				if err := work(); err != nil && !errors.Is(err, ErrStale) && ctx.Err() == nil {
					log.WarnContext(ctx, "workflow reader", "error", err)
				}
			})
		}
		var busy sync.Map
		slots := make(chan struct{}, 8)
		for ctx.Err() == nil {
			if err := h.Store.ReconcileImplementationOwners(ctx, false); err != nil && ctx.Err() == nil {
				log.WarnContext(ctx, "reconcile Implementation ownership", "error", err)
			}
			owners, err := h.Store.LiveWorkflows(ctx)
			if err != nil {
				log.WarnContext(ctx, "read workflow owners", "error", err)
			}
			for _, o := range owners {
				if _, loaded := busy.LoadOrStore(o.Root, true); loaded {
					continue
				}
				select {
				case slots <- struct{}{}:
				case <-ctx.Done():
					return
				}
				workers.Go(func() {
					defer func() { busy.Delete(o.Root); <-slots }()
					if err := live.advance(ctx, o); err != nil && !errors.Is(err, ErrStale) && ctx.Err() == nil {
						log.WarnContext(ctx, "advance workflow", "root", o.Root, "error", err)
					}
				})
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return done
}

func (h *Host) receiver(ctx context.Context, o gen.WorkflowOwner) (*Implementation, error) {
	if o.ObsoleteAgents || o.Executor != "engine" || !o.Provisioned || o.WorkflowRef == "" {
		return nil, ErrStale
	}
	raw, err := h.Store.WorkflowGraph(ctx, o.Snapshot)
	if err != nil {
		return nil, err
	}
	p, err := h.inspectionPlans.LoadPinned(raw, o.Snapshot, o.WorkflowRef)
	a := &Implementation{opening: o.Brief, Versions: h.Versions, AssignmentRequest: o.RequestID, Coordinator: h.Coordinator, Run: Run{Root: domain.SessionID(o.Root), ID: o.RunID}, Plan: p, Sessions: h.Sessions, Auto: h.Auto, Review: h.Review, Lifecycle: h.Lifecycle, Merge: h.Merge}
	problem := ""
	automatic := true
	if err != nil {
		problem = "Unsupported or damaged workflow snapshot"
	} else {
		if route, _ := p.ImplementationRoute(); route == "ao.reviewTarget" {
			rec, found, lookup := h.Store.GetSession(ctx, a.Run.Root)
			if lookup != nil || !found {
				return nil, errors.Join(ErrStale, lookup)
			}
			automatic = rec.AutoReviewEnabled
			if automatic {
				err = h.bindReview(ctx, a)
				if err == nil && o.RunID == "" {
					var current domain.WorkflowPublisher
					current, err = h.GitHub.WorkflowPublisher(ctx)
					if err == nil {
						err = p.Publisher().Check(current)
					}
				}
				if err == nil {
					err = h.Store.CheckPanel(ctx, rec.ProjectID, p, a.Panel.Roster.Reviewers)
				}
			} else {
				// The pinned account can still prove a past POST. Leave
				// dispatch and publication unbound while Auto Review is off.
				a.Panel = &Panel{}
				if h.GitHub != nil && p.Publisher().Approved() {
					a.Panel.Lookup = publicationTarget{h.GitHub, p.Publisher(), a}.Lookup
				}
			}
		}
		if err == nil {
			err = h.Store.CheckWorkflowAgents(ctx, p, automatic)
		}
		if err != nil {
			problem = err.Error()
			// Preserve independent reactions on a running Implementation
			// when a reviewer or task agent becomes unavailable. Never fall
			// back to native review or release the lane in this state.
			if _, routeErr := p.ImplementationRoute(); routeErr == nil && o.RunID != "" {
				a.reactionsOnly = true
				err = nil
			}
		}
	}
	if problem != o.Problem {
		if update := h.Store.WorkflowWrite(ctx, domain.SessionID(o.Root), func(q *gen.Queries) error {
			return q.WorkflowProblem(ctx, gen.WorkflowProblemParams{Root: o.Root, RunID: o.RunID, Problem: problem})
		}); update != nil {
			return nil, update
		}
	}
	if err != nil {
		return nil, err
	}
	a.Authorize = func(ctx context.Context, c Claim) error {
		current, err := h.Store.WorkflowOwner(ctx, c.Root)
		if err != nil {
			return err
		}
		if current.Executor != "engine" || current.RunID != c.ID || current.Snapshot != p.Digest() || current.Item != o.Item {
			return ErrStale
		}
		if a.Panel != nil && automatic && !c.Reconcile && !a.reactionsOnly {
			roster, err := h.Review.TaskReviewerSettings(ctx, c.Root)
			if err != nil {
				return err
			}
			if c.Effect.Name == "ao.submitReview" {
				rec, ok, err := h.Store.GetSession(ctx, c.Root)
				if err != nil || !ok || !rec.AutoReviewEnabled {
					return errors.Join(ErrStale, err)
				}
				if err = h.Store.CheckPanel(ctx, rec.ProjectID, p, roster.Reviewers); err != nil {
					return err
				}
			} else if err = p.CheckReviewers(roster.Reviewers); err != nil {
				return err
			}
		}
		if held, err := h.Store.WorkflowLeadHeld(ctx, c.Root); err != nil || held {
			return errors.Join(ErrStale, err)
		}
		if o.Item != "" {
			item, found, err := h.Store.GetWorkQueueItem(ctx, o.Item)
			if err != nil || !found || item.LeadSessionID != c.Root {
				return errors.Join(ErrStale, err)
			}
			if ok, err := h.canMonitor(ctx, item); err != nil || !ok {
				return errors.Join(ErrStale, err)
			}
			if item.State == "completed" && item.Settings.AutoMerge {
				q, found, err := h.Store.GetWorkQueue(ctx, item.ProjectID)
				if err != nil || !found || !q.Running {
					return errors.Join(ErrStale, err)
				}
			}
			if held, err := h.Store.QueueBudgetBlocked(ctx, o.Item); err != nil || held {
				return errors.Join(ErrStale, err)
			}
		} else if c.Effect.Name == "ao.merge" {
			policy, err := h.Store.TaskAutoMerge(ctx, c.Root)
			if err != nil || !flow.Consent(c.Policy, policy).OK() {
				return errors.Join(ErrStale, err)
			}
		}
		return nil
	}
	return a, nil
}

// Manual release leaves monitoring on the original root. For Auto Merge a
// new open PR must first reacquire capacity and start a different cycle.
func (h *Host) canMonitor(ctx context.Context, item domain.WorkQueueItem) (bool, error) {
	if item.State == "completed" && item.Settings.AutoMerge {
		prs, err := h.Store.ListPRsBySession(ctx, item.LeadSessionID)
		if err != nil {
			return false, err
		}
		for _, pr := range prs {
			if !pr.Closed && !pr.Merged {
				return false, nil
			}
		}
	}
	if item.State != "completed" || item.Settings.AutoMerge {
		if _, paused, err := h.Store.GetWorkQueuePause(ctx, item.ID); err != nil || paused {
			return false, err
		}
	}
	return true, nil
}

func (h *Host) interrupted(ctx context.Context, id domain.SessionID) (bool, error) {
	stopped, err := h.Store.ListInterruptedSessions(ctx, []domain.SessionID{id})
	return stopped[id], err
}

func (h *Host) capture(ctx context.Context, id domain.SessionID, sample ports.SCMObservation) error {
	o, err := h.Store.WorkflowOwner(ctx, id)
	if err != nil {
		return err
	}
	if o.RunID == "" {
		return ErrStale
	}
	r, err := h.Store.WorkflowRun(ctx, o.RunID)
	if err != nil || !r.Active {
		return err
	}
	if o.Item != "" {
		item, found, err := h.Store.GetWorkQueueItem(ctx, o.Item)
		if err != nil || !found || r.Cycle != item.PRCycle {
			return errors.Join(ErrStale, err)
		}
		if item.State == "completed" && item.Settings.AutoMerge && !sample.PR.Closed && !sample.PR.Merged {
			return ErrStale
		}
	}
	a, err := h.receiver(ctx, o)
	if err != nil {
		return err
	}
	if !sample.PR.Merged && !sample.PR.Closed {
		_, _ = h.Lifecycle.ReviewFeedbackReady(ctx, id, sample.PR.URL)
	}
	if err := h.tick(ctx, a.Run); err != nil {
		return err
	}
	return a.CaptureSCM(ctx, uuid.NewString(), sample)
}

func pendingWork(s flow.RunState) bool {
	for _, e := range s.Pending {
		if e.Name != "ao.notifySupervisor" {
			return true
		}
	}
	return false
}

// Emissions can yield a reducer slice before a guarded action or offer is
// eligible. Finish bounded pure transitions before reading fresh evidence.
func (h *Host) settledView(ctx context.Context, id Run) (View, error) {
	for range 8 {
		r, err := h.Store.WorkflowRun(ctx, id.ID)
		if err != nil {
			return View{}, err
		}
		if !r.Continuation {
			return h.View(ctx, id)
		}
		if err = h.tick(ctx, id); err != nil {
			return View{}, err
		}
	}
	return View{}, ErrStale
}

func (h *Host) drainOpening(ctx context.Context, id domain.SessionID) (bool, error) {
	drain, err := h.Store.WorkflowChatDrainPending(ctx, id)
	if err != nil || !drain {
		return false, err
	}
	if stopped, err := h.interrupted(ctx, id); err != nil || stopped {
		return true, err
	}
	return true, h.DrainChatQueue(ctx, id)
}

func (h *Host) advance(ctx context.Context, o gen.WorkflowOwner) error {
	if !h.Merge.DispatchGate.Enter() {
		return nil
	}
	defer h.Merge.DispatchGate.Leave()
	if o.ObsoleteAgents {
		// The migration withdrew proven-unsent direct openings. Only
		// drain held human messages, never instantiate a receiver.
		if o.RequestID != "" || o.Item != "" || h.DrainChatQueue == nil {
			return nil
		}
		id := domain.SessionID(o.Root)
		rec, found, err := h.Store.GetSession(ctx, id)
		if err != nil || !found || rec.ExecutionBlocked() || rec.IsTerminated || rec.Mode != domain.SessionModeChat || rec.Activity.State != domain.ActivityIdle || rec.HibernatedAt != nil || rec.ProvisionState.IsProvisioning() || rec.ProvisionState == domain.SessionProvisionFailed {
			return err
		}
		task, found, err := h.Store.WorkflowHostTask(ctx, id, false)
		if err != nil || !found || task.WorkflowRun != o.RunID || task.Operation != nil || task.CompletedAt != nil || task.Lifecycle != domain.TaskOpen {
			return err
		}
		_, err = h.drainOpening(ctx, id)
		return err
	}
	a, err := h.receiver(ctx, o)
	if err != nil {
		return err
	}
	id := a.Run.Root
	rec, found, err := h.Store.GetSession(ctx, id)
	if err != nil || !found || rec.WorkflowRef != o.WorkflowRef || rec.TaskParentID != "" || rec.Kind != domain.KindWorker || rec.ProvisionState.IsProvisioning() || rec.ProvisionState == domain.SessionProvisionFailed {
		return err
	}
	// Leave the direct opening pending while observation and receipt
	// inspection continue on a stopped task.
	if a.Panel != nil {
		if err := a.retireObsolete(ctx); err != nil {
			return err
		}
	}
	a.parkLead = o.RequestID == "" && openingAwaitsResume(rec)
	task, found, err := h.Store.WorkflowHostTask(ctx, id, a.Plan.Planning())
	if err != nil || !found || task.WorkflowRun != o.RunID {
		return err
	}
	// Epoch changes revoke dispatch immediately. An older receiver may
	// still owe a receipt, even after restore cleared the owner's run ID.
	if task.Epoch > 1 {
		prior, err := h.Store.PriorWorkflowReceipt(ctx, id)
		if err != nil {
			return err
		}
		if prior != "" {
			a.Run.ID = prior
			v, err := h.View(ctx, a.Run)
			if err != nil {
				return err
			}
			_, err = h.inspectReceipt(ctx, a, v)
			return err
		}
	}
	var r gen.WorkflowRun
	if o.RunID != "" {
		r, err = h.Store.WorkflowRun(ctx, o.RunID)
		if err != nil {
			return err
		}
		if r.Executor != "engine" || r.Item != o.Item || r.Epoch != task.Epoch {
			return ErrStale
		}
		if err = h.tick(ctx, a.Run); err != nil {
			return err
		}
	}
	var item domain.WorkQueueItem
	var generation int64
	policy := int64(1)
	if o.Item != "" {
		item, found, err = h.Store.GetWorkQueueItem(ctx, o.Item)
		if err != nil || !found || item.LeadSessionID != id || item.Settings.WorkflowSnapshot != o.Snapshot {
			return err
		}
		if item.CancelRequested || item.Outcome == "cancelled" {
			return h.stop(ctx, a, r, "cancelled")
		}
		if item.State != "completed" || item.Settings.AutoMerge {
			q, ok, err := h.Store.GetWorkQueue(ctx, item.ProjectID)
			if err != nil || !ok || !q.Running {
				return err
			}
			generation = q.Generation
			if item.Phase != "running" && item.State != "completed" {
				return nil
			}
		}
		if ok, err := h.canMonitor(ctx, item); err != nil || !ok {
			return err
		}
	} else {
		consent, err := h.Store.TaskAutoMerge(ctx, id)
		if err != nil {
			return err
		}
		policy = max(1, consent.Revision)
	}
	if task.Lifecycle == domain.TaskArchived && task.CompletedAt == nil {
		return h.stop(ctx, a, r, "archived")
	}
	if task.Lifecycle == domain.TaskOnHold || rec.TaskCostLimitReached || rec.TaskAgentLocked || rec.TaskAgentStopPending {
		return nil
	}
	if paused, err := h.Store.CooperativePauseActive(ctx, id); err != nil || paused {
		return err
	}
	if o.RunID == "" || r.Cycle != item.PRCycle {
		monitorOnly := item.State == "completed" && item.Outcome == "completed" && !item.Settings.AutoMerge
		if task.Lifecycle != domain.TaskOpen || task.Operation != nil || o.Item != "" && item.Phase != "running" && !monitorOnly {
			return nil
		}
		a.Run.ID = uuid.NewString()
		files, paths, err := h.Store.WorkflowInputs(ctx, id)
		if err != nil {
			return err
		}
		assign := !monitorOnly && o.Assign && item.PRCycle == 0 && o.RunID == ""
		if assign && item.RootHoldOperationID != "" {
			w, found, err := h.Store.GetCoordinationWork(ctx, domain.WorkQueueLeadRequestID(item.ID))
			if err != nil || !found {
				return errors.Join(ErrStale, err)
			}
			if heldBeforeDispatch(item, w) {
				assign = false
			}
		}
		brief := sessionmanager.WorkflowPrompt(o.Brief, paths)
		if o.Item != "" {
			brief = item.Prompt
		}
		if assign {
			if err := a.Plan.CheckAssignment(brief, len(files)); err != nil {
				return err
			}
		}
		baseline, err := a.Claims(ctx, flow.RunState{}, "baseline")
		if err != nil {
			return err
		}
		launch := Launch{Live: true, Previous: o.RunID, Run: a.Run, Epoch: task.Epoch, Policy: policy, Plan: a.Plan, Checkout: rec.Metadata.WorkspacePath, Item: o.Item, Cycle: item.PRCycle, Generation: generation, ItemRevision: item.Revision, Baseline: baseline,
			Inputs: a.Plan.TaskInputs(brief, files), Context: flow.Record{"assign": assign}}
		if err = h.Coordinator.Start(ctx, launch); err != nil {
			return err
		}
		r, err = h.Store.WorkflowRun(ctx, a.Run.ID)
		if err != nil {
			return err
		}
	}
	v, err := h.settledView(ctx, a.Run)
	if err != nil {
		return err
	}
	if a.reactionsOnly {
		if !r.Active || task.CompletedAt != nil || task.Operation != nil || rec.IsTerminated {
			return nil
		}
		if err := h.reactions(ctx, a, &v); err != nil {
			return err
		}
		_, err = h.DispatchOne(ctx, a.Run, a)
		return err
	}
	if inspecting, err := h.inspectReceipt(ctx, a, v); inspecting || err != nil {
		return err
	}
	if task.Operation != nil {
		return nil
	}
	var binding *QueueBinding
	if item.Phase == "running" && (r.Generation != generation || r.ItemRevision != item.Revision) {
		binding = &QueueBinding{Generation: generation, ItemRevision: item.Revision}
	}
	// Withdrawing an opening or presenting without a lead produces no turn completion. Wake only
	// the setup queue and use the same serialized drain as Chat startup.
	terminal := !r.Active && v.State.Outcome != "" && v.State.Outcome != "success" && v.State.Outcome != "stopped"
	presented := a.Plan.Planning() && task.OutputReady
	if (terminal || r.Active && (o.RequestID != "" || presented)) && task.CompletedAt == nil && !rec.IsTerminated && rec.Mode == domain.SessionModeChat && rec.Activity.State == domain.ActivityIdle && rec.HibernatedAt == nil && h.DrainChatQueue != nil {
		if drain, err := h.drainOpening(ctx, id); drain || err != nil {
			return err
		}
	}
	if a.Plan.Planning() {
		if !r.Active {
			return nil
		}
		if task.CompletedAt == nil && rec.IsTerminated {
			return nil
		}
		return h.planning(ctx, a, v, task, item, binding, r.Blocked)
	}
	// The task can complete before the last queue callback. Keep the
	// graph subscribed to delivery evidence until its lane is released.
	// A graph that already returned can only recheck its original offer.
	if task.Lifecycle == domain.TaskCompleted && item.Phase == "running" {
		if !r.Active && (binding == nil || v.State.Outcome != "success") {
			return deliver(ctx, a, item, v)
		}
		d, err := a.Merge.Runtime.Delivery(ctx, item)
		if err != nil || !r.Active && !d.Assignment.OK() {
			return err
		}
		facts := flow.DeliveryEvidence(v.State.Subjects, d)
		obs := Observation{Source: fmt.Sprintf("delivery/%d", v.Revision), RefreshQueue: binding, completedDelivery: true}
		obs.add(facts[len(facts)-1])
		if changed(v, obs) {
			if err = h.Observe(ctx, a.Run, v.Version, obs); err != nil {
				return err
			}
			v, err = h.settledView(ctx, a.Run)
			if err != nil {
				return err
			}
		}
		if !d.Assignment.OK() {
			return nil
		}
		return deliver(ctx, a, item, v)
	}
	if !r.Active {
		return nil
	}
	// Keep the run live until the existing archive action can consume
	// confirmed PR settlement, even when the original merge arrived busy.
	if task.Lifecycle == domain.TaskCompleted && task.CompletionReason == "prs_settled" && rec.TerminateOnPRMerge {
		if handled, err := h.Lifecycle.ArchiveWorkflowDelivery(ctx, id); handled || err != nil {
			return err
		}
	}
	if task.CompletedAt == nil {
		if rec.IsTerminated {
			return nil
		}
		if stopped, err := h.interrupted(ctx, id); err != nil || stopped {
			return err
		}
		// Re-read persisted inputs after recovery and after a deferred receipt.
		// Receiver reconciliation owns publication, never the reducer.
		if err = h.reactions(ctx, a, &v); err != nil {
			return err
		}
	}
	source := fmt.Sprintf("facts/%d", v.Revision)
	obs, readErr := a.Candidates(ctx, v, source)
	if task.CompletedAt == nil {
		claims, err := a.Claims(ctx, v.State, source)
		if err != nil {
			return err
		}
		obs.Subjects = append(obs.Subjects, claims.Subjects...)
		obs.Facts = append(obs.Facts, claims.Facts...)
	}
	if task.CompletedAt == nil {
		obs.RefreshQueue = binding
	}
	if policy > v.Policy {
		obs.NextPolicy = policy
	}
	if changed(v, obs) || len(v.Commands) == 0 && r.Blocked && len(v.State.Failures) == 0 {
		if err = h.Observe(ctx, a.Run, v.Version, obs); err != nil {
			return err
		}
		v, err = h.settledView(ctx, a.Run)
		if err != nil {
			return err
		}
	}
	if readErr != nil {
		// Independent work can still proceed. A missing reader vetoes
		// settlement, merge and completion even with an older ready proof.
		a.blockGuarded = true
		_, err = h.DispatchOne(ctx, a.Run, a)
		return errors.Join(err, readErr)
	}
	if err = deliver(ctx, a, item, v); err != nil {
		return err
	}
	return h.dispatchReady(ctx, a)
}

func (h *Host) inspectReceipt(ctx context.Context, a *Implementation, v View) (bool, error) {
	// A requested lookup must not starve behind another uncertain sibling.
	for _, cmd := range v.Commands {
		if cmd.Status == "checking" && cmd.Expires == 0 {
			return true, h.Reconcile(ctx, a.Run, cmd.EffectKey, a)
		}
	}
	for _, cmd := range v.Commands {
		if cmd.AgentRequest != "" {
			w, found, err := h.Store.GetCoordinationWork(ctx, cmd.AgentRequest)
			if err != nil {
				return true, err
			}
			// Uncertain delivery keeps its own resource lease. An explicit
			// recheck is handled above. Do not starve unrelated readers.
			if found && (w.Phase != "finished" || cmd.Status == "inspection" && w.Outcome == "delivery_unknown") {
				continue
			}
		}
		switch cmd.Status {
		case "checking", "claimed":
			if _, active := h.readers.Load(cmd.EffectKey); active {
				continue
			}
			if cmd.Expires > h.now() {
				if cmd.AgentRequest != "" {
					continue
				}
				return true, nil
			}
			fallthrough
		case "inspection":
			// The SCM observer updates SQLite independently. Only enter the
			// receipt transaction on positive evidence or explicit recheck.
			if cmd.Status == "inspection" {
				e, err := request(cmd)
				if err != nil {
					return true, err
				}
				if e.Name == "ao.merge" && a.inspectTargets(ctx, Claim{Run: a.Run, Effect: e}).Unknown {
					return true, nil
				}
			}
			return true, h.Reconcile(ctx, a.Run, cmd.EffectKey, a)
		}
	}
	return false, nil
}

func (h *Host) stop(ctx context.Context, a *Implementation, r gen.WorkflowRun, reason string) error {
	if r.Active {
		return h.Observe(ctx, a.Run, version(r), Observation{Source: reason, Stop: reason})
	}
	if r.ID == "" {
		return nil
	}
	// Stopping retires pending work. Only receipt lookup remains legal.
	v, err := h.View(ctx, a.Run)
	if err != nil {
		return err
	}
	_, err = h.inspectReceipt(ctx, a, v)
	return err
}

func deliver(ctx context.Context, a *Implementation, item domain.WorkQueueItem, v View) error {
	if item.Phase == "running" {
		for _, s := range v.Signals {
			if s.Offered {
				return a.Deliver(ctx, item.ID, s.SignalKey)
			}
		}
	}
	return nil
}

func changed(v View, o Observation) bool {
	if o.RefreshQueue != nil || o.NextPolicy != 0 || o.Hold != v.State.Hold {
		return true
	}
	for _, s := range o.Subjects {
		if v.State.Subjects[s.Scope] != s {
			return true
		}
	}
	for _, f := range o.Facts {
		prev, ok := v.State.Facts[f.Key()]
		if !ok || prev.Check != f.Check || prev.Order != f.Order || f.Check.OK() && prev.Sequence <= v.State.Barrier {
			return true
		}
	}
	return false
}

func (h *Host) reactions(ctx context.Context, a *Implementation, v *View) error {
	prs, err := h.Store.ListPRsBySession(ctx, a.Run.Root)
	if err != nil {
		return err
	}
	for _, pr := range prs {
		if pr.Closed || pr.Merged || pr.HeadSHA == "" {
			continue
		}
		checks, err := h.Store.ListChecks(ctx, pr.URL)
		if err != nil {
			return err
		}
		sample := scm.RecordedObservation(pr, checks)
		_, _ = h.Lifecycle.ReviewFeedbackReady(ctx, a.Run.Root, pr.URL)
		subs, facts, _ := h.Lifecycle.SCMFacts(ctx, a.Run.Root, sample, v.State.Subjects)
		o := Observation{Source: uuid.NewString(), Subjects: subs, Facts: facts, Hold: v.State.Hold}
		if changed(*v, o) {
			if err = h.Observe(ctx, a.Run, v.Version, o); err != nil {
				return err
			}
			*v, err = h.settledView(ctx, a.Run)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// Reserve independent branches under the mutation boundary. Actions and
// the writing lead still dispatch singly after fresh admission.
func (h *Host) dispatchReady(ctx context.Context, a *Implementation) error {
	var group sync.WaitGroup
	var mu sync.Mutex
	var failures error
	for range 8 {
		// Take admission before claiming so a takeover cannot strand an
		// unstarted claim. A scheduled reader inherits it through finish.
		gate := h.Merge.DispatchGate
		if h.scheduleReader != nil && !gate.Enter() {
			group.Wait()
			return failures
		}
		c, ok, err := h.claim(ctx, a.Run, a)
		if h.scheduleReader != nil && (err != nil || !ok || !c.Effect.TaskAgent()) {
			gate.Leave()
		}
		if err != nil || !ok {
			group.Wait()
			return errors.Join(err, failures)
		}
		if !c.Effect.TaskAgent() {
			group.Wait()
			return errors.Join(failures, h.perform(ctx, c, a))
		}
		if h.scheduleReader != nil {
			h.scheduleReader(func() error {
				defer gate.Leave()
				return h.perform(ctx, c, a)
			})
			continue
		}
		group.Go(func() {
			if err := h.perform(ctx, c, a); err != nil {
				mu.Lock()
				failures = errors.Join(failures, err)
				mu.Unlock()
			}
		})
	}
	group.Wait()
	return failures
}
