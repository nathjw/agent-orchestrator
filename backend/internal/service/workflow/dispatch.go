package workflow

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Keep revocation distinguishable from a temporary admission fence while
// retaining ErrStale for callers that only need the current-state check.
var errRevoked = errors.Join(ErrStale, coordination.ErrAssignmentRevoked)

func admitQueue(ctx context.Context, q *gen.Queries, r gen.WorkflowRun) error {
	if r.Item == "" {
		return nil
	}
	i, err := q.GetWorkQueueItem(ctx, r.Item)
	if err != nil {
		return err
	}
	if i.CancelRequested || i.LeadSessionID != r.Root || i.PRCycle != r.Cycle {
		return errRevoked
	}
	if i.State == "completed" && i.Outcome == "completed" {
		return nil
	}
	queue, err := q.GetProjectWorkQueue(ctx, i.ProjectID)
	if err != nil {
		return err
	}
	if i.State != "in_progress" || i.Phase != "running" || i.Revision != r.ItemRevision || !queue.Running || queue.Generation != r.Generation {
		return ErrStale
	}
	return nil
}

// Use the same current guard for dispatch and the lifecycle exemption.
func guardReady(s flow.RunState, e flow.Effect) bool {
	if !s.ReaderCurrent(e) {
		return false
	}
	if e.Occurrence == "" {
		return true
	}
	obs := s.Facts[e.Occurrence]
	return obs.Check.OK() && (!e.Guarded || obs.Sequence > s.Barrier)
}

func allowed(ctx context.Context, q *gen.Queries, r gen.WorkflowRun, s flow.RunState, e flow.Effect, now int64) error {
	if err := checkAdmission(ctx, q, r, s, e, now); err != nil {
		return err
	}
	if e.TaskAgent() {
		_, err := assignmentFiles(ctx, q, r.ID, e)
		return err
	}
	return verifyPins(ctx, q, r.ID, e.Inputs)
}

func checkAdmission(ctx context.Context, q *gen.Queries, r gen.WorkflowRun, s flow.RunState, e flow.Effect, now int64) error {
	if !s.ReaderCurrent(e) {
		return errRevoked
	}
	if r.Continuation || !guardReady(s, e) {
		return ErrStale
	}
	if err := stillCurrent(ctx, q, r, s, e, now); err != nil {
		return err
	}
	// A persisted close can precede the host observation. Apply this
	// fence both at claim and at the final exchange reservation.
	if r.Executor == "engine" && e.TaskAgent() {
		binding := s.OpenedBindings[e.Path]
		var heads []flow.Subject
		if binding.BoundWait {
			heads = s.WaitSubjects[e.Path]
		}
		if binding.WatchHead.Version > 0 {
			heads = append(slices.Clone(heads), binding.WatchHead)
			if binding.WatchBase.Version > 0 {
				heads = append(heads, binding.WatchBase)
			}
		}
		if err := checkPRHeads(ctx, q, domain.SessionID(r.Root), heads); err != nil {
			if errors.Is(err, ErrStale) {
				return errRevoked
			}
			return err
		}
	}
	return nil
}

func stillCurrent(ctx context.Context, q *gen.Queries, r gen.WorkflowRun, s flow.RunState, e flow.Effect, now int64) error {
	if !r.Active || s.Pending[e.Path].Key != e.Key || e.Deadline != 0 && now >= e.Deadline {
		return errRevoked
	}
	for _, sub := range e.Subjects {
		if s.Subjects[sub.Scope] != sub {
			return errRevoked
		}
	}
	if s.Hold != "" {
		return ErrStale
	}
	if err := store.AdmitWorkflow(ctx, q, domain.SessionID(r.Root)); err != nil {
		return err
	}
	return admitQueue(ctx, q, r)
}

type Claim struct {
	Run
	Version
	Effect     flow.Effect
	Generation int64
	Reconcile  bool
}
type Result struct {
	conversationBlocked bool
	merge               *flow.MergeAttempt
	Value               any
	Issued              *flow.Ref
	Pins                []Pin
	Failure             string
	NotAccepted         bool
	Unknown             bool
	// A completed inspection returned no output. Allow the reducer's
	// bounded correction without claiming the launch was refused.
	retryInspection bool
	// The adapter proved dispatch never started. Re-admit the original key once.
	retryUnsent bool
	// Consume single-use evidence in the same transaction as its receipt.
	// A missing proof leaves the command under inspection.
	confirm func(context.Context, *gen.Queries) (bool, error)
}

