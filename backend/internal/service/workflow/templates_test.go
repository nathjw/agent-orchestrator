package workflow

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/artifactversions"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

func TestWorkflowTemplatePinnedDelivery(t *testing.T) {
	h := fixture(t, implementation, false)
	read := func(name string) string {
		b, e := os.ReadFile("../../workflow/testdata/" + name + ".yaml")
		require.NoError(t, e)
		return string(b)
	}
	const ref = "team.impact@2"
	const root = "team.check-change@1"
	source := read("guide-1")
	d := flow.Definition{Ref: root, Source: read("guide-2")}
	edit := func(in flow.TemplateRequest) flow.TemplateResponse {
		t.Helper()
		out, e := h.Store.AgentTemplates(h.ctx, "project", in)
		require.NoError(t, e)
		return out
	}
	draft := edit(flow.TemplateRequest{Operation: "draft", Ref: ref, Source: "incomplete: ["}).Template
	_, err := h.Store.EditWorkflow(h.ctx, "project", "validate", "", d)
	require.ErrorContains(t, err, ref)
	draft = edit(flow.TemplateRequest{Operation: "draft", Ref: ref, Source: source, Revision: draft.Revision}).Template
	_, err = h.Store.AgentTemplates(h.ctx, "project", flow.TemplateRequest{Operation: "draft", Ref: ref, Source: source, Revision: draft.Revision - 1})
	require.Error(t, err)
	published := edit(flow.TemplateRequest{Operation: "publish", Ref: ref, Revision: draft.Revision}).Template
	_, err = h.Store.AgentTemplates(h.ctx, "project", flow.TemplateRequest{Operation: "publish", Ref: ref, Revision: published.Revision, Source: source})
	require.Error(t, err)
	must(t, h.Store.UpsertProject(h.ctx, domain.ProjectRecord{ID: "another", Path: t.TempDir(), RegisteredAt: h.now}))
	_, err = h.Store.EditWorkflow(h.ctx, "another", "validate", "", d)
	require.ErrorContains(t, err, ref)
	saved, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", d)
	must(t, err)
	require.Len(t, saved.Assignments, 2)
	require.Equal(t, ref, saved.Assignments[0].Template)
	uses := edit(flow.TemplateRequest{Operation: "uses", Ref: ref})
	require.Len(t, uses.Uses, 1)
	require.Equal(t, "assess", uses.Uses[0].Step)
	require.Equal(t, "impact", uses.Uses[0].Agent)
	docs, err := h.Store.WorkflowDefinitions(h.ctx, "project")
	must(t, err)
	for _, doc := range docs {
		require.NotEqual(t, ref, doc.Ref)
	}
	selection := flow.Selection{Task: domain.TaskPlanning, Harness: "codex", Ref: root}
	launch, err := h.Store.ResolveWorkflow(h.ctx, "project", selection)
	must(t, err)
	v3 := edit(flow.TemplateRequest{Operation: "publish", Ref: "team.impact@3", Source: strings.NewReplacer(ref, "team.impact@3", "integration risks", "migration risks").Replace(source)}).Template
	archived := edit(flow.TemplateRequest{Operation: "archive", Ref: v3.Ref, Revision: v3.Revision, Generation: v3.Generation}).Template
	require.Empty(t, edit(flow.TemplateRequest{Operation: "list"}).Templates)
	_, err = h.Store.AgentTemplates(h.ctx, "project", flow.TemplateRequest{Operation: "deletePermanently", Ref: v3.Ref, Revision: v3.Revision, Generation: archived.Generation})
	require.ErrorContains(t, err, "saved uses")
	_, err = h.Store.EditWorkflow(h.ctx, "project", "validate", "", flow.Definition{Ref: "team.new@1", Source: strings.Replace(d.Source, root, "team.new@1", 1)})
	require.ErrorContains(t, err, "restore")
	after, err := h.Store.ResolveWorkflow(h.ctx, "project", selection)
	must(t, err)
	require.Equal(t, launch.Snapshot, after.Snapshot)
	require.NotContains(t, after.Graph, "team.impact@3")
	plan, err := flow.Recompile(after.Graph, after.Snapshot)
	must(t, err)
	r := plan.Role(flow.AgentKey(root, "impact"))
	require.Equal(t, ref, r.Template)
	require.Equal(t, "high", r.Agent.Effort)
	require.Equal(t, "codex", r.Harness)
	var calls atomic.Int32
	testReaders(t, func(prompt string, data assignment) string {
		if !strings.Contains(data.Inputs["brief"].(string), "upload request") || len(data.Files) != 1 {
			t.Error(data)
		}
		if calls.Add(1) == 1 {
			if !strings.Contains(prompt, "Identify affected components and integration risks.") || !strings.Contains(prompt, "Check the upload boundary first.") || data.Inputs["files"] == nil {
				t.Error(prompt, data)
			}
			return `{"content":"v2 report"}`
		}
		if !strings.Contains(prompt, "Recommend missing regression tests.") || !strings.Contains(prompt, "Include exactly-at-limit") || data.Inputs["report"] == nil {
			t.Error(prompt, data)
		}
		return `{"content":"regression tests"}`
	})
	host := provisionPlanning(h, root, "upload request", true)
	advanceLive(h, host)
	require.EqualValues(t, 1, calls.Load())
	// Simulate loss of the library in this disposable database. Recovery
	// must need only the approved graph, even for the next delivery.
	db, e := sql.Open("sqlite", filepath.Join(h.dir, "ao.db"))
	must(t, e)
	_, e = db.ExecContext(h.ctx, "DELETE FROM workflow_catalogue WHERE project_id='project'")
	must(t, e)
	must(t, db.Close())
	h.restart()
	rec, ok, err := h.Store.GetSession(h.ctx, h.id.Root)
	must(t, err)
	require.True(t, ok)
	host = liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &feedbackSink{}, &nativeLauncher{})
	host.Versions = artifactversions.New(h.Store, h.dir, nil)
	h.Agents.(*controlledAgents).onAssignment = func(ctx context.Context, id domain.SessionID, data assignment) {
		for key := range data.Files {
			b, e := h.AgentArtifact(ctx, id, key, 0)
			if e != nil || string(b) != "v2 report" {
				t.Error(e, string(b))
			}
		}
	}
	for range 4 {
		advanceLive(h, host)
	}
	require.EqualValues(t, 2, calls.Load())
	task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
	must(t, err)
	require.True(t, task.OutputReady)
	view, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(t, err)
	seen := map[string]string{}
	for _, step := range view.Steps {
		if step.AgentSession != "" {
			require.Equal(t, root, step.Workflow)
			require.Contains(t, step.AgentSettings, "codex · default · high")
			seen[step.Name] = step.Template
		}
	}
	require.Equal(t, map[string]string{"impact": ref, "tests": ""}, seen)
}

