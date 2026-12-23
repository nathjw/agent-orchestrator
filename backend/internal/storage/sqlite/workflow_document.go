package sqlite

import (
	"database/sql/driver"
	"encoding/json"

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
				Fresh bool     `json:"fresh"`
				Calls []string `json:"calls"`
			}
			roles, _ := doc.Fields["roles"].(workflow.Record)
			refs.Fresh = len(roles) > 0
			var visit func(workflow.Record)
			visit = func(node workflow.Record) {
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
