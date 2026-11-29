package workqueue

import (
	"context"
	"encoding/json"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type readySessions struct {
	queueSessions
	task domain.Session
}

func (s readySessions) Get(context.Context, domain.SessionID) (domain.Session, error) {
	return s.task, nil
}

type readyStore struct {
	runtimeStore
	requests []domain.CoordinationWork
	agents   []domain.SessionRecord
	reviews  []domain.CurrentHeadReviewRun
	settled  bool
	paused   bool
}

func (s readyStore) ListWorkQueueOwnedRequests(context.Context, string) ([]domain.CoordinationWork, error) {
	return s.requests, nil
}
func (s readyStore) ListSessions(context.Context, domain.ProjectID) ([]domain.SessionRecord, error) {
	return s.agents, nil
}
func (s readyStore) ListCurrentHeadReviewRunsForSession(context.Context, domain.SessionID) ([]domain.CurrentHeadReviewRun, error) {
	return s.reviews, nil
}
func (s readyStore) ConversationForSession(context.Context, domain.SessionID) (domain.ConversationRecord, error) {
	return domain.ConversationRecord{ID: "conv"}, nil
}
func (s readyStore) LatestVisibleUserTurnSettled(context.Context, string, domain.SessionID) (bool, error) {
	return s.settled, nil
}
func (s readyStore) CooperativePauseActive(context.Context, domain.SessionID) (bool, error) {
	return s.paused, nil
}
func TestReadyRequiresTaskPRReviewAndSettledOwnedWork(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*readySessions, *readyStore)
		want   bool
	}{
		{"explicit checkpoint pause", func(_ *readySessions, s *readyStore) { s.paused = true }, false},
		{"approved current head", func(*readySessions, *readyStore) {}, true},
		{"no PR is not ready", func(s *readySessions, _ *readyStore) { s.task.PRs = nil }, false},
		{"building", func(s *readySessions, _ *readyStore) { s.task.KanbanColumn = domain.KanbanBuilding }, false},
		{"review not yet reported", func(_ *readySessions, s *readyStore) { s.reviews = nil }, false},
		{"different reviewer", func(_ *readySessions, s *readyStore) { s.reviews[0].Harness = domain.ReviewerCodex }, false},
		{"changes requested", func(_ *readySessions, s *readyStore) { s.reviews[0].Verdict = domain.VerdictChangesRequested }, false},
		{"child request active", func(_ *readySessions, s *readyStore) { s.requests[0].Phase = "running" }, false},
		{"callback not accepted", func(_ *readySessions, s *readyStore) { s.requests[0].WakeState = "pending" }, false},
		{"native checkpoint unresolved", func(s *readySessions, _ *readyStore) { s.task.Metadata.ConversationCheckpointUnsettled = true }, false},
		{"extra agent still working", func(_ *readySessions, s *readyStore) {
			s.agents = append(s.agents, domain.SessionRecord{ID: "child", TaskParentID: "lead", Activity: domain.Activity{State: domain.ActivityActive}})
		}, false},
		{"queued chat input", func(_ *readySessions, s *readyStore) { s.agents[0].Mode = domain.SessionModeChat; s.settled = false }, false},
		{"auto review disabled", func(s *readySessions, st *readyStore) { s.task.AutoReviewEnabled = false; st.reviews = nil }, true},
		{"already merged still waits for children", func(s *readySessions, st *readyStore) {
			s.task.Status = domain.StatusMerged
			st.requests[0].Phase = "running"
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sessions := readySessions{task: domain.Session{SessionRecord: domain.SessionRecord{ID: "lead", AutoReviewEnabled: true, ReviewerHarness: domain.ReviewerClaudeCode}, KanbanColumn: domain.KanbanReady, PRs: []domain.PRFacts{{URL: "https://github.com/example/repo/pull/1"}}}}
			st := readyStore{requests: []domain.CoordinationWork{{ID: "request", Phase: "finished", Outcome: "completed", WakeState: "accepted"}}, agents: []domain.SessionRecord{{ID: "lead", Mode: domain.SessionModeTUI}}, reviews: []domain.CurrentHeadReviewRun{{PRURL: sessions.task.PRs[0].URL, Harness: domain.ReviewerClaudeCode, Status: domain.ReviewRunDelivered, Verdict: domain.VerdictApproved}}, settled: true}
			tc.change(&sessions, &st)
			runtime := SessionRuntime{Sessions: sessions, Store: st}
			got, err := runtime.Ready(t.Context(), domain.WorkQueueItem{ID: "item", ProjectID: "p", LeadSessionID: "lead"})
			if err != nil || got != tc.want {
				t.Fatal(got, err)
			}
		})
	}
}

type resumeSessions struct {
	queueSessions
	resumed int
	started int
	caller  domain.SessionID
}

