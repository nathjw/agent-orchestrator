package workflow

import (
	"slices"
	"strings"
)

// Registry is trusted host configuration. Only granted capabilities should be
// supplied. Versions bind the semantics of admission, cancellation and recovery.
type Registry struct {
	Primary                                      string `json:",omitempty"`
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
	Owner                                                         string `json:",omitempty"`
	output                                                        *schema
	review                                                        bool
	Profile                                                       string `json:",omitempty"`
	Bindings                                                      map[string]string
	Version                                                       int
	Harness, Model, Effort, Instructions, Session, Context, Tools string
	Inputs                                                        Record
	Result                                                        string
	Isolated                                                      bool
}

// ImplementationRegistry provides versioned schemas, without granting any roles.
func ImplementationRegistry() Registry {
	r := Registry{Version: 1, Limit: maxNodes, Facts: map[string]FactSpec{}, Actions: map[string]Action{}, Roles: map[string]Role{},
		Opaque: map[string]Record{
			"Artifact": nil, "Head": nil, "Snapshot": nil, "Receipt": nil, "Settlement": nil,
			"Decision":   {"choice": "Text", "notes": "Text", "actor": "Text", "evidence": "Text"},
			"ReviewPass": {"head": "Head", "diff": "Artifact", "source": "Snapshot"},
		},
		Types: Record{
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
		{"prOpened", "Head", "cycle", "pr", "", "", ""},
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
		r.Opaque[row.result] = nil
		if row.action == "" {
			continue
		}
		name := "ao." + row.action
		a := Action{Version: 1, Inputs: Record{row.input: row.result}, Result: "Receipt", Event: event, Authority: name, Admission: event, Resource: row.resource, Cancel: "fence", RetryOwner: "service", Reconcile: name, Exclusive: row.resource == "provider" || row.resource == "lifecycle", Final: row.resource == "lifecycle"}
		if row.action == "reserveReview" {
			a.Result = "ReviewPass"
		}
		r.Actions[name] = a
	}
	r.Actions["ao.submitReview"] = Action{Producers: map[string]string{"pass": "ao.reserveReview", "report": "call"}, Version: 1, Inputs: Record{"pass": "ReviewPass", "report": "PanelReport"}, Result: "Receipt", Event: "ao.reviewTarget", Authority: "ao.submitReview", Admission: "current-pass", Resource: "review", Cancel: "fence", RetryOwner: "service", Reconcile: "publication"}
	return r
}

// BindLead adds the standard task role using the resolved host identity.
// Callers must supply a trusted harness, model, effort and instructions.
func (r Registry) BindLead(lead Role) {
	lead.Version, lead.Session, lead.Tools = 1, "lead", "checkout"
	lead.Inputs = Record{"brief": "Text", "files": "Artifact[]", "plan": "Artifact?"}
	lead.Result = "Receipt"
	r.Roles["task.lead"] = lead
}

func roleContracts(harness, model string) Registry {
	r := ImplementationRegistry()
	role := func(names, result string, ports Record) {
		for _, name := range strings.Fields(names) {
			v := Role{Version: 1, Harness: harness, Model: model, Effort: "default", Instructions: name, Session: "fresh", Context: "selected", Tools: "read-only", Inputs: ports, Result: result, Isolated: true}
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
	role("impact-reader test-reader", "Artifact", Record{"brief": "Text", "files": "Artifact[]", "source": "Snapshot"})
	role("specification-writer", "Artifact", Record{"brief": "Text", "files": "Artifact[]", "previous": "Artifact?", "changes": "Text"})
	role("evidence-reader critical-reader", "Evidence", Record{"question": "Text", "sources": "Artifact[]"})
	role("research-writer", "Artifact", Record{"question": "Text", "sources": "Artifact[]", "evidence": "Evidence"})
	role("general-reviewer", "ReviewResult", Record{"head": "Head", "diff": "Artifact"})
	role("context-reviewer", "ReviewResult", Record{"head": "Head", "diff": "Artifact", "brief": "Text", "files": "Artifact[]"})
	role("spec-reviewer", "ReviewResult", Record{"head": "Head", "diff": "Artifact", "spec": "Artifact"})
	role("security-reviewer", "ReviewResult", Record{"head": "Head", "diff": "Artifact", "source": "Snapshot"})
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
	return readerSafe(t, false)
}
func readerSafe(t *schema, input bool) bool {
	if t.elem != nil {
		return readerSafe(t.elem, input)
	}
	if t.kind != "record" {
		return input && (t.kind == "Head" || t.kind == "Snapshot") || slices.Contains([]string{"Artifact", "Bool", "Int", "Text"}, t.kind)
	}
	for _, v := range t.fields {
		if !readerSafe(v, input) {
			return false
		}
	}
	return true
}

func SimulationRegistry() Registry { return roleContracts("fake", "fake") }
