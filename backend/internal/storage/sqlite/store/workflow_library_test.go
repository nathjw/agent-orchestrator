package store_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func libraryRequest(d flow.Definition, action string) flow.LibraryRequest {
	return flow.LibraryRequest{Action: action, Ref: d.Ref, Generation: d.Family.Generation, Revision: d.Revision}
}

func projectWorkflow(t *testing.T, s *sqlite.Store, id domain.ProjectID, ref string) flow.Definition {
	t.Helper()
	docs, err := s.WorkflowDefinitions(t.Context(), id)
	require.NoError(t, err)
	for _, d := range docs {
		if d.Ref == ref {
			return d
		}
	}
	t.Fatal("missing workflow", ref)
	return flow.Definition{}
}

func TestWorkflowLibraryDraftFences(t *testing.T) {
	ctx := t.Context()
	s, id := queueFixture(t)
	create := func(ref string) flow.Definition {
		copyResult, err := s.EditWorkflow(ctx, id, "copy", domain.ImplementationWorkflow, flow.Definition{Ref: ref})
		require.NoError(t, err)
		return copyResult.Definition
	}
	save := func(d flow.Definition, op string) flow.Definition {
		saved, err := s.EditWorkflow(ctx, id, op, "", d)
		require.NoError(t, err)
		return saved.Definition
	}
	published := save(create("team.edit@1"), "publish")
	d := create("team.edit@2")
	remove := func(d flow.Definition) error {
		_, err := s.ManageWorkflow(ctx, id, libraryRequest(d, "deleteDraft"))
		return err
	}
	changed := save(d, "draft")
	require.Error(t, remove(d))
	require.NoError(t, remove(changed))
	require.Error(t, remove(changed))
	replacement := create(d.Ref)
	require.Greater(t, replacement.Revision, changed.Revision)
	require.Error(t, remove(changed))
	_, err := s.EditWorkflow(ctx, id, "draft", "", changed)
	require.Error(t, err)
	save(replacement, "publish")
	require.Error(t, remove(replacement))
	require.Error(t, remove(projectWorkflow(t, s, id, published.Ref)))
	require.Equal(t, published.Document, projectWorkflow(t, s, id, published.Ref).Source)
}

func TestWorkflowLibraryArchiveAndQueueRestart(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	require.NoError(t, err)
	defer func() { require.NoError(t, s.Close()) }()
	const id = "demo"
	const ref = "team.release@1"
	for _, project := range []domain.ProjectID{id, "other"} {
		require.NoError(t, s.UpsertProject(ctx, domain.ProjectRecord{ID: string(project), Path: t.TempDir(), RegisteredAt: time.Now()}))
		for _, r := range []string{ref, "team.release@12"} {
			d, err := s.EditWorkflow(ctx, project, "copy", domain.ImplementationWorkflow, flow.Definition{Ref: r})
			require.NoError(t, err)
			_, err = s.EditWorkflow(ctx, project, "publish", "", d.Definition)
			require.NoError(t, err)
		}
	}
	before := projectWorkflow(t, s, id, ref)
	req := libraryRequest(before, "details")
	req.Details = &flow.Details{Name: "Implementation", Description: "Release · 変更"}
	_, err = s.ManageWorkflow(ctx, id, req)
	require.NoError(t, err)
	_, err = s.ManageWorkflow(ctx, id, req)
	require.Error(t, err)
	require.NoError(t, s.EnsureWorkQueue(ctx, id, "lane", time.Now()))
	item := queueItem(t, s, id, "item", "lane")
	item.Settings.TaskType = domain.TaskImplementation
	item.Draft = true
	item.Settings.WorkflowRef = ref
	require.NoError(t, s.EditWorkQueueItem(ctx, item))
	saved := readQueueItem(t, s, item.ID)
	require.NotEmpty(t, saved.Settings.WorkflowSnapshot)
	manage := func(action string) (flow.Usage, error) {
		return s.ManageWorkflow(ctx, id, libraryRequest(projectWorkflow(t, s, id, ref), action))
	}
	_, err = manage("archive")
	require.NoError(t, err)
	require.NoError(t, s.Close())
	s, err = sqlite.Open(dir)
	require.NoError(t, err)
	for _, r := range []string{ref, "team.release@12"} {
		d := projectWorkflow(t, s, id, r)
		require.Equal(t, req.Details.Name, d.Family.Name)
		require.Equal(t, req.Details.Description, d.Family.Description)
		require.True(t, d.Family.Archived)
		require.False(t, projectWorkflow(t, s, "other", r).Family.Archived)
	}
	after := projectWorkflow(t, s, id, ref)
	after.Family = before.Family
	require.Equal(t, before, after)
	require.Equal(t, saved, readQueueItem(t, s, item.ID))
	usage, err := manage("assess")
	require.NoError(t, err)
	require.Equal(t, 2, usage.Versions)
	require.Equal(t, []string{"Queue item · item"}, usage.Uses)
	require.Empty(t, usage.Uncertain)
	saved.Draft = false
	require.ErrorContains(t, s.EditWorkQueueItem(ctx, saved), "restore")
	require.Equal(t, saved.Settings, readQueueItem(t, s, item.ID).Settings)
	_, err = manage("deletePermanently")
	require.Error(t, err)
	draft, err := s.EditWorkflow(ctx, id, "copy", ref, flow.Definition{Ref: "team.release@13"})
	require.NoError(t, err)
	_, err = s.EditWorkflow(ctx, id, "publish", "", draft.Definition)
	require.ErrorContains(t, err, "restore")
	_, err = manage("restore")
	require.NoError(t, err)
	_, err = s.EditWorkflow(ctx, id, "publish", "", draft.Definition)
	require.NoError(t, err)
}

