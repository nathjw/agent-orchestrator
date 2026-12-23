package workflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

type ReaderUsage struct {
	Harness string   `json:"harness"`
	Model   string   `json:"model"`
	Input   *int64   `json:"inputTokens,omitempty"`
	Output  *int64   `json:"outputTokens,omitempty"`
	USD     *float64 `json:"costUSD,omitempty"`
}
type StepView struct {
	Usage        *ReaderUsage `json:"usage,omitempty"`
	Path         string       `json:"path"`
	Name         string       `json:"name"`
	Status       string       `json:"status"`
	Attempt      int          `json:"attempt"`
	Revision     int64        `json:"revision"`
	Key          string       `json:"key,omitempty"`
	Evidence     string       `json:"evidence,omitempty"`
	Choices      []string     `json:"choices,omitempty"`
	RequireNotes []string     `json:"requireNotes,omitempty"`
	Detail       string       `json:"detail,omitempty"`
	Target       string       `json:"target,omitempty"`
}
type Inspection struct {
	Run      string     `json:"run"`
	Revision int64      `json:"revision"`
	Steps    []StepView `json:"steps"`
	Outcome  string     `json:"outcome,omitempty"`
	Blockers []string   `json:"blockers,omitempty"`
}
type GateInput struct {
	Run       string `json:"run"`
	Revision  int64  `json:"revision"`
	Key       string `json:"key"`
	Evidence  string `json:"evidence"`
	RequestID string `json:"requestId"`
	Choice    string `json:"choice"`
	Notes     string `json:"notes,omitempty"`
}

func (c *Coordinator) InspectRun(ctx context.Context, root domain.SessionID, in *GateInput) (Inspection, error) {
	var out Inspection
	if caller.HasAgentScope(ctx) || caller.From(ctx) != "" {
		return out, ErrStale
	}
	owner, err := c.Store.WorkflowOwner(ctx, root)
	if err != nil {
		return out, err
	}
	if owner.Executor != "engine" || owner.RunID == "" {
		return out, ErrStale
	}
	id := Run{Root: root, ID: owner.RunID}
	if in != nil {
		if in.Run != id.ID || len(in.Notes) > 16384 || len(in.RequestID) > 200 {
			return out, ErrStale
		}
		// The control listener authenticates the client, not a named individual.
		control := Coordinator{Store: c.Store, Clock: c.Clock, Human: func(context.Context, Run) (string, error) { return "daemon-control", nil }}
		if err = control.Decide(ctx, id, Decision{Key: in.Key, RequestID: in.RequestID, Evidence: in.Evidence, Revision: in.Revision, Choice: in.Choice, Notes: in.Notes}); err != nil {
			return out, err
		}
	}
	err = c.Store.WorkflowWrite(ctx, root, func(q *gen.Queries) error {
		row, err := q.GetWorkflowRun(ctx, id.ID)
		if err != nil {
			return err
		}
		if row.Root != string(root) {
			return ErrStale
		}
		state, err := checkpoint(row)
		if err != nil {
			return err
		}
		out = Inspection{Run: id.ID, Revision: row.Revision, Outcome: state.Outcome, Steps: []StepView{}}
		if owner.Problem != "" {
			out.Blockers = append(out.Blockers, owner.Problem)
		}
		for path, problem := range state.Failures {
			out.Blockers = append(out.Blockers, path+" "+problem)
		}
		cmds, err := q.WorkflowTimeline(ctx, id.ID)
		if err != nil {
			return err
		}
		for _, cmd := range cmds {
			e, err := request(cmd)
			if err != nil {
				return err
			}
			step := StepView{Path: e.Path, Name: e.Name, Attempt: e.Attempt, Revision: cmd.Revision, Status: cmd.Status}
			if e.Session == "fresh" {
				reader, err := q.WorkflowReader(ctx, e.Key)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				if err == nil {
					step.Usage = &ReaderUsage{Harness: reader.Harness, Model: reader.Model}
					if reader.CostUsd.Valid {
						step.Usage.USD = &reader.CostUsd.Float64
					}
					if reader.InputTokens.Valid {
						step.Usage.Input = &reader.InputTokens.Int64
					}
					if reader.OutputTokens.Valid {
						step.Usage.Output = &reader.OutputTokens.Int64
					}
				}
			}
			if cmd.Superseded && cmd.Status != "inspection" {
				step.Status = "superseded"
			}
			if step.Status == "inspection" {
				step.Detail = "Acceptance is unknown. Inspect the original request before taking action."
			}
			if e.Kind == "human" && e.Prompt != "" {
				step.Name = e.Prompt
			}
			if f, ok := state.Facts[e.Occurrence]; ok {
				step.Target = strings.TrimSpace(f.Check.PRURL + " " + f.Check.HeadSHA)
			}
			// Batches have no single check target, and later snapshots may
			// have retired the original feedback fact. Keep the command's
			// pinned heads visible instead of consulting today's PRs.
			if step.Target == "" {
				var targets []string
				for _, sub := range e.Subjects {
					if url, ok := strings.CutPrefix(sub.Scope, "pr/"); ok {
						targets = append(targets, url+" "+sub.Identity)
					}
				}
				step.Target = strings.Join(targets, ", ")
			}
			if step.Status == "gate" {
				step.Key, step.Evidence, step.Choices, step.RequireNotes = e.Key, e.Evidence, e.Choices, e.RequireNotes
				evidence := map[string]any{}
				for k, v := range e.Inputs {
					evidence[k] = v
					if ref, ok := v.(flow.Ref); ok && ref.Kind == "Artifact" {
						content, err := readPin(ctx, q, id.ID, ref.ID)
						if err != nil {
							return err
						}
						evidence[k] = map[string]string{"version": ref.ID, "content": string(content)}
					}
				}
				b, _ := json.MarshalIndent(evidence, "", "  ")
				step.Detail = string(b)
			} else if reply, ok := state.Replies[e.Key]; ok {
				if reply.Failure != "" {
					step.Detail = reply.Failure
				} else if e.Session == "fresh" || e.Kind == "human" || e.Name == "ao.present" {
					value := reply.Result
					if e.Name == "ao.present" {
						value = e.Inputs["file"]
					}
					if ref, ok := value.(flow.Ref); ok && ref.Kind == "Artifact" {
						b, err := readPin(ctx, q, id.ID, ref.ID)
						if err != nil {
							return err
						}
						step.Detail = string(b)
					} else {
						b, _ := json.MarshalIndent(value, "", "  ")
						step.Detail = string(b)
					}
				}
			}
			out.Steps = append(out.Steps, step)
		}
		if row.Item != "" {
			signals, err := q.WorkflowSignals(ctx, id.ID)
			if err != nil {
				return err
			}
			// Only one signal per run can have a delivery receipt. Show it
			// at its emission revision, even after the offer is consumed.
			for _, sig := range signals {
				if sig.Receipt == "" {
					continue
				}
				i := sort.Search(len(out.Steps), func(i int) bool { return out.Steps[i].Revision > sig.Revision })
				out.Steps = slices.Insert(out.Steps, i, StepView{
					Path: "$/signal/" + sig.Name, Name: sig.Name, Revision: sig.Revision,
					Status: "delivered", Attempt: 1,
				})
				break
			}
		}
		return nil
	})
	return out, err
}
