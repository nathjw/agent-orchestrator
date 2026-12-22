// Package workflow runs the deterministic interpreter against a SQLite
// journal. There is deliberately no production dispatcher or launch route.
package workflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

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
type Observation struct {
	Source     string
	Facts      []flow.Fact
	Subjects   []flow.Subject
	Pins       []Pin
	Hold, Stop string
	NextPolicy int64
}
type Coordinator struct {
	Store *store.Store
	Clock func() time.Time
	// Human resolves authenticated control context, never user-provided fields.
	Human func(context.Context, Run) (string, error)
}

func (c *Coordinator) now() int64 {
	if c.Clock != nil {
		return c.Clock().UnixMilli()
	}
	return time.Now().UnixMilli()
}

func (c *Coordinator) Start(ctx context.Context, l Launch) error {
	if l.Root == "" || l.Policy < 1 || l.Timeout < 0 {
		return ErrStale
	}
	s, err := flow.Start(l.Plan, l.ID, l.Inputs, l.Context, l.Timeout.Milliseconds())
	if err != nil {
		return err
	}
	var snapshot flow.Snapshot
	if err = json.Unmarshal([]byte(l.Plan.Snapshot()), &snapshot); err != nil {
		return err
	}
	contract := ""
	if l.Item != "" {
		contract = snapshot.Registry.RequiredSignal
		guarded := false
		for _, spec := range snapshot.Registry.Facts {
			if spec.Barrier && spec.Result == snapshot.Registry.RequiredType {
				guarded = true
			}
		}
		if contract == "" || !guarded {
			return errors.New("queue requires a guarded signal binding")
		}
	}
	return c.Store.WorkflowWrite(ctx, l.Root, func(q *gen.Queries) error {
		if err := store.AdmitWorkflow(ctx, q, l.Root); err != nil {
			return err
		}
		if err := q.SaveWorkflowSnapshot(ctx, gen.SaveWorkflowSnapshotParams{Digest: s.Plan, Graph: l.Plan.Snapshot()}); err != nil {
			return err
		}
		n, err := q.BindWorkflowOwner(ctx, gen.BindWorkflowOwnerParams{Root: string(l.Root), RunID: l.ID})
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrStale
		}
		if l.Item != "" {
			if err := store.CheckWorkflowContract(ctx, q, l.Item, snapshot.Registry.RequiredType); err != nil {
				return err
			}
			n, err = q.BindQueueWorkflow(ctx, gen.BindQueueWorkflowParams{ID: l.Item, Root: string(l.Root), Cycle: l.Cycle, Revision: l.ItemRevision, Digest: s.Plan})
			if err != nil {
				return err
			}
			if n != 1 {
				return ErrStale
			}
			l.ItemRevision++
		}
		initial, err := encode(s)
		if err != nil {
			return err
		}
		if err = q.InsertWorkflowRun(ctx, gen.InsertWorkflowRunParams{ID: l.ID, Root: string(l.Root), Epoch: l.Epoch, Snapshot: s.Plan, Policy: l.Policy, Item: l.Item, Cycle: l.Cycle, Generation: l.Generation, ItemRevision: l.ItemRevision, Contract: contract, Checkout: l.Checkout, Checkpoint: initial}); err != nil {
			return err
		}
		r, err := current(ctx, q, l.Run)
		if err != nil {
			return err
		}
		if err = admitQueue(ctx, q, r); err != nil {
			return err
		}
		if err = seal(ctx, q, r, l.Pins, l.Inputs); err != nil {
			return err
		}
		return c.observe(ctx, q, r, s, l.Plan, l.Baseline, "start", nil)
	})
}
func current(ctx context.Context, q *gen.Queries, id Run) (gen.WorkflowRun, error) {
	r, err := q.CurrentWorkflowRun(ctx, id.ID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (r.Root != string(id.Root) || r.Executor != "simulation") {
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
		if version(r) != v || !r.Active || r.Continuation && o.Stop == "" {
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
	in := flow.RecordedInput{Sequence: s.Sequence + 1, Now: max(s.Now, c.now()), Hold: o.Hold, Stop: o.Stop, Subjects: o.Subjects, Facts: o.Facts, Responses: responses}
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
	d := flow.Decide(p, s, in)
	next := d.State
	if next.Sequence != in.Sequence && in.Stop == "" {
		return fmt.Errorf("invalid observation: %v", d.Waits)
	}
	revision := r.Revision + 1
	open, err := q.OpenWorkflowCommands(ctx, r.ID)
	if err != nil {
		return err
	}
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
			if e.Resource == "lead" && r.Checkout != "" {
				resource = "checkout/" + r.Checkout
			}
		}
		if err = q.ReserveWorkflowCommand(ctx, gen.ReserveWorkflowCommandParams{RunID: r.ID, EffectKey: e.Key, Path: e.Path, Revision: revision, Request: body, RequestHash: hash(body), Resource: resource, Final: e.Final, Status: status}); err != nil {
			return err
		}
	}
	blocked := d.Obligations || next.Hold != "" || next.Outcome != "" && next.Outcome != "success"
	deadline := int64(0)
	for _, e := range next.Pending {
		if !e.Guarded {
			blocked = true
		}
		if next.Hold == "" && e.Deadline > 0 && (deadline == 0 || e.Deadline < deadline) {
			deadline = e.Deadline
		}
	}
	if err = signals(ctx, q, r, d, policy); err != nil {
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
	n, err := q.AdvanceWorkflowRun(ctx, gen.AdvanceWorkflowRunParams{ID: r.ID, Revision: r.Revision, ExpectedPolicy: r.Policy, Policy: policy, Checkpoint: state, Deadline: deadline, Blocked: blocked, Active: next.Outcome == "", Continuation: d.Yield})
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrStale
	}
	return nil
}

func signals(ctx context.Context, q *gen.Queries, r gen.WorkflowRun, d flow.Decision, policy int64) error {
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
	for _, row := range all {
		if !row.Offered {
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
		if !ok || !obs.Check.OK() || sig.Sequence <= d.State.Barrier || d.State.Outcome == "stopped" || r.Policy != policy {
			if err = q.ExpireWorkflowOffer(ctx, gen.ExpireWorkflowOfferParams{RunID: r.ID, SignalKey: sig.Key}); err != nil {
				return err
			}
		}
	}
	return nil
}
