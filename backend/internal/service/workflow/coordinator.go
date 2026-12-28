// Package workflow runs the deterministic interpreter against a SQLite
// journal shared by simulations and admitted live runs.
package workflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/github"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

var ErrStale = errors.New("stale workflow owner, revision or evidence")

type Run struct {
	Root domain.SessionID
	ID   string
}
type Version struct{ Epoch, Policy, Revision int64 }
type Launch struct {
	Live     bool
	Previous string
	Run
	Epoch, Policy                   int64
	Plan                            flow.Plan
	Inputs, Context                 flow.Record
	Pins                            []Pin
	Timeout                         time.Duration
	Item, Checkout                  string
	Cycle, Generation, ItemRevision int64
	Baseline                        Observation
}

// QueueBinding is the pair the queue has revalidated after releasing a
// hold or restarting. It cannot change the owner, item or cycle.
type QueueBinding struct{ Generation, ItemRevision int64 }
type Observation struct {
	completedDelivery bool
	RefreshQueue      *QueueBinding
	Source            string
	Facts             []flow.Fact
	Subjects          []flow.Subject
	Pins              []Pin
	Hold, Stop        string
	NextPolicy        int64
}
type Coordinator struct {
	inspectionPlans flow.InspectionPlans
	Agents          AgentLauncher
	ReviewProvider  *github.Provider
	Reviewers       func(context.Context, domain.SessionID) (domain.TaskReviewerSettings, error)
	// A local reader still owns its result while the adapter is running.
	// After restart the durable lease and authenticated lookup take over.
	readers sync.Map
	Store   *store.Store
	Clock   func() time.Time
	// Human resolves authenticated control context, never user-provided fields.
	Human func(context.Context, Run) (string, error)
}

func (c *Coordinator) now() int64 {
	if c.Clock != nil {
		return c.Clock().UnixMilli()
	}
	return time.Now().UnixMilli()
}

func (c *Coordinator) WorkflowActivity(ctx context.Context, project domain.ProjectID, in store.WorkflowActivityRequest) (store.WorkflowActivityPage, error) {
	return c.Store.WorkflowActivity(ctx, project, in, func(run gen.WorkflowRun) ([]string, error) {
		state, err := checkpoint(run)
		if err != nil {
			return nil, err
		}
		// Entry always creates a frame, even when an immediate end produces
		// no child transitions or waits. Only project keys, never inputs.
		var paths []string
		for path := range state.Frames {
			if strings.HasSuffix(path, "/call") {
				paths = append(paths, path)
			}
		}
		return paths, nil
	})
}