// Exercise the ordinary controlled Design first journey with a mix of
// inline agents and an extracted reviewer with a structural result alias.
func linkedPanel(h *harness, d flow.Definition) string {
	doc, err := flow.Import(strings.ReplaceAll(d.Source, "ReviewResult", "Vote"))
	must(h.T, err)
	agents := flow.Record{}
	doc.Fields["agents"] = agents
	for _, p := range d.Presets {
		inputs := flow.Record{"pr": "PullRequest"}
		switch p.Role {
		case "context-reviewer":
			inputs["brief"], inputs["files"] = "Text", "Artifact[]"
		case "spec-reviewer":
			inputs["spec"] = "Artifact"
		}
		agents[p.Role] = flow.Record{"inputs": inputs, "returns": "Vote", "instructions": p.Role, "harness": p.Harness, "model": p.Model, "effort": p.Effort}
	}
	const ref = "team.audit@1"
	draft, err := h.Store.AgentTemplates(h.ctx, "project", flow.TemplateRequest{Operation: "extract", Ref: ref, Agent: "security-reviewer", Source: doc.Canonical()})
	must(h.T, err)
	_, err = h.Store.AgentTemplates(h.ctx, "project", flow.TemplateRequest{Operation: "publish", Ref: ref, Revision: draft.Template.Revision})
	must(h.T, err)
	agents["security-reviewer"] = flow.Record{"template": ref}
	return doc.Canonical()
}
