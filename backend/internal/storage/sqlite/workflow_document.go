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
