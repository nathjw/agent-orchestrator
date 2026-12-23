package workflow

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"time"

	core "github.com/aoagents/agent-orchestrator/backend/internal/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// The trusted exchange owns attribution. The payload cannot supply a key,
// a price, a target, or any of the receipt's routing fields.
type readerReply struct {
	Binding, Output  string
	Payload, Failure string
	Retryable        bool
}
type readerUsage struct {
	Input, Output *int64
	USD           *float64
}

func (a *Implementation) readerBinding(e flow.Effect, pass string) string {
	// Effect includes the full invocation path, node, attempt, subject versions
	// and immutable Head. The snapshot includes the resolved profile.
	return flow.Identity(a.Run, a.Plan.Digest(), e, pass)
}

var errReaderPreflight = errors.New("reader refused before dispatch")

// A continuation, a new dispatch barrier or another branch's signal can
// defer new commands without revoking an already admitted exchange.
func (a *Implementation) readerRevoked(ctx context.Context, c Claim) error {
	if err := a.Authorize(ctx, c); err != nil {
		return err
	}
	return a.Coordinator.Store.WorkflowWrite(ctx, c.Root, func(q *gen.Queries) error {
		row, err := current(ctx, q, c.Run)
		if err != nil {
			return err
		}
		cmd, err := q.WorkflowCommand(ctx, c.Effect.Key)
		if err != nil {
			return err
		}
		if cmd.RunID != c.ID || cmd.Superseded || cmd.Status != "claimed" || cmd.Generation != c.Generation || row.Epoch != c.Epoch || row.Snapshot != a.Plan.Digest() {
			return ErrStale
		}
		s, err := checkpoint(row)
		if err != nil {
			return err
		}
		return stillCurrent(ctx, q, row, s, c.Effect, a.Coordinator.now())
	})
}

// Recheck admission after materialising potentially slow Git inputs. A second
// executor cannot send, even if it possesses the exact same generation.
func (a *Implementation) reserveReader(ctx context.Context, c Claim, pass string) error {
	if _, err := a.check(ctx, c); err != nil {
		return errors.Join(errReaderPreflight, err)
	}
	return a.reserveCheckedReader(ctx, c, pass)
}

func (a *Implementation) reserveCheckedReader(ctx context.Context, c Claim, pass string) error {
	e := c.Effect
	r := a.Plan.Role(e.Name)
	return a.Coordinator.Store.WorkflowWrite(ctx, c.Root, func(q *gen.Queries) error {
		row, err := current(ctx, q, c.Run)
		if err != nil {
			return err
		}
		cmd, err := q.WorkflowCommand(ctx, e.Key)
		if err != nil {
			return err
		}
		original, err := request(cmd)
		if err != nil || cmd.Generation != c.Generation || cmd.RunID != c.ID || cmd.Status != "claimed" || row.Policy != c.Policy || row.Snapshot != a.Plan.Digest() || !reflect.DeepEqual(original, e) {
			return ErrStale
		}
		// Retirement can race the preceding check. Only an absent reservation
		// proves another executor did not already start this same claim.
		if cmd.Superseded {
			if _, err := q.WorkflowReader(ctx, e.Key); errors.Is(err, sql.ErrNoRows) {
				return errors.Join(errReaderPreflight, ErrStale)
			} else if err != nil {
				return err
			}
			return ErrStale
		}
		s, err := checkpoint(row)
		if err != nil {
			return err
		}
		if err = allowed(ctx, q, row, s, e, a.Coordinator.now()); err != nil {
			return errors.Join(errReaderPreflight, err)
		}
		if (s.Facts[e.Occurrence].Name == "ao.reviewTarget") != (pass != "") {
			return ErrStale
		}
		if pass != "" {
			key := strings.TrimPrefix(pass, core.WorkflowPrefix)
			ref, ok := s.Replies[key].Result.(flow.Ref)
			if !ok || ref.Kind != "ReviewPass" || ref.ID != pass || !reflect.DeepEqual(ref.Fields["head"], e.Inputs["head"]) {
				return ErrStale
			}
		}
		n, err := q.ReserveWorkflowReader(ctx, gen.ReserveWorkflowReaderParams{EffectKey: e.Key, Binding: a.readerBinding(e, pass), Pass: pass, Harness: r.Harness, Model: r.Model})
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrStale
		}
		return nil
	})
}