func TestWorkflowLibraryPermanentDeletion(t *testing.T) {
	ctx := t.Context()
	const ref = "team.release@1"
	for _, scenario := range []string{"unused", "unreadable", "nested", "settings", "new owner", "sibling draft", "history", "spawn", "concurrent settings"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			s, err := sqlite.Open(dir)
			require.NoError(t, err)
			defer func() { require.NoError(t, s.Close()) }()
			const id = "project"
			require.NoError(t, s.UpsertProject(ctx, domain.ProjectRecord{ID: id, Path: t.TempDir(), RegisteredAt: time.Now()}))
			d, err := s.EditWorkflow(ctx, id, "copy", domain.ImplementationWorkflow, flow.Definition{Ref: ref, InitialDetails: &flow.Details{Name: "Old release"}})
			require.NoError(t, err)
			pub, err := s.EditWorkflow(ctx, id, "publish", "", d.Definition)
			require.NoError(t, err)
			launch, err := s.ResolveWorkflow(ctx, id, flow.Selection{Ref: ref, Harness: "codex"})
			require.NoError(t, err)
			_, err = s.ManageWorkflow(ctx, id, libraryRequest(pub.Definition, "deletePermanently"))
			require.Error(t, err)
			_, err = s.ManageWorkflow(ctx, id, libraryRequest(pub.Definition, "archive"))
			require.NoError(t, err)
			archived := projectWorkflow(t, s, id, ref)
			check := func() (flow.Usage, error) { return s.ManageWorkflow(ctx, id, libraryRequest(archived, "assess")) }
			usage, err := check()
			require.NoError(t, err)
			require.Empty(t, usage.Uses)
			require.Empty(t, usage.Uncertain)
			draft := func(r, source string) {
				_, err := s.EditWorkflow(ctx, id, "draft", "", flow.Definition{Ref: r, Source: source})
				require.NoError(t, err)
			}
			owner := func() error {
				_, err := s.CreateSession(ctx, domain.SessionRecord{WorkflowRef: ref, WorkflowLaunch: launch, ProjectID: id, Kind: domain.KindWorker, Harness: domain.HarnessCodex, CreatedAt: time.Now(), UpdatedAt: time.Now()})
				return err
			}
			cfg := queueSettings()
			cfg.WorkflowRef = ref
			settings := func() error {
				_, err := s.UpdateProjectSettings(ctx, id, "demo", domain.ProjectConfig{WorkQueueDefaults: &cfg})
				return err
			}
			switch scenario {
			case "concurrent settings":
				written := make(chan error, 1)
				go func() { written <- settings() }()
				_, deletion := s.ManageWorkflow(ctx, id, libraryRequest(archived, "deletePermanently"))
				require.NotEqual(t, deletion == nil, <-written == nil, "exactly one write must commit")
				return
			case "history", "spawn":
				root, e := s.CreateSession(ctx, domain.SessionRecord{ProjectID: id, Kind: domain.KindWorker, Harness: domain.HarnessCodex, CreatedAt: time.Now(), UpdatedAt: time.Now()})
				require.NoError(t, e)
				if scenario == "spawn" {
					_, _, e = s.ReserveCoordinationWork(ctx, domain.CoordinationWork{ID: "pending", RequestHash: "one", CallerSessionID: root.ID, Operation: "spawn", PayloadJSON: `{"spawn":{"workflowRef":"team.release@1"}}`, CreatedAt: time.Now()})
					require.NoError(t, e)
				} else {
					// A switched task has no current selection. Only the old,
					// inactive run and its immutable graph identify the use.
					require.NoError(t, s.WorkflowWrite(ctx, root.ID, func(q *gen.Queries) error {
						if e := q.SaveWorkflowSnapshot(ctx, gen.SaveWorkflowSnapshotParams{Digest: launch.Snapshot, Graph: launch.Graph}); e != nil {
							return e
						}
						if e := q.InsertWorkflowRun(ctx, gen.InsertWorkflowRunParams{ID: "prior", Root: string(root.ID), Epoch: 1, Executor: "engine", Snapshot: launch.Snapshot, Policy: 1, Checkpoint: []byte{1}}); e != nil {
							return e
						}
						_, e := q.AdvanceWorkflowRun(ctx, gen.AdvanceWorkflowRunParams{ID: "prior", ExpectedActive: true, ExpectedPolicy: 1, Policy: 1, Checkpoint: []byte{1}})
						return e
					}))
				}
				u, e := check()
				require.NoError(t, e)
				require.Len(t, u.Uses, 1)
				require.Empty(t, u.Uncertain)
			case "unreadable":
				draft("team.notes@1", "steps: [")
			case "nested":
				draft("team.child@1", "id: team.child@1\nsteps: [{then: [{call: team.release@1}]}]")
				draft("team.parent@1", "id: team.parent@1\nwatch: [{steps: [{call: team.child@1}]}]")
				u, e := check()
				require.NoError(t, e)
				require.Len(t, u.Uses, 2)
			case "settings":
				require.NoError(t, settings())
			case "new owner":
				require.NoError(t, owner())
			case "sibling draft":
				draft("team.release@2", "id: team.release@2")
			case "unused":
				draft("team.notes@1", "id: team.notes@1\n# call: team.release@1\nsteps: [{with: {call: team.release@1}}]")
			}
			_, err = s.ManageWorkflow(ctx, id, libraryRequest(archived, "deletePermanently"))
			if scenario != "unused" {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.NoError(t, s.Close())
			s, err = sqlite.Open(dir)
			require.NoError(t, err)
			require.ErrorContains(t, settings(), "permanently deleted")
			require.ErrorContains(t, owner(), "permanently deleted")
			_, err = s.ResolveWorkflow(ctx, id, flow.Selection{Ref: ref, Harness: "codex"})
			require.Error(t, err)
			for _, r := range []string{ref, "team.release@77"} {
				_, err = s.EditWorkflow(ctx, id, "publish", "", flow.Definition{Ref: r, Source: strings.ReplaceAll(pub.Definition.Source, ref, r)})
				require.ErrorContains(t, err, "permanently deleted")
			}
			require.NotEmpty(t, projectWorkflow(t, s, id, "team.notes@1").Source)
		})
	}
}
