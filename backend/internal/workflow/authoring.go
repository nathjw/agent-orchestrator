package workflow

import (
	"fmt"
	"slices"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// AuthoringLimits exposes the compiler bounds for an unsaved parent.
func AuthoringLimits() (int, int) { return maxNodes, maxDepth }

// CallContract describes the expanded, pinned program. These hints never
// grant authority or replace compiling the caller in its actual scope.
type CallContract struct {
	QueueIssue   string   `json:"queueIssue,omitempty"`
	MergeIssue   string   `json:"mergeIssue,omitempty"`
	Expanded     int      `json:"expanded,omitempty"`
	Depth        int      `json:"depth,omitempty"`
	Dependencies []string `json:"dependencies,omitempty"`
	Signals      []string `json:"signals,omitempty"`
	Reactive     bool     `json:"reactive,omitempty"`
	Lead         bool     `json:"lead,omitempty"`
	// Reviewers are valid for manual wiring. PanelIssue also covers extra
	// constraints imposed by the one-click Implementation replacement.
	Reviewers  []string `json:"reviewers,omitempty"`
	PanelIssue string   `json:"panelIssue,omitempty"`
}

func CatalogueEntry(def Definition, docs []Definition) (Definition, CallContract, error) {
	var contract CallContract
	var root *program
	preview, err := InspectWithChecks(def, docs, "", func(p Plan) error {
		root = p.root
		contract.Expanded, contract.Depth = p.expanded, p.depth
		contract.Signals = keys(p.root.emitted)
		if p.root.outputs["report"] != nil {
			reviewers, err := p.manualRoster()
			contract.Reviewers = reviewers
			if err == nil {
				err = checkReplacement(def.Ref, docs, reviewers)
			}
			if err != nil {
				contract.PanelIssue = err.Error()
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
	// Reuse the compiler's expanded actions and typed root offers. Finite
	// Planning tasks acquire their acceptance handler in the launch wrapper.
	task := domain.TaskType(preview.Definition.TaskType)
	if task == domain.TaskImplementation {
		issue := func(merge bool) string {
			var r Registry
			r.requireQueueDelivery(task, merge)
			if err := r.checkDelivery(root, func(name string) bool { return slices.Contains(preview.Actions, name) }); err != nil {
				return err.Error()
			}
			return ""
		}
		contract.QueueIssue, contract.MergeIssue = issue(false), issue(true)
	} else if task == domain.TaskPlanning {
		if _, err := build(preview.Definition, docs, Role{Harness: "task", Model: "saved"}, true, false, task); err != nil {
			contract.QueueIssue = err.Error()
		}
	}
	return preview.Definition, contract, nil
}

func (p Plan) manualRoster() ([]string, error) {
	r := p.snapshot.Registry
	_, schemas := r.schemas()
	if !p.root.inputs["pr"].accepts(schemas.resolve("pr", "PullRequest", 0)) ||
		!schemas.resolve("report", "PanelReport", 0).accepts(p.root.outputs["report"]) {
		return nil, fmt.Errorf("a panel must accept the reserved PR and return a validated panel report")
	}
	readers, _, err := r.panelReviewers(p.root.steps, schemas.resolve("review", "ReviewResult", 0))
	return readers, err
}

// Check the full shortcut separately. Manual callers can bind a different
// input set and are validated when their own graph is compiled.
func checkReplacement(ref string, docs []Definition, roster []string) error {
	caller, err := Import(Implementation)
	if err != nil {
		return err
	}
	replacement, err := Import(ReviewReplacement())
	if err != nil {
		return err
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
	_, err = build(def, docs, Role{Harness: "task", Model: "saved"}, false, false, "")
	return err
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
