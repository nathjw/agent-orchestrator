package store

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

type WorkflowActivityRequest struct {
	Ref         string `json:"ref"`
	Runs        bool   `json:"runs"`
	AllVersions bool   `json:"allVersions,omitempty"`
	Cursor      string `json:"cursor,omitempty"`
}
type WorkflowActivityPage struct {
	Items      []WorkflowActivityItem `json:"items"`
	Next       string                 `json:"next,omitempty"`
	Incomplete bool                   `json:"incomplete,omitempty"`
}
type WorkflowActivityItem struct {
	Kind       string   `json:"kind"`
	ID         string   `json:"id"`
	Title      string   `json:"title,omitempty"`
	Status     string   `json:"status,omitempty"`
	Root       string   `json:"root"`
	Run        string   `json:"run,omitempty"`
	Historical bool     `json:"historical,omitempty"`
	Started    int64    `json:"started,omitempty"`
	Calls      []string `json:"calls,omitempty"`
}

// WorkflowActivity reads saved selections separately from executions. The SQL
// source-key filter is just a candidate search over canonical JSON. Confirm
// exact membership using the signed-off snapshot, never a current definition.
func (s *Store) WorkflowActivity(ctx context.Context, id domain.ProjectID, in WorkflowActivityRequest, callPaths func(gen.WorkflowRun) ([]string, error)) (WorkflowActivityPage, error) {
	page := WorkflowActivityPage{Items: []WorkflowActivityItem{}}
	if caller.HasAgentScope(ctx) || caller.From(ctx) != "" {
		return page, ErrWorkflowScope
	}
	if !domain.ValidWorkflowRevision(in.Ref) || len(in.Cursor) > 512 {
		return page, errors.New("invalid workflow activity request")
	}
	plans := map[string]flow.Plan{}
	err := s.WorkflowRead(ctx, func(q *gen.Queries) error {
		if err := workflowProject(ctx, q, id); err != nil {
			return err
		}
		load := func(snapshot string) flow.Plan {
			if plan, ok := plans[snapshot]; ok {
				return plan
			}
			raw, err := q.WorkflowGraph(ctx, snapshot)
			var plan flow.Plan
			if err == nil {
				plan, err = flow.Recompile(raw, snapshot)
			}
			if err != nil {
				page.Incomplete = true
				plan = flow.Plan{}
			}
			plans[snapshot] = plan
			return plan
		}
		key := strconv.Quote(in.Ref) + ":"
		if !in.Runs {
			kind, after, _ := strings.Cut(in.Cursor, "/")
			rows, err := q.WorkflowSavedPage(ctx, gen.WorkflowSavedPageParams{ProjectID: string(id), AfterKind: kind, AfterID: after, Ref: in.Ref, SourceKey: key})
			if err != nil {
				return err
			}
			if len(rows) > 20 {
				page.Next = rows[19].Kind + "/" + rows[19].ID
				rows = rows[:20]
			}
			for _, row := range rows {
				if !domain.ValidWorkflowRevision(row.Ref) {
					page.Incomplete = true
					continue
				}
				item := WorkflowActivityItem{ID: row.ID, Kind: row.Kind, Title: row.Title, Status: row.Status, Root: row.Ref, Run: row.RunID}
				if row.Ref != in.Ref {
					var topology *flow.Topology
					if row.Kind == "Project defaults" && row.Snapshot == "" {
						topology = defaultTopology(ctx, q, id, row.Ref)
					} else {
						topology = load(row.Snapshot).Topology()
					}
					if topology == nil || topology.Root != row.Ref {
						page.Incomplete = true
						continue
					}
					for _, node := range topology.Nodes {
						if node.Kind == "call" && node.Name == in.Ref {
							item.Calls = append(item.Calls, node.Binding+" · "+node.Name)
						}
					}
					if len(item.Calls) == 0 {
						continue
					}
				}
				page.Items = append(page.Items, item)
			}
			return nil
		}
		var before int64
		if in.Cursor != "" {
			n, err := strconv.ParseInt(in.Cursor, 10, 64)
			if err != nil || n <= 0 {
				return errors.New("invalid run cursor")
			}
			before = n
		}
		if in.AllVersions {
			key = `"` + flow.FamilyID(in.Ref) + "@"
		}
		rows, err := q.WorkflowRunPage(ctx, gen.WorkflowRunPageParams{ProjectID: &id, BeforeID: before, SourceKey: key})
		if err != nil {
			return err
		}
		if len(rows) > 20 {
			page.Next = strconv.FormatInt(rows[19].CursorID, 10)
			rows = rows[:20]
		}
		matches := func(ref string) bool {
			return ref == in.Ref || in.AllVersions && flow.FamilyID(ref) == flow.FamilyID(in.Ref)
		}
		for _, row := range rows {
			plan := load(row.Snapshot)
			graph := plan.Topology()
			if graph == nil {
				continue
			}
			item := WorkflowActivityItem{Kind: "Run", ID: row.Root, Run: row.ID, Title: row.DisplayName, Root: graph.Root, Historical: row.CurrentID != row.ID, Started: row.Started, Status: "Ended"}
			if row.Active {
				item.Status = "Active"
				if row.Blocked {
					item.Status = "Waiting"
				}
			}
			if slices.ContainsFunc(graph.Nodes, func(n flow.RunNode) bool { return n.Kind == "call" && matches(n.Name) }) {
				run, err := q.GetWorkflowRun(ctx, row.ID)
				if err != nil {
					return err
				}
				calls, complete := matchingInvocations(plan, run, callPaths, matches)
				item.Calls = calls
				if !complete {
					page.Incomplete = true
				}
			}
			if matches(item.Root) || len(item.Calls) > 0 {
				page.Items = append(page.Items, item)
			}
		}
		return ctx.Err()
	})
	return page, err
}

// Project defaults retain an exact published ref but no launch snapshot.
// Only resolve this one root. Historical selections never use the catalogue.
func defaultTopology(ctx context.Context, q *gen.Queries, id domain.ProjectID, ref string) *flow.Topology {
	docs, err := workflowDefinitions(ctx, q, id)
	if err != nil {
		return nil
	}
	for _, d := range docs {
		if d.Published && d.Ref == ref {
			var topology *flow.Topology
			_, err = flow.InspectWithChecks(d, docs, "", func(plan flow.Plan) error {
				topology = plan.Topology()
				return nil
			})
			if err == nil {
				return topology
			}
			break
		}
	}
	return nil
}

// Every ancestor has its own entry. Count just the call at this frame,
// retaining distinct occurrences across iterations and event handlers.
func matchingInvocations(plan flow.Plan, run gen.WorkflowRun, callPaths func(gen.WorkflowRun) ([]string, error), matches func(string) bool) ([]string, bool) {
	if callPaths == nil {
		return nil, false
	}
	paths, err := callPaths(run)
	if err != nil {
		return nil, false
	}
	var calls []string
	slices.Sort(paths)
	for _, path := range paths {
		for _, call := range plan.Invocations(path) {
			if call.Path == path && matches(call.Ref) {
				calls = append(calls, call.Label)
				if len(calls) > 64 {
					return calls[:64], false
				}
			}
		}
	}
	return calls, true
}