// Adapter receives one selected operation. Admit is a pure veto under
// the mutation gate. Inspect must query by the original key, never resubmit.
type Adapter interface {
	Admit(Claim) error
	Execute(context.Context, Claim) Result
	Inspect(context.Context, Claim) Result
}

const lease = 30 * time.Second

func request(cmd gen.WorkflowCommand) (flow.Effect, error) {
	var e flow.Effect
	if hash(cmd.Request) != cmd.RequestHash {
		return e, errors.New("workflow request hash mismatch")
	}
	if err := decode(cmd.Request, &e); err != nil {
		return e, err
	}
	restore(e.Inputs)
	if e.Key != cmd.EffectKey || e.Path != cmd.Path {
		return e, ErrStale
	}
	return e, nil
}

func (c *Coordinator) claim(ctx context.Context, id Run, adapter Adapter) (Claim, bool, error) {
	var claim Claim
	err := c.Store.WorkflowWrite(ctx, id.Root, func(q *gen.Queries) error {
		r, err := q.GetWorkflowRun(ctx, id.ID)
		if err != nil {
			return err
		}
		if r.Root != string(id.Root) {
			return ErrStale
		}
		cmds, err := q.OpenWorkflowCommands(ctx, id.ID)
		if err != nil {
			return err
		}
		now := c.now()
		for _, cmd := range cmds {
			check := (cmd.Status == "claimed" || cmd.Status == "checking") && cmd.Expires <= now
			if !check && cmd.Status != "pending" {
				continue
			}
			e, err := request(cmd)
			if err != nil {
				return err
			}
			if check && cmd.AgentRequest != "" {
				continue
			}
			if check && e.TaskAgent() && (e.Deadline == 0 || now < e.Deadline) {
				if _, active := c.readers.Load(e.Key); active {
					continue
				}
			}
			candidate := Claim{Run: id, Version: version(r), Effect: e, Generation: cmd.Generation + 1, Reconcile: check}
			status := "checking"
			if !check {
				status = "claimed"
				if _, err = current(ctx, q, id); err != nil {
					return err
				}
				if _, err = plan(ctx, q, r.Snapshot); err != nil {
					return err
				}
				s, err := checkpoint(r)
				if err != nil {
					return err
				}
				if err = allowed(ctx, q, r, s, e, now); err != nil {
					if errors.Is(err, ErrStale) {
						continue
					}
					return err
				}
				// An exclusive request may have been reserved just before a
				// new obligation arrived. Require another current observation
				// after any intervening receipt.
				if e.Guarded && (r.Blocked || len(cmds) != 1) {
					continue
				}
				if err = adapter.Admit(candidate); err != nil {
					continue
				}
			}
			_, err = q.ClaimWorkflowCommand(ctx, gen.ClaimWorkflowCommandParams{EffectKey: e.Key, Status: cmd.Status, Generation: cmd.Generation, NextStatus: status, Expires: now + lease.Milliseconds()})
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			claim = candidate
			return nil
		}
		return nil
	})
	return claim, claim.Generation != 0 && err == nil, err
}

// DispatchOne admits exactly one operation. No physical lock spans receiver
// I/O. Losing the receipt transaction leaves a reconciliation-only claim.
func (c *Coordinator) DispatchOne(ctx context.Context, id Run, a Adapter) (bool, error) {
	claim, ok, err := c.claim(ctx, id, a)
	if err != nil || !ok {
		return false, err
	}
	return true, c.perform(ctx, claim, a)
}

