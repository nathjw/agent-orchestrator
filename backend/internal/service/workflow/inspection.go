package workflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

type StepView struct {
	Location      flow.Location    `json:"location,omitempty"`
	Candidate     *DocumentVersion `json:"candidate,omitempty"`
	Previous      *DocumentVersion `json:"previous,omitempty"`
	Decision      *DecisionView    `json:"decision,omitempty"`
	Received      bool             `json:"received,omitempty"`
	Failed        bool             `json:"failed,omitempty"`
	Request       string           `json:"request,omitempty"`
	AgentSession  string           `json:"agentSession,omitempty"`
	AgentTurn     string           `json:"agentTurn,omitempty"`
	AgentSettings string           `json:"agentSettings,omitempty"`
	Path          string           `json:"path"`
	Name          string           `json:"name"`
	Status        string           `json:"status"`
	Attempt       int              `json:"attempt"`
	Revision      int64            `json:"revision"`
	Key           string           `json:"key,omitempty"`
	Evidence      string           `json:"evidence,omitempty"`
	Choices       []string         `json:"choices,omitempty"`
	RequireNotes  []string         `json:"requireNotes,omitempty"`
	Detail        string           `json:"detail,omitempty"`
	Target        string           `json:"target,omitempty"`
}
type Inspection struct {
	WorkflowRef string     `json:"workflowRef,omitempty"`
	Selection   []string   `json:"selection,omitempty"`
	Waits       []string   `json:"waits,omitempty"`
	Milestones  []string   `json:"milestones,omitempty"`
	Run         string     `json:"run"`
	Revision    int64      `json:"revision"`
	Steps       []StepView `json:"steps"`
	Outcome     string     `json:"outcome,omitempty"`
	Blockers    []string   `json:"blockers,omitempty"`
}
type GateInput struct {
	Operation string `json:"operation,omitempty" enum:"recheck"`
	Run       string `json:"run"`
	Revision  int64  `json:"revision"`
	Key       string `json:"key"`
	Evidence  string `json:"evidence"`
	RequestID string `json:"requestId"`
	Choice    string `json:"choice,omitempty"`
	Notes     string `json:"notes,omitempty"`
}

func agentLabel(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")
}

