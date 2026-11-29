package sessionmanager

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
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

func (s *pausedArchiveFacts) ListPRFactsForSession(context.Context, domain.SessionID) ([]domain.PRFacts, error) {
	s.once.Do(func() { close(s.entered) })
	<-s.proceed
	return []domain.PRFacts{{Merged: s.merged}}, nil
}

type archiveChatConversation struct {
	*integrationChatConversation
	inventory      func(context.Context) (bool, error)
	inventoryCalls atomic.Int32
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
	chat := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, NewID: uuid.NewString, Log: slog.New(slog.DiscardHandler), Reader: chatsvc.SnapshotReaderFunc(func(ctx context.Context, id string) (chatsvc.ConversationRows, error) {
		rows, err := st.LoadConversationSnapshot(ctx, id)
		return chatsvc.ConversationRows{Conversation: rows.Conversation, Turns: rows.Turns, Messages: rows.Messages, Activities: rows.Activities}, err
	}), Drivers: integrationChatRegistry{domain.HarnessCodex: integrationChatDriver{harness: domain.HarnessCodex, start: func() ports.ChatConversation {
		provider := &archiveChatConversation{integrationChatConversation: newIntegrationChatConversation("archive-provider")}
		providers = append(providers, provider)
		if len(configure) != 0 {
			return configure[0](len(providers)-1, provider)
		}
		return provider
	}}}})
	t.Cleanup(func() { chat.StopAll(context.Background()) })
	store := &pausedArchiveFacts{Store: st, entered: make(chan struct{}), proceed: make(chan struct{}), merged: true}
	m := New(Deps{Store: store, Chat: integrationChatLauncher{chat}, Lifecycle: lifecycle.New(st, nil), Runtime: &fakeRuntime{}, Agents: fakeAgents{}, Workspace: &fakeWorkspace{path: t.TempDir()}, Messenger: &fakeMessenger{}, DataDir: t.TempDir(), LookPath: func(string) (string, error) { return "/bin/true", nil }, Logger: slog.New(slog.DiscardHandler)})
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

func TestArchiveCompletedFencesRealChatIntakeThroughPRLookup(t *testing.T) {
	for _, merged := range []bool{true, false} {
		t.Run(map[bool]string{true: "archive", false: "reversible refusal"}[merged], func(t *testing.T) {
			m, st, chat, ids, providers := archiveChatFixture(t)
			st.merged = merged
			st.staleChildMode = true
			finished := make(chan error, 1)
			go func() { _, err := m.RequestArchiveCompleted(context.Background(), ids[0], "mer"); finished <- err }()
			select {
			case <-st.entered:
			case err := <-finished:
				t.Fatalf("archive never reached PR lookup: %v", err)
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
				if !errors.Is(err, ErrTaskNotSafelyCompleted) {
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
			if _, err := m.RequestArchiveCompleted(t.Context(), ids[0], "mer"); !errors.Is(err, ErrTaskNotSafelyCompleted) {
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
			if _, err := m.RequestArchiveCompleted(t.Context(), ids[0], "mer"); !errors.Is(err, ErrTaskNotSafelyCompleted) {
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
			if _, err := m.RequestArchiveCompleted(t.Context(), ids[0], "mer"); err != nil {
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
			if err != nil || !found || !history.TaskAgentArchived || history.IsTerminated || history.Activity.State != domain.ActivityExited {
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
				_, err := m.RequestArchiveCompleted(t.Context(), ids[0], "mer")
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
						if index == 0 && !rec.IsTerminated || index == 1 && !rec.TaskAgentArchived {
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