func (c *Coordinator) perform(ctx context.Context, claim Claim, a Adapter) error {
	var result Result
	if claim.Reconcile {
		result = a.Inspect(ctx, claim)
	} else {
		if claim.Effect.TaskAgent() {
			c.readers.Store(claim.Effect.Key, true)
			defer c.readers.Delete(claim.Effect.Key)
		}
		result = a.Execute(ctx, claim)
	}
	if result.merge != nil {
		// Shutdown can race with acquiring the task or SQLite writer lock.
		// Detach only the bounded local receipt commit, never the write.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
	}
	return c.finish(ctx, claim, result)
}

// Reconcile asks for new evidence for an unresolved receipt. Compare the
// inspection generation again at commit. Never call Execute on this path.
func (c *Coordinator) Reconcile(ctx context.Context, id Run, key string, a Adapter) error {
	var claim Claim
	err := c.Store.WorkflowWrite(ctx, id.Root, func(q *gen.Queries) error {
		cmd, err := q.WorkflowCommand(ctx, key)
		if err != nil {
			return err
		}
		r, err := q.GetWorkflowRun(ctx, id.ID)
		if err != nil {
			return err
		}
		if cmd.RunID != id.ID || r.Root != string(id.Root) {
			return ErrStale
		}
		if cmd.Status != "inspection" {
			now := c.now()
			if (cmd.Status != "checking" && cmd.Status != "claimed") || cmd.Expires > now {
				return ErrStale
			}
			// No session can start before coordination commits its request.
			// A crash before that transaction leaves only an expired claim.
			// Release it under the same writer lock as reservation. Once a
			// request exists only its own delivery path may continue it.
			e, err := request(cmd)
			if err != nil {
				return err
			}
			if r.Executor == "engine" && e.TaskAgent() && cmd.Status == "claimed" {
				status := "retired"
				if r.Active && !cmd.Superseded {
					if _, err := current(ctx, q, id); err == nil {
						status = "pending"
					} else if !errors.Is(err, ErrStale) {
						return err
					}
				}
				n, err := q.ResolveUnreservedAgent(ctx, gen.ResolveUnreservedAgentParams{EffectKey: key, Generation: cmd.Generation, NextStatus: status})
				if err != nil {
					return err
				}
				if n == 1 {
					if status == "pending" {
						return c.observeUnsentReader(ctx, q, r, e)
					}
					return nil
				}
				// Reservation may have raced the host's receipt lookup.
				// Keep the accepted generation valid until its callback settles.
				work, err := q.GetCoordinationWork(ctx, cmd.AgentRequest)
				if err != nil || work.Phase != "finished" {
					return err
				}
			}
			cmd, err = q.ClaimWorkflowCommand(ctx, gen.ClaimWorkflowCommandParams{EffectKey: key, Status: cmd.Status, Generation: cmd.Generation, NextStatus: "checking", Expires: now + lease.Milliseconds()})
			if err != nil {
				return err
			}
		}
		e, err := request(cmd)
		if err != nil {
			return err
		}
		claim = Claim{Run: id, Version: version(r), Effect: e, Generation: cmd.Generation, Reconcile: true}
		return nil
	})
	if err != nil {
		return err
	}
	if claim.Generation == 0 {
		return nil
	}
	return c.finish(ctx, claim, a.Inspect(ctx, claim))
}

