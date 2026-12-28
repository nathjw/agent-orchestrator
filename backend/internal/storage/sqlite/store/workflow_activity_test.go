package store_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func TestWorkflowActivityExactUpdates(t *testing.T) {
	s, id := queueFixture(t)
	ctx := t.Context()
	s.SetWorkflowAgentResolver(func(_ context.Context, _ domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
		return flow.TaskAgentSettings{Model: r.Model, Effort: r.Effort, AccountID: "fixture"}, nil
	})
	edit := func(op string, d flow.Definition) flow.Definition {
		t.Helper()
		v, err := s.EditWorkflow(ctx, id, op, "", d)
		require.NoError(t, err)
		return v.Definition
	}
	for _, v := range []int{2, 3, 4} {
		ref := fmt.Sprintf("team.impact@%d", v)
		input, extra := "", ""
		if v > 2 {
			extra = " Include migration risks."
		}
		if v == 4 {
			input = ", design: Artifact"
		}
		source := fmt.Sprintf(`{apiVersion: ao/v1, id: %s, name: Impact analyst, harness: codex, model: default, effort: high, instructions: "Inspect the change.%s", inputs: {brief: Text, files: "Artifact[]"%s}, returns: Artifact}`, ref, extra, input)
		draft, err := s.AgentTemplates(ctx, id, flow.TemplateRequest{Operation: "draft", Ref: ref, Source: source})
		require.NoError(t, err)
		_, err = s.AgentTemplates(ctx, id, flow.TemplateRequest{Operation: "publish", Ref: ref, Revision: draft.Template.Revision})
		require.NoError(t, err)
	}
	examples := flow.ExampleDefinitions()
	spec := edit("publish", examples[0])
	newer := examples[0]
	newer.Ref = "team.specification@2"
	newer.Source = strings.Replace(newer.Source, spec.Ref, newer.Ref, 1)
	edit("publish", newer)
	design := examples[3]
	design.Source = strings.Replace(design.Source, "ao.impact-reader@1", "team.impact@2", 1)
	design.Source = strings.Replace(design.Source, "  - id: design", "  - id: early\n    call: team.specification@1\n    with: {prompt: $in.prompt, files: $in.files}\n  - id: design", 1)
	edit("publish", design)
	saved := projectWorkflow(t, s, id, design.Ref)
	resolve := func() domain.WorkflowLaunch {
		launch, err := s.ResolveWorkflow(ctx, id, flow.Selection{Ref: design.Ref, Harness: "codex", Queued: true})
		require.NoError(t, err)
		return launch
	}
	original := resolve()
	item := queueItem(t, s, id, "approved", "lane-a")
	item.Settings.TaskType = domain.TaskImplementation
	item.Draft = true
	item.Settings.WorkflowRef = saved.Ref
	require.NoError(t, s.EditWorkQueueItem(ctx, item))
	before := readQueueItem(t, s, item.ID)
	plan, err := flow.Recompile(original.Graph, original.Snapshot)
	require.NoError(t, err)
	for _, path := range []string{"$/2/call/0/round/1/0", "$/3/call/0/round/1/0"} {
		calls := plan.Invocations(path)
		require.Len(t, calls, 1)
		require.Equal(t, spec.Ref, calls[0].Ref)
		require.Equal(t, path[:8], calls[0].Path)
	}
	query := store.WorkflowActivityRequest{Ref: spec.Ref}
	page, err := s.WorkflowActivity(ctx, id, query, nil)
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.Equal(t, "Draft", page.Items[0].Status)
	require.Len(t, page.Items[0].Calls, 2)
	require.Empty(t, page.Items[0].Run)
	require.NoError(t, s.UpsertProject(ctx, domain.ProjectRecord{ID: "foreign", Path: t.TempDir(), RegisteredAt: time.Now()}))
	foreign, err := s.WorkflowActivity(ctx, "foreign", query, nil)
	require.NoError(t, err)
	require.Empty(t, foreign.Items)
	_, err = s.WorkflowActivity(caller.WithAgentScope(ctx, "worker", string(id)), id, query, nil)
	require.Error(t, err)
	before.Draft = false
	require.NoError(t, s.EditWorkQueueItem(ctx, before))
	approved := readQueueItem(t, s, item.ID)
	d := flow.Definition{Ref: "team.design-first@2"}
	d.Source = strings.Replace(saved.Source, saved.Ref, d.Ref, 1)
	d.Source = strings.Replace(d.Source, spec.Ref, newer.Ref, 1)
	d.Source = strings.Replace(d.Source, "team.impact@2", "team.impact@3", 1)
	validated := edit("validate", d)
	require.Equal(t, "implementation", validated.TaskType)
	updated := edit("draft", d)
	calls, err := flow.DirectCalls(updated.Source)
	require.NoError(t, err)
	require.Equal(t, []string{newer.Ref, spec.Ref, domain.ImplementationWorkflow}, calls)
	uses, err := s.AgentTemplates(ctx, id, flow.TemplateRequest{Operation: "uses", Ref: "team.impact@3"})
	require.NoError(t, err)
	require.Len(t, uses.Uses, 1)
	require.Equal(t, "$.steps.0.parallel.0", uses.Uses[0].Path)
	require.False(t, uses.Uses[0].Published)
	for _, bad := range []string{strings.Replace(d.Source, "team.impact@3", "team.impact@4", 1), strings.Replace(d.Source, newer.Ref, d.Ref, 1), strings.Replace(d.Source, "$design.spec", "$design.removed", 1)} {
		_, err = s.EditWorkflow(ctx, id, "validate", saved.Ref, flow.Definition{Ref: d.Ref, Source: bad})
		require.Error(t, err)
	}
	require.Equal(t, saved.Source, projectWorkflow(t, s, id, saved.Ref).Source)
	require.Equal(t, original.Snapshot, resolve().Snapshot)
	require.Equal(t, approved, readQueueItem(t, s, item.ID))
}