func (s *resumeSessions) SpawnOrchestrator(context.Context, domain.ProjectID, bool, domain.SessionMode, domain.PermissionMode) (domain.Session, error) {
	s.started++
	return domain.Session{SessionRecord: domain.SessionRecord{ID: s.caller}, StatusReadiness: "ready"}, nil
}
func (s *resumeSessions) Get(_ context.Context, id domain.SessionID) (domain.Session, error) {
	return domain.Session{SessionRecord: domain.SessionRecord{ID: id}, StatusReadiness: "ready"}, nil
}
func (s *resumeSessions) ResumeAgent(_ context.Context, id domain.SessionID) (sessionsvc.ResumeAgentOutcome, error) {
	s.resumed++
	return sessionsvc.ResumeAgentOutcome{Session: domain.Session{SessionRecord: domain.SessionRecord{ID: id}}}, nil
}

type resumeStore struct {
	runtimeStore
	snapshot domain.WorkQueuePause
	rows     []domain.SessionRecord
	requests []domain.CoordinationWork
	cleared  bool
}

func (s *resumeStore) GetWorkQueuePause(context.Context, string) (domain.WorkQueuePause, bool, error) {
	return s.snapshot, true, nil
}
func (s *resumeStore) ListSessions(context.Context, domain.ProjectID) ([]domain.SessionRecord, error) {
	return s.rows, nil
}
func (s *resumeStore) ListWorkQueueOwnedRequests(context.Context, string) ([]domain.CoordinationWork, error) {
	return s.requests, nil
}
func (s *resumeStore) ListInterruptedSessions(context.Context, []domain.SessionID) (map[domain.SessionID]bool, error) {
	return map[domain.SessionID]bool{}, nil
}
func (s *resumeStore) GetCoordinationWork(context.Context, string) (domain.CoordinationWork, bool, error) {
	return domain.CoordinationWork{}, false, nil
}
func (s *resumeStore) ClearWorkQueuePause(context.Context, string) error {
	s.cleared = true
	return nil
}
func TestResumeDoesNotReplayLiveOrCompletedTerminalWork(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		exited, completedAfter bool
		wantInputs             int
	}{{"adopt a live native turn", false, false, 0}, {"completed while daemon detached", true, true, 0}, {"explicit stop interrupted untracked native work", true, false, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			st := sqlitetest.MustOpen(t)
			sessions := &resumeSessions{caller: coordinationActor(t, st)}
			lead := coordinationActor(t, st)
			now := time.Now().UTC()
			activity := domain.ActivityActive
			if tc.exited {
				activity = domain.ActivityExited
			}
			store := &resumeStore{snapshot: domain.WorkQueuePause{CapturedAt: now, Agents: []domain.SessionID{lead}, Active: []domain.SessionID{lead}}, rows: []domain.SessionRecord{{ID: lead, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: activity}}}}
			if tc.completedAfter {
				done := now.Add(time.Second)
				store.requests = []domain.CoordinationWork{{ID: "completed", TargetSessionID: lead, Phase: "finished", Outcome: "completed", CompletedAt: &done}}
			}
			runtime := SessionRuntime{Sessions: sessions, Store: store, Coordination: coordination.New(coordination.Deps{Store: st})}
			if err := runtime.Resume(t.Context(), domain.WorkQueueItem{ID: "item", ProjectID: "p", LeadSessionID: lead}, 2); err != nil {
				t.Fatal(err)
			}
			requests, err := st.ListOutstandingCoordinationWork(t.Context(), 100)
			if err != nil || len(requests) != tc.wantInputs || !store.cleared {
				t.Fatal("native work was replayed or its continuation lost", len(requests), err, store.cleared)
			}
		})
	}
}

func TestResumeRejectsUncertainDeliveryBeforeStartingAnyController(t *testing.T) {
	sessions := &resumeSessions{}
	store := &resumeStore{requests: []domain.CoordinationWork{{ID: "uncertain", Phase: "finished", Outcome: "delivery_unknown"}}}
	runtime := SessionRuntime{Sessions: sessions, Store: store}
	err := runtime.Resume(t.Context(), domain.WorkQueueItem{ID: "item", ProjectID: "p", LeadSessionID: "lead"}, 2)
	if err == nil || !strings.Contains(err.Error(), "uncertain delivery") || sessions.started != 0 || sessions.resumed != 0 {
		t.Fatal("uncertain work was replayed", err, sessions.started, sessions.resumed)
	}
}