func (c *Coordinator) finish(ctx context.Context, claim Claim, result Result) error {
	return c.Store.WorkflowWrite(ctx, claim.Root, func(q *gen.Queries) error {
		cmd, err := q.WorkflowCommand(ctx, claim.Effect.Key)
		if err != nil {
			return err
		}
		if cmd.RunID != claim.ID || cmd.Generation != claim.Generation || cmd.Status != "claimed" && cmd.Status != "checking" && cmd.Status != "inspection" {
			return ErrStale
		}
		r, err := q.GetWorkflowRun(ctx, claim.ID)
		if err != nil {
			return err
		}
		if r.Root != string(claim.Root) {
			return ErrStale
		}
		if r.Executor == "engine" && claim.Effect.TaskAgent() && !result.Unknown && result.Failure == "" {
			w, err := q.GetCoordinationWork(ctx, cmd.AgentRequest)
			if err != nil || w.Phase != "finished" || w.Outcome != "completed" || cmd.ResultTurn != w.TargetTurnID {
				return ErrStale
			}
			if _, err = ownedAgent(ctx, q, claim.Run, cmd, w); err != nil {
				return err
			}
			if cmd.ResultTurn == "" || cmd.ResultJson == "" {
				return ErrStale
			}
			p, err := plan(ctx, q, r.Snapshot)
			if err != nil {
				return err
			}
			e, err := request(cmd)
			if err != nil {
				return err
			}
			saved := submission(claim.Run, e, p.EffectRole(e), cmd.ResultJson)
			if saved.Failure != "" || flow.Identity(saved.Value, saved.Pins) != flow.Identity(result.Value, result.Pins) {
				return ErrStale
			}
		}
		if result.confirm != nil {
			confirmed, err := result.confirm(ctx, q)
			if err != nil {
				return err
			}
			if !confirmed {
				result = Result{Unknown: true}
			}
		}
		if claim.Effect.Name == "ao.present" && result.Failure == "" && !result.Unknown && r.Active && !cmd.Superseded {
			if err := settleOpening(ctx, q, r, c.now(), "completed", "Planning output presented for acceptance"); err != nil {
				return err
			}
		}
		reply := flow.Response{ConversationBlocked: result.conversationBlocked, Key: cmd.EffectKey, Received: c.now(), Result: result.Value, Issued: result.Issued, Failure: result.Failure, Retryable: result.NotAccepted || result.retryInspection}
		if claim.Effect.Name == "ao.merge" && r.Executor == "engine" {
			if result.Unknown && cmd.Status == "inspection" {
				// No new evidence. Leave the original receipt and generation intact.
				return nil
			}
			if claim.Reconcile {
				var prior flow.Response
				if len(cmd.Receipt) > 0 {
					if err := decode(cmd.Receipt, &prior); err != nil {
						return err
					}
				}
				reply.Merge = prior.Merge
				if reply.Merge == nil {
					// Lost commit or an older host. No reliable dispatch time or reason.
					reply.Merge = &flow.MergeAttempt{Occurrence: claim.Effect.Occurrence, Outcome: flow.MergeUnknown, Reason: "Original merge response unavailable"}
				}
			} else if result.merge != nil {
				reply.Merge = result.merge
				reply.Merge.At = reply.Received
			}
		}
		if result.retryUnsent && !result.Unknown && !claim.Reconcile && cmd.Generation == 1 && r.Active && !cmd.Superseded {
			if err := settle(ctx, q, cmd, "pending", "", reply); err != nil {
				return err
			}
			return c.observeUnsentReader(ctx, q, r, claim.Effect)
		}
		if result.Unknown || result.NotAccepted && result.Failure == "" {
			status := "inspection"
			if cmd.Status == "claimed" && reply.Merge == nil {
				status = "claimed"
			}
			return settle(ctx, q, cmd, status, "", reply)
		}
		if err = settle(ctx, q, cmd, "settled", "", reply); err != nil {
			return err
		}
		if claim.Effect.Session == "reuse" && result.Failure != "" && cmd.AgentRequest != "" {
			n, err := q.ReleaseUndeliveredAgent(ctx, gen.ReleaseUndeliveredAgentParams{
				EffectKey: cmd.EffectKey, Generation: cmd.Generation,
				ClientMessageID: domain.CoordinationWorkDeliveryID(cmd.AgentRequest),
			})
			if err != nil || n == 1 && cmd.Superseded {
				return err
			}
		}
		_, err = current(ctx, q, claim.Run)
		if errors.Is(err, ErrStale) || !r.Active {
			return nil
		}
		if err != nil {
			return err
		}
		s, err := checkpoint(r)
		if err != nil {
			return err
		}
		p, err := plan(ctx, q, r.Snapshot)
		if err != nil {
			return err
		}
		return c.observe(ctx, q, r, s, p, Observation{Hold: s.Hold, Pins: result.Pins}, "receipt/"+reply.Key, []flow.Response{reply})
	})
}