func TestWorkflowActivityPages(t *testing.T) {
	s, id := queueFixture(t)
	ctx := t.Context()
	launch, err := s.ResolveWorkflow(ctx, id, flow.Selection{Ref: domain.ImplementationWorkflow, Harness: "codex"})
	require.NoError(t, err)
	root, err := s.CreateSession(ctx, domain.SessionRecord{ProjectID: id, Kind: domain.KindWorker, Harness: domain.HarnessCodex, Metadata: domain.SessionMetadata{Prompt: "Private task input"}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	require.NoError(t, err)
	require.NoError(t, s.WorkflowWrite(ctx, root.ID, func(q *gen.Queries) error {
		if err := q.SaveWorkflowSnapshot(ctx, gen.SaveWorkflowSnapshotParams{Digest: launch.Snapshot, Graph: launch.Graph}); err != nil {
			return err
		}
		for i := range 23 {
			run := fmt.Sprintf("earlier-%d", i)
			executor := "engine"
			if i == 22 {
				executor = "simulation"
			}
			if err := q.InsertWorkflowRun(ctx, gen.InsertWorkflowRunParams{ID: run, Root: string(root.ID), Epoch: 1, Executor: executor, Snapshot: launch.Snapshot, Policy: 1, Checkpoint: []byte{1}}); err != nil {
				return err
			}
			if _, err := q.AdvanceWorkflowRun(ctx, gen.AdvanceWorkflowRunParams{ID: run, ExpectedActive: true, ExpectedPolicy: 1, Policy: 1, Checkpoint: []byte{1}}); err != nil {
				return err
			}
		}
		return nil
	}))
	in := store.WorkflowActivityRequest{Ref: domain.ImplementationWorkflow, Runs: true}
	first, err := s.WorkflowActivity(ctx, id, in, nil)
	require.NoError(t, err)
	require.Len(t, first.Items, 20)
	require.NotEmpty(t, first.Next)
	in.Cursor = first.Next
	last, err := s.WorkflowActivity(ctx, id, in, nil)
	require.NoError(t, err)
	require.Len(t, last.Items, 2)
	require.Empty(t, last.Next)
	for i, item := range append(first.Items, last.Items...) {
		require.Equal(t, fmt.Sprintf("earlier-%d", 21-i), item.Run)
		require.True(t, item.Historical)
		require.NotContains(t, item.Title, "Private task input")
	}
}

func TestWorkflowActivityIndirectDefaults(t *testing.T) {
	s, id := queueFixture(t)
	ctx := t.Context()
	s.SetWorkflowAgentResolver(func(_ context.Context, _ domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
		return flow.TaskAgentSettings{Model: r.Model, Effort: r.Effort, AccountID: "fixture"}, nil
	})
	examples := flow.ExampleDefinitions()
	spec, design := examples[0], examples[3]
	newer := spec
	newer.Ref = "team.specification@2"
	newer.Source = strings.Replace(newer.Source, spec.Ref, newer.Ref, 1)
	for _, d := range []flow.Definition{spec, newer, design} {
		_, err := s.EditWorkflow(ctx, id, "publish", "", d)
		require.NoError(t, err)
	}
	cfg := queueSettings()
	cfg.WorkflowRef = design.Ref
	_, err := s.UpdateProjectSettings(ctx, string(id), "demo", domain.ProjectConfig{WorkQueueDefaults: &cfg})
	require.NoError(t, err)
	lookup := func(ref string) []store.WorkflowActivityItem {
		t.Helper()
		page, err := s.WorkflowActivity(ctx, id, store.WorkflowActivityRequest{Ref: ref}, nil)
		require.NoError(t, err)
		require.False(t, page.Incomplete)
		return page.Items
	}
	require.Len(t, lookup(design.Ref), 1)
	require.Empty(t, lookup(newer.Ref))
	items := lookup(spec.Ref)
	require.Len(t, items, 1)
	require.Equal(t, "Project defaults", items[0].Kind)
	require.Equal(t, design.Ref, items[0].Root)
	require.Equal(t, []string{"design · " + spec.Ref}, items[0].Calls)
}
