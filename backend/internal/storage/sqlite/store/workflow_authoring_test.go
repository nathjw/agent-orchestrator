package store_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

func TestWorkflowAuthorisationAtWrite(t *testing.T) {
	dir := t.TempDir()
	s := sqlitetest.MustOpenAt(t, dir)
	ctx, now := t.Context(), time.Now().UTC()
	require.NoError(t, s.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: dir, RegisteredAt: now}))
	session, err := s.CreateSession(ctx, domain.SessionRecord{Kind: domain.KindOrchestrator, ProjectID: "p", CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	id := string(session.ID)
	epoch := session.CreatedAt.UTC().Format(time.RFC3339Nano)
	agent := caller.WithAgentIdentity(caller.With(ctx, id), id, "p", epoch)
	save := func(ctx context.Context, d flow.Definition) error {
		_, err := s.SaveAgentWorkflowDraft(ctx, "p", d)
		return err
	}
	draft := flow.Definition{Ref: "team.edit@1", Source: "id: team.edit@1\nsteps: []"}
	for _, denied := range []context.Context{ctx, caller.With(ctx, id), caller.WithAgentIdentity(ctx, id, "p", epoch), caller.WithAgentIdentity(agent, id, "p", "old"), caller.WithAgentIdentity(agent, id, "other", epoch), caller.With(agent, "impostor")} {
		require.ErrorIs(t, save(denied, draft), store.ErrWorkflowScope)
	}
	require.NoError(t, save(agent, draft))
	require.Error(t, save(agent, draft))
	draft.Revision = 1
	draft.Source = strings.Replace(flow.Implementation, domain.ImplementationWorkflow, draft.Ref, 1)
	_, err = s.EditWorkflow(agent, "p", "publish", "", draft)
	require.ErrorIs(t, err, store.ErrWorkflowScope)
	_, err = s.EditWorkflowFor(agent, "p", "preview", "", draft, &flow.ReviewerSelection{})
	require.ErrorIs(t, err, store.ErrWorkflowScope)
	_, err = s.EditWorkflowDocument(agent, "p", "draft", "", flow.Definition{Ref: "team.edit@2", Source: "id: team.edit@2\nsteps: []"}, nil, &flow.DraftOrigin{Ref: draft.Ref, Revision: draft.Revision})
	require.ErrorIs(t, err, store.ErrWorkflowScope)
	_, err = s.ReservedWorkflowVersions(agent, "p")
	require.ErrorIs(t, err, store.ErrWorkflowScope)
	_, err = s.RetiredWorkflowFamilies(agent, "p")
	require.ErrorIs(t, err, store.ErrWorkflowScope)
	// Change durable fences after a successful read, without going via the broker.
	raw, err := sql.Open("sqlite", filepath.Join(dir, "ao.db"))
	require.NoError(t, err)
	defer raw.Close()
	before, err := s.AgentWorkflowDefinitions(agent, "p")
	require.NoError(t, err)
	_, err = raw.ExecContext(ctx, "UPDATE sessions SET activity_state=? WHERE id=?", domain.ActivityExited, id)
	require.NoError(t, err)
	require.ErrorIs(t, save(agent, draft), store.ErrWorkflowScope)
	after, err := s.WorkflowDefinitions(ctx, "p")
	require.NoError(t, err)
	require.Equal(t, before, after)
	_, err = raw.ExecContext(ctx, "UPDATE sessions SET activity_state=? WHERE id=?", domain.ActivityIdle, id)
	require.NoError(t, err)
	for _, field := range []string{"task_agent_locked", "task_agent_stop_pending", "task_agent_archived", "is_terminated"} {
		_, err = raw.ExecContext(ctx, "UPDATE sessions SET "+field+"=1 WHERE id=?", id)
		require.NoError(t, err)
		require.ErrorIs(t, save(agent, draft), store.ErrWorkflowScope, field)
		_, err = raw.ExecContext(ctx, "UPDATE sessions SET "+field+"=0 WHERE id=?", id)
		require.NoError(t, err)
	}
	published, err := s.EditWorkflow(ctx, "p", "publish", "", draft)
	require.NoError(t, err)
	require.Error(t, save(agent, draft))
	draft.Revision = published.Definition.Revision
	require.Error(t, save(agent, draft))
	draft.Ref = "team.deleted@1"
	draft.Source = "id: team.deleted@1"
	require.Error(t, save(agent, draft))
	require.Error(t, save(agent, flow.Definition{Ref: domain.ImplementationWorkflow, Source: flow.Implementation}))
	docs, err := s.WorkflowDefinitions(agent, "p")
	require.NoError(t, err)
	require.Len(t, docs, len(flow.Builtins())+1)
	require.True(t, docs[len(docs)-1].Published)
}

func TestWorkflowAgentLibraryFences(t *testing.T) {
	ctx, now := t.Context(), time.Now().UTC()
	s := sqlitetest.MustOpen(t)
	require.NoError(t, s.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}))
	session, err := s.CreateSession(ctx, domain.SessionRecord{Kind: domain.KindWorker, ProjectID: "p", CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	id := string(session.ID)
	agent := caller.WithAgentIdentity(caller.With(ctx, id), id, "p", session.CreatedAt.UTC().Format(time.RFC3339Nano))
	const ref = "team.library@1"
	details := &flow.Details{Name: "Build", Description: "Managed by operator"}
	copy, err := s.EditWorkflow(ctx, "p", "copy", domain.ImplementationWorkflow, flow.Definition{Ref: ref, InitialDetails: details})
	require.NoError(t, err)
	d := copy.Definition
	_, err = s.ManageWorkflow(agent, "p", libraryRequest(d, "deleteDraft"))
	require.ErrorIs(t, err, store.ErrWorkflowScope)
	edit := flow.Definition{Ref: ref, Revision: d.Revision, Source: d.Source + "\n# edit"}
	saved, err := s.SaveAgentWorkflowDraft(agent, "p", edit)
	require.NoError(t, err)
	require.Equal(t, details.Name, saved.Family.Name)
	require.Equal(t, details.Description, saved.Family.Description)
	require.Greater(t, saved.Family.Generation, d.Family.Generation)
	_, err = s.SaveAgentWorkflowDraft(agent, "p", edit)
	require.ErrorContains(t, err, "revision changed")
	stored := []flow.Definition{projectWorkflow(t, s, "p", ref)}
	flow.AttachTemplates(stored, nil)
	require.Equal(t, saved, stored[0])
	pub, err := s.EditWorkflow(ctx, "p", "publish", "", saved)
	require.NoError(t, err)
	_, err = s.ManageWorkflow(ctx, "p", libraryRequest(pub.Definition, "archive"))
	require.NoError(t, err)
	_, err = s.ManageWorkflow(ctx, "p", libraryRequest(projectWorkflow(t, s, "p", ref), "deletePermanently"))
	require.NoError(t, err)
	for _, draft := range []flow.Definition{
		{Ref: "team.library@2", Source: "id: team.library@2"},
		{Ref: "team.caller@1", Source: "id: team.caller@1\nsteps:\n  - call: " + ref},
	} {
		_, err = s.SaveAgentWorkflowDraft(agent, "p", draft)
		require.ErrorContains(t, err, "permanently deleted")
	}
	docs, err := s.WorkflowDefinitions(ctx, "p")
	require.NoError(t, err)
	require.Len(t, docs, len(flow.Builtins()))
}

func TestWorkflowSavedTemplateMetadata(t *testing.T) {
	dir := t.TempDir()
	s := sqlitetest.MustOpenAt(t, dir)
	ctx := t.Context()
	require.NoError(t, s.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: dir, RegisteredAt: time.Now()}))
	const ref = "team.summary@1"
	const source = `{apiVersion: ao/v1, id: team.summary@1, name: Summary, harness: codex, model: default, effort: high, instructions: Summarise, inputs: {}, returns: Text}`
	edit := func(in flow.TemplateRequest) flow.Template {
		t.Helper()
		v, err := s.AgentTemplates(ctx, "p", in)
		require.NoError(t, err)
		return *v.Template
	}
	doc, err := flow.Import(source)
	require.NoError(t, err)
	check := func(saved flow.Template) {
		t.Helper()
		for _, operation := range []string{"validate", "preview"} {
			got := edit(flow.TemplateRequest{Operation: operation, Ref: ref})
			require.Equal(t, doc.Canonical(), got.Source)
			require.Equal(t, "Summary", got.Name)
			require.Equal(t, saved.Revision, got.Revision, operation)
			require.Equal(t, saved.Generation, got.Generation, operation)
			require.Equal(t, saved.Published, got.Published, operation)
			require.Equal(t, saved.Archived, got.Archived, operation)
		}
	}
	draft := edit(flow.TemplateRequest{Operation: "draft", Ref: ref, Source: source})
	check(draft)
	published := edit(flow.TemplateRequest{Operation: "publish", Ref: ref, Revision: draft.Revision})
	archived := edit(flow.TemplateRequest{Operation: "archive", Ref: ref, Revision: published.Revision, Generation: published.Generation})
	check(archived)
}
