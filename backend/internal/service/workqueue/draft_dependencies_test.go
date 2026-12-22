package workqueue

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

func TestAgentDraftDependenciesReplayAndRevisionedEdits(t *testing.T) {
	s, st, _ := fixture(t)
	s.d.Attachments = attachmentstore.New(t.TempDir())
	creator := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
	editor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
	ctx := draftContext(t, editor.ID)
	a, err := s.Raise(t.Context(), "p", creator.ID, AgentDraftInput{ClientRequestID: "a", Title: "Foundation", Description: "First"})
	if err != nil {
		t.Fatal(err)
	}
	files := attachmentBytes("notes.txt", "Keep these")
	in := AgentDraftInput{ClientRequestID: "b", Title: "Consumer", Description: "Second", DependencyIDs: []string{a.ID}, Attachments: &files}
	b, err := s.Raise(t.Context(), "p", creator.ID, in)
	if err != nil || len(b.Dependencies) != 1 || b.Dependencies[0].ID != a.ID || !b.Dependencies[0].Draft {
		t.Fatal(b, err)
	}
	if retry, err := s.Raise(t.Context(), "p", creator.ID, in); err != nil || !reflect.DeepEqual(retry, b) {
		t.Fatal("replay", retry, err)
	}
	changed := in
	changed.DependencyIDs = nil
	if _, err := s.Raise(t.Context(), "p", creator.ID, changed); err == nil {
		t.Fatal("changed dependencies reused the request ID")
	}
	check := func(item domain.WorkQueueItem, ids ...string) {
		t.Helper()
		saved, err := s.ReadDraft(ctx, "p", b.ID, editor.ID)
		if err != nil || !reflect.DeepEqual(saved, item) || !slices.Equal(item.DependencyIDs, ids) || len(item.Dependencies) != len(ids) {
			t.Fatalf("want %v, mutation %+v, read %+v, error %v", ids, item, saved, err)
		}
		for i, id := range ids {
			if item.Dependencies[i].ID != id {
				t.Fatal("stale dependency details", item.Dependencies)
			}
		}
		if item.Position != b.Position || item.LaneID != b.LaneID || item.Prompt != b.Prompt || !reflect.DeepEqual(item.Attachments, b.Attachments) || !reflect.DeepEqual(item.Settings, b.Settings) || !reflect.DeepEqual(item.RaisedByAgent, b.RaisedByAgent) {
			t.Fatal("unrelated fields changed", item)
		}
	}
	check(b, a.ID)
	for _, ids := range [][]string{{b.ID}, {a.ID, a.ID}, {""}, {"missing"}} {
		_, err := s.EditDraft(ctx, "p", b.ID, editor.ID, AgentDraftEdit{Revision: b.Revision, Title: draftString("Rollback"), DependencyIDs: ids})
		var api *apierr.Error
		if !errors.As(err, &api) || api.Code != "INVALID_WORK_QUEUE" {
			t.Fatalf("invalid dependencies %v: %v", ids, err)
		}
		check(b, a.ID)
	}
	if _, err := s.EditDraft(ctx, "p", a.ID, editor.ID, AgentDraftEdit{Revision: a.Revision, DependencyIDs: []string{b.ID}}); err == nil {
		t.Fatal("accepted a cycle")
	}
	c := add(t, s, "c", a.LaneID)
	replaced, err := s.EditDraft(ctx, "p", b.ID, editor.ID, AgentDraftEdit{Revision: b.Revision, DependencyIDs: []string{c.ID}})
	if err != nil || !slices.Equal(replaced.ChangedFields, []string{"dependencyIds"}) || replaced.Item.Revision != b.Revision+1 || len(read(t, s, a.ID).Dependents) != 0 {
		t.Fatal("replace", replaced, err)
	}
	check(replaced.Item, c.ID)
	if _, err := s.EditDraft(ctx, "p", b.ID, editor.ID, AgentDraftEdit{Revision: b.Revision, DependencyIDs: []string{}}); err == nil {
		t.Fatal("accepted stale clear")
	}
	renamed, err := s.EditDraft(ctx, "p", b.ID, editor.ID, AgentDraftEdit{Revision: replaced.Item.Revision, Title: draftString("Renamed")})
	if err != nil || !slices.Equal(renamed.ChangedFields, []string{"title"}) {
		t.Fatal("preserve", renamed, err)
	}
	check(renamed.Item, c.ID)
	cleared, err := s.EditDraft(ctx, "p", b.ID, editor.ID, AgentDraftEdit{Revision: renamed.Item.Revision, DependencyIDs: []string{}})
	if err != nil || !slices.Equal(cleared.ChangedFields, []string{"dependencyIds"}) || len(read(t, s, c.ID).Dependents) != 0 {
		t.Fatal("clear", cleared, err)
	}
	check(cleared.Item)
}

