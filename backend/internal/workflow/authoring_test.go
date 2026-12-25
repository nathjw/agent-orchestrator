package workflow

import (
	"slices"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestAuthoringContracts(t *testing.T) {
	src := catalogue(t)
	docs := Builtins()
	for _, ref := range []string{spec, panel, custom} {
		docs = append(docs, Definition{Ref: ref, Source: src[ref], Published: true})
	}
	def, contract, err := CatalogueEntry(docs[3], docs)
	if err != nil || !slices.Equal(contract.Reviewers, readers) || contract.PanelIssue != "" || def.TaskType != "" {
		t.Fatal(err, contract, def.TaskType)
	}
	if _, err := (Selection{Ref: panel, Harness: "codex", Task: domain.TaskImplementation}).Resolve(docs); err == nil {
		t.Fatal("panel accepted as task")
	}
	// Same input and output names, but two copies of one reviewer. This is
	// still a valid ordinary parallel workflow, not an automatic panel.
	bad := docs[3]
	bad.Source = strings.Replace(bad.Source, "security-reviewer", "general-reviewer", 1)
	badDocs := slices.Clone(docs)
	badDocs[3] = bad
	_, contract, err = CatalogueEntry(bad, badDocs)
	if err != nil || len(contract.Reviewers) != 0 || !strings.Contains(contract.PanelIssue, "distinct") {
		t.Fatal(err, contract)
	}
	wrong := docs[4]
	wrong.Source = strings.Replace(wrong.Source, "call: "+panel, "call: "+panel+"\n        roster: [security-reviewer, general-reviewer]", 1)
	if _, err := InspectDefinition(wrong, docs, ""); err == nil || !strings.Contains(err.Error(), "declared order") {
		t.Fatalf("wrong roster: %v", err)
	}
	designDef := Definition{Ref: design, Source: strings.Replace(src[design], implementation, custom, 1)}
	_, contract, err = CatalogueEntry(designDef, docs)
	if err != nil || !contract.Reactive || !contract.Lead || contract.QueueIssue != "" || contract.MergeIssue != "" ||
		!slices.Equal(contract.Signals, []string{"merged", "opened", "ready"}) ||
		!slices.Equal(contract.Dependencies, []string{design, custom, panel, spec}) {
		t.Fatal(err, contract)
	}
	designDef.Source = strings.Replace(designDef.Source, "[opened, ready, merged]", "[opened, ready]", 1)
	_, contract, err = CatalogueEntry(designDef, docs)
	if err != nil || contract.QueueIssue != "" || !strings.Contains(contract.MergeIssue, "signals.merged") {
		t.Fatal(err, contract)
	}
	v, err := InspectDefinition(designDef, docs, "")
	if err != nil {
		t.Fatal(err)
	}
	v.CheckDelivery(docs)
	if len(v.Delivery) != 2 || strings.Contains(v.Delivery[0], "Unavailable") || !strings.Contains(v.Delivery[1], "missing or incompatible offer") {
		t.Fatal(v.Delivery)
	}
	designDef.Source = strings.Replace(designDef.Source, "[opened, ready]", "[opened, merged]", 1)
	_, contract, err = CatalogueEntry(designDef, docs)
	if err != nil || !strings.Contains(contract.QueueIssue, "signals.ready") || contract.MergeIssue != "" {
		t.Fatal(err, contract)
	}
}

func TestAuthoringDecisionRequiresRejectionNotes(t *testing.T) {
	for _, require := range []bool{false, true} {
		src := catalogue(t)
		if require {
			src[spec] = strings.Replace(src[spec], "requireNotes: [revise]", "requireNotes: [revise, reject]", 1)
		}
		x := start(t, compileFixture(t, spec, src), brief(), false)
		writer := x.expect(x.send(), "specification-writer")[0]
		gate := x.send(reply(writer, ref("Artifact", "draft"))).Effects[0]
		x.expect(x.send(x.gate(gate, "reject", "")))
		if require {
			if len(x.s.Pending) != 1 || x.s.Outcome != "" {
				t.Fatal("missing notes settled the edited decision")
			}
			x.expect(x.send(x.gate(gate, "reject", "Wrong scope")))
		}
		if x.s.Outcome != "rejected" || x.s.Outputs != nil {
			t.Fatal(x.s.Outcome)
		}
	}
}

func TestAuthoringManualReviewPanel(t *testing.T) {
	src := catalogue(t)
	doc, err := Import(src[panel])
	if err != nil {
		t.Fatal(err)
	}
	doc.Fields["inputs"] = Record{"pr": "PullRequest"}
	group := doc.Fields["steps"].([]any)[0].(Record)
	branches := group["parallel"].([]any)
	group["parallel"] = []any{branches[0], branches[3]}
	slim := Definition{Ref: panel, Source: doc.Canonical(), Published: true}
	docs := append(Builtins(), slim)
	caller, err := Import(src[custom])
	if err != nil {
		t.Fatal(err)
	}
	call := caller.Fields["watch"].([]any)[0].(Record)["steps"].([]any)[1].(Record)
	call["with"] = Record{"pr": "$pr"}
	want := []string{"general-reviewer", "security-reviewer"}
	call["roster"] = []any{want[0], want[1]}
	v, err := InspectDefinition(Definition{Ref: custom, Source: caller.Canonical()}, docs, "")
	if err != nil || !slices.Equal(v.PanelRoles, want) {
		t.Fatalf("manual call: %v, %v", err, v.PanelRoles)
	}
	_, contract, err := CatalogueEntry(slim, docs)
	if err != nil || !slices.Equal(contract.Reviewers, v.PanelRoles) || contract.PanelIssue == "" {
		t.Fatalf("manual panel should be available outside the replacement shortcut: %+v, %v", contract, err)
	}
}
