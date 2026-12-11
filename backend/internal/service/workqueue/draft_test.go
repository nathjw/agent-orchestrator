package workqueue

import (
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

func TestDraftItemsStayEditableAndDoNotBlockTheirLane(t *testing.T) {
	s, _, rt := fixture(t)
	var conflict *apierr.Error
	v := view(t, s)
	if !v.DraftSupported {
		t.Fatal("draft capability missing")
	}
	draft := true
	in := ItemInput{ClientRequestID: "draft", LaneID: v.Lanes[0].ID, Title: "Plan first", Prompt: "Draft brief", Draft: &draft}
	i, err := s.Create(t.Context(), "p", in)
	if err != nil || !i.Draft || i.State != "pending" {
		t.Fatal("draft create", i, err)
	}
	if replay, err := s.Create(t.Context(), "p", in); err != nil || replay.ID != i.ID || !replay.Draft {
		t.Fatal("draft retry changed intent", replay, err)
	}
	in.Draft = nil
	if _, err := s.Create(t.Context(), "p", in); !errors.As(err, &conflict) || conflict.Code != "WORK_QUEUE_CHANGED" {
		t.Fatal("conflicting draft create accepted", err)
	}
	if !view(t, s).Items[0].Draft {
		t.Fatal("list lost draft")
	}
	// Older clients that omit Draft must leave a saved draft held.
	in.Revision = i.Revision
	in.Prompt = "Edited draft brief"
	i, err = s.Edit(t.Context(), "p", i.ID, in)
	if err != nil || !i.Draft || i.Prompt != in.Prompt {
		t.Fatal("omitted draft edit", i, err)
	}
	later := add(t, s, "later", i.LaneID)
	start(t, s)
	sweep(t, s, 4)
	if read(t, s, i.ID).State != "pending" || read(t, s, later.ID).State != "in_progress" || rt.launches != 1 {
		t.Fatal("draft was admitted or blocked later work")
	}
	// Move the held item to a free lane, then explicitly release it.
	lane, err := s.AddLane(t.Context(), "p", "Draft lane")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Move(t.Context(), "p", i.ID, lane.ID, "", i.Revision); err != nil {
		t.Fatal(err)
	}
	i = read(t, s, i.ID)
	if !i.Draft {
		t.Fatal("move cleared draft")
	}
	// Free the project startup slot without requiring an agent process.
	later = read(t, s, later.ID)
	if _, err := s.Launch(t.Context(), later.ID, later.Attempt, "orchestrator"); err != nil {
		t.Fatal(err)
	}
	draft = false
	in.Draft, in.LaneID, in.Revision = &draft, lane.ID, i.Revision
	i, err = s.Edit(t.Context(), "p", i.ID, in)
	if err != nil || i.Draft {
		t.Fatal("release draft", i, err)
	}
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	if i.State != "in_progress" || i.Draft {
		t.Fatal("released item did not start", i)
	}
	draft = true
	in.Draft, in.Revision = &draft, i.Revision
	if _, err := s.Edit(t.Context(), "p", i.ID, in); !errors.As(err, &conflict) || conflict.Code != "WORK_QUEUE_CHANGED" {
		t.Fatal("admitted item became draft", err)
	}
}

func TestPendingItemCanBecomeDraftAndBeDeleted(t *testing.T) {
	s, _, _ := fixture(t)
	var conflict *apierr.Error
	i := add(t, s, "hold", view(t, s).Lanes[0].ID)
	draft := true
	in := ItemInput{LaneID: i.LaneID, Prompt: i.Prompt, Revision: i.Revision, Draft: &draft}
	held, err := s.Edit(t.Context(), "p", i.ID, in)
	if err != nil || !held.Draft {
		t.Fatal("pending item draft transition", held, err)
	}
	if _, err := s.Edit(t.Context(), "p", i.ID, in); !errors.As(err, &conflict) || conflict.Code != "WORK_QUEUE_CHANGED" {
		t.Fatal("stale edit accepted", err)
	}
	start(t, s)
	sweep(t, s, 3)
	if read(t, s, i.ID).State != "pending" {
		t.Fatal("draft started")
	}
	if err := s.Delete(t.Context(), "p", i.ID, held.Revision); err != nil {
		t.Fatal("delete draft", err)
	}
	if len(view(t, s).Items) != 0 {
		t.Fatal("draft was not deleted")
	}
}

func TestNonDraftCreateRetriesMatchOmittedDraft(t *testing.T) {
	for _, explicitFirst := range []bool{true, false} {
		s, _, _ := fixture(t)
		draft := false
		in := ItemInput{Title: "Retry work", ClientRequestID: "legacy", LaneID: view(t, s).Lanes[0].ID, Prompt: "Existing pending intent"}
		if explicitFirst {
			in.Draft = &draft
		}
		first, err := s.Create(t.Context(), "p", in)
		if err != nil {
			t.Fatal(err)
		}
		in.Draft = &draft
		if explicitFirst {
			in.Draft = nil
		}
		retry, err := s.Create(t.Context(), "p", in)
		if err != nil || retry.ID != first.ID || retry.Draft {
			t.Fatal("omitted and false Draft diverged", retry, err)
		}
	}
}
