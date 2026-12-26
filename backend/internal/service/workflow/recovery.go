package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/cdc"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Sweep handles one slice per runnable root. A missed notification is a
// latency issue only. Sleeping gates and settled waits never enter this list.
func (c *Coordinator) Sweep(ctx context.Context, a Adapter) error {
	rows, err := c.Store.WorkflowDue(ctx, c.now())
	if err != nil {
		return err
	}
	var failures []error
	for _, row := range rows {
		id := Run{domain.SessionID(row.Root), row.ID}
		if err := c.tick(ctx, id); err != nil {
			failures = append(failures, err)
			continue
		}
		if a != nil {
			if _, err := c.DispatchOne(ctx, id, a); err != nil {
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}
func (c *Coordinator) tick(ctx context.Context, id Run) error {
	return c.Store.WorkflowWrite(ctx, id.Root, func(q *gen.Queries) error {
		r, err := current(ctx, q, id)
		// An old claim can still be inspected.
		if errors.Is(err, ErrStale) {
			return nil
		}
		if err != nil {
			return err
		}
		now := c.now()
		if !r.Active || !r.Continuation && (r.Deadline == 0 || now < r.Deadline) {
			return nil
		}
		p, err := plan(ctx, q, r.Snapshot)
		if err != nil {
			return err
		}
		s, err := checkpoint(r)
		if err != nil {
			return err
		}
		in := flow.RecordedInput{Sequence: s.Sequence, Now: s.Now}
		if !r.Continuation {
			in.Sequence++
			in.Now = max(now, s.Now)
		}
		return reduce(ctx, q, r, s, p, in, fmt.Sprintf("tick/%d", r.Revision), r.Policy)
	})
}

// Serve subscribes before startup recovery. The broadcaster is only a hint.
// No subscription is installed by the production daemon in this increment.
func (c *Coordinator) Serve(ctx context.Context, b *cdc.Broadcaster, a Adapter, report func(error)) {
	wake := make(chan struct{}, 1)
	unsubscribe := b.Subscribe(func(e cdc.Event) {
		if e.Type == cdc.EventSessionUpdated {
			select {
			case wake <- struct{}{}:
			default:
			}
		}
	})
	defer unsubscribe()
	// Bound receiver I/O independently of the scheduler. A slow reader
	// must not prevent a sibling from starting or a deadline from firing.
	const width = 8
	done := make(chan error, width)
	var workers sync.WaitGroup
	defer workers.Wait()
	running := 0
	for ctx.Err() == nil {
		rows, err := c.Store.WorkflowDue(ctx, c.now())
		if err != nil {
			report(err)
		}
		for _, row := range rows {
			id := Run{Root: domain.SessionID(row.Root), ID: row.ID}
			if err := c.tick(ctx, id); err != nil {
				report(err)
				continue
			}
			for a != nil && running < width {
				claim, ok, err := c.claim(ctx, id, a)
				if err != nil {
					report(err)
					break
				}
				if !ok {
					break
				}
				running++
				workers.Go(func() { done <- c.perform(ctx, claim, a) })
			}
		}
		wait := time.Minute
		if due, err := c.Store.WorkflowTimer(ctx); err != nil {
			report(err)
		} else if due != 0 {
			wait = min(wait, max(time.Second, time.Duration(due-c.now())*time.Millisecond))
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-wake:
		case err := <-done:
			running--
			if err != nil {
				report(err)
			}
		case <-timer.C:
		}
		timer.Stop()
	}
}

type View struct {
	Version
	State    flow.RunState
	Commands []gen.WorkflowCommand
	Signals  []gen.WorkflowSignal
}

func (c *Coordinator) View(ctx context.Context, id Run) (View, error) {
	var view View
	err := c.Store.WorkflowWrite(ctx, id.Root, func(q *gen.Queries) error {
		r, err := q.GetWorkflowRun(ctx, id.ID)
		if err != nil {
			return err
		}
		if r.Root != string(id.Root) {
			return ErrStale
		}
		view.Version = version(r)
		if view.State, err = checkpoint(r); err != nil {
			return err
		}
		if view.Commands, err = q.OpenWorkflowCommands(ctx, r.ID); err != nil {
			return err
		}
		view.Signals, err = q.WorkflowSignals(ctx, r.ID)
		return err
	})
	return view, err
}
func (c *Coordinator) Artifact(ctx context.Context, id Run, ref string) ([]byte, error) {
	var content []byte
	err := c.Store.WorkflowWrite(ctx, id.Root, func(q *gen.Queries) error {
		r, err := q.GetWorkflowRun(ctx, id.ID)
		if err != nil {
			return err
		}
		if r.Root != string(id.Root) {
			return ErrStale
		}
		content, err = readPin(ctx, q, id.ID, ref)
		return err
	})
	return content, err
}

// The occurrence is optional journal metadata for an unannotated end.
// Compare every stored occurrence and require one for any authored text.
// Carry only recorded evidence into later revisions. A failure without
// an occurrence still blocks on its original waits, never a new PR binding.
func replayTransitions(recorded string, d *flow.Decision) bool {
	var journal []flow.Transition
	if json.Unmarshal([]byte(recorded), &journal) != nil || len(journal) != len(d.Transitions) {
		return false
	}
	for i, change := range d.Transitions {
		if journal[i].Exit == nil && change.Exit != nil && change.Exit.Reason == "" {
			d.Transitions[i].Exit = nil
			if change.Path == "$" {
				d.State.Exit = nil
			} else {
				delete(d.State.HandlerExits, change.Path)
				delete(d.State.OpenedBindings, change.Path)
			}
		}
	}
	raw, err := json.Marshal(d.Transitions)
	return err == nil && string(raw) == recorded
}

// Replay verifies every decision against its stored transitions and waits.
// It never invokes a receiver, reads live facts or advances the run.
func (c *Coordinator) Replay(ctx context.Context, id Run) ([]flow.Decision, error) {
	var rows []gen.WorkflowHistory
	var p flow.Plan
	var state flow.RunState
	err := c.Store.WorkflowWrite(ctx, id.Root, func(q *gen.Queries) error {
		r, err := q.GetWorkflowRun(ctx, id.ID)
		if err != nil {
			return err
		}
		if r.Root != string(id.Root) {
			return ErrStale
		}
		if p, err = plan(ctx, q, r.Snapshot); err != nil {
			return err
		}
		if state, err = checkpoint(r); err != nil {
			return err
		}
		rows, err = q.WorkflowHistory(ctx, id.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	s, err := flow.Start(p, id.ID, state.Inputs, state.Context, state.Timeout)
	if err != nil {
		return nil, err
	}
	s.Preparation = state.Preparation
	for path, v := range state.Preparation {
		s.Results[path] = v
	}
	var decisions []flow.Decision
	for _, row := range rows {
		var in flow.RecordedInput
		if err = decode(row.Evidence, &in); err != nil {
			return nil, err
		}
		restoreInput(&in)
		d := flow.Decide(p, s, in)
		waits, err := json.Marshal(d.Waits)
		if err != nil {
			return nil, err
		}
		if !replayTransitions(row.Transitions, &d) || string(waits) != row.Waits {
			return nil, fmt.Errorf("replay diverged at revision %d", row.Revision)
		}
		decisions = append(decisions, d)
		s = d.State
	}
	return decisions, nil
}
