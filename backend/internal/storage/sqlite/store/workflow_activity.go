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
func (s *Store) WorkflowActivity(ctx context.Context, id domain.ProjectID, in WorkflowActivityRequest) (WorkflowActivityPage, error) {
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
					topology := load(row.Snapshot).Topology()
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
				paths, err := q.WorkflowParticipation(ctx, row.ID)
				if err != nil || len(paths) > 4096 {
					page.Incomplete = true
				}
				item.Calls = matchingInvocations(plan, paths, matches)
				if len(item.Calls) > 64 {
					page.Incomplete = true
					item.Calls = item.Calls[:64]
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

// A pinned but unreached call (for example after rejection) is not a
// participation. Multiple receipts inside one dynamic call count once.
func matchingInvocations(plan flow.Plan, paths []string, matches func(string) bool) []string {
	var calls []string
	seen := map[string]bool{}
	for _, path := range paths {
		for _, call := range plan.Invocations(path) {
			if seen[call.Path] || !matches(call.Ref) {
				continue
			}
			seen[call.Path] = true
			calls = append(calls, call.Label)
			if len(calls) > 64 {
				return calls
			}
		}
	}
	return calls
}
