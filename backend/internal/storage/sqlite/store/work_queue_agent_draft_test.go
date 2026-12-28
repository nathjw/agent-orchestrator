package store_test

import (
	"database/sql"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func TestAgentDraftMutationAuditAndChangeEvents(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	p := domain.ProjectID("p")
	if err := s.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureWorkQueue(t.Context(), p, "lane", time.Now()); err != nil {
		t.Fatal(err)
	}
	actor, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: p, Kind: domain.KindWorker, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	prerequisite := queueItem(t, s, p, "prerequisite", "lane")
	item := queueItem(t, s, p, "draft", "lane")
	item.Draft = true
	if err := s.EditWorkQueueItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	item = readQueueItem(t, s, item.ID)
	events, err := s.EventsAfter(t.Context(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	seq := events[len(events)-1].Seq
	item.Title = "Edited"
	item.UpdatedAt = time.Now().UTC()
	revision := item.Revision
	item.DependencyIDs = []string{prerequisite.ID, "missing"}
	if err := s.EditWorkQueueDraft(t.Context(), &item, actor.ID); !errors.Is(err, domain.ErrWorkQueueDependency) {
		t.Fatal("invalid link", err)
	}
	if saved := readQueueItem(t, s, item.ID); saved.Revision != revision || saved.Title == item.Title || len(saved.Dependencies) != 0 {
		t.Fatal("failed validation wrote the draft", saved)
	}
	item.DependencyIDs = []string{prerequisite.ID}
	if err := s.EditWorkQueueDraft(t.Context(), &item, actor.ID); err != nil {
		t.Fatal(err)
	}
	if len(item.Dependencies) != 1 || item.Dependencies[0].ID != prerequisite.ID {
		t.Fatal("edit returned stale dependencies", item.Dependencies)
	}
	if err := s.EditWorkQueueDraft(t.Context(), &item, actor.ID); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal("replayed edit", err)
	}
	current := readQueueItem(t, s, item.ID)
	for _, draft := range []bool{false, true} {
		require.ErrorIs(t, s.TransitionWorkQueueDraft(t.Context(), &current, actor.ID), domain.ErrWorkQueueConflict)
		current.Draft = draft
		current.UpdatedAt = time.Now().UTC()
		require.NoError(t, s.TransitionWorkQueueDraft(t.Context(), &current, actor.ID))
		current.Revision++
		require.Equal(t, current, readQueueItem(t, s, item.ID))
		require.Equal(t, []string{prerequisite.ID}, current.DependencyIDs)
	}
	if err := s.DeleteWorkQueueDraft(t.Context(), p, item.ID, revision, actor.ID, time.Now()); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal("stale delete", err)
	}
	if err := s.DeleteWorkQueueDraft(t.Context(), p, item.ID, current.Revision, actor.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	// A rejected reuse must retain all historical audit rows and emit no
	// new item event; stale revision-based requests must not find a new item.
	if _, err := s.CreateWorkQueueItem(t.Context(), item); !errors.Is(err, domain.ErrWorkQueueItemRetired) {
		t.Fatal("retired identity was reused", err)
	}
	events, err = s.EventsAfter(t.Context(), seq, 100)
	if err != nil {
		t.Fatal(err)
	}
	itemEvents := 0
	for _, event := range events {
		if !strings.Contains(string(event.Payload), "workQueueChanged") {
			t.Fatal(event)
		}
		if strings.Contains(string(event.Payload), `"itemId":"draft"`) {
			itemEvents++
		}
	}
	if itemEvents != 4 || len(events) != 5 {
		t.Fatal("expected one edit, one dependency insertion, two transitions and one deletion", events)
	}
	uri := url.URL{Scheme: "file", Path: filepath.Join(dir, "ao.db"), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(t.Context(), `SELECT action, actor_session_id, revision, created_at FROM work_queue_draft_mutations ORDER BY revision`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for i, want := range []string{"edit", "edit", "edit", "delete"} {
		if !rows.Next() {
			t.Fatal("missing audit row", rows.Err())
		}
		var action, who string
		var rev int64
		var at time.Time
		if err := rows.Scan(&action, &who, &rev, &at); err != nil {
			t.Fatal(err)
		}
		if action != want || who != string(actor.ID) || rev != revision+int64(i) || at.IsZero() {
			t.Fatal(action, who, rev, at)
		}
	}
	if rows.Next() || rows.Err() != nil {
		t.Fatal("unexpected audit rows", rows.Err())
	}
}

func TestAgentDraftStorageRejectsWrongProjectAndAdmittedStates(t *testing.T) {
	for _, state := range []string{"pending", "in_progress", "completed"} {
		t.Run(state, func(t *testing.T) {
			s, p := queueFixture(t)
			actor, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: p, Kind: domain.KindWorker, CreatedAt: time.Now(), UpdatedAt: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
			item := queueItem(t, s, p, "draft", "lane-a")
			item.Draft = true
			if err := s.EditWorkQueueItem(t.Context(), item); err != nil {
				t.Fatal(err)
			}
			item = readQueueItem(t, s, item.ID)
			foreign := item
			foreign.ProjectID = "foreign"
			if err := s.EditWorkQueueDraft(t.Context(), &foreign, actor.ID); err == nil {
				t.Fatal("cross-project edit accepted")
			}
			if err := s.DeleteWorkQueueDraft(t.Context(), "foreign", item.ID, item.Revision, actor.ID, time.Now()); err == nil {
				t.Fatal("cross-project delete accepted")
			}
			if state != "pending" {
				item.Draft = false
				if err := s.EditWorkQueueItem(t.Context(), item); err != nil {
					t.Fatal(err)
				}
				item = readQueueItem(t, s, item.ID)
			}
			now := time.Now()
			item.StartedAt = &now
			item.State = state
			if state == "completed" {
				item.Phase = "completed"
				item.Outcome = "cancelled"
				item.CompletedAt = &now
			}
			if err := s.UpdateWorkQueueItem(t.Context(), item); err != nil {
				t.Fatal(err)
			}
			item = readQueueItem(t, s, item.ID)
			if err := s.EditWorkQueueDraft(t.Context(), &item, actor.ID); !errors.Is(err, domain.ErrWorkQueueConflict) {
				t.Fatal(err)
			}
			if err := s.DeleteWorkQueueDraft(t.Context(), p, item.ID, item.Revision, actor.ID, time.Now()); !errors.Is(err, domain.ErrWorkQueueConflict) {
				t.Fatal(err)
			}
		})
	}
}

func TestAgentDraftWorkflowRevalidatedOnApproval(t *testing.T) {
	s, project := queueFixture(t)
	ctx := t.Context()
	actor, err := s.CreateSession(ctx, domain.SessionRecord{ProjectID: project, Kind: domain.KindWorker, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	require.NoError(t, err)
	item := queueItem(t, s, project, "draft", "lane-a")
	item.Draft = true
	require.NoError(t, s.EditWorkQueueItem(ctx, item))
	item = readQueueItem(t, s, item.ID)
	item.Settings.TaskType = domain.TaskImplementation
	item.Settings.WorkflowRef = domain.ImplementationWorkflow
	require.NoError(t, s.EditWorkQueueDraft(ctx, &item, actor.ID))
	saved := readQueueItem(t, s, item.ID)
	require.NotEmpty(t, saved.Settings.WorkflowSnapshot)
	enableQueue(t, s, project)
	_, claimed, err := s.ClaimWorkQueueItem(ctx, project, "attempt", "dispatch", time.Now())
	require.NoError(t, err)
	require.False(t, claimed)

	approval := saved
	approval.Draft = false
	approval.Settings.WorkflowRef = "team.unpublished@1"
	require.ErrorIs(t, s.EditWorkQueueItem(ctx, approval), domain.ErrWorkQueueWorkflow)
	require.Equal(t, saved, readQueueItem(t, s, item.ID))
	approval.Settings.WorkflowRef = saved.Settings.WorkflowRef
	approval.Settings.WorkflowSnapshot = "stale"
	require.NoError(t, s.EditWorkQueueItem(ctx, approval))
	approved := readQueueItem(t, s, item.ID)
	require.False(t, approved.Draft)
	require.Equal(t, saved.Settings, approved.Settings)
	raw, err := s.WorkflowGraph(ctx, approved.Settings.WorkflowSnapshot)
	require.NoError(t, err)
	_, err = workflow.PinnedImplementation(raw, approved.Settings.WorkflowSnapshot, domain.ImplementationWorkflow, true, approved.Settings.AutoMerge)
	require.NoError(t, err)
	approved.Draft = true
	approved.Settings.WorkflowRef = ""
	require.ErrorIs(t, s.EditWorkQueueDraft(ctx, &approved, actor.ID), domain.ErrWorkQueueConflict)
	started, claimed, err := s.ClaimWorkQueueItem(ctx, project, "attempt", "dispatch", time.Now())
	require.NoError(t, err)
	require.True(t, claimed)
	require.Equal(t, saved.Settings, started.Settings)
}