// Receipt and usage can arrive independently, including after cancellation.
// Only fill missing values. A conflicting duplicate cannot replace evidence.
func (a *Implementation) recordReader(ctx context.Context, e flow.Effect, pass string, reply *readerReply, usage readerUsage) error {
	binding := a.readerBinding(e, pass)
	return a.Coordinator.Store.WorkflowWrite(ctx, a.Run.Root, func(q *gen.Queries) error {
		row, err := q.WorkflowReader(ctx, e.Key)
		if err != nil {
			return err
		}
		if binding != row.Binding || pass != row.Pass {
			return ErrStale
		}
		update := gen.RecordWorkflowReaderParams{EffectKey: e.Key, Binding: binding, Reply: row.Reply, InputTokens: row.InputTokens, OutputTokens: row.OutputTokens, CostUsd: row.CostUsd}
		if reply != nil {
			if reply.Binding != binding {
				return ErrStale
			}
			raw, err := json.Marshal(reply)
			if err != nil {
				return err
			}
			if row.Reply != nil && !bytes.Equal(row.Reply, raw) {
				return ErrStale
			}
			update.Reply = raw
		}
		if usage.USD != nil {
			cost := *usage.USD
			if cost < 0 || math.IsNaN(cost) || math.IsInf(cost, 0) || row.CostUsd.Valid && row.CostUsd.Float64 != cost {
				return ErrStale
			}
			update.CostUsd = sql.NullFloat64{Float64: cost, Valid: true}
		}
		for dest, value := range map[*sql.NullInt64]*int64{&update.InputTokens: usage.Input, &update.OutputTokens: usage.Output} {
			if value != nil {
				if *value < 0 || dest.Valid && dest.Int64 != *value {
					return ErrStale
				}
				*dest = sql.NullInt64{Int64: *value, Valid: true}
			}
		}
		if bytes.Equal(update.Reply, row.Reply) && update.InputTokens == row.InputTokens && update.OutputTokens == row.OutputTokens && update.CostUsd == row.CostUsd {
			return nil
		}
		if err = q.RecordWorkflowReader(ctx, update); err != nil {
			return err
		}
		if update.CostUsd.Valid && !row.CostUsd.Valid {
			return store.ObserveReaderSpend(ctx, q, a.Run.Root)
		}
		return nil
	})
}

func (a *Implementation) lookupReader(ctx context.Context, e flow.Effect, expectedPass string) Result {
	var reply readerReply
	err := a.Coordinator.Store.WorkflowWrite(ctx, a.Run.Root, func(q *gen.Queries) error {
		row, err := q.WorkflowReader(ctx, e.Key)
		if err != nil {
			return err
		}
		if expectedPass != "" && row.Pass != expectedPass || row.Binding != a.readerBinding(e, row.Pass) || json.Unmarshal(row.Reply, &reply) != nil || reply.Binding != row.Binding {
			return ErrStale
		}
		return nil
	})
	if err != nil {
		return Result{Unknown: true, Failure: "reader acceptance unconfirmed"}
	}
	return a.validateReader(e, reply)
}

func (a *Implementation) validateReader(e flow.Effect, reply readerReply) Result {
	if reply.Failure != "" {
		return Result{Failure: reply.Failure, NotAccepted: reply.Retryable}
	}
	return submission(a.Run, e, a.Plan.Role(e.Name), reply.Payload)
}

// Do not let a cancelled worker lose evidence that has already arrived.
func (a *Implementation) acceptReader(ctx context.Context, e flow.Effect, pass string, reply readerReply, usage readerUsage) Result {
	reply.Binding = a.readerBinding(e, pass)
	out := a.validateReader(e, reply)
	if out.Failure != "" {
		reply.Payload = ""
		reply.Failure = out.Failure
		reply.Retryable = out.NotAccepted
	}
	reply.Output = readerOutput(out)
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := a.recordReader(save, e, pass, &reply, usage); err != nil {
		return Result{Unknown: true, Failure: "reader receipt could not be verified"}
	}
	return out
}

// Match the validated result (including any sealed document bytes) again at
// settlement. Even two individually valid replies cannot trade places.
func readerOutput(out Result) string {
	return flow.Identity(out.Value, out.Issued, out.Pins, out.Failure, out.NotAccepted)
}

func verifyReaderResult(ctx context.Context, q *gen.Queries, run gen.WorkflowRun, cmd gen.WorkflowCommand, c Claim, out Result) error {
	original, err := request(cmd)
	if err != nil || !reflect.DeepEqual(original, c.Effect) {
		return ErrStale
	}
	row, err := q.WorkflowReader(ctx, cmd.EffectKey)
	if err == sql.ErrNoRows && out.Failure != "" {
		// A preflight refusal can precede the exchange reservation.
		return nil
	}
	if err != nil {
		return err
	}
	var saved readerReply
	if row.Binding != flow.Identity(c.Run, run.Snapshot, original, row.Pass) || json.Unmarshal(row.Reply, &saved) != nil || saved.Binding != row.Binding || saved.Output != readerOutput(out) {
		return ErrStale
	}
	return nil
}
