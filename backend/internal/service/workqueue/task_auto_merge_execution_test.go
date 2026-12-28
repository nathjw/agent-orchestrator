package workqueue

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type mergeRecoverySessions struct {
	queueSessions
	lead     *readySessions
	children map[domain.SessionID]domain.Session
	readErr  error
}

func (s *mergeRecoverySessions) Get(ctx context.Context, id domain.SessionID) (domain.Session, error) {
	if id == s.lead.task.ID {
		return s.lead.Get(ctx, id)
	}
	if s.readErr != nil {
		return domain.Session{}, s.readErr
	}
	child, ok := s.children[id]
	if !ok {
		return domain.Session{}, fmt.Errorf("unknown child %s", id)
	}
	return child, nil
}

type mergeStopRuntime struct{ ports.Runtime }

func (*mergeStopRuntime) Destroy(context.Context, ports.RuntimeHandle) error { return nil }
func (*mergeStopRuntime) GetOutput(context.Context, ports.RuntimeHandle, int) (string, error) {
	return "retained terminal output", nil
}
func (*mergeStopRuntime) ProbeFencedRuntime(context.Context, ports.FencedRuntimeRef) ports.FencedProbeResult {
	panic("unexpected probe after confirmed stop")
}

func TestDirectAutoMergeHonorsDurableTerminalStop(t *testing.T) {
	for _, target := range []string{"lead", "child"} {
		for _, during := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/during-refresh=%v", target, during), func(t *testing.T) {
				svc, facts, sessions, merger := directFixture()
				db := sqlitetest.MustOpen(t)
				if err := db.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
					t.Fatal(err)
				}
				rec := facts.rec
				rec.Metadata.WorkspacePath = t.TempDir()
				rec.Activity.State = domain.ActivityIdle
				rec.Metadata.RuntimeHandleID = "terminal"
				rec.Metadata.RuntimeLaunchID = "launch"
				rec.CreatedAt = time.Now()
				rec.UpdatedAt = rec.CreatedAt
				lead, err := db.CreateSession(t.Context(), rec)
				if err != nil {
					t.Fatal(err)
				}
				childRec := rec
				childRec.Kind = domain.KindTaskAgent
				childRec.TaskParentID = lead.ID
				child, err := db.CreateSession(t.Context(), childRec)
				if err != nil {
					t.Fatal(err)
				}
				facts.policy.TaskID = lead.ID
				facts.pr.SessionID = lead.ID
				enriched := &mergeRecoverySessions{lead: sessions, children: map[domain.SessionID]domain.Session{}}
				svc.Runtime.Sessions = enriched
				refresh := func() {
					row, ok, err := db.GetSession(t.Context(), lead.ID)
					if err != nil || !ok {
						t.Fatal(err)
					}
					facts.rec = row
					sessions.task.SessionRecord = row
					sessions.task.StatusReadiness = "ready"
					facts.agents, err = db.ListSessions(t.Context(), "p")
					if err != nil {
						t.Fatal(err)
					}
					for _, r := range facts.agents {
						if r.TaskParentID == lead.ID {
							enriched.children[r.ID] = domain.Session{SessionRecord: r, StatusReadiness: "ready"}
						}
					}
				}
				refresh()
				manager := sessionmanager.New(sessionmanager.Deps{Store: db, Runtime: &mergeStopRuntime{}, Lifecycle: lifecycle.New(db, nil)})
				stoppedID := lead.ID
				if target == "child" {
					stoppedID = child.ID
				}
				stop := func() {
					results, err := manager.StopAgents(t.Context(), sessionmanager.StopAgentsSelection{Scope: "agent", SessionID: stoppedID})
					if err != nil || len(results) != 1 || results[0].Err != nil {
						t.Fatalf("stop: %+v %v", results, err)
					}
					stopped, ok, err := db.GetSession(t.Context(), stoppedID)
					if err != nil || !ok {
						t.Fatal(err)
					}
					if stopped.Activity.State != domain.ActivityExited || stopped.IsTerminated || stopped.ExecutionBlocked() || !stopped.RuntimeReleased() {
						t.Fatalf("unexpected durable stop facts: %+v", stopped)
					}
					refresh()
				}
				if during {
					merger.before = stop
				} else {
					stop()
				}
				if err := svc.exerciseMergeGuards(t.Context()); err != nil {
					t.Fatal(err)
				}
				if merger.calls != 0 {
					t.Fatal("merged after confirmed terminal Stop")
				}
				merger.before = nil
				restarted := &TaskMergeService{Store: svc.Store, Runtime: svc.Runtime}
				if err := restarted.exerciseMergeGuards(t.Context()); err != nil {
					t.Fatal(err)
				}
				if merger.calls != 0 {
					t.Fatal("restart bypassed stopped controller")
				}
				// A resumed terminal has a new launch identity and an observed idle state.
				resumed, _, err := db.GetSession(t.Context(), stoppedID)
				if err != nil {
					t.Fatal(err)
				}
				resumed.Metadata.RuntimeLaunchID = "resumed-launch"
				if err := db.UpdateSession(t.Context(), resumed); err != nil {
					t.Fatal(err)
				}
				resumed, _, err = db.GetSession(t.Context(), stoppedID)
				if err != nil {
					t.Fatal(err)
				}
				resumed.Activity.State = domain.ActivityIdle
				if ok, err := db.UpdateSessionFromActivitySignal(t.Context(), resumed, resumed.Revision); err != nil || !ok {
					t.Fatal(ok, err)
				}
				refresh()
				if err := restarted.exerciseMergeGuards(t.Context()); err != nil {
					t.Fatal(err)
				}
				if merger.calls != 1 {
					t.Fatalf("resumed task remained blocked: %s", facts.reason)
				}
			})
		}
	}
}