// With the proven-unsent command back in pending, the reducer can
// retire a reader whose PR binding began draining during the claim.
// Record this in the same transaction, even if no more SCM facts arrive.
func (c *Coordinator) observeUnsentReader(ctx context.Context, q *gen.Queries, r gen.WorkflowRun, e flow.Effect) error {
	if !e.TaskAgent() {
		return nil
	}
	s, err := checkpoint(r)
	if err != nil || s.ReaderCurrent(e) {
		return err
	}
	p, err := plan(ctx, q, r.Snapshot)
	if err != nil {
		return err
	}
	return c.observe(ctx, q, r, s, p, Observation{Hold: s.Hold}, "unsent/"+e.Key, nil)
}

func settle(ctx context.Context, q *gen.Queries, cmd gen.WorkflowCommand, status, decision string, reply flow.Response) error {
	b, err := encode(reply)
	if err != nil {
		return err
	}
	n, err := q.SettleWorkflowCommand(ctx, gen.SettleWorkflowCommandParams{EffectKey: cmd.EffectKey, Status: cmd.Status, Generation: cmd.Generation, NextStatus: status, Receipt: b, DecisionID: sql.NullString{String: decision, Valid: decision != ""}})
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrStale
	}
	return nil
}

type Decision struct {
	Key, RequestID, Evidence, Choice, Notes string
	Revision                                int64
}

func (c *Coordinator) Decide(ctx context.Context, id Run, d Decision) error {
	if caller.HasAgentScope(ctx) || caller.From(ctx) != "" || c.Human == nil || d.RequestID == "" {
		return ErrStale
	}
	actor, err := c.Human(ctx, id)
	if err != nil {
		return err
	}
	if strings.TrimSpace(actor) == "" {
		return ErrStale
	}
	return c.Store.WorkflowWrite(ctx, id.Root, func(q *gen.Queries) error {
		r, err := current(ctx, q, id)
		if err != nil {
			return err
		}
		cmd, err := q.WorkflowCommand(ctx, d.Key)
		if err != nil {
			return err
		}
		if cmd.RunID != id.ID || cmd.Revision != d.Revision {
			return ErrStale
		}
		e, err := request(cmd)
		if err != nil {
			return err
		}
		if e.Kind != "human" || !e.MatchesEvidence() || d.Evidence != e.Evidence || !slices.Contains(e.Choices, d.Choice) || slices.Contains(e.RequireNotes, d.Choice) && strings.TrimSpace(d.Notes) == "" {
			return ErrStale
		}
		value := flow.Ref{Kind: "Decision", ID: e.Key, Fields: flow.Record{"choice": d.Choice, "notes": d.Notes, "actor": actor, "evidence": d.Evidence}}
		if cmd.Status == "settled" {
			var old flow.Response
			if err = decode(cmd.Receipt, &old); err != nil {
				return err
			}
			ref, ok := old.Result.(flow.Ref)
			if !ok || cmd.DecisionID.String != d.RequestID || ref.Fields["actor"] != actor || ref.Fields["choice"] != d.Choice || ref.Fields["notes"] != d.Notes {
				return ErrStale
			}
			return nil
		}
		if cmd.Status != "gate" {
			return ErrStale
		}
		s, err := checkpoint(r)
		if err != nil {
			return err
		}
		if !s.GateSourceCurrent(e) {
			return ErrStale
		}
		if r.Executor == "engine" {
			if err = checkPRHeads(ctx, q, id.Root, e.Subjects); err != nil {
				return err
			}
		}
		if err = allowed(ctx, q, r, s, e, c.now()); err != nil {
			return err
		}
		p, err := plan(ctx, q, r.Snapshot)
		if err != nil {
			return err
		}
		reply := flow.Response{Key: e.Key, Received: c.now(), Result: value}
		if err = settle(ctx, q, cmd, "settled", d.RequestID, reply); err != nil {
			return err
		}
		if err = c.observe(ctx, q, r, s, p, Observation{}, "decision/"+d.RequestID, []flow.Response{reply}); err != nil {
			return err
		}
		next, err := q.GetWorkflowRun(ctx, id.ID)
		if err != nil {
			return err
		}
		state, err := checkpoint(next)
		if err != nil {
			return err
		}
		if state.Pending[e.Path].Key == e.Key {
			return fmt.Errorf("invalid decision for %s", e.Path)
		}
		return nil
	})
}
