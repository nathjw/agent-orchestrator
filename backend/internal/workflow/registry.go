package workflow

import (
	"slices"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Registry is trusted host configuration. Only granted capabilities should be
// supplied. Versions bind the semantics of admission, cancellation and recovery.
type Registry struct {
	OutputOwner string            `json:",omitempty"`
	Templates   map[string]string `json:",omitempty"`
	// Preserve the digest of pre-binding snapshots, without treating a
	// configured login as approval of a provider account.
	LegacyPrimary                                string                   `json:"Primary,omitempty"`
	Publisher                                    domain.WorkflowPublisher `json:",omitzero"`
	Version                                      int
	Types, Validate                              Record
	Opaque                                       map[string]Record
	Facts                                        map[string]FactSpec
	Actions                                      map[string]Action
	Roles                                        map[string]Role
	RequiredSignal, RequiredType, RequiredAction string
	Limit                                        int
}
type FactSpec struct {
	Version                                           int
	Result, Subject, Occurrence, Admission, Exclusive string
	Barrier, Passive                                  bool
}
type Action struct {
	Producers                                                             map[string]string
	Version                                                               int
	Inputs                                                                Record
	Result, Authority, Admission, Resource, Cancel, RetryOwner, Reconcile string
	Event                                                                 string
	Exclusive                                                             bool
	Final                                                                 bool
}
type Role struct {
	Template                                      string `json:",omitempty"`
	ports                                         scope
	Owner                                         string `json:",omitempty"`
	output                                        *schema
	review, reviewPR                              bool
	Agent                                         *TaskAgentSettings `json:",omitempty"`
	Bindings                                      map[string]string
	Version                                       int
	Harness, Model, Effort, Instructions, Session string
	Inputs                                        Record
	Result                                        string
}

// ImplementationRegistry provides versioned schemas, without granting any roles.
func ImplementationRegistry() Registry {
	r := Registry{Version: 1, Limit: maxNodes, Facts: map[string]FactSpec{}, Actions: map[string]Action{}, Roles: map[string]Role{},
		Opaque: map[string]Record{
			"Artifact": nil, "Receipt": nil, "Settlement": nil,
			"Decision": {"choice": "Text", "notes": "Text", "actor": "Text", "evidence": "Text"},
		},
		Types: Record{
			"PullRequest":  Record{"url": "Text", "repository": "Text", "head": "Text", "base": "Text"},
			"Finding":      Record{"file": "Text", "line": "Int?", "severity": Record{"enum": []any{"low", "medium", "high", "critical"}}, "description": "Text", "recommendation": "Text"},
			"ReviewResult": Record{"approved": "Bool", "summary": "Text", "requiredChanges": "Finding[]", "suggestions": "Finding[]"},
			"PanelReport":  Record{"approved": "Bool", "requiredChanges": "Finding[]", "suggestions": "Finding[]", "reports": "ReviewResult[]"},
			"Claim":        Record{"statement": "Text", "source": "Artifact", "locator": "Text", "stance": Record{"enum": []any{"supports", "challenges", "uncertain"}}},
			"Evidence":     Record{"claims": "Claim[]", "gaps": "Text[]"},
		},
		Validate: Record{"ReviewResult": Record{"eq": []any{"$value.approved", Record{"empty": "$value.requiredChanges"}}}},
	}
	for _, row := range []struct{ event, result, subject, key, action, input, resource string }{
		{"reviewBatch", "ReviewBatch", "worker", "targets+pass", "requestNativeReview", "batch", "review"},
		{"reviewTarget", "ReviewTarget", "head", "pass", "reserveReview", "target", "review"},
		{"ciFailure", "CIFailure", "head", "run/signature", "sendCI", "failure", "lead"},
		{"feedbackReady", "FeedbackBatch", "head", "batch", "sendFeedback", "batch", "lead"},
		{"stackConflict", "Conflict", "head", "episode", "sendConflict", "conflict", "lead"},
		{"queueAttention", "Notice", "item", "boundary", "notifySupervisor", "notice", "supervisor"},
		{"mergeEligible", "MergeTarget", "head", "consent", "merge", "target", "provider"},
		{"prOpened", "PullRequest", "cycle", "pr", "", "", ""},
		{"readyForHuman", "ReadyProof", "cycle", "readiness", "", "", ""},
		{"allMerged", "MergeProof", "cycle", "settled", "", "", ""},
		{"completionCandidate", "CompletionCandidate", "epoch", "candidate", "requestCompletion", "candidate", "lifecycle"},
		{"taskCompleted", "Settlement", "epoch", "shutdown", "", "", ""},
	} {
		event := "ao." + row.event
		f := FactSpec{Version: 1, Result: row.result, Subject: row.subject, Occurrence: row.key, Admission: event, Passive: row.result == "Settlement", Barrier: row.result == "ReadyProof" || row.result == "MergeProof"}
		if row.resource == "review" {
			f.Exclusive = "review"
		}
		r.Facts[event] = f
		if r.Types[row.result] == nil {
			r.Opaque[row.result] = nil
		}
		if row.action == "" {
			continue
		}
		name := "ao." + row.action
		a := Action{Version: 1, Inputs: Record{row.input: row.result}, Result: "Receipt", Event: event, Authority: name, Admission: event, Resource: row.resource, Cancel: "fence", RetryOwner: "service", Reconcile: name, Exclusive: row.resource == "provider" || row.resource == "lifecycle", Final: row.resource == "lifecycle"}
		if row.action == "reserveReview" {
			a.Result = "PullRequest"
		}
		r.Actions[name] = a
	}
	r.Actions["ao.submitReview"] = Action{Producers: map[string]string{"pr": "ao.reserveReview", "report": "call"}, Version: 1, Inputs: Record{"pr": "PullRequest", "report": "PanelReport"}, Result: "Receipt", Event: "ao.reviewTarget", Authority: "ao.submitReview", Admission: "current-pass", Resource: "review", Cancel: "fence", RetryOwner: "service", Reconcile: "publication"}
	return r
}

// BindLead adds the standard task role using the resolved host identity.
// Callers must supply a trusted harness, model, effort and instructions.
func (r Registry) BindLead(lead Role) {
	lead.Version, lead.Session = 1, "lead"
	lead.Inputs = Record{"brief": "Text", "files": "Artifact[]", "plan": "Artifact?"}
	lead.Result = "Receipt"
	r.Roles["task.lead"] = lead
}

func (r Role) IsReview() bool { return r.review }

// ReviewsPR requires a compatible port and a comparison bound for this
// invocation. A local review can omit an optional PR.
func (r Role) ReviewsPR(inputs Record) bool {
	pr, _ := inputs["pr"].(Record)
	return r.reviewPR && pr != nil
}

// InspectionPreset identifies the built-in roles that only inspect or
// return documents, even when the author overrides the preset text.
func InspectionPreset(name string) bool {
	switch name {
	case "impact-reader", "test-reader", "evidence-reader", "critical-reader",
		"specification-writer", "research-writer",
		"general-reviewer", "context-reviewer", "spec-reviewer", "security-reviewer":
		return true
	}
	return false
}

func roleContracts(harness, model string) Registry {
	r := ImplementationRegistry()
	role := func(names, result string, ports Record) {
		for _, name := range strings.Fields(names) {
			v := Role{Version: 1, Harness: harness, Model: model, Effort: "default", Instructions: name, Session: "fresh", Inputs: ports, Result: result}
			if strings.HasSuffix(name, "-reviewer") {
				v.Bindings = map[string]string{}
				for k := range ports {
					v.Bindings[k] = "in." + k
				}
				if ports["brief"] != nil {
					v.Bindings["brief"] = "in.prompt"
				}
			}
			if name == "task.lead" {
				r.BindLead(v)
				continue
			}
			r.Roles[name] = v
		}
	}
	role("task.lead", "Receipt", nil)
	role("impact-reader test-reader", "Artifact", Record{"brief": "Text", "files": "Artifact[]"})
	role("specification-writer", "Artifact", Record{"brief": "Text", "files": "Artifact[]", "previous": "Artifact?", "changes": "Text"})
	role("evidence-reader critical-reader", "Evidence", Record{"question": "Text", "sources": "Artifact[]"})
	role("research-writer", "Artifact", Record{"question": "Text", "sources": "Artifact[]", "evidence": "Evidence"})
	role("general-reviewer", "ReviewResult", Record{"pr": "PullRequest"})
	role("context-reviewer", "ReviewResult", Record{"pr": "PullRequest", "brief": "Text", "files": "Artifact[]"})
	role("spec-reviewer", "ReviewResult", Record{"pr": "PullRequest", "spec": "Artifact"})
	role("security-reviewer", "ReviewResult", Record{"pr": "PullRequest"})
	return r
}

func (r Registry) schemas() (scope, *schemas) {
	base := scope{"Bool": boolType, "Text": textType, "Int": intType}
	for k := range r.Opaque {
		base[k] = &schema{kind: k}
	}
	s := Document{Fields: Record{"types": r.Types, "validate": r.Validate}}.types(base)
	for _, k := range keys(r.Opaque) {
		if m := r.Opaque[k]; m != nil {
			base[k].fields = s.fields(k, m, 0)
		}
	}
	return base, s
}

func modelSafe(t *schema) bool {
	if t.elem != nil {
		return modelSafe(t.elem)
	}
	if t.kind != "record" {
		return slices.Contains([]string{"Artifact", "Bool", "Int", "Text"}, t.kind)
	}
	for _, v := range t.fields {
		if !modelSafe(v) {
			return false
		}
	}
	return true
}

func SimulationRegistry() Registry { return roleContracts("fake", "fake") }
