package workqueue

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

func draftContext(t *testing.T, actor domain.SessionID) context.Context {
	return caller.WithAgentScope(t.Context(), string(actor), "p")
}
func draftString(s string) *string { return &s }

func TestManageDraftPreservesBriefFilesAndCreatorAcrossSessions(t *testing.T) {
	s, st, rt := fixture(t)
	root := t.TempDir()
	s.d.Attachments = attachmentstore.New(root)
	creator := queueActor(t, st, domain.SessionRecord{ProjectID: "p", DisplayName: "Planner"})
	editor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
	files := attachmentBytes("screenshot.txt", "same bytes")
	item, err := s.Raise(t.Context(), "p", creator.ID, AgentDraftInput{ClientRequestID: "plan", Title: "Original", Description: "Full description", Attachments: &files})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Raise(t.Context(), "p", editor.ID, AgentDraftInput{Title: "Test proposal", ClientRequestID: "other", Description: "Another proposal", Attachments: &files})
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlitetest.ArchiveTask(t.Context(), st, creator.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteTerminatedSession(t.Context(), creator.ID); err != nil {
		t.Fatal(err)
	}
	ctx := draftContext(t, editor.ID)
	saved, err := s.ReadDraft(ctx, "p", item.ID, editor.ID)
	if err != nil || !reflect.DeepEqual(item, saved) {
		t.Fatal("read lost content", saved, err)
	}
	result, err := s.EditDraft(ctx, "p", item.ID, editor.ID, AgentDraftEdit{Revision: item.Revision, Title: draftString("Revised")})
	if err != nil {
		t.Fatal(err)
	}
	edited := result.Item
	if edited.ID != item.ID || !edited.Draft || edited.State != "pending" || edited.Position != item.Position || edited.LaneID != item.LaneID || edited.Category != item.Category || edited.Prompt != item.Prompt || !reflect.DeepEqual(edited.Settings, item.Settings) || !reflect.DeepEqual(edited.Attachments, item.Attachments) || !reflect.DeepEqual(edited.RaisedByAgent, item.RaisedByAgent) || edited.Revision != item.Revision+1 || !reflect.DeepEqual(result.ChangedFields, []string{"title"}) {
		t.Fatal("partial edit lost fields", edited)
	}
	if _, err := s.EditDraft(ctx, "p", item.ID, editor.ID, AgentDraftEdit{Revision: item.Revision, Title: draftString("Retry")}); err == nil {
		t.Fatal("stale edit accepted")
	}
	if _, err := s.DeleteDraft(ctx, "p", item.ID, editor.ID, item.Revision); err == nil {
		t.Fatal("stale delete accepted")
	}
	lane, err := s.AddLane(t.Context(), "p", "New lane")
	if err != nil {
		t.Fatal(err)
	}
	replacement := append([]AttachmentInput{{Path: item.Attachments[0].Path}}, attachmentBytes("new.txt", "new")...)
	result, err = s.EditDraft(ctx, "p", item.ID, editor.ID, AgentDraftEdit{Revision: edited.Revision, Category: draftString("bug"), LaneID: &lane.ID, Description: draftString("Detailed revision"), Attachments: &replacement})
	if err != nil || result.Item.Category != "bug" || result.Item.LaneID != lane.ID || len(result.Item.Attachments) != 2 {
		t.Fatal(result, err)
	}
	saved = read(t, s, item.ID)
	if saved.Position != result.Item.Position {
		t.Fatal("response position was stale")
	}
	empty := []AttachmentInput{}
	result, err = s.EditDraft(ctx, "p", item.ID, editor.ID, AgentDraftEdit{Revision: saved.Revision, Attachments: &empty})
	if err != nil || len(result.Item.Attachments) != 0 {
		t.Fatal(result, err)
	}
	assertQueueFiles(t, root, item.ID)
	assertQueueFiles(t, root, other.ID, other.Attachments[0].Path)
	result, err = s.EditDraft(ctx, "p", item.ID, editor.ID, AgentDraftEdit{Revision: result.Item.Revision, Attachments: &files})
	if err != nil {
		t.Fatal(err)
	}
	deletion, err := s.DeleteDraft(ctx, "p", item.ID, editor.ID, result.Item.Revision)
	if err != nil || !deletion.Deleted || deletion.ID != item.ID {
		t.Fatal(deletion, err)
	}
	if _, err := s.DeleteDraft(ctx, "p", item.ID, editor.ID, result.Item.Revision); err == nil {
		t.Fatal("repeated delete claimed success")
	}
	assertQueueFiles(t, root, other.ID, other.Attachments[0].Path)
	if read(t, s, other.ID).Revision != other.Revision || rt.launches != 0 || len(rt.work) != 0 {
		t.Fatal("unrelated work changed")
	}
}

func TestManageDraftRejectsScopeActorsAndInvalidContent(t *testing.T) {
	s, st, _ := fixture(t)
	actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
	item, err := s.Raise(t.Context(), "p", actor.ID, AgentDraftInput{Title: "Test proposal", ClientRequestID: "scope", Description: "Brief"})
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []domain.SessionRecord{{}, {ProjectID: "p", IsTerminated: true}, {ProjectID: "p", TaskParentID: actor.ID, TaskAgentLocked: true}, {ProjectID: "p", TaskParentID: actor.ID, TaskAgentArchived: true}} {
		bad := queueActor(t, st, record)
		ctx := draftContext(t, bad.ID)
		if _, err := s.ReadDraft(ctx, "p", item.ID, bad.ID); err == nil {
			t.Fatal("read accepted bad actor")
		}
		if _, err := s.EditDraft(ctx, "p", item.ID, bad.ID, AgentDraftEdit{Revision: item.Revision, DependencyIDs: []string{}}); err == nil {
			t.Fatal("edit accepted bad actor")
		}
		if _, err := s.DeleteDraft(ctx, "p", item.ID, bad.ID, item.Revision); err == nil {
			t.Fatal("delete accepted bad actor")
		}
	}
	for _, ctx := range []context.Context{t.Context(), caller.WithAgentScope(t.Context(), "spoofed", "p"), caller.WithAgentScope(t.Context(), string(actor.ID), "foreign")} {
		if _, err := s.ReadDraft(ctx, "p", item.ID, actor.ID); err == nil {
			t.Fatal("untrusted scope accepted")
		}
	}
	ctx := draftContext(t, actor.ID)
	if _, err := s.ReadDraft(ctx, "foreign", item.ID, actor.ID); err == nil {
		t.Fatal("foreign project accepted")
	}
	if _, err := s.ReadDraft(ctx, "p", "missing", actor.ID); err == nil {
		t.Fatal("missing accepted")
	}
	for _, in := range []AgentDraftEdit{{Revision: 1}, {Revision: 0, Title: draftString("New")}, {Revision: 1, Title: draftString(" ")}, {Revision: 1, Description: draftString("")}, {Revision: 1, Category: draftString("")}, {Revision: 1, LaneID: draftString("")}} {
		if _, err := s.EditDraft(ctx, "p", item.ID, actor.ID, in); err == nil {
			t.Fatal("invalid edit accepted", in)
		}
	}
	promoted := false
	human, err := s.Edit(t.Context(), "p", item.ID, ItemInput{Revision: item.Revision, Title: "Human", Prompt: item.Prompt, LaneID: item.LaneID, Draft: &promoted})
	if err != nil {
		t.Fatal(err)
	}
	for _, revision := range []int64{item.Revision, human.Revision} {
		if _, err := s.EditDraft(ctx, "p", item.ID, actor.ID, AgentDraftEdit{Revision: revision, DependencyIDs: []string{}}); err == nil {
			t.Fatal("non-draft edit accepted")
		}
		if _, err := s.DeleteDraft(ctx, "p", item.ID, actor.ID, revision); err == nil {
			t.Fatal("non-draft delete accepted")
		}
	}
}

type draftRaceStore struct {
	Store
	before func()
}

func (s draftRaceStore) EditWorkQueueDraft(ctx context.Context, item *domain.WorkQueueItem, actor domain.SessionID) error {
	s.before()
	return s.Store.EditWorkQueueDraft(ctx, item, actor)
}
func (s draftRaceStore) TransitionWorkQueueDraft(ctx context.Context, item *domain.WorkQueueItem, actor domain.SessionID) error {
	s.before()
	return s.Store.TransitionWorkQueueDraft(ctx, item, actor)
}
func (s draftRaceStore) DeleteWorkQueueDraft(ctx context.Context, p domain.ProjectID, id string, revision int64, actor domain.SessionID, now time.Time) error {
	s.before()
	return s.Store.DeleteWorkQueueDraft(ctx, p, id, revision, actor, now)
}

func TestManageDraftAtomicFenceAfterHumanChange(t *testing.T) {
	for _, action := range []string{"edit", "delete", "mark-pending"} {
		for _, race := range []string{"edit", "promote", "start", "lock", "archive-project"} {
			t.Run(action+"/"+race, func(t *testing.T) {
				s, st, _ := fixture(t)
				root := t.TempDir()
				s.d.Attachments = attachmentstore.New(root)
				parent := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
				actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p", TaskParentID: parent.ID})
				prerequisite := add(t, s, "prerequisite", view(t, s).Lanes[0].ID)
				files := attachmentBytes("old.txt", "retain me")
				item, err := s.Raise(t.Context(), "p", actor.ID, AgentDraftInput{Title: "Test proposal", ClientRequestID: "race", Description: "Brief", Attachments: &files})
				if err != nil {
					t.Fatal(err)
				}
				s.d.Store = draftRaceStore{Store: st, before: func() {
					human := item
					switch race {
					case "lock":
						if err := st.SetTaskAgentState(t.Context(), actor.ID, true, false, time.Now()); err != nil {
							t.Fatal(err)
						}
						return
					case "archive-project":
						p, _, err := st.GetProject(t.Context(), "p")
						if err != nil {
							t.Fatal(err)
						}
						p.ArchivedAt = time.Now()
						if err := st.UpsertProject(t.Context(), p); err != nil {
							t.Fatal(err)
						}
						return
					case "edit":
						human.Title = "Human wins"
					case "promote", "start":
						human.Draft = false
					}
					if err := st.EditWorkQueueItem(t.Context(), human); err != nil {
						t.Fatal(err)
					}
					if race == "start" {
						human = read(t, s, item.ID)
						human.State = "in_progress"
						now := time.Now()
						human.StartedAt = &now
						if err := st.UpdateWorkQueueItem(t.Context(), human); err != nil {
							t.Fatal(err)
						}
					}
				}}
				ctx := draftContext(t, actor.ID)
				switch action {
				case "mark-pending":
					_, err = s.EditDraft(ctx, "p", item.ID, actor.ID, AgentDraftEdit{Revision: item.Revision, Transition: &action})
				case "edit":
					newFiles := attachmentBytes("loser.txt", "must prune")
					_, err = s.EditDraft(ctx, "p", item.ID, actor.ID, AgentDraftEdit{Revision: item.Revision, WorkflowRef: draftString(domain.ImplementationWorkflow), Title: draftString("Agent loses"), Attachments: &newFiles, DependencyIDs: []string{prerequisite.ID}})
				case "delete":
					_, err = s.DeleteDraft(ctx, "p", item.ID, actor.ID, item.Revision)
				}
				if err == nil {
					t.Fatal("race accepted")
				}
				current := read(t, s, item.ID)
				if current.Title == "Agent loses" || current.Settings.WorkflowRef != "" || len(current.DependencyIDs) != 0 || !reflect.DeepEqual(current.Attachments, item.Attachments) {
					t.Fatal("human state overwritten", current)
				}
				assertQueueFiles(t, root, item.ID, item.Attachments[0].Path)
			})
		}
	}
}

func TestDraftStorageRequiresActualDraftEvenWithCurrentRevision(t *testing.T) {
	s, st, _ := fixture(t)
	actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
	item, err := s.Raise(t.Context(), "p", actor.ID, AgentDraftInput{Title: "Test proposal", ClientRequestID: "storage", Description: "Brief"})
	if err != nil {
		t.Fatal(err)
	}
	item.Draft = false
	if err := st.EditWorkQueueItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	current := read(t, s, item.ID)
	forged := current
	forged.Draft = true
	if err := st.EditWorkQueueDraft(t.Context(), &forged, actor.ID); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal(err)
	}
	if err := st.DeleteWorkQueueDraft(t.Context(), "p", item.ID, current.Revision, actor.ID, time.Now()); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal(err)
	}
}

