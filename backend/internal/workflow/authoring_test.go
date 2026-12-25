package workflow

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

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
	bad.Source = strings.Replace(bad.Source, "agent: security", "agent: general", 1)
	badDocs := slices.Clone(docs)
	badDocs[3] = bad
	_, contract, err = CatalogueEntry(bad, badDocs)
	if err != nil || len(contract.Reviewers) != 0 || !strings.Contains(contract.PanelIssue, "distinct") {
		t.Fatal(err, contract)
	}
	wrong := docs[4]
	wrong.Source = strings.Replace(wrong.Source, "[general, intent, compliance, security]", "[security, general]", 1)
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
	want := []string{"general", "security"}
	call["roster"] = []any{want[0], want[1]}
	v, err := InspectDefinition(Definition{Ref: custom, Source: caller.Canonical()}, docs, "")
	if err != nil || !slices.Equal(v.PanelRoles, want) {
		t.Fatalf("manual call: %v, %v", err, v.PanelRoles)
	}
	_, contract, err := CatalogueEntry(slim, docs)
	if err != nil || !slices.Equal(contract.Reviewers, v.PanelRoles) || contract.PanelIssue != "" {
		t.Fatalf("PR-only panel should also be available in the replacement shortcut: %+v, %v", contract, err)
	}
}

func TestReplacementEvidenceAndObligations(t *testing.T) {
	for _, tc := range []struct {
		name    string
		inputs  Record
		order   []int
		plan    string
		problem string
	}{
		{"diff", Record{"pr": "PullRequest"}, []int{3, 0}, "Artifact?", ""},
		{"intent", Record{"pr": "PullRequest", "prompt": "Text", "files": "Artifact[]"}, []int{0, 1, 3}, "Artifact?", ""},
		{"optional", Record{"pr": "PullRequest", "spec": "Artifact?"}, []int{0, 3}, "Artifact?", ""},
		{"unused but required", Record{"pr": "PullRequest", "spec": "Artifact"}, []int{0, 3}, "Artifact", ""},
		{"spec", Record{"pr": "PullRequest", "prompt": "Text", "files": "Artifact[]", "spec": "Artifact"}, []int{0, 1, 2, 3}, "Artifact", ""},
		{"manual", Record{"pr": "PullRequest", "design": "Artifact"}, []int{0, 3}, "", "design"},
		{"wrong type", Record{"pr": "PullRequest", "files": "Text"}, []int{0, 3}, "", "needs Text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := catalogue(t)
			doc, err := Import(src[panel])
			require.NoError(t, err)
			group := doc.Fields["steps"].([]any)[0].(Record)
			branches := group["parallel"].([]any)
			var selected []any
			var roster []string
			for _, idx := range tc.order {
				selected = append(selected, branches[idx])
				roster = append(roster, branches[idx].(Record)["agent"].(string))
			}
			group["parallel"] = selected
			doc.Fields["inputs"] = tc.inputs
			d := Definition{Ref: panel, Source: doc.Canonical(), Published: true}
			docs := append(Builtins(), d)
			_, contract, err := CatalogueEntry(d, docs)
			require.NoError(t, err)
			require.Equal(t, roster, contract.Reviewers)
			parent := Definition{Ref: custom, Source: strings.Replace(Implementation, implementation, custom, 1)}
			edited, err := ReplaceReview(parent, panel, docs)
			if tc.problem != "" {
				require.ErrorContains(t, err, tc.problem)
				require.Contains(t, contract.PanelIssue, tc.problem)
				return
			}
			require.Empty(t, contract.PanelIssue)
			require.NoError(t, err)
			result, err := Import(edited.Source)
			require.NoError(t, err)
			require.Equal(t, tc.plan, result.Fields["inputs"].(Record)["plan"])
			call := result.Fields["watch"].([]any)[0].(Record)["steps"].([]any)[1].(Record)
			with := call["with"].(Record)
			require.Len(t, with, len(tc.inputs))
			for key := range tc.inputs {
				require.Equal(t, map[string]string{"pr": "$pr", "prompt": "$in.prompt", "files": "$in.files", "spec": "$in.plan"}[key], with[key])
			}
			_, err = ReplaceReview(edited, panel, docs)
			require.ErrorContains(t, err, "handler has changed")
			stricter := parent
			stricter.Source = strings.Replace(parent.Source, "Artifact?", "Artifact", 1)
			stillRequired, err := ReplaceReview(stricter, panel, docs)
			require.NoError(t, err)
			require.Contains(t, stillRequired.Source, `"plan":"Artifact"`)
			src[custom], src[panel] = edited.Source, d.Source
			id := custom
			if tc.plan == "Artifact" {
				id = design
				src[design] = strings.Replace(src[design], implementation, custom, 1)
			}
			x := start(t, compileFixture(t, id, src), brief(), true)
			decision := x.send()
			plan := ref("Artifact", "approved")
			if id == design {
				analysts := x.expect(decision, "impact-reader", "test-reader")
				writer := x.expect(x.send(reply(analysts[1], ref("Artifact", "tests")), reply(analysts[0], ref("Artifact", "impact"))), "specification-writer")[0]
				gate := x.send(reply(writer, plan)).Effects[0]
				decision = x.send(x.gate(gate, "approve", ""))
			}
			lead := x.expect(decision, "task.lead")[0]
			x.expect(x.send(ack(lead)))
			x.expect(x.signal(facts(bHead, "prOpened"), "opened"))
			reserve := x.expect(x.step(facts(bHead, "reviewTarget")), "ao.reserveReview")[0]
			pr := panelInputs()["pr"]
			effects := x.expect(x.send(reply(reserve, pr)), roster...)
			for i := len(effects) - 1; i >= 0; i-- {
				expected := Record{"pr": pr}
				switch tc.order[i] {
				case 1:
					expected["brief"], expected["files"] = lead.Inputs["brief"], lead.Inputs["files"]
				case 2:
					expected["spec"] = plan
				}
				require.Equal(t, expected, effects[i].Inputs)
				decision = x.send(reply(effects[i], review(i, true)))
				if i > 0 {
					x.expect(decision)
				}
			}
			submit := x.expect(decision, "ao.submitReview")[0]
			require.Len(t, submit.Inputs["report"].(Record)["reports"], len(roster))
			x.expect(x.send(ack(submit)))
		})
	}
}