func TestStartupPinsCurrentCLIAndKeepsSavedDispatchAcrossUpgrades(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable quoting check")
	}
	st := sqlitetest.MustOpen(t)
	coord := coordination.New(coordination.Deps{Store: st})
	path := "/runtime/with spaces 'quotes' $literal/ao"
	rt := SessionRuntime{Store: st, Coordination: coord, CLIPath: path, Sessions: readySessions{}}
	item := domain.WorkQueueItem{ID: "item", Attempt: "token", DispatchID: "queue-start-pin", OrchestratorID: coordinationActor(t, st)}
	w, err := rt.Startup(t.Context(), item)
	if err != nil {
		t.Fatal(err)
	}
	var input coordination.Input
	if err = json.Unmarshal([]byte(w.PayloadJSON), &input); err != nil {
		t.Fatal(err)
	}
	command := strings.Split(input.Message, "\n")[1]
	parsed, err := exec.CommandContext(t.Context(), "/bin/sh", "-c", "set -- "+command+"; printf '%s' \"$1\"").Output()
	if err != nil || string(parsed) != path {
		t.Fatal("startup used PATH or lost shell quoting", string(parsed), err)
	}
	rt.CLIPath = "/runtime/new-install/ao"
	again, err := rt.Startup(t.Context(), item)
	if err != nil || again.PayloadJSON != w.PayloadJSON || again.RequestHash != w.RequestHash {
		t.Fatal("upgrade changed an existing dispatch", err)
	}
}

func TestCodexChatStartupUsesPinnedCLITransport(t *testing.T) {
	st := sqlitetest.MustOpen(t)
	coord := coordination.New(coordination.Deps{Store: st})
	rt := SessionRuntime{Store: st, Coordination: coord, CLIPath: "/private/ao",
		Sessions: readySessions{task: domain.Session{Harness: domain.HarnessCodex, Mode: domain.SessionModeChat}}}
	item := domain.WorkQueueItem{ID: "wq-saved", Attempt: "exact-attempt", DispatchID: "queue-start-mcp", OrchestratorID: coordinationActor(t, st)}
	w, err := rt.Startup(t.Context(), item)
	if err != nil {
		t.Fatal(err)
	}
	var input coordination.Input
	if err := json.Unmarshal([]byte(w.PayloadJSON), &input); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(input.Message, "/private/ao") || !strings.Contains(input.Message, "work-queue launch wq-saved --attempt exact-attempt") || strings.Contains(input.Message, "work_queue_launch") {
		t.Fatal("Codex Chat startup did not use the shared CLI transport", input.Message)
	}
	// A saved dispatch must remain byte-identical even if its interface changes.
	rt.Sessions = readySessions{task: domain.Session{Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI}}
	again, err := rt.Startup(t.Context(), item)
	if err != nil || again.PayloadJSON != w.PayloadJSON || again.RequestHash != w.RequestHash {
		t.Fatal("existing dispatch changed after an interface switch", err)
	}
}

func TestLaunchUsesSavedTitleAndKeepsUntitledFallback(t *testing.T) {
	for _, tc := range []struct{ name, title, want string }{
		{"titled", "Cancel safely", "Cancel safely"},
		{"full title", strings.Repeat("界", 120), strings.Repeat("界", 120)},
		{"untitled", "", "Original prompt heading"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := sqlitetest.MustOpen(t)
			caller, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindOrchestrator, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
			// Retain the actual durable launch without starting a provider process.
			coord := coordination.New(coordination.Deps{Store: st, HoldWork: func(context.Context, domain.CoordinationWork) (bool, error) { return true, nil }})
			rt := SessionRuntime{Store: st, Coordination: coord}
			item := domain.WorkQueueItem{ID: "item", ProjectID: "p", OrchestratorID: caller.ID, Attachments: []domain.WorkQueueAttachment{{Path: "attachment-content.txt", Name: "spec.txt", Bytes: 4}}, Title: tc.title, Prompt: "Original prompt heading\nFull instructions", Settings: settingsFixture()}
			work, err := rt.Launch(t.Context(), item)
			if err != nil {
				t.Fatal(err)
			}
			var input coordination.Input
			if err := json.Unmarshal([]byte(work.PayloadJSON), &input); err != nil {
				t.Fatal(err)
			}
			if input.Spawn == nil || input.Spawn.DisplayName != tc.want || !input.Spawn.DisplayNameExplicit || !strings.HasPrefix(input.Spawn.Prompt, item.Prompt+"\n\n") {
				t.Fatal("launch lost title or brief", input.Spawn)
			}
			if !strings.Contains(input.Spawn.Prompt, ".ao/attachments/attachment-1.txt") {
				t.Fatal("deferred prompt lost attachments", input.Spawn.Prompt)
			}
			item.Title = "Changed after acceptance"
			again, err := rt.Launch(t.Context(), item)
			if err != nil || again.PayloadJSON != work.PayloadJSON {
				t.Fatal("retry rewrote accepted launch", again, err)
			}
		})
	}
}

func coordinationActor(t *testing.T, st *sqlite.Store) domain.SessionID {
	t.Helper()
	rec, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindOrchestrator, Mode: domain.SessionModeTUI, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	return rec.ID
}
