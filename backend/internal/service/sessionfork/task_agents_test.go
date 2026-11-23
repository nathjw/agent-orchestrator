package sessionfork

import (
	"context"
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func taskAgentSource() domain.SessionRecord {
	rec := source()
	rec.Kind, rec.TaskParentID = domain.KindTaskAgent, "p-lead"
	return rec
}

func TestTaskAgentForkSharesParentWithoutCapturingOrRestoringFiles(t *testing.T) {
	for _, mode := range []domain.SessionMode{domain.SessionModeChat, domain.SessionModeTUI} {
		t.Run(string(mode), func(t *testing.T) {
			rec := taskAgentSource()
			rec.Mode = mode
			s, sp, _ := newService(rec)
			s.deps.Sessions.(fakeSessions)[rec.TaskParentID] = domain.SessionRecord{ID: rec.TaskParentID, Kind: domain.KindWorker, ProjectID: rec.ProjectID}
			s.deps.Projects = fakeProjects{"p": {ID: "p", Kind: domain.ProjectKindWorkspace}}
			s.deps.Seeds = fakeSeeds{err: errors.New("must never snapshot a shared checkout")}
			s.deps.Sources = fakeSources{latestTurn: "turn-4", anyTurn: true}
			opts, err := s.Options(t.Context(), rec.ID)
			if err != nil || !opts.Allowed || opts.AnyTurn {
				t.Fatalf("options=%+v err=%v", opts, err)
			}
			_, err = s.Fork(t.Context(), rec.ID, "shared-fork")
			if err != nil {
				t.Fatal(err)
			}
			cfg := sp.got[0]
			if cfg.TaskParentID != rec.TaskParentID || cfg.RequestedMode != mode || cfg.Fork.SourceSessionID != rec.ID || cfg.Fork.SeedRef != "" || cfg.Fork.StartPoint != "" || !cfg.KeepDisplayName {
				t.Fatalf("wrong shared fork config: %+v, %+v", cfg, cfg.Fork)
			}
		})
	}
}

func TestTaskAgentForkRespectsLocksArchiveAndParentState(t *testing.T) {
	for _, state := range []string{"lock", "archive", "pending", "parent-archived", "parent-missing"} {
		t.Run(state, func(t *testing.T) {
			rec := taskAgentSource()
			rec.TaskAgentLocked = state == "lock"
			rec.TaskAgentArchived = state == "archive"
			rec.TaskAgentStopPending = state == "pending"
			s, sp, _ := newService(rec)
			if state != "parent-missing" {
				s.deps.Sessions.(fakeSessions)[rec.TaskParentID] = domain.SessionRecord{ID: rec.TaskParentID, IsTerminated: state == "parent-archived"}
			}
			opts, err := s.Options(t.Context(), rec.ID)
			if err != nil || opts.Allowed || opts.Refusal == nil || opts.Refusal.Code != CodeTaskAgentReadOnly {
				t.Fatalf("options=%+v err=%v", opts, err)
			}
			_, err = s.Fork(t.Context(), rec.ID, "blocked")
			if refusalCode(t, err) != CodeTaskAgentReadOnly || len(sp.got) != 0 {
				t.Fatalf("err=%v spawns=%d", err, len(sp.got))
			}
		})
	}
}

func TestTaskAgentForkDoesNotRestoreOlderTurnFiles(t *testing.T) {
	rec := taskAgentSource()
	s, sp, _ := newService(rec)
	s.deps.Sessions.(fakeSessions)[rec.TaskParentID] = domain.SessionRecord{ID: rec.TaskParentID}
	_, err := s.ForkTurn(context.Background(), rec.ID, "old-turn", "turn-1")
	if refusalCode(t, err) != CodeOlderTurn || len(sp.got) != 0 {
		t.Fatalf("err=%v spawns=%d", err, len(sp.got))
	}
}
