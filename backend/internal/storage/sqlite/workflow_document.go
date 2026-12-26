package sqlite

import (
	"database/sql/driver"
	"encoding/json"
	"strings"

	sqlitedriver "modernc.org/sqlite"

	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// The task-agent cutover must distinguish draft YAML fields from quoted
// text and comments. Preserve any draft that the normal parser cannot read.
func init() {
	sqlitedriver.MustRegisterDeterministicScalarFunction("ao_workflow_references", 1,
		func(_ *sqlitedriver.FunctionContext, args []driver.Value) (driver.Value, error) {
			source, ok := args[0].(string)
			if !ok {
				return nil, nil
			}
			doc, err := workflow.Import(source)
			if err != nil {
				return nil, nil
			}
			// Only executable positions have workflow semantics. A record
			// in a prompt, type or input can also have a field named call.
			var refs struct {
				Obsolete bool     `json:"obsolete"`
				Fresh    bool     `json:"fresh"`
				Calls    []string `json:"calls"`
			}
			_, refs.Obsolete = doc.Fields["sourceScope"]
			// Match typed ports and expressions, not prose or unrelated keys.
			var scan func(any, bool)
			scan = func(v any, types bool) {
				switch x := v.(type) {
				case workflow.Record:
					for k, val := range x {
						if _, list := val.([]any); types && k == "enum" && list {
							continue
						}
						scan(val, types)
					}
				case []any:
					for _, val := range x {
						scan(val, types)
					}
				case string:
					if types {
						switch strings.TrimRight(x, "[]?") {
						case "Head", "Snapshot", "ReviewPass":
							refs.Obsolete = true
						}
					} else if x == "$ctx.source" || strings.HasPrefix(x, "$ctx.source.") {
						refs.Obsolete = true
					}
				}
			}
			for _, k := range []string{"inputs", "outputs", "types", "signals"} {
				scan(doc.Fields[k], true)
			}
			roles, _ := doc.Fields["roles"].(workflow.Record)
			refs.Fresh = len(roles) > 0
			for _, raw := range roles {
				role, _ := raw.(workflow.Record)
				scan(role["inputs"], true)
				scan(role["returns"], true)
			}
			var visit func(workflow.Record)
			visit = func(node workflow.Record) {
				for _, k := range []string{"with", "transform", "initial", "next", "if", "value", "end"} {
					scan(node[k], false)
				}
				scan(node["returns"], true)
				if node["action"] == "ao.reserveReview" || node["action"] == "ao.submitReview" || node["event"] == "ao.prOpened" || node["wait"] == "ao.prOpened" {
					refs.Obsolete = true
				}
				if node["session"] == "fresh" {
					refs.Fresh = true
				}
				if ref, ok := node["call"].(string); ok {
					refs.Calls = append(refs.Calls, ref)
				}
				for _, key := range []string{"steps", "watch", "parallel", "then", "else"} {
					children, _ := node[key].([]any)
					for _, child := range children {
						if step, ok := child.(workflow.Record); ok {
							visit(step)
						}
					}
				}
			}
			visit(doc.Fields)
			raw, err := json.Marshal(refs)
			return string(raw), err
		})
}

// Only declarations and executable positions can depend on the removed
// language. Unreadable WIP stays available for repair.
func agentDependencies(source string) (obsolete bool, calls []string) {
	d, err := workflow.Import(source)
	if err != nil {
		return false, nil
	}
	_, old := d.Fields["roles"]
	_, sidecar := d.Fields["presets"]
	obsolete = old || sidecar
	agents, _ := d.Fields["agents"].(workflow.Record)
	var walk func(workflow.Record)
	walk = func(m workflow.Record) {
		if ref, ok := m["call"].(string); ok {
			calls = append(calls, ref)
		}
		if name, ok := m["agent"].(string); ok && name != "" && name != "task.lead" {
			if _, declared := agents[name]; !declared {
				obsolete = true
			}
		}
		for _, k := range []string{"steps", "watch", "parallel", "then", "else"} {
			children, _ := m[k].([]any)
			for _, child := range children {
				if step, ok := child.(workflow.Record); ok {
					walk(step)
				}
			}
		}
	}
	walk(d.Fields)
	return
}

func init() {
	sqlitedriver.MustRegisterDeterministicScalarFunction("ao_obsolete_presentation", 1, func(_ *sqlitedriver.FunctionContext, args []driver.Value) (driver.Value, error) {
		graph, _ := args[0].(string)
		if obsoletePresentation(graph) {
			return int64(1), nil
		}
		return int64(0), nil
	})
	sqlitedriver.MustRegisterDeterministicScalarFunction("ao_agent_dependencies", 1, func(_ *sqlitedriver.FunctionContext, args []driver.Value) (driver.Value, error) {
		source, _ := args[0].(string)
		obsolete, calls := agentDependencies(source)
		b, err := json.Marshal(map[string]any{"obsolete": obsolete, "calls": calls})
		return string(b), err
	})
	// Walk from the pinned entry point, never the current catalogue or
	// unused registry entries in older native Implementation snapshots.
	sqlitedriver.MustRegisterDeterministicScalarFunction("ao_removed_agents", 1, func(_ *sqlitedriver.FunctionContext, args []driver.Value) (driver.Value, error) {
		graph, _ := args[0].(string)
		var plan struct {
			Root    string
			Sources map[string]string
		}
		if json.Unmarshal([]byte(graph), &plan) != nil {
			return int64(0), nil
		}
		pending := []string{plan.Root}
		for len(pending) > 0 {
			ref := pending[0]
			pending = pending[1:]
			source, ok := plan.Sources[ref]
			if !ok {
				continue
			}
			delete(plan.Sources, ref)
			obsolete, calls := agentDependencies(source)
			if obsolete {
				return int64(1), nil
			}
			pending = append(pending, calls...)
		}
		return int64(0), nil
	})
}

// Classify the old, canonical Planning graphs at upgrade time. Follow only
// pinned calls and executable steps. The registry can contain unused actions,
// and nested workflows may return any number of files to their caller.
func obsoletePresentation(graph string) bool {
	var plan struct {
		Root     string
		Registry struct{ OutputOwner string }
		Sources  map[string]string
	}
	if json.Unmarshal([]byte(graph), &plan) != nil {
		return false
	}
	// Decode only executable positions. A field named "action" inside a
	// record or a literal containing "ao.present" has no effect.
	type step struct {
		Action, Session, Wait, Call        string
		Steps, Watch, Parallel, Then, Else []step
	}
	entry := plan.Root
	wrapped := plan.Registry.OutputOwner != ""
	if wrapped {
		// Exclude the host's own presentation and task-completion handler.
		entry = "ao.output@1"
	}
	pending := []string{entry}
	for len(pending) > 0 {
		ref := pending[0]
		pending = pending[1:]
		source, ok := plan.Sources[ref]
		if !ok {
			continue
		}
		delete(plan.Sources, ref)
		var doc struct {
			step
			Outputs, Signals workflow.Record
			Deliverable      string
		}
		if json.Unmarshal([]byte(source), &doc) != nil {
			continue
		}
		if wrapped && ref == entry && doc.Deliverable == "" {
			files := 0
			for _, typ := range doc.Outputs {
				if typ == "Artifact" {
					files++
				}
			}
			if files > 1 {
				return true
			}
		}
		accepted, _ := doc.Signals["planAccepted"].(string)
		if wrapped && strings.TrimRight(accepted, "?") == "Acceptance" {
			return true
		}
		nodes := []step{doc.step}
		for len(nodes) > 0 {
			n := nodes[0]
			nodes = nodes[1:]
			if n.Action == "ao.present" || wrapped && (len(n.Watch) > 0 || n.Action != "" || n.Wait != "" || n.Session == "lead") {
				return true
			}
			if n.Call != "" {
				pending = append(pending, n.Call)
			}
			for _, children := range [][]step{n.Steps, n.Watch, n.Parallel, n.Then, n.Else} {
				nodes = append(nodes, children...)
			}
		}
	}
	return false
}
