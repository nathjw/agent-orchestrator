package workflow

import (
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// CallContract describes the expanded, pinned program. These hints never
// grant authority or replace compiling the caller in its actual scope.
type CallContract struct {
	Dependencies []string `json:"dependencies,omitempty"`
	Signals      []string `json:"signals,omitempty"`
	Reactive     bool     `json:"reactive,omitempty"`
	Lead         bool     `json:"lead,omitempty"`
	Reviewers    []string `json:"reviewers,omitempty"`
	PanelIssue   string   `json:"panelIssue,omitempty"`
}

func CatalogueEntry(def Definition, docs []Definition) (Definition, CallContract, error) {
	var contract CallContract
	preview, err := InspectWithChecks(def, docs, "", func(p Plan) error {
		contract.Signals = keys(p.root.emitted)
		if p.root.outputs["report"] != nil {
			reviewers, err := p.replacementRoster(def.Ref, docs)
			if err != nil {
				contract.PanelIssue = err.Error()
			} else {
				contract.Reviewers = reviewers
			}
		}
		return nil
	})
	if err != nil {
		return def, contract, err
	}
	contract.Lead = preview.UsesLead
	contract.Reactive = preview.Reactive
	contract.Dependencies = preview.Calls
	return preview.Definition, contract, nil
}

// Test the actual replacement with the compiler, including validated record
// shapes, evidence sources and the declared order of custom reviewers.
func (p Plan) replacementRoster(ref string, docs []Definition) ([]string, error) {
	caller, err := Import(Implementation)
	if err != nil {
		return nil, err
	}
	replacement, err := Import(ReviewReplacement())
	if err != nil {
		return nil, err
	}
	var roster []any
	for _, n := range p.root.steps {
		if n.kind == "parallel" {
			for _, branch := range n.body {
				roster = append(roster, branch.name)
			}
			break
		}
	}
	for _, step := range replacement.Fields["steps"].([]any) {
		if row := step.(Record); row["call"] != nil {
			row["call"], row["roster"] = ref, roster
		}
	}
	caller.Fields["inputs"].(Record)["plan"] = "Artifact"
	for i, handler := range caller.Fields["watch"].([]any) {
		if handler.(Record)["event"] == "ao.reviewBatch" {
			caller.Fields["watch"].([]any)[i] = replacement.Fields
		}
	}
	def := Definition{Ref: domain.ImplementationWorkflow, Source: caller.Canonical()}
	plan, err := build(def, docs, Role{Harness: "task", Model: "saved"}, false, false, "")
	if err != nil {
		return nil, err
	}
	return plan.PanelRoles(), nil
}

// Check the same delivery requirements as selection without a task, roster,
// credentials, provider calls or any running state.
func (v *Preview) CheckDelivery(docs []Definition) {
	task := domain.TaskType(v.Definition.TaskType)
	if task == "" {
		return
	}
	for _, merge := range []bool{false, true} {
		if merge && task != domain.TaskImplementation {
			break
		}
		rule := "Ready for human review"
		if merge {
			rule = "Auto Merge · Confirmed merge"
		} else if task == domain.TaskPlanning {
			rule = "Explicit plan acceptance"
		}
		_, err := build(v.Definition, docs, Role{Harness: "task", Model: "saved"}, true, merge, task)
		if err != nil {
			rule += " · Unavailable · " + err.Error()
		}
		v.Delivery = append(v.Delivery, rule)
	}
}
