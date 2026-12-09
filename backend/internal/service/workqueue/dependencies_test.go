package workqueue

import (
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

func TestDependenciesCreateEditSummaryAndAdmission(t *testing.T) {
	s, _, _ := fixture(t)
	v := view(t, s)
	if !v.DependenciesSupported {
		t.Fatal("missing capability")
	}
	draft := true
	prerequisite, err := s.Create(t.Context(), "p", ItemInput{ClientRequestID: "prerequisite", LaneID: v.Lanes[0].ID, Prompt: "First", Draft: &draft})
	if err != nil {
		t.Fatal(err)
	}
	in := ItemInput{ClientRequestID: "dependent", LaneID: v.Lanes[0].ID, Prompt: "Then", DependencyIDs: []string{prerequisite.ID}}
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
