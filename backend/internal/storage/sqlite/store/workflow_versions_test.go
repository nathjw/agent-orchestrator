package store_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func TestWorkflowVersionRaceAndMove(t *testing.T) {
	s, id := queueFixture(t)
	ctx := t.Context()
	const ref = "team.edit@13"
	results := make(chan error, 2)
	start := make(chan struct{})
	for _, note := range []string{"first", "second"} {
		go func() {
			<-start
			_, err := s.EditWorkflow(ctx, id, "draft", "", flow.Definition{Ref: ref, Source: "id: " + ref + "\n# " + note})
			results <- err
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	require.NoError(t, a)
	require.ErrorContains(t, b, "revision changed")
	winner := projectWorkflow(t, s, id, ref)
	require.Equal(t, int64(1), winner.Revision)
	moved := func(from flow.Definition, to string) error {
		_, err := s.EditWorkflowDocument(ctx, id, "draft", "", flow.Definition{Ref: to, Source: strings.Replace(from.Source, from.Ref, to, 1)}, nil, &flow.DraftOrigin{Ref: from.Ref, Revision: from.Revision, Generation: from.Family.Generation})
		return err
	}
	draft, err := s.EditWorkflow(ctx, id, "draft", "", winner)
	require.NoError(t, err)
	require.Error(t, moved(winner, "team.edit@14"))
	require.NoError(t, moved(draft.Definition, "team.edit@14"))
	require.Error(t, moved(draft.Definition, "team.edit@15"))
	fresh, err := s.EditWorkflow(ctx, id, "copy", domain.ImplementationWorkflow, flow.Definition{Ref: ref})
	require.NoError(t, err)
	require.Greater(t, fresh.Definition.Revision, draft.Definition.Revision)
	require.Error(t, moved(fresh.Definition, "team.edit@14"))
	require.Equal(t, fresh.Definition.Revision, projectWorkflow(t, s, id, ref).Revision)
	published, err := s.EditWorkflow(ctx, id, "publish", "", fresh.Definition)
	require.NoError(t, err)
	require.Error(t, moved(published.Definition, "team.other@1"))
	_, err = s.EditWorkflow(ctx, id, "publish", "", fresh.Definition)
	require.Error(t, err)
	_, err = s.EditWorkflow(ctx, id, "copy", domain.ImplementationWorkflow, flow.Definition{Ref: "team.edit@1000000000"})
	require.Error(t, err)
}

func TestWorkflowVersionMovePreservesConcurrentDetails(t *testing.T) {
	s, id := queueFixture(t)
	ctx := t.Context()
	draft, err := s.EditWorkflow(ctx, id, "draft", "", flow.Definition{Ref: "team.only@1", Source: "id: team.only@1\nsteps: []"})
	require.NoError(t, err)
	d := draft.Definition
	from := flow.DraftOrigin{Ref: d.Ref, Revision: d.Revision, Generation: d.Family.Generation}
	update := libraryRequest(d, "details")
	update.Details = &flow.Details{Name: "Operator edit", Description: "Keep this description"}
	_, err = s.ManageWorkflow(ctx, id, update)
	require.NoError(t, err)
	sibling := flow.Definition{Ref: "team.only@2", Source: "id: team.only@2\nsteps: []",
		InitialDetails: &flow.Details{Name: "Stale creation details", Description: "Do not overwrite"}}
	_, err = s.EditWorkflowDocument(ctx, id, "draft", "", sibling, nil, &from)
	require.ErrorContains(t, err, "already exists")
	target := flow.Definition{Ref: "team.other@1", Source: "id: team.other@1\nsteps: []"}
	_, err = s.EditWorkflowDocument(ctx, id, "draft", "", target, nil, &from)
	require.ErrorContains(t, err, "workflow changed")
	current := projectWorkflow(t, s, id, d.Ref)
	require.Equal(t, d.Revision, current.Revision)
	require.Equal(t, d.Source, current.Source)
	require.Equal(t, update.Details.Name, current.Family.Name)
	require.Equal(t, update.Details.Description, current.Family.Description)
	require.Greater(t, current.Family.Generation, from.Generation)
	// Retrying under an independent ID must leave the conflicting source intact.
	retry := flow.Definition{Ref: "team.independent@1", Source: "id: team.independent@1\nsteps: []",
		InitialDetails: &flow.Details{Name: "Independent", Description: "My changes"}}
	_, err = s.EditWorkflowDocument(ctx, id, "draft", "", retry, nil, nil)
	require.NoError(t, err)
	copy := projectWorkflow(t, s, id, retry.Ref)
	require.Equal(t, retry.InitialDetails.Name, copy.Family.Name)
	require.Equal(t, retry.InitialDetails.Description, copy.Family.Description)
	require.Equal(t, current, projectWorkflow(t, s, id, d.Ref))
	// An explicit move after reloading the source can use the fresh generation.
	from.Generation = current.Family.Generation
	_, err = s.EditWorkflowDocument(ctx, id, "draft", "", sibling, nil, &from)
	require.ErrorContains(t, err, "already exists")
	require.Equal(t, current, projectWorkflow(t, s, id, d.Ref))
	_, err = s.EditWorkflowDocument(ctx, id, "draft", "", target, nil, &from)
	require.NoError(t, err)
}

func TestWorkflowVersionHistoryAndPinnedQueueRestart(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	require.NoError(t, err)
	defer func() { require.NoError(t, s.Close()) }()
	resolve := func(_ context.Context, _ domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
		return flow.TaskAgentSettings{Model: r.Model, Effort: r.Effort, AccountID: "fixture"}, nil
	}
	s.SetWorkflowAgentResolver(resolve)
	const id = "project"
	require.NoError(t, s.UpsertProject(ctx, domain.ProjectRecord{ID: id, Path: t.TempDir(), RegisteredAt: time.Now()}))
	require.NoError(t, s.EnsureWorkQueue(ctx, id, "lane", time.Now()))
	publish := func(d flow.Definition) flow.Definition {
		saved, e := s.EditWorkflow(ctx, id, "draft", "", d)
		require.NoError(t, e)
		v, e := s.EditWorkflow(ctx, id, "publish", "", saved.Definition)
		require.NoError(t, e)
		return v.Definition
	}
	examples := flow.ExampleDefinitions()
	publish(examples[0])
	design := examples[3]
	design.Source = strings.Replace(design.Source, design.Ref, "team.design-first@9", 1)
	design.Ref = "team.design-first@9"
	design.InitialDetails = &flow.Details{Name: "Design first"}
	design.Source = strings.Replace(design.Source, "{template: ao.impact-reader@1}", `{harness: codex, model: default, effort: high, instructions: Inspect the original design., inputs: {brief: Text, files: "Artifact[]"}, returns: Artifact}`, 1)
	v9 := publish(design)
	copyVersion := func(base flow.Definition, ref string, details *flow.Details) flow.Definition {
		d, e := s.EditWorkflow(ctx, id, "copy", base.Ref, flow.Definition{Ref: ref, InitialDetails: details})
		require.NoError(t, e)
		return d.Definition
	}
	edit := copyVersion(v9, "team.design-first@10", nil)
	edit.Source = strings.Replace(edit.Source, "Inspect the original design.", "Inspect the updated design.", 1)
	v10 := publish(edit)
	before := queueItem(t, s, id, "before", "lane")
	before.Settings.TaskType = domain.TaskImplementation
	item := queueItem(t, s, id, "item", "lane")
	item.Settings.TaskType = domain.TaskImplementation
	item.Draft = true
	item.Settings.WorkflowRef = v9.Ref
	require.NoError(t, s.EditWorkQueueItem(ctx, item))
	item = readQueueItem(t, s, item.ID)
	snapshot := item.Settings.WorkflowSnapshot
	require.NotEmpty(t, snapshot)
	v12 := publish(copyVersion(v10, "team.design-first@12", nil))
	restore := publish(copyVersion(v9, "team.design-first@13", nil))
	duplicate := publish(copyVersion(v9, "team.separate@1", &flow.Details{Name: "Independent"}))
	require.NoError(t, s.MoveWorkQueueItem(ctx, id, item.ID, "lane", before.ID, "", item.Revision, time.Now()))
	item = readQueueItem(t, s, item.ID)
	item.Title = "Updated brief"
	require.NoError(t, s.EditWorkQueueItem(ctx, item))
	item = readQueueItem(t, s, item.ID)
	item.Draft = false
	require.NoError(t, s.EditWorkQueueItem(ctx, item))
	require.NoError(t, s.Close())
	s, err = sqlite.Open(dir)
	require.NoError(t, err)
	s.SetWorkflowAgentResolver(resolve)
	item = readQueueItem(t, s, item.ID)
	require.False(t, item.Draft)
	require.Equal(t, v9.Ref, item.Settings.WorkflowRef)
	require.Equal(t, snapshot, item.Settings.WorkflowSnapshot)
	docs, err := s.WorkflowDefinitions(ctx, id)
	require.NoError(t, err)
	for _, v := range []flow.Definition{v9, v10, v12, restore, duplicate} {
		d := projectWorkflow(t, s, id, v.Ref)
		require.True(t, d.Published)

		require.Equal(t, v.Document, d.Source)
		def, contract, e := flow.CatalogueEntry(d, docs)
		require.NoError(t, e)
		require.Equal(t, "implementation", def.TaskType)
		require.Greater(t, contract.Depth, 1)
		require.Greater(t, contract.Expanded, 5)
		require.Contains(t, contract.Dependencies, examples[0].Ref)
		_, e = s.ResolveWorkflow(ctx, id, flow.Selection{Ref: v.Ref, Harness: "codex", Queued: true})
		require.NoError(t, e)
		if v.Ref == duplicate.Ref {
			require.Equal(t, "Independent", d.Family.Name)
		} else {
			require.Equal(t, "Design first", d.Family.Name)
		}
	}
	for _, v := range []flow.Definition{restore, duplicate} {
		require.Contains(t, v.Source, "Inspect the original design.")
	}
	require.Contains(t, v12.Source, "Inspect the updated design.")
}

func TestWorkflowLaunchCheckAlwaysUsesPublishedInputs(t *testing.T) {
	s, id := queueFixture(t)
	ctx := t.Context()
	const ref = "team.check@1"
	for _, example := range flow.ExampleDefinitions() {
		if example.Ref == "team.research@1" {
			_, err := s.EditWorkflow(ctx, id, "publish", "", flow.Definition{Ref: ref, Source: strings.Replace(example.Source, example.Ref, ref, 1)})
			require.NoError(t, err)
		}
	}
	check := &flow.LaunchCheck{Task: domain.TaskPlanning, Queued: true, Draft: true}
	preview := func(op string) (flow.Preview, error) {
		return s.EditWorkflowFor(ctx, id, op, "", flow.Definition{Ref: ref}, &flow.ReviewerSelection{Launch: check})
	}
	v, err := preview("preview")
	require.NoError(t, err)
	require.Len(t, v.InputIssues, 2)
	require.Equal(t, "min_items", v.InputIssues[0].Code)
	require.Equal(t, "non_blank", v.InputIssues[1].Code)
	_, err = preview("validate")
	require.ErrorContains(t, err, "require a preview")
	for _, count := range []int{-1, 9} {
		check.FileCount = count
		_, err = preview("preview")
		require.ErrorContains(t, err, "attachment count")
	}
}
