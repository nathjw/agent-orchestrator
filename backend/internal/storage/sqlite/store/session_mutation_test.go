package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestGeneralSessionUpdateCannotOverwriteConcurrentPin(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "task")
	rec, err := s.CreateSession(t.Context(), sampleRecord("task"))
	if err != nil {
		t.Fatal(err)
	}
	now := rec.UpdatedAt
	if changed, err := s.SetSessionPinned(t.Context(), rec.ID, true, &now, now); err != nil || !changed {
		t.Fatalf("pin: changed=%v error=%v", changed, err)
	}
	rec.Activity.State = domain.ActivityExited
	if err := s.UpdateSession(t.Context(), rec); !errors.Is(err, domain.ErrSessionChanged) {
		t.Fatalf("stale update: %v", err)
	}
	current, found, err := s.GetSession(t.Context(), rec.ID)
	if err != nil || !found || !current.IsPinned || current.IsTerminated {
		t.Fatalf("conflict changed state: %+v, found=%v error=%v", current, found, err)
	}
	current.Activity.State = domain.ActivityExited
	if err := s.UpdateSession(t.Context(), current); err != nil {
		t.Fatal(err)
	}
}

func TestStaleSessionLaunchOptionsCommitRollsBack(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "task")
	rec, err := s.CreateSession(t.Context(), sampleRecord("task"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateSessionModel(t.Context(), rec.ID, "new-model"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSessionWithLaunchOptions(t.Context(), rec, domain.AgentLaunchOptions{}); !errors.Is(err, domain.ErrSessionChanged) {
		t.Fatalf("stale launch options commit: %v", err)
	}
	current, _, err := s.GetSession(t.Context(), rec.ID)
	if err != nil || current.Metadata.Model != "new-model" {
		t.Fatalf("model=%q error=%v", current.Metadata.Model, err)
	}
}

func reloadSessionRecord(t *testing.T, s *sqlite.Store, id domain.SessionID) domain.SessionRecord {
	t.Helper()
	rec, found, err := s.GetSession(t.Context(), id)
	if err != nil || !found {
		t.Fatalf("reload session %s: found=%v error=%v", id, found, err)
	}
	return rec
}

func TestTaskMutationOwnershipIncludesAdditionalAgents(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "task")
	parent, err := s.CreateSession(t.Context(), sampleRecord("task"))
	if err != nil {
		t.Fatal(err)
	}
	child := sampleRecord("task")
	child.TaskParentID = parent.ID
	child, err = s.CreateSession(t.Context(), child)
	if err != nil {
		t.Fatal(err)
	}
	owner, release, err := s.AcquireTaskMutation(t.Context(), parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	childScope, endChild, err := s.AcquireTaskMutation(owner, child.ID)
	if err != nil || childScope != owner {
		t.Fatalf("child did not join parent authority: %v", err)
	}
	endChild()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	now := parent.UpdatedAt
	if _, err := s.SetSessionPinned(ctx, child.ID, true, &now, now); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("foreign mutation entered owned task: %v", err)
	}
	if changed, err := s.SetSessionPinned(owner, child.ID, true, &now, now); err != nil || !changed {
		t.Fatalf("owner child mutation: changed=%v error=%v", changed, err)
	}
	release()
	if changed, err := s.SetSessionPinned(t.Context(), child.ID, false, nil, now); err != nil || !changed {
		t.Fatalf("mutation after release: changed=%v error=%v", changed, err)
	}
}

func TestSessionMutationUsesFreshFactsAndDoesNotPublishNoopEdits(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "task")
	rec, err := s.CreateSession(t.Context(), sampleRecord("task"))
	if err != nil {
		t.Fatal(err)
	}
	now := rec.UpdatedAt
	if _, err := s.SetSessionPinned(t.Context(), rec.ID, true, &now, now); err != nil {
		t.Fatal(err)
	}
	current, err := s.MutateSessionRecord(t.Context(), rec.ID, func(next *domain.SessionRecord) (bool, error) {
		if !next.IsPinned {
			t.Error("mutation read stale facts")
		}
		next.Activity.State = domain.ActivityIdle
		return true, nil
	})
	if err != nil || !current.IsPinned || current.Activity.State != domain.ActivityIdle {
		t.Fatalf("mutation: %+v, %v", current, err)
	}
	noop, err := s.MutateSessionRecord(t.Context(), rec.ID, func(next *domain.SessionRecord) (bool, error) {
		next.IsPinned = false
		return false, nil
	})
	if err != nil || !noop.IsPinned || noop.Revision != current.Revision {
		t.Fatalf("no-op published edits: %+v, %v", noop, err)
	}
	rejected := errors.New("reject transition")
	if _, err := s.MutateSessionRecord(t.Context(), rec.ID, func(next *domain.SessionRecord) (bool, error) {
		next.IsTerminated = true
		return true, rejected
	}); !errors.Is(err, rejected) {
		t.Fatalf("rejection: %v", err)
	}
	after := reloadSessionRecord(t, s, rec.ID)
	if after.IsTerminated || after.Revision != current.Revision {
		t.Fatalf("failed mutation published state: %+v", after)
	}
}
