package workflow

import (
	"fmt"
	"slices"
	"strings"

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
				_, err = p.replaceReview(Definition{Ref: domain.ImplementationWorkflow, Source: Implementation}, docs, reviewers)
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
	readers, err := r.panelReviewers(p.root.steps, schemas.resolve("review", "ReviewResult", 0))
	return readers, err
}

// ReplaceReview prepares one edit against the actual unsaved parent. Only the
// editor applies it. Publishing still compiles the resulting source separately.
func ReplaceReview(parent Definition, ref string, docs []Definition) (Definition, error) {
	if strings.HasPrefix(parent.Ref, "ao.") {
		return Definition{}, fmt.Errorf("duplicate the built-in workflow first")
	}
	for _, d := range docs {
		if !d.Published || d.Ref != ref || d.Family != nil && d.Family.Archived {
			continue
		}
		panel, err := build(d, docs, Role{Harness: "task", Model: "saved"}, false, false, "")
		if err != nil {
			return Definition{}, err
		}
		roster, err := panel.manualRoster()
		if err != nil {
			return Definition{}, err
		}
		return panel.replaceReview(parent, docs, roster)
	}
	return Definition{}, fmt.Errorf("choose a published panel in this project")
}

func (panel Plan) replaceReview(parent Definition, docs []Definition, roster []string) (Definition, error) {
	lead := Role{Harness: "task", Model: "saved"}
	original, err := build(parent, docs, lead, false, false, "")
	if err != nil {
		return Definition{}, err
	}
	caller, _ := Import(parent.Source)
	native, _ := Import(Implementation)
	var expected string
	for _, h := range native.Fields["watch"].([]any) {
		if h.(Record)["event"] == "ao.reviewBatch" {
			expected = canonical(h)
		}
	}
	handlers, _ := caller.Fields["watch"].([]any)
	at := -1
	for i, h := range handlers {
		if canonical(h) == expected {
			at = i
		}
	}
	if at < 0 {
		return Definition{}, fmt.Errorf("the usual review handler has changed. Wire this panel manually")
	}
	inputs, _ := caller.Fields["inputs"].(Record)
	with := Record{"pr": "$pr"}
	for _, name := range keys(panel.root.inputs) {
		if name == "pr" {
			continue
		}
		port := panel.root.inputs[name]
		i := slices.IndexFunc(panelEvidence, func(e evidencePort) bool { return e.panel == name })
		if i < 0 {
			if port.optional {
				continue
			}
			return Definition{}, fmt.Errorf("no verified source for required panel input %s", name)
		}
		evidence := panelEvidence[i]
		binding := original.root.leadInputs[evidence.lead]
		if binding == nil || binding.inputPort == "" {
			if binding == nil && port.optional {
				continue
			}
			return Definition{}, fmt.Errorf("connect the lead’s %s to a workflow input to supply %s", evidence.lead, name)
		}
		source := binding.inputPort
		t := original.root.inputs[source]
		if name == "spec" && !port.optional && t.displayType() == "Artifact?" {
			inputs[source] = "Artifact"
		} else if !port.accepts(t) {
			return Definition{}, fmt.Errorf("panel input %s needs %s, but the lead receives %s", name, port.displayType(), t.displayType())
		}
		with[name] = "$in." + source
	}
	replacement, _ := Import(ReviewReplacement())
	for _, step := range replacement.Fields["steps"].([]any) {
		if row := step.(Record); row["call"] != nil {
			row["call"], row["roster"], row["with"] = panel.snapshot.Root, roster, with
		}
	}
	handlers[at] = replacement.Fields
	parent.Source = caller.Canonical()
	parent.Published = false
	_, err = build(parent, docs, lead, false, false, "")
	return parent, err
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