func TestDraftRetiredRequestIDCannotBeRecreated(t *testing.T) {
	for _, history := range []string{"delete", "human-delete", "human-promote-delete", "edit-delete", "edit-human-delete"} {
		t.Run(history, func(t *testing.T) {
			s, st, _ := fixture(t)
			actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
			in := AgentDraftInput{Title: "Test proposal", ClientRequestID: "retired", Description: "Original brief"}
			item, err := s.Raise(t.Context(), "p", actor.ID, in)
			if err != nil {
				t.Fatal(err)
			}
			ctx := draftContext(t, actor.ID)
			if history == "edit-delete" || history == "edit-human-delete" {
				edited, err := s.EditDraft(ctx, "p", item.ID, actor.ID, AgentDraftEdit{Revision: item.Revision, Title: draftString("Edited")})
				if err != nil {
					t.Fatal(err)
				}
				item = edited.Item
				// Existing-item create retries must still return the edited saved item.
				replay, err := s.Raise(t.Context(), "p", actor.ID, in)
				if err != nil || replay.Revision != item.Revision || replay.Title != item.Title {
					t.Fatal("live retry changed", replay, err)
				}
			}
			if history == "human-promote-delete" {
				promoted := false
				saved, err := s.Edit(t.Context(), "p", item.ID, ItemInput{Revision: item.Revision, Prompt: item.Prompt, LaneID: item.LaneID, Draft: &promoted})
				if err != nil {
					t.Fatal(err)
				}
				item = saved
			}
			if history == "edit-human-delete" || history == "human-delete" || history == "human-promote-delete" {
				err = s.Delete(t.Context(), "p", item.ID, item.Revision)
			} else {
				_, err = s.DeleteDraft(ctx, "p", item.ID, actor.ID, item.Revision)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "other", Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			other := queueActor(t, st, domain.SessionRecord{ProjectID: "other"})
			in.Description = "A different replacement brief"
			for _, caller := range []domain.SessionRecord{actor, other} {
				_, err := s.Raise(t.Context(), caller.ProjectID, caller.ID, in)
				var apiError *apierr.Error
				if !errors.As(err, &apiError) || apiError.Kind != apierr.KindConflict || apiError.Code != "WORK_QUEUE_ITEM_RETIRED" {
					t.Fatal("retired ID was not an explicit conflict", err)
				}
				queue, err := s.View(t.Context(), caller.ProjectID)
				if err != nil {
					t.Fatal(err)
				}
				_, err = s.Create(t.Context(), caller.ProjectID, ItemInput{Title: "Test work", ClientRequestID: in.ClientRequestID, Prompt: in.Description, LaneID: queue.Lanes[0].ID})
				if !errors.As(err, &apiError) || apiError.Kind != apierr.KindConflict || apiError.Code != "WORK_QUEUE_ITEM_RETIRED" {
					t.Fatal("human create reused retired ID", err)
				}
			}
			if _, found, err := st.GetWorkQueueItem(t.Context(), item.ID); err != nil || found {
				t.Fatal("retired item resurrected", found, err)
			}
			// A delayed request from the original read cannot touch any replacement.
			if _, err := s.EditDraft(ctx, "p", item.ID, actor.ID, AgentDraftEdit{Revision: 1, Title: draftString("Stale overwrite")}); err == nil {
				t.Fatal("stale edit succeeded")
			}
			if _, err := s.DeleteDraft(ctx, "p", item.ID, actor.ID, 1); err == nil {
				t.Fatal("stale delete succeeded")
			}
			// A newly authorized proposal with a fresh identity can be edited/deleted.
			in.ClientRequestID = "fresh"
			fresh, err := s.Raise(t.Context(), "p", actor.ID, in)
			if err != nil {
				t.Fatal(err)
			}
			edited, err := s.EditDraft(ctx, "p", fresh.ID, actor.ID, AgentDraftEdit{Revision: fresh.Revision, Title: draftString("New lifetime")})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.DeleteDraft(ctx, "p", fresh.ID, actor.ID, edited.Item.Revision); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAgentDraftCannotEnterCompletedLane(t *testing.T) {
	s, st, _ := fixture(t)
	actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
	draft, err := s.Raise(t.Context(), "p", actor.ID, AgentDraftInput{Title: "Test proposal", ClientRequestID: "planning", Description: "Keep planning"})
	if err != nil {
		t.Fatal(err)
	}
	finished, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: "finished", LaneID: draft.LaneID, Prompt: "History"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	finished.State, finished.Phase, finished.Outcome, finished.CompletedAt = "completed", "completed", "completed", &now
	if err := st.UpdateWorkQueueItem(t.Context(), finished); err != nil {
		t.Fatal(err)
	}
	finished = read(t, s, finished.ID)
	if finished.LaneID == draft.LaneID {
		t.Fatal("completed item stayed in the execution lane")
	}
	if _, err := s.EditDraft(draftContext(t, actor.ID), "p", draft.ID, actor.ID, AgentDraftEdit{Revision: draft.Revision, LaneID: &finished.LaneID}); err == nil {
		t.Fatal("agent edit accepted protected lane")
	}
	// The storage boundary must retain the same guard, even without the service check.
	forged := draft
	forged.LaneID = finished.LaneID
	if err := st.EditWorkQueueDraft(t.Context(), &forged, actor.ID); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal("storage accepted protected lane", err)
	}
	if current := read(t, s, draft.ID); current.Revision != draft.Revision || current.LaneID != draft.LaneID || !current.Draft {
		t.Fatal("planning draft changed", current)
	}
	if _, err := s.ReadDraft(draftContext(t, actor.ID), "p", finished.ID, actor.ID); err == nil {
		t.Fatal("completed item exposed as draft")
	}
}

func TestHumanDeletionFencesInFlightDraftMutation(t *testing.T) {
	for _, action := range []string{"edit", "delete"} {
		t.Run(action, func(t *testing.T) {
			s, st, _ := implementationFixture(t)
			actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
			item, err := s.Raise(t.Context(), "p", actor.ID, AgentDraftInput{Title: "Test proposal", ClientRequestID: "in-flight", Description: "Original brief"})
			if err != nil {
				t.Fatal(err)
			}
			s.d.Store = draftRaceStore{Store: st, before: func() {
				if err := st.DeleteWorkQueueItem(t.Context(), "p", item.ID, item.Revision); err != nil {
					t.Fatal(err)
				}
				replacement := item
				replacement.Prompt, replacement.CreationHash = "Different brief", "different-intent"
				if _, err := st.CreateWorkQueueItem(t.Context(), replacement); !errors.Is(err, domain.ErrWorkQueueItemRetired) {
					t.Fatal("replacement reused original revision identity", err)
				}
			}}
			if action == "edit" {
				_, err = s.EditDraft(draftContext(t, actor.ID), "p", item.ID, actor.ID, AgentDraftEdit{Revision: item.Revision, WorkflowRef: draftString(domain.ImplementationWorkflow), Title: draftString("Stale edit")})
			} else {
				_, err = s.DeleteDraft(draftContext(t, actor.ID), "p", item.ID, actor.ID, item.Revision)
			}
			var apiError *apierr.Error
			if !errors.As(err, &apiError) || apiError.Kind != apierr.KindConflict || apiError.Code != "WORK_QUEUE_CHANGED" {
				t.Fatal("in-flight mutation was not fenced", err)
			}
			if _, found, err := st.GetWorkQueueItem(t.Context(), item.ID); err != nil || found {
				t.Fatal("deleted item resurrected", found, err)
			}
		})
	}
}

func TestAgentDraftTransitionBeforePickup(t *testing.T) {
	s, st, rt := fixture(t)
	actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
	ctx := draftContext(t, actor.ID)
	item := add(t, s, "human", view(t, s).Lanes[0].ID)
	start(t, s)
	transition := func(item domain.WorkQueueItem, action string) domain.WorkQueueItem {
		t.Helper()
		result, err := s.EditDraft(ctx, "p", item.ID, actor.ID, AgentDraftEdit{Revision: item.Revision, Transition: &action})
		require.NoError(t, err)
		item.Draft = !item.Draft
		item.Revision++
		item.UpdatedAt = result.Item.UpdatedAt
		require.Equal(t, item, result.Item)
		require.Equal(t, item, read(t, s, item.ID))
		return item
	}
	draft := transition(item, "return-to-draft")
	sweep(t, s, 2)
	require.Zero(t, rt.launches)
	for _, edit := range []AgentDraftEdit{
		{Transition: draftString("return-to-draft")},
		{Transition: draftString("start")},
		{Transition: draftString("mark-pending"), Title: draftString("Sneaky")},
		{Transition: draftString("mark-pending"), DependencyIDs: []string{}},
	} {
		edit.Revision = draft.Revision
		_, err := s.EditDraft(ctx, "p", draft.ID, actor.ID, edit)
		require.Error(t, err)
	}
	require.Equal(t, draft, read(t, s, item.ID))
	require.Len(t, s.wake, 1)
	<-s.wake
	s.takeWakeProjects()
	pending := transition(draft, "mark-pending")
	require.Len(t, s.wake, 1)
	<-s.wake
	require.Equal(t, []domain.ProjectID{"p"}, s.takeWakeProjects())
	s.d.Store = draftRaceStore{Store: st, before: func() {
		_, claimed, err := st.ClaimWorkQueueItem(t.Context(), "p", "attempt", "dispatch", time.Now())
		require.NoError(t, err)
		require.True(t, claimed)
	}}
	_, err := s.EditDraft(ctx, "p", pending.ID, actor.ID, AgentDraftEdit{Revision: pending.Revision, Transition: draftString("return-to-draft")})
	var conflict *apierr.Error
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, "WORK_QUEUE_CHANGED", conflict.Code)
	current := read(t, s, pending.ID)
	require.Equal(t, "in_progress", current.State)
	require.False(t, current.Draft)
	_, err = s.EditDraft(ctx, "p", current.ID, actor.ID, AgentDraftEdit{Revision: current.Revision, Transition: draftString("return-to-draft")})
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, current, read(t, s, current.ID))
}

func TestAgentDraftTransitionRejectsIncompleteWorkflow(t *testing.T) {
	s, st, _ := fixture(t)
	actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
	ctx := draftContext(t, actor.ID)
	settings := settingsFixture()
	settings.WorkflowRef = domain.ImplementationWorkflow
	draft := true
	item, err := s.Create(t.Context(), "p", ItemInput{ClientRequestID: "incomplete", Title: "Missing brief", LaneID: view(t, s).Lanes[0].ID, Settings: &settings, Draft: &draft})
	require.NoError(t, err)
	_, err = s.EditDraft(ctx, "p", item.ID, actor.ID, AgentDraftEdit{Revision: item.Revision, Transition: draftString("mark-pending")})
	var invalid *apierr.Error
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, "INVALID_WORK_QUEUE", invalid.Code)
	require.Equal(t, item, read(t, s, item.ID))
}
