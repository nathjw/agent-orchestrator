package workflow

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

type AgentRun struct {
	HandlerExits   []*flow.ExitEvidence `json:"handlerExits,omitempty"`
	Exit           *flow.ExitEvidence   `json:"exit,omitempty"`
	WorkflowRef    string               `json:"workflowRef"`
	Lifecycle      string               `json:"lifecycle"`
	Active         bool                 `json:"active"`
	CurrentEpoch   bool                 `json:"currentEpoch"`
	GraphAvailable bool                 `json:"graphAvailable"`
	Partial        bool                 `json:"partial"`
	Outcome        string               `json:"outcome,omitempty"`
	Blockers       []string             `json:"blockers,omitempty"`
	Steps          []AgentStep          `json:"steps"`
}

type AgentStep struct {
	Merge        *MergeEvidence `json:"merge,omitempty"`
	Session      string         `json:"session,omitempty"`
	Conversation string         `json:"conversation,omitempty"`
	Node         string         `json:"node,omitempty"`
	Name         string         `json:"name,omitempty"`
	Kind         string         `json:"kind,omitempty"`
	Round        int            `json:"round,omitempty"`
	Status       string         `json:"status"`
	Attempt      int            `json:"attempt,omitempty"`
}

// Use only pinned structural names and recorded statuses. Neither raw wait
// reasons nor command paths are safe (they may include input or PR data).
func (c *Coordinator) InspectAgentRun(ctx context.Context, root domain.SessionID) (AgentRun, error) {
	var out AgentRun
	err := c.Store.WorkflowRead(ctx, func(q *gen.Queries) error {
		target, err := q.GetSession(ctx, root)
		if err != nil || target.ProjectID == nil || target.TaskParentID.Valid || store.AuthorizeWorkflowAgent(ctx, q, *target.ProjectID) != nil {
			return store.ErrWorkflowScope
		}
		owner, err := q.WorkflowOwner(ctx, root)
		if err != nil || owner.Root != string(root) || owner.Executor != "engine" || owner.RunID == "" {
			return ErrStale
		}
		row, _, task, err := pinnedRun(ctx, q, root, owner)
		if err != nil {
			return ErrStale
		}
		state, err := checkpoint(row)
		if err != nil {
			return ErrStale
		}
		out = AgentRun{WorkflowRef: owner.WorkflowRef, Lifecycle: task.Lifecycle, Active: row.Active, CurrentEpoch: row.Epoch == task.Epoch, Outcome: state.Outcome, Steps: []AgentStep{}}
		if !row.Active {
			out.Exit = state.Exit
		}
		if owner.Problem != "" {
			out.Blockers = append(out.Blockers, "Workflow requires operator inspection")
		}
		if state.Hold != "" {
			out.Blockers = append(out.Blockers, "Workflow on hold")
		}
		if len(state.Failures) > 0 {
			out.Blockers = append(out.Blockers, "Step failure recorded")
		}
		for _, path := range slices.Sorted(maps.Keys(state.HandlerExits)) {
			out.HandlerExits = append(out.HandlerExits, state.HandlerExits[path])
		}
		var plan flow.Plan
		nodes := map[string]flow.RunNode{}
		if raw, e := q.WorkflowGraph(ctx, owner.Snapshot); e == nil {
			plan = c.inspectionPlans.Load(raw, owner.Snapshot)
			if topo := plan.Topology(); topo != nil {
				if topo.Root != owner.WorkflowRef {
					return ErrStale
				}
				out.GraphAvailable = true
				for _, n := range topo.Nodes {
					nodes[n.ID] = n
				}
			}
		}
		cmds, err := q.WorkflowInspectionCommands(ctx, gen.WorkflowInspectionCommandsParams{Run: row.ID, WindowSize: historyWindow + 1})
		if err != nil {
			return ErrStale
		}
		var window Inspection
		cmds = recentRows(&window, cmds, func(cmd gen.WorkflowCommand) bool { return cmd.Status == "settled" || cmd.Status == "retired" })
		out.Partial = window.Truncated || !out.GraphAvailable
		stepAt := func(path string) AgentStep {
			loc := plan.Location(path)
			n := nodes[loc.Node]
			name := n.Name
			if name == "" {
				name = n.Binding
			}
			return AgentStep{Node: n.ID, Kind: n.Kind, Name: name, Round: loc.Round}
		}
		agents, err := inspectionAgents(ctx, q, row.Root, cmds)
		if err != nil {
			return err
		}
		prs, err := q.ListPRsBySession(ctx, root)
		if err != nil {
			return ErrStale
		}
		possible, err := possibleMergeWrites(ctx, q, row.Root, "")
		if err != nil {
			return ErrStale
		}
		rounds := newReviewRounds(out.Partial)
		for _, cmd := range cmds {
			e, err := request(cmd)
			if err != nil {
				out.Partial = true
				continue
			}
			step := stepAt(e.Path)
			if round := rounds.observe(e, state); round > 0 {
				step.Round = round
			}
			if e.Name == "ao.merge" {
				var view StepView
				step.Merge = inspectMerge(cmd, e, view.recordedReceipt(cmd), prs, possible, c.now())
			}
			step.Session = e.Session
			if e.TaskAgent() {
				step.Conversation = inspectConversation(Run{Root: root, ID: row.ID}, e, cmd, agents[cmd.AgentRequest]).State
			}
			step.Status, step.Attempt = cmd.Status, e.Attempt
			switch {
			// A superseded request may already have been accepted. The
			// receipt still blocks progress until its status is known.
			case cmd.Status == "inspection":
				if out.CurrentEpoch {
					out.Blockers = append(out.Blockers, "A person must inspect an uncertain receipt")
				} else {
					step.Status = "unknown"
				}
			case cmd.Status == "checking":
				out.Blockers = append(out.Blockers, "Checking an uncertain receipt")
			case cmd.Superseded || (e.TaskAgent() || e.Name == "ao.submitReview") && slices.ContainsFunc(e.Subjects, func(sub flow.Subject) bool {
				current, ok := state.Subjects[sub.Scope]
				return ok && current != sub
			}):
				step.Status = "superseded"
			case cmd.Status == "gate":
				step.Kind = "human"
				if !out.GraphAvailable || !out.CurrentEpoch || !e.MatchesEvidence() || !state.GateSourceCurrent(e) || checkPRHeads(ctx, q, root, e.Subjects) != nil || allowed(ctx, q, row, state, e, c.now()) != nil {
					step.Status = "blocked"
					out.Blockers = append(out.Blockers, "Decision evidence unavailable or stale")
				} else {
					step.Status = "awaiting human decision"
					out.Blockers = append(out.Blockers, "A person must decide in Run")
				}
			case step.Conversation == "unconfirmed":
				step.Status = "unknown"
			case step.Conversation == "blocked":
				step.Status = "blocked"
			case state.Replies[e.Key].Failure != "":
				step.Status = "failed"
			}
			out.Steps = append(out.Steps, step)
		}
		var waits []flow.Transition
		if raw, e := q.WorkflowStatus(ctx, row.ID); e != nil || json.Unmarshal([]byte(raw), &waits) != nil {
			out.Partial = true
		}
		for _, w := range waits {
			if w.Reason == flow.MergeIntervention {
				out.Blockers = append(out.Blockers, "Merge needs human intervention")
			}
			step := stepAt(w.Path)
			switch step.Kind {
			case "wait":
				step.Status = "waiting"
			case "watch":
				// A failed or unknown observation can block settlement
				// before the handler issues any command.
				fact, ok := state.Facts[w.Key]
				if !ok || fact.Name != step.Name {
					out.Partial = true
					continue
				}
				if fact.Check.State != flow.Failed && fact.Check.State != flow.Unknown {
					continue
				}
				step.Status = string(fact.Check.State)
				out.Blockers = append(out.Blockers, step.Name+" check "+step.Status)
			default:
				continue
			}
			out.Steps = append(out.Steps, step)
		}
		return nil
	})
	if err != nil {
		return AgentRun{}, err
	}
	return out, nil
}
