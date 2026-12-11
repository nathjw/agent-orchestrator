package workqueue

import (
	"errors"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

func TestDependenciesCreateEditSummaryAndAdmission(t *testing.T) {
	s, _, _ := fixture(t)
	v := view(t, s)
	if !v.DependenciesSupported {
		t.Fatal("missing capability")
	}
	draft := true
	prerequisite, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: "prerequisite", LaneID: v.Lanes[0].ID, Prompt: "First", Draft: &draft})
	if err != nil {
		t.Fatal(err)
	}
	in := ItemInput{Title: "Dependent work", ClientRequestID: "dependent", LaneID: v.Lanes[0].ID, Prompt: "Then", DependencyIDs: []string{prerequisite.ID}}
	item, err := s.Create(t.Context(), "p", in)
	if err != nil || len(item.Dependencies) != 1 {
		t.Fatalf("create: %+v %v", item, err)
	}
	in.Revision = item.Revision
	in.DependencyIDs = nil
	item, err = s.Edit(t.Context(), "p", item.ID, in)
	if err != nil || len(item.DependencyIDs) != 1 {
		t.Fatalf("omission dropped link: %+v %v", item, err)
	}
	if len(summary(item).Dependencies) != 1 {
		t.Fatal("summary lost dependencies")
	}
	if parent := read(t, s, prerequisite.ID); len(parent.Dependents) != 1 || parent.Dependents[0].ID != item.ID {
		t.Fatalf("missing reverse link: %+v", parent)
	}
	in.DependencyIDs = []string{"missing"}
	in.Revision = item.Revision
	var apiError *apierr.Error
	if _, err := s.Edit(t.Context(), "p", item.ID, in); !errors.As(err, &apiError) || apiError.Code != "INVALID_WORK_QUEUE" {
		t.Fatalf("invalid dependency envelope: %v", err)
	}
	start(t, s)
	sweep(t, s, 3)
	if saved := read(t, s, item.ID); saved.State != "pending" {
		t.Fatal("draft prerequisite admitted dependent", saved)
	}
	in.DependencyIDs = []string{}
	item, err = s.Edit(t.Context(), "p", item.ID, in)
	if err != nil || len(item.DependencyIDs) != 0 {
		t.Fatalf("clear: %+v %v", item, err)
	}
	sweep(t, s, 3)
	if saved := read(t, s, item.ID); saved.State != "in_progress" {
		t.Fatal("cleared dependency did not release item", saved)
	}
}

func TestDependencyBlockedDeletionHasActionableEnvelope(t *testing.T) {
	for _, agent := range []bool{false, true} {
		t.Run(map[bool]string{false: "human", true: "agent-draft"}[agent], func(t *testing.T) {
			s, st, _ := fixture(t)
			actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
			ctx := draftContext(t, actor.ID)
			lane := view(t, s).Lanes[0].ID
			draft := agent
			item, err := s.Create(ctx, "p", ItemInput{Title: "Test work", ClientRequestID: "prerequisite", LaneID: lane, Prompt: "Prerequisite", Draft: &draft})
			if err != nil {
				t.Fatal(err)
			}
			// A positive stale revision must remain distinguishable from a dependency restriction.
			item, err = s.Edit(ctx, "p", item.ID, ItemInput{Revision: item.Revision, LaneID: lane, Prompt: "Edited prerequisite"})
			if err != nil {
				t.Fatal(err)
			}
			dependent, err := s.Create(ctx, "p", ItemInput{Title: "Dependent work", ClientRequestID: "dependent", LaneID: lane, Prompt: "Consumer", DependencyIDs: []string{item.ID}})
			if err != nil {
				t.Fatal(err)
			}
			remove := func(revision int64) error {
				if agent {
					_, err := s.DeleteDraft(ctx, "p", item.ID, actor.ID, revision)
					return err
				}
				return s.Delete(ctx, "p", item.ID, revision)
			}
			for _, test := range []struct {
				revision int64
				code     string
			}{{item.Revision - 1, "WORK_QUEUE_CHANGED"}, {item.Revision, "WORK_QUEUE_ITEM_REQUIRED"}} {
				err := remove(test.revision)
				var envelope *apierr.Error
				if !errors.As(err, &envelope) || envelope.Kind != apierr.KindConflict || envelope.Code != test.code {
					t.Fatalf("revision %d: got %v, want %s", test.revision, err, test.code)
				}
				if test.code == "WORK_QUEUE_ITEM_REQUIRED" && (!strings.Contains(envelope.Message, "Remove their dependency links") || strings.Contains(envelope.Message, "Refresh")) {
					t.Fatalf("wrong recovery instruction: %s", envelope.Message)
				}
			}
			if saved := read(t, s, item.ID); saved.Revision != item.Revision || len(saved.Dependents) != 1 {
				t.Fatalf("rejected deletion changed item: %+v", saved)
			}
			if _, err := s.Edit(ctx, "p", dependent.ID, ItemInput{Revision: dependent.Revision, LaneID: lane, Prompt: dependent.Prompt, DependencyIDs: []string{}}); err != nil {
				t.Fatal(err)
			}
			if err := remove(item.Revision); err != nil {
				t.Fatalf("deletion after removing incoming links: %v", err)
			}
			if _, found, err := st.GetWorkQueueItem(ctx, item.ID); err != nil || found {
				t.Fatalf("item survived deletion: %v %v", found, err)
			}
		})
	}
}
