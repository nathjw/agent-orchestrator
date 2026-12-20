package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestTaskAgentAssociationAndStateSurviveStaleControllerWrites(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	seedProject(t, s, "mer")
	parent := sampleRecord("mer")
	parent.Metadata.WorkspacePath = t.TempDir()
	parent, err := s.CreateSession(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	child := sampleRecord("mer")
	child.Kind = domain.KindTaskAgent
	child.TaskParentID = parent.ID
	child.DisplayName = "Independent review"
	child.DisplayNameExplicit = true
	child, err = s.CreateSession(ctx, child)
	if err != nil {
		t.Fatal(err)
	}
	stale, _, err := s.GetSession(ctx, child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stale.Kind != domain.KindTaskAgent || stale.TaskParentID != parent.ID {
		t.Fatalf("association = %+v", stale)
	}
	if err := s.SetTaskAgentState(ctx, child.ID, true, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTaskAgentStopPending(ctx, child.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTaskAgentTerminalOutput(ctx, child.ID, "saved output", "launch-1"); err != nil {
		t.Fatal(err)
	}
	stale.Activity.State = domain.ActivityExited
	if err := s.UpdateSession(ctx, stale); !errors.Is(err, domain.ErrSessionChanged) {
		t.Fatal(err)
	}
	saved, _, err := s.GetSession(ctx, child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !saved.TaskAgentLocked || !saved.TaskAgentArchived || !saved.TaskAgentStopPending || saved.TaskAgentTerminalOutput != "saved output" || saved.TaskAgentTerminalGeneration != "launch-1" || saved.TaskParentID != parent.ID || saved.Kind != domain.KindTaskAgent {
		t.Fatalf("stale controller lost task agent facts: %+v", saved)
	}
	blocked, err := s.TaskAgentInputBlocked(ctx, child.ID)
	if err != nil || !blocked {
		t.Fatalf("locked gate = %v, %v", blocked, err)
	}
	if err := s.SetTaskAgentState(ctx, child.ID, false, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if blocked, err = s.TaskAgentInputBlocked(ctx, child.ID); err != nil || !blocked {
		t.Fatalf("archive must still gate unlocked agent: %v %v", blocked, err)
	}
	if err := s.SetTaskAgentState(ctx, child.ID, false, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if blocked, err = s.TaskAgentInputBlocked(ctx, child.ID); err != nil || !blocked {
		t.Fatalf("incomplete stop must still gate restored agent: %v %v", blocked, err)
	}
	if err := s.SetTaskAgentStopPending(ctx, child.ID, false); err != nil {
		t.Fatal(err)
	}
	if blocked, err = s.TaskAgentInputBlocked(ctx, child.ID); err != nil || blocked {
		t.Fatalf("unlocked restored gate: %v %v", blocked, err)
	}
	parent = archiveTaskFixture(t, s, parent)
	if err := s.UpdateSession(ctx, parent); err != nil {
		t.Fatal(err)
	}
	if blocked, err = s.TaskAgentInputBlocked(ctx, child.ID); err != nil || !blocked {
		t.Fatalf("archived parent must gate child: %v %v", blocked, err)
	}
}

func TestTaskAgentRejectsInvalidParentBeforePublishingSession(t *testing.T) {
	for _, kind := range []string{"missing", "orchestrator", "archived", "nested", "other-project", "unprepared", "preparation"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			s := newTestStore(t)
			seedProject(t, s, "mer")
			seedProject(t, s, "other")
			parent := sampleRecord("mer")
			parent.Metadata.WorkspacePath = t.TempDir()
			if kind == "preparation" {
				parent.IsTaskPreparation = true
			}
			if kind == "orchestrator" {
				parent.Kind = domain.KindOrchestrator
			}
			if kind == "archived" {
				parent.IsTerminated = true
			}
			if kind == "unprepared" {
				parent.Metadata.WorkspacePath = ""
			}
			if kind == "other-project" {
				parent.ProjectID = "other"
			}
			parent, err := s.CreateSession(ctx, parent)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "nested" {
				nested := sampleRecord("mer")
				nested.TaskParentID = parent.ID
				nested.Metadata.WorkspacePath = parent.Metadata.WorkspacePath
				parent, err = s.CreateSession(ctx, nested)
				if err != nil {
					t.Fatal(err)
				}
			}
			child := sampleRecord("mer")
			child.TaskParentID = parent.ID
			if kind == "missing" {
				child.TaskParentID = "no-such-task"
			}
			if _, err := s.CreateSession(ctx, child); err == nil {
				t.Fatal("invalid parent accepted")
			}
		})
	}
}

func TestStandaloneTaskAgentsPersistAndNeverReuseDeletedIDs(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	parent := sampleRecord("")
	parent.Metadata.WorkspacePath = t.TempDir()
	parent, err := s.CreateSession(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	var children []domain.SessionRecord
	for range 2 {
		child := sampleRecord("")
		child.Kind, child.TaskParentID = domain.KindTaskAgent, parent.ID
		child, err = s.CreateSession(ctx, child)
		if err != nil {
			t.Fatal(err)
		}
		children = append(children, child)
	}
	roster, err := s.ListSessions(ctx, "")
	if err != nil || len(roster) != 3 {
		t.Fatalf("NULL-project roster = %+v, %v", roster, err)
	}
	agents, err := s.ListTaskAgentSessions(ctx, parent.ID)
	if err != nil || len(agents) != 2 || agents[0].ID != children[0].ID || agents[1].ID != children[1].ID {
		t.Fatalf("task roster = %+v, %v", agents, err)
	}
	for _, child := range children {
		saved, found, err := s.GetSession(ctx, child.ID)
		if err != nil || !found || saved.Kind != domain.KindTaskAgent || saved.TaskParentID != parent.ID || saved.ProjectID != "" {
			t.Fatalf("standalone association = %+v, %v", saved, err)
		}
	}
	seedProject(t, s, "other")
	mismatch := sampleRecord("other")
	mismatch.TaskParentID = parent.ID
	if _, err := s.CreateSession(ctx, mismatch); err == nil {
		t.Fatal("project agent accepted under standalone parent")
	}
	parent = archiveTaskFixture(t, s, parent)
	if err := s.UpdateSession(ctx, parent); err != nil {
		t.Fatal(err)
	}
	for _, child := range children {
		blocked, err := s.TaskAgentInputBlocked(ctx, child.ID)
		if err != nil || !blocked {
			t.Fatalf("parent archive did not fence standalone child: %v, %v", blocked, err)
		}
		if err := s.SetTaskAgentState(ctx, child.ID, false, true, time.Now()); err != nil {
			t.Fatal(err)
		}
		child = reloadSessionRecord(t, s, child.ID)
		child.Activity.State = domain.ActivityExited
		if err := s.UpdateSession(ctx, child); err != nil {
			t.Fatal(err)
		}
	}
	if deleted, err := s.DeleteTerminatedSession(ctx, parent.ID); err != nil || !deleted {
		t.Fatalf("delete standalone parent = %v, %v", deleted, err)
	}
	for _, child := range children {
		if _, found, err := s.GetSession(ctx, child.ID); err != nil || found {
			t.Fatalf("parent deletion left child %s: %v, %v", child.ID, found, err)
		}
	}
	next, err := s.CreateSession(ctx, sampleRecord(""))
	if err != nil {
		t.Fatal(err)
	}
	if next.ID == parent.ID || next.ID == children[0].ID || next.ID == children[1].ID {
		t.Fatalf("reused a standalone parent/child ID: %s", next.ID)
	}
}

func TestTaskAgentHistorySurvivesReopenAndPreventsAutomaticParentExpiry(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := sqlitetest.MustOpenAt(t, dir)
	seedProject(t, s, "mer")
	parent := sampleRecord("mer")
	group := testGroup(t, s, "mer", "Delivery")
	parent.InitialTaskGroup = &domain.TaskGroupLaunch{Group: group}
	parent.Metadata.WorkspacePath = t.TempDir()
	parent, err := s.CreateSession(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	child := sampleRecord("mer")
	child.TaskParentID = parent.ID
	child.Kind = domain.KindTaskAgent
	child, err = s.CreateSession(ctx, child)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTaskAgentState(ctx, child.ID, true, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTaskAgentTerminalOutput(ctx, child.ID, "kept across daemon replacement", "terminal-launch"); err != nil {
		t.Fatal(err)
	}
	child = reloadSessionRecord(t, s, child.ID)
	child.Activity.State = domain.ActivityExited
	if err := s.UpdateSession(ctx, child); err != nil {
		t.Fatal(err)
	}
	parent = archiveTaskFixture(t, s, parent)
	parent.Metadata.WorkspacePath = ""
	if err := s.UpdateSession(ctx, parent); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := sqlite.OpenPreMigrated(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if root, found, err := reopened.GetSession(ctx, parent.ID); err != nil || !found || root.TaskGroupID != group.ID || root.TaskGroupRevision != 1 {
		t.Fatal("lost group after restart", root.TaskGroupID, err)
	}
	saved, found, err := reopened.GetSession(ctx, child.ID)
	if err != nil || !found || !saved.TaskAgentLocked || !saved.TaskAgentArchived || saved.TaskAgentTerminalOutput != "kept across daemon replacement" {
		t.Fatalf("reopened facts = %+v %v %v", saved, found, err)
	}
	expired, err := reopened.ListReleasedArchivedSessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range expired {
		if rec.ID == parent.ID {
			t.Fatal("automatic expiry would delete a task with retained agent histories")
		}
	}
	// A user's explicit permanent task deletion includes its attached histories.
	deleted, err := reopened.DeleteTerminatedSession(ctx, parent.ID)
	if err != nil || !deleted {
		t.Fatalf("explicit parent delete=%v %v", deleted, err)
	}
	if _, found, err := reopened.GetSession(ctx, child.ID); err != nil || found {
		t.Fatalf("explicit parent delete left orphaned child: %v %v", found, err)
	}
}
