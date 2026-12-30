package sessionmanager

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

type pausedArchiveFacts struct {
	*sqlite.Store
	entered        chan struct{}
	proceed        chan struct{}
	once           sync.Once
	merged         bool
	staleChildMode bool
}

func (s *pausedArchiveFacts) ListSessions(ctx context.Context, project domain.ProjectID) ([]domain.SessionRecord, error) {
	rows, err := s.Store.ListSessions(ctx, project)
	if s.staleChildMode {
		for i := range rows {
			if rows[i].TaskParentID != "" {
				rows[i].Mode = domain.SessionModeTUI
			}
		}
	}
	return rows, err
}

// Pause acceptance after Prepare has fenced every member, before durable ownership.
func (s *pausedArchiveFacts) BeginTaskOperation(ctx context.Context, id domain.SessionID, request string, command domain.TaskCommand, reason string, revision int64, now time.Time) (domain.TaskOperation, bool, error) {
	if command == domain.TaskComplete {
		s.once.Do(func() { close(s.entered) })
		select {
		case <-s.proceed:
		case <-ctx.Done():
			return domain.TaskOperation{}, false, ctx.Err()
		}
		if !s.merged {
			return domain.TaskOperation{}, false, domain.ErrTaskDeliveryUnaccepted
		}
	}
	return s.Store.BeginTaskOperation(ctx, id, request, command, reason, revision, now)
}
func completeChatTask(ctx context.Context, m *Manager, id domain.SessionID) (domain.TaskWorkflow, error) {
	task, err := m.taskState(ctx, id)
	if err != nil {
		return task, err
	}
	return m.ApplyTaskCommand(ctx, taskworkflow.Request{TaskID: id, RequestID: uuid.NewString(), Command: domain.TaskComplete, Reason: "accepted", ExpectedRevision: task.Revision})
}
func completeAndArchiveChatTask(ctx context.Context, m *Manager, id domain.SessionID) (KillResult, error) {
	if _, err := completeChatTask(ctx, m, id); err != nil {
		return KillResult{}, err
	}
	return m.RequestArchiveCompleted(ctx, id, "mer")
}

type archiveChatConversation struct {
	*integrationChatConversation
	inventory      func(context.Context) (bool, error)
	inventoryCalls atomic.Int32
	hostStops      *atomic.Int32
	hostStopErr    error
}

func (c *archiveChatConversation) CanHibernate(ctx context.Context) (bool, error) {
	c.inventoryCalls.Add(1)
	if c.inventory != nil {
		return c.inventory(ctx)
	}
	return true, nil
}

func (c *archiveChatConversation) Hibernate() error { return c.Close() }

func archiveChatFixture(t *testing.T, configure ...func(int, *archiveChatConversation) ports.ChatConversation) (*Manager, *pausedArchiveFacts, *chatsvc.Service, []domain.SessionID, []*archiveChatConversation) {
	t.Helper()
	st := sqlitetest.MustOpen(t)
	if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "mer", Path: t.TempDir(), Config: testRoleAgents()}); err != nil {
		t.Fatal(err)
	}
	var providers []*archiveChatConversation
	var hostStops atomic.Int32
	newProvider := func() ports.ChatConversation {
		provider := &archiveChatConversation{integrationChatConversation: newIntegrationChatConversation("archive-provider"), hostStops: &hostStops}
		providers = append(providers, provider)
		if len(configure) != 0 {
			return configure[0](len(providers)-1, provider)
		}
		return provider
	}
	life := lifecycle.New(st, nil)
	chat := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Activity: life, HibernationEnabled: func() bool { return true }, StopProviderHost: func(context.Context, domain.SessionID) error {
		hostStops.Add(1)
		for _, p := range providers {
			if p.hostStopErr != nil {
				return p.hostStopErr
			}
		}
		return nil
	}, NewID: uuid.NewString, Log: slog.New(slog.DiscardHandler), Reader: chatsvc.SnapshotReaderFunc(func(ctx context.Context, id string) (chatsvc.ConversationRows, error) {
		rows, err := st.LoadConversationSnapshot(ctx, id)
		return chatsvc.ConversationRows{Conversation: rows.Conversation, Turns: rows.Turns, Messages: rows.Messages, Activities: rows.Activities}, err
	}), PageReader: chatsvc.SnapshotPageReaderFunc(func(ctx context.Context, id string, before, after, limit int64) (chatsvc.ConversationRows, error) {
		return st.LoadConversationSnapshotRange(ctx, id, before, after, limit)
	}), Drivers: integrationChatRegistry{domain.HarnessCodex: integrationChatDriver{harness: domain.HarnessCodex, start: newProvider, resume: newProvider}}})
	t.Cleanup(func() { chat.StopAll(context.Background()) })
	store := &pausedArchiveFacts{Store: st, entered: make(chan struct{}), proceed: make(chan struct{}), merged: true}
	m := New(Deps{Store: store, Chat: integrationChatLauncher{chat}, Lifecycle: life, Runtime: &fakeRuntime{}, Agents: fakeAgents{}, Workspace: &fakeWorkspace{path: t.TempDir()}, Messenger: &fakeMessenger{}, DataDir: t.TempDir(), LookPath: func(string) (string, error) { return "/bin/true", nil }, Logger: slog.New(slog.DiscardHandler)})
	parent, _, _, err := m.Spawn(t.Context(), ports.SpawnConfig{ProjectID: "mer", Harness: domain.HarnessCodex, Kind: domain.KindWorker, RequestedMode: domain.SessionModeChat})
	if err != nil {
		t.Fatal(err)
	}
	child, _, _, err := m.Spawn(t.Context(), ports.SpawnConfig{TaskParentID: parent.ID, DisplayName: "Extra", Harness: domain.HarnessCodex, RequestedMode: domain.SessionModeChat})
	if err != nil {
		t.Fatal(err)
	}
	return m, store, chat, []domain.SessionID{parent.ID, child.ID}, providers
}