// Read the same effective roster and consent as the native services. A
// failed read must not hide the journal or imply that consent was granted.
func (c *Coordinator) selection(ctx context.Context, root domain.SessionID) []string {
	rec, ok, err := c.Store.GetSession(ctx, root)
	if err != nil || !ok {
		return []string{"Task settings unavailable"}
	}
	rows := []string{agentLabel("Lead", string(rec.Harness), rec.Metadata.Model, rec.Metadata.Effort)}
	if rec.TaskType.WithDefault() != domain.TaskImplementation {
		return rows
	}
	toggle := func(enabled bool) string {
		if enabled {
			return "on"
		}
		return "off"
	}
	merge := "unavailable"
	if policy, err := c.Store.TaskAutoMerge(ctx, root); err == nil {
		merge = toggle(policy.Enabled)
	}
	rows = append(rows, "Auto Review "+toggle(rec.AutoReviewEnabled)+" · Auto Merge "+merge)
	if c.Reviewers == nil {
		return rows
	}
	settings, err := c.Reviewers(ctx, root)
	if err != nil {
		return append(rows, "Reviewer settings unavailable")
	}
	for i, member := range settings.Reviewers {
		if member.Disabled {
			continue
		}
		label := "Additional reviewer"
		if i == 0 {
			label = "Primary reviewer"
		}
		rows = append(rows, agentLabel(label, string(member.Harness), member.AgentConfig.Model, member.AgentConfig.Effort))
	}
	return rows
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
		if in.Operation == "recheck" {
			if in.Choice != "" {
				return out, ErrStale
			}
			if err = c.recheck(ctx, id, *in); err != nil {
				return out, err
			}
		} else if in.Operation != "" {
			return out, ErrStale
		} else if err = control.Decide(ctx, id, Decision{Key: in.Key, RequestID: in.RequestID, Evidence: in.Evidence, Revision: in.Revision, Choice: in.Choice, Notes: in.Notes}); err != nil {
			return out, err
		}
	}
	selection := c.selection(ctx, root)
	// Decode the immutable graph outside the mutation transaction. Preserve
	// access to receipts even if a newer host cannot compile this snapshot.
	var graph flow.Plan
	if raw, e := c.Store.WorkflowGraph(ctx, owner.Snapshot); e == nil {
		graph, _ = flow.Recompile(raw, owner.Snapshot)
		if roles := graph.PanelRoles(); len(roles) > 0 {
			if publisher := graph.Publisher(); publisher.Approved() {
				selection = append(selection, "Approved GitHub publisher · @"+publisher.Login)
			} else {
				selection = append(selection, "No GitHub publisher approved")
			}
			selection = append(selection, "Shared worktree · Separate conversations · "+strings.Join(roles, " → "))
		} else if route, _ := graph.ImplementationRoute(); route == "ao.reviewBatch" {
			selection = append(selection, "Native review")
		}
	}
	err = c.Store.WorkflowWrite(ctx, root, func(q *gen.Queries) error {
		row, err := q.GetWorkflowRun(ctx, id.ID)
		if err != nil {
			return err
		}
		if row.Root != string(root) || row.Snapshot != owner.Snapshot {
			return ErrStale
		}
		state, err := checkpoint(row)
		if err != nil {
			return err
		}
		out = Inspection{WorkflowRef: owner.WorkflowRef, Selection: selection, Run: id.ID, Revision: row.Revision, Outcome: state.Outcome, Steps: []StepView{}}
		if owner.Problem != "" {
			out.Blockers = append(out.Blockers, owner.Problem)
		}
		for path, problem := range state.Failures {
			out.Blockers = append(out.Blockers, path+" "+problem)
		}
		slices.Sort(out.Blockers)
		cmds, err := q.WorkflowTimeline(ctx, id.ID)
		if err != nil {
			return err
		}
		if state.Hold != "" {
			out.Blockers = append(out.Blockers, state.Hold)
		}
		raw, err := q.WorkflowStatus(ctx, row.ID)
		if err != nil {
			return err
		}
		var waits []flow.Transition
		if err = json.Unmarshal([]byte(raw), &waits); err != nil {
			return err
		}
		for _, w := range waits {
			if w.Reason == flow.MergeIntervention {
				out.Blockers = append(out.Blockers, flow.MergeInterventionAction)
			}
			if w.Reason != "" && w.Reason != "unsettled" && w.Reason != "awaiting_response" && !slices.Contains(out.Waits, w.Reason) {
				out.Waits = append(out.Waits, w.Reason)
			}
		}
		for _, cmd := range cmds {
			e, err := request(cmd)
			if err != nil {
				return err
			}
			step := StepView{Location: graph.Location(e.Path), Path: e.Path, Name: e.Name, Attempt: e.Attempt, Revision: cmd.Revision, Status: cmd.Status}
			if e.Session == "fresh" {
				r := graph.Role(e.Name)
				if r.Agent != nil {
					step.AgentSettings = agentLabel(r.Harness, r.Agent.Model, r.Agent.Effort, r.Agent.AccountID)
				}
				if cmd.AgentRequest != "" {
					w, err := q.GetCoordinationWork(ctx, cmd.AgentRequest)
					if err != nil && !errors.Is(err, sql.ErrNoRows) {
						return err
					}
					step.AgentSession, step.AgentTurn = w.TargetSessionID, w.TargetTurnID
					if cmd.Status == "claimed" && w.Phase != "" {
						step.Status = w.Phase
					}
				}
			}
			if cmd.Superseded && cmd.Status != "inspection" && cmd.Status != "checking" {
				step.Status = "superseded"
			}
			if step.Status == "inspection" {
				step.Key, step.Evidence = e.Key, inspectionEvidence(cmd)
				if e.Session == "fresh" {
					e.Inputs, err = agentInputs(ctx, q, root, e.Inputs)
					if err != nil {
						return err
					}
				}
				b, _ := json.MarshalIndent(e, "", "  ")
				step.Request = string(b)
				step.Detail = "Acceptance is unknown. Inspect the original request before taking action."
				// An unresolved POST has a command receipt but no reducer reply.
				// Only surface known, credential-free publisher diagnostics.
				var pending flow.Response
				if e.Name == "ao.submitReview" && decode(cmd.Receipt, &pending) == nil {
					for _, reason := range []error{domain.ErrPublisherChanged, domain.ErrPublisherMissing, domain.ErrPublisherUnavailable, domain.ErrPublisherVerification} {
						if pending.Failure == reason.Error() {
							out.Blockers = append(out.Blockers, reason.Error())
						}
					}
				}
			}
			if e.Kind == "human" && e.Prompt != "" {
				step.Name = e.Prompt
			}
			if f, ok := state.Facts[e.Occurrence]; ok && e.Name != "ao.merge" && (e.Kind != "human" || f.Name != "ao.prOpened") {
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
			if e.Kind == "human" {
				step.Decision = decisionReceipt(cmd, e, state)
				for k, dest := range map[string]**DocumentVersion{"candidate": &step.Candidate, "previous": &step.Previous} {
					if ref, ok := e.Inputs[k].(flow.Ref); ok && ref.Kind == "Artifact" {
						content, err := readPin(ctx, q, id.ID, ref.ID)
						if err != nil {
							out.Blockers = append(out.Blockers, err.Error())
							step.Status = "missing evidence"
							continue
						}
						*dest = &DocumentVersion{ref.ID, string(content)}
					}
				}
			}
			if step.Status == "gate" && (!e.MatchesEvidence() || !state.GateSourceCurrent(e) || checkPRHeads(ctx, q, id.Root, e.Subjects) != nil) {
				step.Status = "stale"
				out.Blockers = append(out.Blockers, "Gate evidence changed. Wait for updated evidence before deciding.")
			}
			if step.Status == "gate" {
				step.Key, step.Evidence, step.Choices, step.RequireNotes = e.Key, e.Evidence, e.Choices, e.RequireNotes
				evidence := map[string]any{}
				for k, v := range e.Inputs {
					if k == "candidate" && step.Candidate != nil || k == "previous" && step.Previous != nil {
						continue
					}
					evidence[k] = v
					if ref, ok := v.(flow.Ref); ok && ref.Kind == "Artifact" {
						content, err := readPin(ctx, q, id.ID, ref.ID)
						if err != nil {
							return err
						}
						evidence[k] = map[string]string{"version": ref.ID, "content": string(content)}
					}
				}
				if len(evidence) > 0 {
					b, _ := json.MarshalIndent(evidence, "", "  ")
					step.Detail = string(b)
				}
			} else if reply, ok := state.Replies[e.Key]; ok {
				_, settled := state.Results[e.Path]
				step.Received = settled && step.Status == "settled" && reply.Failure == ""
				step.Failed = reply.Failure != "" || state.Failures[e.Path] != ""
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
							out.Blockers = append(out.Blockers, err.Error())
							step.Detail = err.Error()
						} else {
							step.Detail = string(b)
						}
					} else {
						b, _ := json.MarshalIndent(value, "", "  ")
						step.Detail = string(b)
					}
				}
			}
			if e.Name == "ao.merge" {
				var receipt flow.Response
				if len(cmd.Receipt) > 0 {
					if err := decode(cmd.Receipt, &receipt); err != nil {
						return err
					}
				}
				// Never display legacy provider error text. Only the typed
				// outcome is safe, including after positive reconciliation.
				if m := receipt.Merge; m != nil && m.Outcome != flow.MergeAccepted {
					step.Detail = m.Reason
					if m.At > 0 {
						step.Detail += " (" + time.UnixMilli(m.At).UTC().Format(time.RFC3339) + ")"
					}
				} else if receipt.Failure != "" || step.Status == "inspection" || step.Status == "checking" {
					step.Detail = "Original merge response unavailable"
				}
				if cmd.Status == "inspection" || cmd.Status == "checking" {
					step.Detail += ". No confirmed merge for this PR and head. " + flow.MergeLookupAction
					out.Blockers = append(out.Blockers, flow.MergeUnconfirmed+". "+flow.MergeLookupAction)
				} else if receipt.Merge != nil && receipt.Merge.Outcome == flow.MergeUnknown && receipt.Failure == "" && cmd.Status == "settled" {
					step.Detail += ". Merge confirmed on the original head."
				}
			}
			out.Steps = append(out.Steps, step)
		}
		signals, err := q.WorkflowSignals(ctx, id.ID)
		if err != nil {
			return err
		}
		for _, sig := range signals {
			if !slices.Contains(out.Milestones, sig.Name) {
				out.Milestones = append(out.Milestones, sig.Name)
			}
		}
		if row.Item != "" {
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