func (c *Coordinator) Start(ctx context.Context, l Launch) error {
	if l.Root == "" || l.Policy < 1 || l.Timeout < 0 {
		return ErrStale
	}
	s, err := flow.Start(l.Plan, l.ID, l.Inputs, l.Context, l.Timeout.Milliseconds())
	if err != nil {
		return err
	}
	contract, proofType := l.Plan.GuardedSignal()
	if l.Item == "" {
		contract = ""
	} else if contract == "" {
		return errors.New("queue requires a guarded signal binding")
	}
	return c.Store.WorkflowWrite(ctx, l.Root, func(q *gen.Queries) error {
		if err := store.AdmitWorkflow(ctx, q, l.Root); err != nil {
			return err
		}
		if err := q.SaveWorkflowSnapshot(ctx, gen.SaveWorkflowSnapshotParams{Digest: s.Plan, Graph: l.Plan.Snapshot()}); err != nil {
			return err
		}
		executor := "simulation"
		if l.Live {
			executor = "engine"
		}
		if l.Previous != "" {
			n, err := q.EndWorkflowCycle(ctx, gen.EndWorkflowCycleParams{ID: l.Previous, NextCycle: l.Cycle})
			if err != nil {
				return err
			}
			if n != 1 {
				return ErrStale
			}
			cmds, err := q.OpenWorkflowCommands(ctx, l.Previous)
			if err != nil {
				return err
			}
			for _, cmd := range cmds {
				if err := q.RetireWorkflowCommand(ctx, cmd.EffectKey); err != nil {
					return err
				}
			}
			n, err = q.ReleaseWorkflowCycle(ctx, gen.ReleaseWorkflowCycleParams{Root: string(l.Root), RunID: l.Previous})
			if err != nil {
				return err
			}
			if n != 1 {
				return ErrStale
			}
		}
		n, err := q.BindWorkflowOwner(ctx, gen.BindWorkflowOwnerParams{Executor: executor, Snapshot: s.Plan, Root: string(l.Root), RunID: l.ID})
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrStale
		}
		if l.Item != "" {
			if !l.Live {
				n, err = q.BindQueueWorkflow(ctx, gen.BindQueueWorkflowParams{ID: l.Item, Root: string(l.Root), Cycle: l.Cycle, Revision: l.ItemRevision, Digest: s.Plan})
				if err != nil {
					return err
				}
				if n != 1 {
					return ErrStale
				}
				l.ItemRevision++
			}
			released, err := q.ReleasedWorkflowCycle(ctx, gen.ReleasedWorkflowCycleParams{Root: string(l.Root), Item: l.Item, Cycle: l.Cycle, Snapshot: s.Plan})
			if err != nil {
				return err
			}
			if !released && l.Live && contract == "ready" && l.Context["assign"] == false {
				released, err = q.AdoptedManualRelease(ctx, gen.AdoptedManualReleaseParams{Root: string(l.Root), Item: l.Item, Cycle: l.Cycle, Revision: l.ItemRevision, Snapshot: s.Plan})
				if err != nil {
					return err
				}
			}
			if released && l.Live {
				// A reopened manual task retains its lane identity and checks,
				// but this cycle's sole receipt belongs to the previous epoch.
				if l.Context["assign"] != false || contract != "ready" {
					return ErrStale
				}
				contract = ""
			} else if err := store.CheckWorkflowContract(ctx, q, l.Item, proofType, s.Plan); err != nil {
				return err
			}
		}
		prior := ""
		if l.Live && !l.Plan.Planning() && l.Context["assign"] == false && (l.Epoch > 1 || l.Cycle > 0) {
			prior, err = q.PriorWorkflowRun(ctx, gen.PriorWorkflowRunParams{Root: string(l.Root), Snapshot: s.Plan})
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if prior != "" {
				row, err := q.GetWorkflowRun(ctx, prior)
				if err != nil {
					return err
				}
				previous, err := checkpoint(row)
				if err != nil {
					return err
				}
				s.Preparation, err = l.Plan.Preparation(previous)
				if err != nil {
					return err
				}
				for path, v := range s.Preparation {
					s.Results[path] = v
				}
			}
		}
		initial, err := encode(s)
		if err != nil {
			return err
		}
		if err = q.InsertWorkflowRun(ctx, gen.InsertWorkflowRunParams{Executor: executor, ID: l.ID, Root: string(l.Root), Epoch: l.Epoch, Snapshot: s.Plan, Policy: l.Policy, Item: l.Item, Cycle: l.Cycle, Generation: l.Generation, ItemRevision: l.ItemRevision, Contract: contract, Checkout: l.Checkout, Checkpoint: initial}); err != nil {
			return err
		}
		r, err := current(ctx, q, l.Run)
		if err != nil {
			return err
		}
		if err = admitQueue(ctx, q, r); err != nil {
			return err
		}
		if l.Live {
			if err = q.PinWorkflowInputs(ctx, gen.PinWorkflowInputsParams{Root: string(l.Root), RunID: l.ID}); err != nil {
				return err
			}
		}
		if len(s.Preparation) > 0 {
			if err = q.InheritWorkflowPins(ctx, gen.InheritWorkflowPinsParams{NextRun: r.ID, PreviousRun: prior}); err != nil {
				return err
			}
		}
		if err = seal(ctx, q, r, l.Pins, l.Inputs, s.Preparation); err != nil {
			return err
		}
		return c.observe(ctx, q, r, s, l.Plan, l.Baseline, "start", nil)
	})
}
func current(ctx context.Context, q *gen.Queries, id Run) (gen.WorkflowRun, error) {
	r, err := q.CurrentWorkflowRun(ctx, id.ID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (r.Root != string(id.Root) || r.Executor != "simulation" && r.Executor != "engine") {
		return r, ErrStale
	}
	return r, err
}
func version(r gen.WorkflowRun) Version { return Version{r.Epoch, r.Policy, r.Revision} }

// Observe returns only after the source identity, delta and all resulting
// intents commit. Redelivery after a lost acknowledgement is harmless.
func (c *Coordinator) Observe(ctx context.Context, id Run, v Version, o Observation) error {
	if o.Source == "" {
		return ErrStale
	}
	return c.Store.WorkflowWrite(ctx, id.Root, func(q *gen.Queries) error {
		r, err := current(ctx, q, id)
		if err != nil {
			return err
		}
		source := "source/" + o.Source
		_, err = q.WorkflowSource(ctx, gen.WorkflowSourceParams{RunID: r.ID, Source: source})
		if err == nil {
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if version(r) != v || r.Continuation && o.Stop == "" {
			return ErrStale
		}
		s, err := checkpoint(r)
		if err != nil {
			return err
		}
		p, err := plan(ctx, q, r.Snapshot)
		if err != nil {
			return err
		}
		if !r.Active || o.RefreshQueue != nil || o.completedDelivery {
			if r.Item == "" || o.Stop != "" || o.Hold != "" {
				return ErrStale
			}
			if !r.Active || o.completedDelivery {
				if (!r.Active && s.Outcome != "success") || len(o.Facts) != 1 || len(o.Pins) != 0 || o.NextPolicy != 0 {
					return ErrStale
				}
				if err := store.AdmitCompletedDelivery(ctx, q, id.Root); err != nil {
					return err
				}
			} else if err := store.AdmitWorkflow(ctx, q, id.Root); err != nil {
				return err
			}
			name, proofType := p.GuardedSignal()
			if name == "" || name != r.Contract {
				return ErrStale
			}
			if err := store.CheckWorkflowContract(ctx, q, r.Item, proofType, r.Snapshot); err != nil {
				return err
			}
			// Persist the new binding only with the decision that fences old proofs.
			if binding := o.RefreshQueue; binding != nil {
				if r.Generation == binding.Generation && r.ItemRevision == binding.ItemRevision {
					return ErrStale
				}
				r.Generation, r.ItemRevision = binding.Generation, binding.ItemRevision
			}
			if err := admitQueue(ctx, q, r); err != nil {
				return err
			}
		}
		return c.observe(ctx, q, r, s, p, o, source, nil)
	})
}
func (c *Coordinator) observe(ctx context.Context, q *gen.Queries, r gen.WorkflowRun, s flow.RunState, p flow.Plan, o Observation, source string, responses []flow.Response) error {
	policy := r.Policy
	if o.NextPolicy != 0 {
		if o.NextPolicy <= policy {
			return ErrStale
		}
		policy = o.NextPolicy
	}
	in := flow.RecordedInput{
		RecheckOffer:      !r.Active,
		RefreshSettlement: o.RefreshQueue != nil || policy != r.Policy,
		Sequence:          s.Sequence + 1, Now: max(s.Now, c.now()), Hold: o.Hold, Stop: o.Stop,
		Subjects: o.Subjects, Facts: o.Facts, Responses: responses,
	}
	values := []any{}
	for _, f := range in.Facts {
		values = append(values, f.Value)
	}
	for _, resp := range responses {
		values = append(values, resp.Result)
	}
	if err := seal(ctx, q, r, o.Pins, values...); err != nil {
		return err
	}
	return reduce(ctx, q, r, s, p, in, source, policy)
}

// One bounded reducer slice per commit. Continuations reuse the recorded
// sequence and clock and cannot admit an effect until the round completes.
func reduce(ctx context.Context, q *gen.Queries, r gen.WorkflowRun, s flow.RunState, p flow.Plan, in flow.RecordedInput, source string, policy int64) error {
	open, err := q.OpenWorkflowCommands(ctx, r.ID)
	if err != nil {
		return err
	}
	// Capture dispatch evidence under the same write lock as retirement.
	// A claim may already be at the provider. Only pending commands are
	// known unsent, including claims explicitly returned by preflight.
	for _, cmd := range open {
		e := s.Pending[cmd.Path]
		if cmd.Status == "pending" && e.TaskAgent() && e.Key == cmd.EffectKey {
			if in.UnsentReaders == nil {
				in.UnsentReaders = map[string]bool{}
			}
			in.UnsentReaders[e.Key] = true
		}
	}
	d := flow.Decide(p, s, in)
	next := d.State
	if next.Sequence != in.Sequence && in.Stop == "" {
		return fmt.Errorf("invalid observation: %v", d.Waits)
	}
	if len(d.HandlerFailures) != 0 {
		if err := failUnpublishedPanels(ctx, q, r, s, d); err != nil {
			return err
		}
	}
	revision := r.Revision + 1
	for _, cmd := range open {
		if next.Pending[cmd.Path].Key != cmd.EffectKey {
			if err = q.RetireWorkflowCommand(ctx, cmd.EffectKey); err != nil {
				return err
			}
		}
	}
	for _, e := range d.Effects {
		body, err := encode(e)
		if err != nil {
			return err
		}
		status := "pending"
		if e.Kind == "human" {
			status = "gate"
		}
		resource := ""
		if e.Resource != "" {
			resource = e.Resource + "/" + r.Root
			if e.Session == "reuse" {
				resource = flow.Identity(r.Root, r.Epoch, r.ID, r.Snapshot, e.Resource)
			}
			if e.Resource == "lead" && r.Checkout != "" {
				resource = "checkout/" + r.Checkout
			}
		}
		if err = q.ReserveWorkflowCommand(ctx, gen.ReserveWorkflowCommandParams{RunID: r.ID, EffectKey: e.Key, Path: e.Path, Revision: revision, Request: body, RequestHash: hash(body), Resource: resource, Final: e.Final, Status: status}); err != nil {
			return err
		}
	}
	if r.Executor == "engine" && r.Active && in.Stop == "" && next.Outcome != "" && next.Outcome != "success" {
		if err := settleOpening(ctx, q, r, in.Now, "failed", "Workflow ended before assignment: "+next.Outcome); err != nil {
			return err
		}
	}
	blocked := d.Obligations || next.Hold != "" || next.Outcome != "" && next.Outcome != "success"
	// A cancelled graph has no further steps. WorkflowObligations still
	// checks the queue shutdown and every unresolved command independently.
	if r.Executor == "engine" && r.Item != "" && in.Stop == "cancelled" {
		blocked = false
	}
	deadline := int64(0)
	for _, e := range next.Pending {
		if !e.Guarded || !guardReady(next, e) {
			blocked = true
		}
		if next.Hold == "" && e.Deadline > 0 && (deadline == 0 || e.Deadline < deadline) {
			deadline = e.Deadline
		}
	}
	if err = signals(ctx, q, r, d); err != nil {
		return err
	}
	state, err := encode(next)
	if err != nil {
		return err
	}
	evidence, err := encode(in)
	if err != nil {
		return err
	}
	changes, err := json.Marshal(d.Transitions)
	if err != nil {
		return err
	}
	waits, err := json.Marshal(d.Waits)
	if err != nil {
		return err
	}
	if err = q.RecordWorkflowStep(ctx, gen.RecordWorkflowStepParams{RunID: r.ID, Revision: revision, Source: source, Recorded: in.Now, Policy: policy, Evidence: evidence, Transitions: string(changes), Waits: string(waits)}); err != nil {
		return err
	}
	n, err := q.AdvanceWorkflowRun(ctx, gen.AdvanceWorkflowRunParams{
		ID: r.ID, Revision: r.Revision, ExpectedActive: r.Active, ExpectedPolicy: r.Policy, Policy: policy,
		Generation: r.Generation, ItemRevision: r.ItemRevision,
		Checkpoint: state, Deadline: deadline, Blocked: blocked, Active: r.Active && next.Outcome == "", Continuation: d.Yield,
	})
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrStale
	}
	return nil
}

func signals(ctx context.Context, q *gen.Queries, r gen.WorkflowRun, d flow.Decision) error {
	for _, sig := range d.Signals {
		data, err := encode(sig)
		if err != nil {
			return err
		}
		if err = q.SaveWorkflowSignal(ctx, gen.SaveWorkflowSignalParams{RunID: r.ID, SignalKey: sig.Key, Name: sig.Name, Revision: r.Revision + 1, Evidence: data, Offered: r.Contract == sig.Name && sig.Occurrence != ""}); err != nil {
			return err
		}
	}
	if r.Item == "" {
		return nil
	}
	all, err := q.WorkflowSignals(ctx, r.ID)
	if err != nil {
		return err
	}
	// The receipt belongs to the entire queue cycle. Never rearm any
	// signal after consumption, even if the workflow continues to monitor.
	delivered := false
	for _, row := range all {
		if row.Receipt != "" {
			delivered = true
			break
		}
	}
	rechecked := false
	for _, row := range all {
		if row.Receipt != "" || row.Name != r.Contract {
			continue
		}
		var sig flow.Signal
		if err = decode(row.Evidence, &sig); err != nil {
			return err
		}
		obs, ok := d.State.Facts[sig.Occurrence]
		for _, sub := range sig.Subjects {
			if d.State.Subjects[sub.Scope] != sub {
				ok = false
			}
		}
		// Use the latest verified observation for availability. The original
		// signal (including every forwarded subject) remains immutable.
		if !delivered && ok && obs.Sequence == d.State.Sequence {
			rechecked = true
		}
		offered := !delivered && ok && obs.Check.OK() && obs.Sequence > d.State.OfferBarrier && d.State.Outcome != "stopped"
		if offered != row.Offered {
			if err = q.SetWorkflowOffer(ctx, gen.SetWorkflowOfferParams{RunID: r.ID, SignalKey: sig.Key, Offered: offered}); err != nil {
				return err
			}
		}
	}
	// A completed run may only update evidence for an actual outstanding
	// root offer. Roll back the binding change for any unrelated observation.
	if !r.Active && !rechecked {
		return ErrStale
	}
	return nil
}