func TestCompletionFencesRealChatIntakeThroughAcceptance(t *testing.T) {
	for _, merged := range []bool{true, false} {
		t.Run(map[bool]string{true: "archive", false: "reversible refusal"}[merged], func(t *testing.T) {
			m, st, chat, ids, providers := archiveChatFixture(t)
			st.merged = merged
			st.staleChildMode = true
			finished := make(chan error, 1)
			go func() { _, err := completeChatTask(context.Background(), m, ids[0]); finished <- err }()
			select {
			case <-st.entered:
			case err := <-finished:
				t.Fatalf("completion never reached acceptance: %v", err)
			case <-t.Context().Done():
				t.Fatal(t.Context().Err())
			}
			for _, id := range ids {
				if _, err := chat.Send(t.Context(), id, ports.ChatUserMessage{Text: "new human work", Origin: domain.MessageOriginHuman}); !errors.Is(err, chatsvc.ErrControllerHandoff) {
					t.Errorf("normal Chat send for %s = %v", id, err)
				}
				if _, err := chat.RelaySessionChatTurn(t.Context(), id, "new relay work", "archive-relay", ports.MessageDeliveryOptions{}); !errors.Is(err, chatsvc.ErrControllerHandoff) {
					t.Errorf("relay for %s = %v", id, err)
				}
				if _, err := chat.QueueUserMessage(t.Context(), id, ports.ChatUserMessage{Text: "queued work"}); !errors.Is(err, chatsvc.ErrControllerHandoff) {
					t.Errorf("queue for %s = %v", id, err)
				}
			}
			for _, provider := range providers {
				provider.mu.Lock()
				count := len(provider.sent)
				provider.mu.Unlock()
				if count != 0 {
					t.Error("archive fence allowed provider work")
				}
			}
			close(st.proceed)
			err := <-finished
			if merged && err != nil {
				t.Fatal(err)
			}
			if !merged {
				if !errors.Is(err, domain.ErrTaskDeliveryUnaccepted) {
					t.Fatal(err)
				}
				for _, id := range ids {
					if _, err := chat.Send(t.Context(), id, ports.ChatUserMessage{Text: "work after refusal", Origin: domain.MessageOriginHuman}); err != nil {
						t.Fatalf("refusal retained Chat fence: %v", err)
					}
				}
			}
		})
	}
}