func TestDirectAutoMergeWaitsForChildRuntimeRecovery(t *testing.T) {
	for _, state := range []string{"checking", "unavailable", "", "read-error"} {
		for _, during := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/during-refresh=%v", state, during), func(t *testing.T) {
				svc, st, sessions, merger := directFixture()
				sessions.task.StatusReadiness = "ready"
				child := domain.SessionRecord{ID: "child", TaskParentID: st.rec.ID, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityIdle}}
				st.agents = append(st.agents, child)
				enriched := &mergeRecoverySessions{lead: sessions, children: map[domain.SessionID]domain.Session{child.ID: {SessionRecord: child, StatusReadiness: "ready"}}}
				svc.Runtime.Sessions = enriched
				unavailable := func() {
					value := enriched.children[child.ID]
					value.StatusReadiness = state
					enriched.children[child.ID] = value
					if state == "read-error" {
						enriched.readErr = errors.New("child runtime unavailable")
					}
				}
				if during {
					merger.before = unavailable
				} else {
					unavailable()
				}
				if err := svc.exerciseMergeGuards(t.Context()); err != nil {
					t.Fatal(err)
				}
				if merger.calls != 0 {
					t.Fatal("unverified child allowed merge")
				}
				merger.before = nil
				enriched.readErr = nil
				enriched.children[child.ID] = domain.Session{SessionRecord: child, StatusReadiness: "ready"}
				if err := svc.exerciseMergeGuards(t.Context()); err != nil {
					t.Fatal(err)
				}
				if merger.calls != 1 {
					t.Fatalf("recovered child did not release merge: %s", st.reason)
				}
			})
		}
	}
}

func TestDirectAutoMergeAllowsIdleChatHibernation(t *testing.T) {
	for _, target := range []string{"lead", "child"} {
		t.Run(target, func(t *testing.T) {
			svc, st, sessions, merger := directFixture()
			now := time.Now()
			sleeping := domain.SessionRecord{ID: "child", TaskParentID: st.rec.ID, Mode: domain.SessionModeChat, HibernatedAt: &now, Activity: domain.Activity{State: domain.ActivityIdle}}
			if target == "lead" {
				st.rec.Mode = domain.SessionModeChat
				st.rec.HibernatedAt = &now
				st.rec.Activity.State = domain.ActivityIdle
				sessions.task.SessionRecord = st.rec
				st.agents = []domain.SessionRecord{st.rec}
			} else {
				st.agents = append(st.agents, sleeping)
				svc.Runtime.Sessions = &mergeRecoverySessions{lead: sessions, children: map[domain.SessionID]domain.Session{sleeping.ID: {SessionRecord: sleeping, StatusReadiness: "ready"}}}
			}
			if err := svc.exerciseMergeGuards(t.Context()); err != nil {
				t.Fatal(err)
			}
			if merger.calls != 1 {
				t.Fatalf("legitimate hibernation blocked merge: %s", st.reason)
			}
		})
	}
}