func TestAgentDraftDependenciesRejectForeignItems(t *testing.T) {
	s, st, _ := fixture(t)
	actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
	ctx := draftContext(t, actor.ID)
	if err := st.UpsertProject(ctx, domain.ProjectRecord{ID: "other", Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	other, err := s.View(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := s.Create(ctx, "other", ItemInput{ClientRequestID: "foreign", Title: "Foreign", Prompt: "Other work", LaneID: other.Lanes[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	in := AgentDraftInput{ClientRequestID: "local", Title: "Local", Description: "This project", DependencyIDs: []string{foreign.ID}}
	if _, err := s.Raise(ctx, "p", actor.ID, in); err == nil {
		t.Fatal("accepted a foreign prerequisite on raise")
	}
	in.DependencyIDs = nil
	item, err := s.Raise(ctx, "p", actor.ID, in)
	if err != nil {
		t.Fatal("failed raise consumed the request ID", err)
	}
	if _, err := s.EditDraft(ctx, "p", item.ID, actor.ID, AgentDraftEdit{Revision: item.Revision, DependencyIDs: []string{foreign.ID}}); err == nil {
		t.Fatal("accepted a foreign prerequisite on edit")
	}
	if saved := read(t, s, item.ID); !reflect.DeepEqual(saved, item) {
		t.Fatal("foreign prerequisite changed the draft", saved)
	}
}

func TestAgentDraftDependenciesSurviveApprovalAndGateAdmission(t *testing.T) {
	for _, outcome := range []string{"completed", "cancelled"} {
		t.Run(outcome, func(t *testing.T) {
			s, st, rt := fixture(t)
			actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
			ctx := draftContext(t, actor.ID)
			lane, err := s.AddLane(ctx, "p", "Other")
			if err != nil {
				t.Fatal(err)
			}
			a, err := s.Raise(ctx, "p", actor.ID, AgentDraftInput{ClientRequestID: "a", Title: "Foundation", Description: "First", LaneID: lane.ID})
			if err != nil {
				t.Fatal(err)
			}
			c := add(t, s, "c", view(t, s).Lanes[0].ID)
			b, err := s.Raise(ctx, "p", actor.ID, AgentDraftInput{ClientRequestID: "b", Title: "Consumer", Description: "Last", LaneID: c.LaneID, DependencyIDs: []string{c.ID, a.ID}})
			if err != nil || b.LaneID == a.LaneID {
				t.Fatal(b, err)
			}
			approve := func(item domain.WorkQueueItem) {
				t.Helper()
				draft := false
				saved, err := s.Edit(t.Context(), "p", item.ID, ItemInput{Revision: item.Revision, Draft: &draft, Title: item.Title, Prompt: item.Prompt, LaneID: item.LaneID})
				if err != nil || saved.Draft || !slices.Equal(saved.DependencyIDs, item.DependencyIDs) {
					t.Fatal(saved, err)
				}
			}
			approve(b)
			approve(a)
			start(t, s)
			sweepUntil(t, s, "both prerequisites should start", func() bool {
				return read(t, s, a.ID).Phase == "running" && read(t, s, c.ID).Phase == "running"
			})
			rt.ready[c.ID] = true
			sweepUntil(t, s, "C should succeed", func() bool {
				return read(t, s, c.ID).Outcome == "completed"
			})
			sweep(t, s, 2)
			a = read(t, s, a.ID)
			if read(t, s, b.ID).State != "pending" {
				t.Fatal("B did not wait for A after C succeeded")
			}
			if outcome == "cancelled" {
				if err := s.Cancel(ctx, "p", a.ID, a.Revision); err != nil {
					t.Fatal(err)
				}
			} else {
				rt.ready[a.ID] = true
			}
			sweepUntil(t, s, "A should be "+outcome, func() bool {
				return read(t, s, a.ID).Outcome == outcome
			})
			sweep(t, s, 2)
			want := "in_progress"
			if outcome == "cancelled" {
				want = "pending"
			}
			if got := read(t, s, b.ID); got.State != want || len(got.Dependencies) != 2 {
				t.Fatalf("after A %s, want B %s, got %+v", outcome, want, got)
			}
		})
	}
}