func TestArchiveCompletedKeepsAcceptedChatWorkAndQueue(t *testing.T) {
	for _, target := range []int{0, 1} {
		t.Run([]string{"lead", "child"}[target], func(t *testing.T) {
			m, st, chat, ids, _ := archiveChatFixture(t)
			close(st.proceed)
			for _, text := range []string{"running work", "queued work"} {
				if _, err := chat.Send(t.Context(), ids[target], ports.ChatUserMessage{Text: text, Origin: domain.MessageOriginHuman}); err != nil {
					t.Fatal(err)
				}
			}
			conv, err := st.ConversationForSession(t.Context(), ids[target])
			if err != nil {
				t.Fatal(err)
			}
			before, err := st.LoadConversationSnapshot(t.Context(), conv.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := completeAndArchiveChatTask(t.Context(), m, ids[0]); !errors.Is(err, ErrTaskNotSafelyCompleted) {
				t.Fatalf("busy task archive = %v", err)
			}
			after, err := st.LoadConversationSnapshot(t.Context(), conv.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(before.Turns) != 2 || len(after.Turns) != 2 {
				t.Fatalf("lost accepted work: before %v after %v", before.Turns, after.Turns)
			}
			for i, turn := range before.Turns {
				if after.Turns[i].State != turn.State {
					t.Fatalf("archive changed accepted turn %s: %s -> %s", turn.ID, turn.State, after.Turns[i].State)
				}
			}
		})
	}
}

func TestArchiveCompletedKeepsHibernatedChatQueue(t *testing.T) {
	for _, target := range []int{0, 1} {
		t.Run([]string{"lead", "child"}[target], func(t *testing.T) {
			m, st, chat, ids, _ := archiveChatFixture(t)
			close(st.proceed)
			id := ids[target]
			if err := chat.StopChat(t.Context(), id); err != nil {
				t.Fatal(err)
			}
			rec, found, err := st.GetSession(t.Context(), id)
			if err != nil || !found {
				t.Fatalf("session: %v", err)
			}
			now := time.Now()
			if updated, err := st.SetSessionHibernated(t.Context(), id, rec.Revision, &now); err != nil || !updated {
				t.Fatalf("hibernate: %v", err)
			}
			if _, err := chat.QueueUserMessage(t.Context(), id, ports.ChatUserMessage{Text: "accepted sleeping work", Origin: domain.MessageOriginHuman}); err != nil {
				t.Fatal(err)
			}
			if _, err := completeAndArchiveChatTask(t.Context(), m, ids[0]); !errors.Is(err, ErrTaskNotSafelyCompleted) {
				t.Fatalf("archive ignored durable queue: %v", err)
			}
			conv, err := st.ConversationForSession(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			turn, err := st.NextQueuedTurn(t.Context(), conv.ID)
			if err != nil || turn.TurnID == "" {
				t.Fatalf("archive lost queued work: %v", err)
			}
		})
	}
}

func TestArchiveCompletedAllowsStoppedReadOnlyChatChildren(t *testing.T) {
	for _, action := range []string{"lock", "archive"} {
		t.Run(action, func(t *testing.T) {
			m, st, chat, ids, providers := archiveChatFixture(t)
			close(st.proceed)
			child := ids[1]
			providers[1].inventory = func(context.Context) (bool, error) {
				return false, errors.New("stopped provider has no live inventory")
			}
			stopped, err := m.ManageTaskAgent(t.Context(), child, action, "")
			if err != nil {
				t.Fatal(err)
			}
			if stopped.IsTerminated || stopped.Activity.State != domain.ActivityExited || !stopped.ExecutionBlocked() || stopped.TaskAgentStopPending {
				t.Fatalf("expected confirmed stopped read-only history: %+v", stopped)
			}
			assertInputBlocked := func() {
				t.Helper()
				if _, err := chat.Send(t.Context(), child, ports.ChatUserMessage{Text: "must stay blocked", Origin: domain.MessageOriginHuman}); !errors.Is(err, domain.ErrTaskAgentReadOnly) {
					t.Errorf("normal input = %v", err)
				}
				if _, err := chat.RelaySessionChatTurn(t.Context(), child, "must stay blocked", "readonly-relay", ports.MessageDeliveryOptions{}); !errors.Is(err, domain.ErrTaskAgentReadOnly) {
					t.Errorf("relay input = %v", err)
				}
				if _, err := chat.QueueUserMessage(t.Context(), child, ports.ChatUserMessage{Text: "must stay blocked"}); !errors.Is(err, domain.ErrTaskAgentReadOnly) {
					t.Errorf("queued input = %v", err)
				}
			}
			assertInputBlocked()
			// The completed child-stop transaction is durable proof even without
			// this service's old controller or any in-memory reconnect state.
			cold := chatsvc.New(chatsvc.Options{Store: st, Sessions: st})
			release, err := cold.FenceIdleChat(t.Context(), child)
			if err != nil {
				t.Fatalf("cold service rejected confirmed stopped child: %v", err)
			}
			release()
			if _, err := completeAndArchiveChatTask(t.Context(), m, ids[0]); err != nil {
				t.Fatalf("stopped %s child blocked parent archival: %v", action, err)
			}
			if providers[1].inventoryCalls.Load() != 0 {
				t.Fatal("confirmed stopped child required live inventory")
			}
			parent, found, err := st.GetSession(t.Context(), ids[0])
			if err != nil || !found || !parent.IsTerminated {
				t.Fatalf("parent not archived: %+v %v", parent, err)
			}
			history, found, err := st.GetSession(t.Context(), child)
			if err != nil || !found || history.TaskLifecycle != domain.TaskArchived || history.IsTerminated || history.Activity.State != domain.ActivityExited {
				t.Fatalf("child history lost: %+v %v", history, err)
			}
			if action == "lock" && !history.TaskAgentLocked {
				t.Error("archival removed child's lock")
			}
			assertInputBlocked()
		})
	}
}

// A ready controller and an empty durable queue say nothing about native
// background work. Exercise the real service and parent/child teardown boundary.
func TestArchiveCompletedRequiresChatProviderQuiescence(t *testing.T) {
	for _, target := range []int{0, 1} {
		for _, outcome := range []string{"busy", "error", "unsupported", "quiescent"} {
			t.Run([]string{"lead", "child"}[target]+"/"+outcome, func(t *testing.T) {
				m, st, chat, ids, providers := archiveChatFixture(t, func(index int, provider *archiveChatConversation) ports.ChatConversation {
					if index == target {
						switch outcome {
						case "busy":
							provider.inventory = func(context.Context) (bool, error) { return false, nil }
						case "error":
							provider.inventory = func(context.Context) (bool, error) { return true, errors.New("inventory unavailable") }
						case "unsupported":
							return provider.integrationChatConversation
						}
					}
					return provider
				})
				close(st.proceed)
				for _, id := range ids {
					conv, err := st.ConversationForSession(t.Context(), id)
					if err != nil {
						t.Fatal(err)
					}
					rows, err := st.LoadConversationSnapshot(t.Context(), conv.ID)
					if err != nil || len(rows.Turns) != 0 {
						t.Fatalf("expected no durable work: %+v %v", rows.Turns, err)
					}
					controller, err := chat.Controller(id)
					if err != nil || controller.State() != ports.ChatControllerReady {
						t.Fatalf("expected ready controller: %v", err)
					}
				}
				_, err := completeAndArchiveChatTask(t.Context(), m, ids[0])
				if outcome == "quiescent" {
					if err != nil {
						t.Fatal(err)
					}
				} else if !errors.Is(err, ErrTaskNotSafelyCompleted) {
					t.Fatalf("archive with %s provider inventory = %v", outcome, err)
				}
				wantCalls := int32(1)
				if outcome == "unsupported" {
					wantCalls = 0
				}
				if calls := providers[target].inventoryCalls.Load(); calls != wantCalls {
					t.Fatalf("inventory calls = %d, want %d", calls, wantCalls)
				}
				for index, id := range ids {
					rec, found, err := st.GetSession(t.Context(), id)
					if err != nil || !found {
						t.Fatalf("session: %v", err)
					}
					if outcome == "quiescent" {
						if rec.TaskLifecycle != domain.TaskArchived {
							t.Fatalf("quiescent task was kept: %+v", rec)
						}
						continue
					}
					if rec.IsTerminated || rec.TaskAgentArchived || rec.TaskAgentStopPending {
						t.Fatalf("unverified task was stopped: %+v", rec)
					}
					select {
					case <-providers[index].events:
						t.Fatal("provider was closed despite unverified background work")
					default:
					}
					if _, err := chat.Send(t.Context(), id, ports.ChatUserMessage{Text: "work after refusal", Origin: domain.MessageOriginHuman}); err != nil {
						t.Fatalf("refusal retained intake fence: %v", err)
					}
				}
			})
		}
	}
}

// Close drops only the attachment; the simulated background command survives
// until an explicit provider or host termination.
type persistentArchiveChatConversation struct {
	*archiveChatConversation
	terminations atomic.Int32
}

func (*persistentArchiveChatConversation) PreservesProviderOnClose() bool { return true }
func (c *persistentArchiveChatConversation) Terminate() error {
	c.terminations.Add(1)
	return c.Close()
}

func awaitArchiveChat(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("Chat projection did not reach expected state")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestCompletionRequiresConfirmedStopForDisconnectedChatProvider(t *testing.T) {
	for _, detached := range []bool{false, true} {
		t.Run(map[bool]string{false: "stopped controller", true: "missing controller"}[detached], func(t *testing.T) {
			m, st, chat, ids, providers := archiveChatFixture(t, func(_ int, provider *archiveChatConversation) ports.ChatConversation {
				return &persistentArchiveChatConversation{archiveChatConversation: provider}
			})
			close(st.proceed)
			controller, err := chat.Controller(ids[0])
			if err != nil {
				t.Fatal(err)
			}
			providers[0].events <- ports.ChatEvent{Kind: ports.ChatEventControllerState, ControllerState: ports.ChatControllerStopped, Err: ports.ErrChatRecoveryInconclusive}
			awaitArchiveChat(t, func() bool {
				rec, _, err := st.GetSession(t.Context(), ids[0])
				return err == nil && rec.Activity.State == domain.ActivityExited && controller.State() == ports.ChatControllerStopped
			})
			if detached {
				if err := providers[0].Close(); err != nil {
					t.Fatal(err)
				}
				controller.Wait()
				awaitArchiveChat(t, func() bool { _, err := chat.Controller(ids[0]); return errors.Is(err, chatsvc.ErrNoController) })
			}
			providers[0].hostStopErr = ports.ErrChatRecoveryInconclusive
			task, err := completeChatTask(t.Context(), m, ids[0])
			if !errors.Is(err, ports.ErrChatRecoveryInconclusive) || task.Lifecycle != domain.TaskOpen || task.Operation == nil || task.Operation.Phase != domain.TaskOperationRecovery {
				t.Fatalf("unknown provider completed: %+v %v", task, err)
			}
			providers[0].hostStopErr = nil
			task, err = m.ResumeTaskOperation(t.Context(), task.Operation.ID)
			if err != nil || task.Lifecycle != domain.TaskCompleted || task.Operation != nil {
				t.Fatalf("confirmed recovery: %+v %v", task, err)
			}
		})
	}
}

func TestCompletionAfterExitAndIdleChatHibernation(t *testing.T) {
	for _, stop := range []string{"exit", "hibernate"} {
		for _, acceptance := range []string{"accepted", "prs_settled"} {
			t.Run(stop+"/"+acceptance, func(t *testing.T) {
				m, st, chat, ids, providers := archiveChatFixture(t)
				close(st.proceed)
				if stop == "exit" {
					if _, err := m.ExitAgent(t.Context(), ids[0]); err != nil {
						t.Fatal(err)
					}
				} else {
					controller, err := chat.Controller(ids[0])
					if err != nil {
						t.Fatal(err)
					}
					turn, err := chat.Send(t.Context(), ids[0], ports.ChatUserMessage{Text: "finish work", Origin: domain.MessageOriginHuman})
					if err != nil {
						t.Fatal(err)
					}
					providers[0].events <- ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: turn.ProviderTurnID}
					providers[0].events <- ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: turn.ProviderTurnID, TurnState: domain.TurnStateCompleted}
					awaitArchiveChat(t, func() bool {
						rows, err := st.LoadConversationSnapshot(t.Context(), controller.ConversationID())
						return err == nil && len(rows.Turns) == 1 && rows.Turns[0].State == domain.TurnStateCompleted && controller.State() == ports.ChatControllerReady
					})
					if err := chat.DrainQueued(t.Context(), ids[0]); err != nil {
						t.Fatal(err)
					}
					if _, err := st.MutateSessionRecord(t.Context(), ids[0], func(rec *domain.SessionRecord) (bool, error) {
						rec.Activity.LastActivityAt = time.Now().UTC().Add(-2 * chatsvc.IdleBeforeHibernate)
						return true, nil
					}); err != nil {
						t.Fatal(err)
					}
					if stopped, err := chat.HibernateChat(t.Context(), ids[0]); err != nil || !stopped {
						t.Fatalf("hibernate: %v %v", stopped, err)
					}
				}
				if chat.HasLiveChatController(ids[0]) {
					t.Fatal("root controller still live")
				}
				if acceptance == "prs_settled" {
					now := time.Now().UTC()
					if err := st.WriteSCMObservation(t.Context(), domain.PullRequest{URL: "https://github.com/o/r/pull/1", SessionID: ids[0], Number: 1, Provider: "github", Host: "github.com", Repo: "o/r", Merged: true, MergedAtProvider: now, UpdatedAt: now}, nil, nil, nil, nil, ports.ReviewWritePreserve); err != nil {
						t.Fatal(err)
					}
					if err := completeFromDelivery(t, m, ids[0]); err != nil {
						t.Fatal(err)
					}
				} else if _, err := completeChatTask(t.Context(), m, ids[0]); err != nil {
					t.Fatal(err)
				}
				task, _, err := st.GetTaskWorkflow(t.Context(), ids[0])
				if err != nil || task.Lifecycle != domain.TaskCompleted || task.Operation != nil {
					t.Fatalf("stopped Chat completion: %+v %v", task, err)
				}
				if providers[0].hostStops.Load() == 0 {
					t.Fatal("completion did not confirm remaining provider ownership")
				}
			})
		}
	}
}

func TestTaskRestoreRevealsHistoryAndExplicitResumeReopens(t *testing.T) {
	m, st, chat, ids, _ := archiveChatFixture(t)
	close(st.proceed)
	if _, err := completeAndArchiveChatTask(t.Context(), m, ids[0]); err != nil {
		t.Fatal(err)
	}
	result, err := m.RestoreWithMode(t.Context(), ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if result.Mode != RestoreModeRevealed || result.Session.IsTerminated || result.Session.TaskLifecycle != domain.TaskCompleted || result.Session.Activity.State != domain.ActivityExited {
		t.Fatalf("restore changed completed execution: %+v", result)
	}
	for _, id := range ids {
		if chat.HasLiveChatController(id) {
			t.Fatalf("restore launched %s", id)
		}
	}
	if _, err := chat.Send(t.Context(), ids[0], ports.ChatUserMessage{Text: "must explicitly resume", Origin: domain.MessageOriginHuman}); !errors.Is(err, domain.ErrTaskAgentReadOnly) {
		t.Fatalf("completed intake: %v", err)
	}
	// A delayed workspace cleanup may still own its short service lease. Wait
	// for this test's background cleanup before exercising the explicit resume.
	if err := m.WaitBackgroundWorkers(t.Context()); err != nil {
		t.Fatal(err)
	}
	resumed, err := m.ResumeTaskWithMode(t.Context(), ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Session.TaskLifecycle != domain.TaskOpen || !chat.HasLiveChatController(ids[0]) || chat.HasLiveChatController(ids[1]) {
		t.Fatalf("explicit resume did not reopen only the lead: %+v", resumed)
	}
}

func TestHoldStopsAllChatAgentsWithoutArchivingAndRequiresExplicitRelease(t *testing.T) {
	m, st, _, ids, _ := archiveChatFixture(t)
	close(st.proceed)
	group, err := st.CreateTaskGroup(t.Context(), "mer", "Delivery", "hold")
	if err != nil {
		t.Fatal(err)
	}
	if err = st.SetTaskGroup(t.Context(), "mer", ids[0], 0, domain.TaskGroupRef{ID: group.ID, Revision: group.Revision}); err != nil {
		t.Fatal(err)
	}
	task, _, err := st.GetTaskWorkflow(t.Context(), ids[0])
	if err != nil {
		t.Fatal(err)
	}
	held, err := m.ApplyTaskCommand(t.Context(), taskworkflow.Request{TaskID: ids[0], RequestID: "hold-task", Command: domain.TaskHold, ExpectedRevision: task.Revision})
	if err != nil || held.Lifecycle != domain.TaskOnHold {
		t.Fatalf("hold: %+v %v", held, err)
	}
	for _, id := range ids {
		rec, found, err := st.GetSession(t.Context(), id)
		if err != nil || !found || rec.IsTerminated || rec.TaskAgentArchived || rec.Activity.State != domain.ActivityExited || !rec.ExecutionBlocked() {
			t.Fatalf("held member %s: %+v %v", id, rec, err)
		}
		if err := m.ReopenTaskForResume(t.Context(), id); !errors.Is(err, domain.ErrTaskExecutionClosed) {
			t.Fatalf("resume bypassed hold: %v", err)
		}
	}
	if archived, err := m.ArchiveCompletedDelivery(t.Context(), ids[0]); err != nil || archived {
		t.Fatalf("auto-archive bypassed hold: %v %v", archived, err)
	}
	released, err := m.ApplyTaskCommand(t.Context(), taskworkflow.Request{TaskID: ids[0], RequestID: "release-task", Command: domain.TaskReleaseHold, ExpectedRevision: held.Revision})
	if err != nil || released.Lifecycle != domain.TaskOpen {
		t.Fatalf("release: %+v %v", released, err)
	}
	for _, id := range ids {
		rec, _, err := st.GetSession(t.Context(), id)
		if (id == ids[0] && rec.TaskGroupID != group.ID) || (id != ids[0] && rec.TaskGroupID != "") {
			t.Fatal("hold changed membership", id, rec.TaskGroupID)
		}
		if err != nil || rec.Activity.State != domain.ActivityExited || rec.IsTerminated {
			t.Fatalf("release started member: %+v %v", rec, err)
		}
	}
}

func TestTaskGroupRootSpawnAndArchiveKeepSiblingIndependent(t *testing.T) {
	ctx := t.Context()
	m, st, chat, ids, _ := archiveChatFixture(t)
	close(st.proceed)
	group, err := st.CreateTaskGroup(ctx, "mer", "Feature", "feature")
	if err != nil {
		t.Fatal(err)
	}
	first, _, err := st.GetSession(ctx, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	m.workspace = &fakeWorkspace{path: t.TempDir()}
	cfg := ports.SpawnConfig{ProjectID: "mer", Harness: domain.HarnessCodex, Kind: domain.KindWorker, RequestedMode: domain.SessionModeChat,
		ClientRequestID: "related", ClientRequestHash: "related-hash", TaskGroup: &domain.TaskGroupLaunch{Group: domain.TaskGroupRef{ID: group.ID, Revision: 1}, IncludeTaskID: first.ID}}
	other, _, _, err := m.Spawn(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if other.TaskGroupID != group.ID || other.Metadata.Branch == first.Metadata.Branch || other.Metadata.WorkspacePath == first.Metadata.WorkspacePath || other.TaskParentID != "" {
		t.Fatal("new lead did not get an independent checkout", other.ID, other.Metadata.Branch, other.TaskGroupID)
	}
	replay, _, _, err := m.Spawn(ctx, cfg)
	if err != nil || replay.ID != other.ID {
		t.Fatal("retry", replay.ID, err)
	}
	helper, _, err := st.GetSession(ctx, ids[1])
	if err != nil || helper.TaskGroupID != "" || helper.TaskParentID != first.ID || helper.Metadata.WorkspacePath != first.Metadata.WorkspacePath {
		t.Fatal("helper moved", helper.ID, err)
	}
	if _, err = completeAndArchiveChatTask(ctx, m, first.ID); err != nil {
		t.Fatal(err)
	}
	if !chat.HasLiveChatController(other.ID) || chat.HasLiveChatController(first.ID) || chat.HasLiveChatController(helper.ID) {
		t.Fatal("archive crossed the group boundary")
	}
}

func TestRelatedTaskWorkspaceFailureAllowsSameRequestRetry(t *testing.T) {
	t.Run("unlimited", func(t *testing.T) { checkRelatedRetry(t, nil) })
	cap := int64(50)
	t.Run("capped", func(t *testing.T) { checkRelatedRetry(t, &cap) })
}

func checkRelatedRetry(t *testing.T, limit *int64) {
	ctx := t.Context()
	m, st, _, ids, _ := archiveChatFixture(t)
	close(st.proceed)
	group, err := st.CreateTaskGroup(ctx, "mer", "Feature", "feature")
	if err != nil {
		t.Fatal(err)
	}
	ref := domain.TaskGroupRef{ID: group.ID, Revision: group.Revision}
	if limit != nil {
		if err := st.SetTaskGroupLimit(ctx, "mer", ref, limit); err != nil {
			t.Fatal(err)
		}
		ref.Revision++
	}
	cfg := ports.SpawnConfig{ProjectID: "mer", Harness: domain.HarnessCodex, Kind: domain.KindWorker, RequestedMode: domain.SessionModeChat,
		ClientRequestID: "related", ClientRequestHash: "related-hash", TaskGroup: &domain.TaskGroupLaunch{Group: ref, IncludeTaskID: ids[0]}}
	m.workspace = &fakeWorkspace{createErr: ports.ErrWorkspaceBranchCheckedOutElsewhere}
	if _, _, _, err = m.Spawn(ctx, cfg); !errors.Is(err, ports.ErrWorkspaceBranchCheckedOutElsewhere) {
		t.Fatal(err)
	}
	source, ok, err := st.GetSession(ctx, ids[0])
	if err != nil || !ok || source.TaskGroupID != "" || source.TaskGroupRevision != 0 {
		t.Errorf("source after rollback = %q revision %d, %v", source.TaskGroupID, source.TaskGroupRevision, err)
	}
	m.workspace = &fakeWorkspace{path: t.TempDir()}
	other, _, _, err := m.Spawn(ctx, cfg)
	if err != nil || other.TaskGroupID != group.ID {
		t.Fatal("retry", other.ID, err)
	}
	source, _, err = st.GetSession(ctx, ids[0])
	if err != nil || source.TaskGroupID != group.ID || source.TaskGroupRevision <= 1 {
		t.Fatal("retry reused an observable revision", source.TaskGroupID, source.TaskGroupRevision, err)
	}
}

func TestTaskGroupConflictPreservesPreparedDocument(t *testing.T) {
	t.Run("renamed group", func(t *testing.T) { checkPreparedDocumentRetry(t, false) })
	t.Run("deleted source", func(t *testing.T) { checkPreparedDocumentRetry(t, true) })
}

func checkPreparedDocumentRetry(t *testing.T, deleteSource bool) {
	ctx := t.Context()
	m, st, _, _, _ := archiveChatFixture(t)
	close(st.proceed)
	project, _, err := st.GetProject(ctx, "mer")
	if err != nil {
		t.Fatal(err)
	}
	var source domain.SessionID
	if deleteSource {
		seed := seedRecord(ports.SpawnConfig{ProjectID: "mer", Kind: domain.KindWorker, Harness: domain.HarnessCodex}, project.Config, m.clock())
		seed.IsTerminated = true
		root, err := st.CreateSession(ctx, seed)
		if err != nil {
			t.Fatal(err)
		}
		source = root.ID
	}
	ws := &fakeWorkspace{path: t.TempDir()}
	m.workspace = ws
	m.runBackground = func(work func()) { work() }
	token, err := m.PrepareTaskWorkspace(ctx, project)
	if err != nil || token == "" {
		t.Fatal(token, err)
	}
	m.taskPreparationsMu.Lock()
	prep := m.taskPreparations[token]
	expiry := prep.expiryGeneration
	m.taskPreparationsMu.Unlock()
	paths, err := m.StageAttachments(ctx, domain.SessionID(token), []ports.SpawnAttachment{{Ext: ".txt", Data: []byte("plan draft")}})
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.CreateTaskGroup(ctx, "mer", "Feature", "feature")
	if err != nil {
		t.Fatal(err)
	}
	cfg := ports.SpawnConfig{ProjectID: "mer", Kind: domain.KindWorker, Harness: domain.HarnessCodex, RequestedMode: domain.SessionModeChat,
		Prompt: "Review " + paths[0], TaskPreparation: token, TaskGroup: &domain.TaskGroupLaunch{Group: domain.TaskGroupRef{ID: g.ID, Revision: g.Revision}}}
	cfg.TaskGroup.IncludeTaskID = source
	if deleteSource {
		if deleted, err := st.DeleteTerminatedSession(ctx, source); err != nil || !deleted {
			t.Fatal("delete source while draft is open", deleted, err)
		}
	} else {
		g, err = st.RenameTaskGroup(ctx, "mer", cfg.TaskGroup.Group, "Renamed")
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, _, _, err := m.Spawn(ctx, cfg); !errors.Is(err, domain.ErrTaskGroupConflict) {
		t.Fatal("expected conflict", err)
	}
	// Simulate a previous timer callback that was already waiting on the claim lock.
	if err := m.cancelTaskPreparation(ctx, token, prep, expiry); err != nil {
		t.Fatal(err)
	}
	cfg.TaskGroup.IncludeTaskID = ""
	cfg.TaskGroup.Group.Revision = g.Revision
	rec, _, _, err := m.Spawn(ctx, cfg)
	if err != nil || rec.ID != domain.SessionID(token) || rec.TaskGroupID != g.ID || ws.createCount != 1 || ws.destroyed != 0 {
		t.Fatalf("prepared %s, launched %s, creates %d, destroys %d, err %v", token, rec.ID, ws.createCount, ws.destroyed, err)
	}
	data, err := os.ReadFile(filepath.Join(rec.Metadata.WorkspacePath, paths[0]))
	if err != nil || string(data) != "plan draft" {
		t.Fatal(string(data), err)
	}
}

type breachWorkspace struct {
	*fakeWorkspace
	breach func()
}

func (w *breachWorkspace) Create(ctx context.Context, cfg ports.WorkspaceConfig) (ports.WorkspaceInfo, error) {
	ws, err := w.fakeWorkspace.Create(ctx, cfg)
	w.breach()
	return ws, err
}

type breachChatLauncher struct {
	integrationChatLauncher
	beforeStart func()
}

func (l *breachChatLauncher) StartChat(ctx context.Context, cfg ChatStart) (ChatStarted, error) {
	if hook := l.beforeStart; hook != nil {
		l.beforeStart = nil
		hook()
	}
	return l.integrationChatLauncher.StartChat(ctx, cfg)
}

type trackedQueueAgent struct{ fakeAgent }

func (trackedQueueAgent) EmitsCoordinationTurns() bool { return true }

func TestGroupBudgetDuringQueuedProvisioning(t *testing.T) {
	for _, stage := range []string{"admission", "driver start"} {
		t.Run("chat "+stage, func(t *testing.T) { checkQueuedProvisioningBreach(t, domain.SessionModeChat, stage, "") })
	}
	for _, mode := range []domain.SessionMode{domain.SessionModeTUI, domain.SessionModeChat} {
		t.Run(string(mode), func(t *testing.T) { checkQueuedProvisioningBreach(t, mode, "workspace", "") })
	}
}

// ResumedWorkflowLead lets the external integration test continue the
// provisioning fixture through the host without an import cycle.
func ResumedWorkflowLead(t *testing.T, mode domain.SessionMode) (*sqlite.Store, domain.SessionRecord) {
	return checkQueuedProvisioningBreach(t, mode, "workspace", domain.ImplementationWorkflow)
}

func checkQueuedProvisioningBreach(t *testing.T, mode domain.SessionMode, stage, workflowRef string) (*sqlite.Store, domain.SessionRecord) {
	ctx := t.Context()
	var duringStart func()
	var unpublished *archiveChatConversation
	var launched []*archiveChatConversation
	m, st, chat, ids, _ := archiveChatFixture(t, func(i int, c *archiveChatConversation) ports.ChatConversation {
		if i == 2 && duringStart != nil {
			// The fake driver has created the provider but has yet to
			// return it to Chat for the durable generation claim.
			unpublished = c
			duringStart()
		} else if i >= 2 {
			launched = append(launched, c)
		}
		return c
	})
	close(st.proceed)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	g, err := st.CreateTaskGroup(ctx, "mer", "Queued", "queued")
	check(err)
	ref := domain.TaskGroupRef{ID: g.ID, Revision: g.Revision}
	now := time.Now()
	peer, err := st.CreateSession(ctx, domain.SessionRecord{
		ProjectID: "mer", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI,
		Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: now, UpdatedAt: now,
		InitialTaskGroup: &domain.TaskGroupLaunch{Group: ref},
	})
	check(err)
	conv, err := st.CreateConversation(ctx, "peer", domain.ConversationScopeSession, "mer", peer.ID, now)
	check(err)
	limit := int64(1)
	check(st.SetTaskGroupLimit(ctx, "mer", ref, &limit))
	ref.Revision++
	check(st.EnsureWorkQueue(ctx, "mer", "one", now))
	_, err = st.CreateWorkQueueItem(ctx, domain.WorkQueueItem{
		ID: "queued", CreationHash: "hash", ProjectID: "mer", LaneID: "one", Prompt: "Start", TaskGroupChange: &ref,
		Settings: domain.WorkQueueSettings{WorkflowRef: workflowRef, Mode: mode, Lead: domain.RoleOverride{
			Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "fixture", Permissions: domain.PermissionModeAuto},
		}}, CreatedAt: now,
	})
	check(err)
	queue, _, err := st.GetWorkQueue(ctx, "mer")
	check(err)
	_, err = st.SetWorkQueueRunning(ctx, "mer", queue.Revision, true, "ready", now)
	check(err)
	if _, ok, err := st.ClaimWorkQueueItem(ctx, "mer", "attempt", "dispatch", now); !ok || err != nil {
		t.Fatal(ok, err)
	}
	ws := &breachWorkspace{fakeWorkspace: &fakeWorkspace{path: t.TempDir()}, breach: func() {
		amount := 1.0
		check(st.RecordConversationUsageSample(ctx, domain.ConversationUsageSample{
			ID: "late", ConversationID: conv.ID, Owner: domain.SessionConversationOwner(peer.ID),
			Harness: domain.HarnessCodex, ControllerGeneration: "gen", SampledAt: now, CostReported: true,
			Usage: domain.ConversationUsage{Cost: &amount, Currency: "USD"},
		}))
	}}
	switch stage {
	case "admission":
		m.chat = &breachChatLauncher{integrationChatLauncher{chat}, ws.breach}
		ws.breach = func() {}
	case "driver start":
		duringStart = ws.breach
		ws.breach = func() {}
	}
	_, _, err = st.ReserveCoordinationWork(ctx, domain.CoordinationWork{
		ID: domain.WorkQueueLeadRequestID("queued"), RequestHash: "same", CallerSessionID: ids[0], Operation: "spawn",
		PayloadJSON: `{"spawn":{"deferInitialPrompt":true,"prompt":"Start"}}`, CreatedAt: now, WakeState: "unavailable",
	})
	check(err)
	m.workspace = ws
	cfg := ports.SpawnConfig{ProjectID: "mer", Kind: domain.KindWorker, Harness: domain.HarnessCodex, RequestedMode: mode,
		ClientRequestID: "work:queue-lead-queued", ClientRequestHash: "same", TaskGroup: &domain.TaskGroupLaunch{Group: ref, SavedAssignment: true}}
	{
		m.agents = singleAgent{agent: trackedQueueAgent{}}
		item, _, err := st.GetWorkQueueItem(ctx, "queued")
		check(err)
		cfg.WorkflowRef = item.Settings.WorkflowRef
		cfg.WorkflowLaunch = domain.WorkflowLaunch{Item: item.ID, RequestID: domain.WorkQueueLeadRequestID(item.ID), Snapshot: item.Settings.WorkflowSnapshot, Brief: "Start"}
	}
	_, _, _, err = m.Spawn(ctx, cfg)
	if !errors.Is(err, domain.ErrTaskCostLimitReached) {
		t.Fatalf("spawn: %v", err)
	}
	lead, found, err := st.GetSessionByClientRequestID(ctx, cfg.ClientRequestID)
	check(err)
	if stage == "driver start" {
		if unpublished == nil || chat.HasLiveChatController(lead.ID) {
			t.Fatal("expected the first provider to fail its controller claim")
		}
		select {
		case _, open := <-unpublished.Events():
			if open {
				t.Fatal("unpublished provider still open")
			}
		default:
			t.Fatal("unpublished provider was not closed")
		}
		unpublished.mu.Lock()
		sent := len(unpublished.sent)
		unpublished.mu.Unlock()
		if sent != 0 {
			t.Fatal("unpublished provider received input")
		}
	}
	rt := m.runtime.(*fakeRuntime)
	if !found || !lead.ClientRequestCommitted || lead.Metadata.WorkspacePath != ws.path || lead.Activity.State != domain.ActivityExited || ws.destroyed != 0 || rt.created+len(launched) != 0 {
		t.Fatalf("unresumable lead %s committed=%v path=%q activity=%s destroyed=%d launches=%d", lead.ID, lead.ClientRequestCommitted, lead.Metadata.WorkspacePath, lead.Activity.State, ws.destroyed, rt.created)
	}
	item, ok, err := st.GetWorkQueueItem(ctx, "queued")
	if err != nil || !ok || item.Phase != "paused" || item.Attempt != "attempt" || item.RuntimeFailures != 0 {
		t.Fatal("lost queue reservation", item.Phase, item.Attempt, item.RuntimeFailures, err)
	}
	for _, id := range []domain.SessionID{lead.ID, peer.ID} {
		results, err := m.StopAgents(ctx, StopAgentsSelection{Scope: "task", SessionID: id})
		check(err)
		for _, result := range results {
			check(result.Err)
		}
		b, err := st.ShutdownBudget(ctx, id)
		check(err)
		check(st.ConfirmTaskCostStop(ctx, b))
	}
	refresh := func() {
		costs, err := st.TaskGroupCosts(ctx, "mer", g.ID)
		check(err)
		ref.Revision = costs[0].Revision
	}
	refresh()
	check(st.SetTaskGroupLimit(ctx, "mer", ref, nil))
	if _, err := m.ResumeAgentWithMode(ctx, lead.ID); !errors.Is(err, domain.ErrTaskAgentReadOnly) || rt.created+len(launched) != 0 {
		t.Fatal("expected resume admission to remain closed", err)
	}
	refresh()
	check(st.ResumeTaskGroup(ctx, "mer", ref))
	if rt.created+len(launched) != 0 {
		t.Fatal("spontaneous launch")
	}
	_, err = m.ResumeAgentWithMode(ctx, lead.ID)
	check(err)
	same, _, _, err := m.Spawn(ctx, cfg)
	check(err)
	if same.ID != lead.ID || rt.created+len(launched) != 1 || ws.createCount != 1 {
		t.Fatal("duplicate lead or workspace", same.ID, rt.created, ws.createCount)
	}
	work, ok, err := st.GetCoordinationWork(ctx, domain.WorkQueueLeadRequestID("queued"))
	if err != nil || !ok || work.Phase != "finished" || work.Outcome != "interrupted" || work.TargetSessionID != lead.ID {
		t.Fatal("deferred input was not cancelled", work.Phase, work.Outcome, err)
	}
	{
		owner, err := st.WorkflowOwner(ctx, lead.ID)
		check(err)
		if owner.WorkflowRef != domain.ImplementationWorkflow || owner.Assign || owner.Item != item.ID || owner.Brief != "Start" {
			t.Fatal("resumed lead is not monitoring-only")
		}
	}
	if mode == domain.SessionModeChat {
		if len(launched) != 1 || !chat.HasLiveChatController(lead.ID) {
			t.Fatal("expected one live Chat controller")
		}
		launched[0].mu.Lock()
		n := len(launched[0].sent)
		launched[0].mu.Unlock()
		if n != 0 {
			t.Fatal("interrupted input replayed")
		}
		if workflowRef != "" {
			turn, err := chat.Send(ctx, lead.ID, ports.ChatUserMessage{Origin: domain.MessageOriginHuman, Text: "finish resumed work"})
			check(err)
			launched[0].events <- ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: turn.ProviderTurnID}
			launched[0].events <- ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: turn.ProviderTurnID, TurnState: domain.TurnStateCompleted}
			conv, err := st.ConversationForSession(ctx, lead.ID)
			check(err)
			require.Eventually(t, func() bool {
				settled, err := st.LatestVisibleUserTurnSettled(ctx, conv.ID, lead.ID)
				return err == nil && settled
			}, 3*time.Second, time.Millisecond)
		}
	}
	return st.Store, same
}

func TestAndroidResumeRequiresOpenRevision(t *testing.T) {
	m, st, chat, ids, _ := archiveChatFixture(t)
	close(st.proceed)
	id := ids[0]
	before, err := m.taskState(t.Context(), id)
	require.NoError(t, err)
	completed, err := completeChatTask(t.Context(), m, id)
	require.NoError(t, err)
	require.NotEqual(t, before.Revision, completed.Revision)
	_, err = m.ResumeOpenTaskWithMode(t.Context(), id, before.Revision)
	require.ErrorIs(t, err, domain.ErrTaskChanged)
	current, err := m.taskState(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, domain.TaskCompleted, current.Lifecycle)
	_, err = m.ResumeOpenTaskWithMode(t.Context(), id, current.Revision)
	require.ErrorIs(t, err, domain.ErrTaskChanged)
	require.False(t, chat.HasLiveChatController(id))
	require.NoError(t, m.ReopenTaskForResume(t.Context(), id))
	open, err := m.taskState(t.Context(), id)
	require.NoError(t, err)
	_, err = m.ResumeOpenTaskWithMode(t.Context(), id, before.Revision)
	require.ErrorIs(t, err, domain.ErrTaskChanged)
	require.False(t, chat.HasLiveChatController(id))
	_, err = m.ResumeOpenTaskWithMode(t.Context(), id, open.Revision)
	require.NoError(t, err)
	require.True(t, chat.HasLiveChatController(id))
}

func TestAndroidGuardedChatRestart(t *testing.T) {
	for index, role := range []string{"lead", "member"} {
		t.Run(role, func(t *testing.T) {
			m, st, chat, ids, _ := archiveChatFixture(t)
			close(st.proceed)
			id := ids[index]
			rec, err := m.getRecord(t.Context(), id)
			require.NoError(t, err)
			revision := AgentRevision(rec)
			require.NotEmpty(t, revision)
			ctx := WithAgentRevision(t.Context(), revision)
			stop := StopAgentsSelection{Scope: "agent", SessionID: id}
			results, err := m.StopAgents(ctx, stop)
			require.NoError(t, err)
			require.Len(t, results, 1)
			require.NoError(t, results[0].Err)
			require.False(t, chat.HasLiveChatController(id))
			require.True(t, chat.HasLiveChatController(ids[1-index]))
			exited, err := m.getRecord(ctx, id)
			require.NoError(t, err)
			require.Equal(t, revision, AgentRevision(exited))
			if index == 0 {
				task, readErr := m.taskState(ctx, id)
				require.NoError(t, readErr)
				_, err = m.ResumeOpenTaskWithMode(ctx, id, task.Revision)
			} else {
				_, err = m.ResumeTaskWithMode(ctx, id)
			}
			require.NoError(t, err)
			require.True(t, chat.HasLiveChatController(id))
			_, err = m.StopAgents(ctx, stop)
			require.ErrorIs(t, err, domain.ErrTaskChanged)
			require.True(t, chat.HasLiveChatController(id))
		})
	}
}

func TestRetireLiveChatOrchestrator(t *testing.T) {
	m, st, chat, _, _ := archiveChatFixture(t, func(i int, c *archiveChatConversation) ports.ChatConversation {
		if i > 2 {
			c.providerID = "new-provider"
			c.sent = append(c.sent, ports.ChatUserMessage{})
		}
		return c
	})
	ctx := t.Context()
	spawn := func(prompt string) domain.SessionID {
		rec, _, _, err := m.Spawn(ctx, ports.SpawnConfig{ProjectID: "mer", Kind: domain.KindOrchestrator,
			Harness: domain.HarnessCodex, RequestedMode: domain.SessionModeChat, Prompt: prompt})
		require.NoError(t, err)
		return rec.ID
	}
	old := spawn("old instructions")
	before, err := chat.Snapshot(ctx, old)
	require.NoError(t, err)
	require.NotEmpty(t, before.Messages)
	rec, err := m.getRecord(ctx, old)
	require.NoError(t, err)
	// Back has found the old owner. Complete a reset before its page read
	// so the same SQLite conversation ID now points at the new branch.
	var next domain.SessionID
	overlap := chatsvc.New(chatsvc.Options{Store: st.Store, Sessions: st.Store,
		PageReader: chatsvc.SnapshotPageReaderFunc(func(ctx context.Context, id string, before, after, limit int64) (chatsvc.ConversationRows, error) {
			require.NoError(t, m.RetireForReplacement(WithAgentRevision(ctx, AgentRevision(rec)), old))
			require.False(t, chat.HasLiveChatController(old))
			next = spawn("new instructions")
			rows, err := st.LoadConversationSnapshotRange(ctx, id, before, after, limit)
			require.NoError(t, err)
			require.Equal(t, next, rows.Conversation.SessionID)
			rows.Conversation.Settings.Model = "replacement-model"
			return rows, nil
		})})
	back, err := overlap.SnapshotPage(ctx, old, 0, 0, 12)
	require.NoError(t, err)
	require.Equal(t, old, back.Conversation.SessionID)
	require.Equal(t, before.Conversation.ActiveBranchID, back.Conversation.ActiveBranchID)
	require.NotEqual(t, "replacement-model", back.Conversation.Settings.Model)
	require.Equal(t, ports.ChatControllerStopped, back.Controller)
	require.Len(t, back.Messages, 1)
	require.Equal(t, "old instructions", back.Messages[0].Text)
	fresh, err := chat.SnapshotPage(ctx, next, 0, 0, 12)
	require.NoError(t, err)
	require.Equal(t, before.Conversation.ID, fresh.Conversation.ID)
	require.Len(t, fresh.Messages, 1)
	require.Equal(t, "new instructions", fresh.Messages[0].Text)
	previous, err := chat.SnapshotPage(ctx, old, 0, 0, 12)
	require.NoError(t, err)
	require.Equal(t, before.Conversation.ID, previous.Conversation.ID)
	require.Equal(t, before.Conversation.ActiveBranchID, previous.Conversation.ActiveBranchID)
	require.Equal(t, ports.ChatControllerStopped, previous.Controller)
	require.Len(t, previous.Messages, 1)
	require.Equal(t, "old instructions", previous.Messages[0].Text)
	require.True(t, chat.HasLiveChatController(next))
	_, err = chat.StartChatTurn(ctx, old, "must stay read-only")
	require.Error(t, err)
	require.False(t, chat.HasLiveChatController(old))
}

type unconfirmedRetirementProvider struct{ *archiveChatConversation }

func (c *unconfirmedRetirementProvider) Terminate() error {
	return errors.Join(c.Close(), ports.ErrChatRecoveryInconclusive)
}

func TestRetireLiveChatRequiresProviderShutdown(t *testing.T) {
	m, _, chat, _, _ := archiveChatFixture(t, func(_ int, c *archiveChatConversation) ports.ChatConversation {
		return &unconfirmedRetirementProvider{c}
	})
	ctx := t.Context()
	rec, _, _, err := m.Spawn(ctx, ports.SpawnConfig{ProjectID: "mer", Kind: domain.KindOrchestrator, Harness: domain.HarnessCodex, RequestedMode: domain.SessionModeChat, Prompt: "ongoing"})
	require.NoError(t, err)
	require.True(t, chat.HasLiveChatController(rec.ID))
	err = m.RetireForReplacement(WithAgentRevision(ctx, AgentRevision(rec)), rec.ID)
	require.ErrorIs(t, err, ports.ErrChatRecoveryInconclusive)
	current, err := m.getRecord(ctx, rec.ID)
	require.NoError(t, err)
	require.False(t, current.IsTerminated)
	require.Zero(t, m.workspace.(*fakeWorkspace).destroyed)
}