func TestDirectAutoMergeDoesNotProbeRetiredChildControllers(t *testing.T) {
	for _, archived := range []bool{false, true} {
		t.Run(fmt.Sprintf("archived=%v", archived), func(t *testing.T) {
			svc, st, sessions, merger := directFixture()
			child := domain.SessionRecord{ID: "child", TaskParentID: st.rec.ID, IsTerminated: !archived, TaskAgentArchived: archived, Activity: domain.Activity{State: domain.ActivityExited}}
			st.agents = append(st.agents, child)
			svc.Runtime.Sessions = &mergeRecoverySessions{lead: sessions, readErr: errors.New("retired controllers are not recovered")}
			if err := svc.exerciseMergeGuards(t.Context()); err != nil {
				t.Fatal(err)
			}
			if merger.calls != 1 {
				t.Fatalf("retired child blocked merge: %s", st.reason)
			}
		})
	}
}

// Keep real persisted interruption history while faking provider/review facts.
type mergeHistoryStore struct {
	*directMergeStore
	history interface {
		ListInterruptedSessions(context.Context, []domain.SessionID) (map[domain.SessionID]bool, error)
	}
}

func (s *mergeHistoryStore) ListInterruptedSessions(ctx context.Context, ids []domain.SessionID) (map[domain.SessionID]bool, error) {
	return s.history.ListInterruptedSessions(ctx, ids)
}

func TestDirectAutoMergeIgnoresRetiredChildInterruptionHistory(t *testing.T) {
	for _, state := range []string{"archived", "terminated", "live", "stop-pending", "locked"} {
		t.Run(state, func(t *testing.T) {
			svc, facts, sessions, merger := directFixture()
			db := sqlitetest.MustOpen(t)
			now := time.Now()
			lead, err := db.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindWorker, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			child, err := db.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindTaskAgent, TaskParentID: lead.ID, Mode: domain.SessionModeChat, CreatedAt: now, UpdatedAt: now, Metadata: domain.SessionMetadata{ControllerGeneration: "generation"}})
			if err != nil {
				t.Fatal(err)
			}
			conversation, err := db.CreateConversation(t.Context(), "interrupted-child", domain.ConversationScopeSession, "", child.ID, now)
			if err != nil {
				t.Fatal(err)
			}
			if created, err := db.AppendUserMessage(t.Context(), conversation.ID, child.ID, "generation", domain.ConversationMessage{ID: "message", Origin: domain.MessageOriginHuman, Text: "work", ClientMessageID: "client"}, "turn", now); err != nil || !created {
				t.Fatal(created, err)
			}
			if err := db.SettleTurnByID(t.Context(), "turn", domain.TurnStateInterrupted, "", now); err != nil {
				t.Fatal(err)
			}
			if state == "terminated" {
				child, _, err = db.GetSession(t.Context(), child.ID)
				if err != nil {
					t.Fatal(err)
				}
				child.IsTerminated = true
				if err := db.UpdateSession(t.Context(), child); err != nil {
					t.Fatal(err)
				}
			} else if state != "live" {
				if err := db.SetTaskAgentState(t.Context(), child.ID, state == "locked", true, now); err != nil {
					t.Fatal(err)
				}
			}
			child, _, err = db.GetSession(t.Context(), child.ID)
			if err != nil {
				t.Fatal(err)
			}
			// Archive may still be draining its stop; that fence must win over retirement.
			if err := db.SetTaskAgentStopPending(t.Context(), child.ID, state == "stop-pending"); err != nil {
				t.Fatal(err)
			}
			child, _, err = db.GetSession(t.Context(), child.ID)
			if err != nil {
				t.Fatal(err)
			}
			child.Activity.State = domain.ActivityIdle
			history, err := db.ListInterruptedSessions(t.Context(), []domain.SessionID{child.ID})
			if err != nil || !history[child.ID] {
				t.Fatalf("missing retained interruption: %v %v", history, err)
			}
			facts.rec.ID = lead.ID
			facts.policy.TaskID = lead.ID
			facts.pr.SessionID = lead.ID
			facts.agents = []domain.SessionRecord{facts.rec, child}
			sessions.task.SessionRecord = facts.rec
			svc.Runtime.Store = &mergeHistoryStore{directMergeStore: facts, history: db}
			svc.Runtime.Sessions = &mergeRecoverySessions{lead: sessions, children: map[domain.SessionID]domain.Session{child.ID: {SessionRecord: child, StatusReadiness: "ready"}}}
			if err := svc.exerciseMergeGuards(t.Context()); err != nil {
				t.Fatal(err)
			}
			want := 0
			if state == "archived" || state == "terminated" {
				want = 1
			}
			if merger.calls != want {
				t.Fatalf("merges=%d want=%d: %s", merger.calls, want, facts.reason)
			}
		})
	}
}
