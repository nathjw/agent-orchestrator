package chat_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

func TestStopReviewerWithoutControllerConfirmsPersistentHostShutdown(t *testing.T) {
	hostErr := errors.New("review host shutdown failed")
	var stopped []domain.SessionID
	svc := chatsvc.New(chatsvc.Options{
		StopProviderHost: func(_ context.Context, id domain.SessionID) error {
			stopped = append(stopped, id)
			return hostErr
		},
	})
	owner := domain.ReviewConversationOwner("saved-review")
	if err := chatsvc.New(chatsvc.Options{}).StopForOwner(t.Context(), owner); !errors.Is(err, ports.ErrChatRecoveryInconclusive) {
		t.Fatalf("accepted missing stop evidence: %v", err)
	}
	if err := svc.StopForOwner(t.Context(), owner); !errors.Is(err, hostErr) {
		t.Fatalf("unconfirmed host shutdown = %v, want %v", err, hostErr)
	}
	hostErr = nil
	if err := svc.StopForOwner(t.Context(), owner); err != nil {
		t.Fatalf("retry host shutdown: %v", err)
	}
	if len(stopped) != 2 || stopped[0] != "review-saved-review" || stopped[1] != stopped[0] {
		t.Fatalf("stopped owners = %v, want only the review's provider host", stopped)
	}
}

func TestRetireIdleReviewerPreservesRunningAndQueuedTurns(t *testing.T) {
	st := openStore(t)
	now := time.Now().UTC()
	owner := domain.ReviewConversationOwner("retire-review")
	if err := st.UpsertReview(t.Context(), domain.Review{ID: owner.ID, SessionID: testSession,
		ProjectID: testProject, Harness: domain.ReviewerCodex, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	provider := &hibernationConversation{fakeConversation: newFakeConversation()}
	started := make(chan string, 2)
	provider.onSend = func(turn string) {
		provider.emit(ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: turn})
		started <- turn
	}
	var ids atomic.Uint64
	svc := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Reader: fullSnapshotReader(st),
		NewID:   func() string { return fmt.Sprintf("retire-%d", ids.Add(1)) },
		Drivers: fakeRegistry{driver: fakeDriver{conv: provider}}})
	t.Cleanup(func() { _ = svc.StopForOwner(context.Background(), owner) })
	if _, err := svc.Start(t.Context(), chatsvc.StartConfig{Owner: owner, SessionID: testSession,
		ProjectID: testProject, Harness: domain.HarnessCodex, WorkspacePath: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"running", "queued"} {
		if _, err := svc.SendForOwner(t.Context(), owner, ports.ChatUserMessage{Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	if stopped, err := svc.RetireIdleReviewChat(t.Context(), owner.ID); !errors.Is(err, ports.ErrChatRecoveryInconclusive) || stopped {
		t.Fatalf("retired accepted work: stopped=%v err=%v", stopped, err)
	}
	var hostStops int
	cold := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, StopProviderHost: func(_ context.Context, id domain.SessionID) error {
		if id != "review-"+domain.SessionID(owner.ID) {
			t.Fatalf("wrong host: %s", id)
		}
		hostStops++
		return nil
	}})
	if stopped, err := cold.RetireIdleReviewChat(t.Context(), owner.ID); err != nil || stopped || hostStops != 0 {
		t.Fatalf("cold recovery retired unfinished Chat: stopped=%v err=%v", stopped, err)
	}
	conversation, err := st.ConversationForReview(t.Context(), owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		turnID := fmt.Sprintf("provider-turn-%d", i)
		select {
		case got := <-started:
			if got != turnID {
				t.Fatalf("started %q, want %q", got, turnID)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("provider did not start queued turn %s", turnID)
		}
		provider.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted,
			ProviderTurnID: turnID, TurnState: domain.TurnStateCompleted})
		awaitStoreSnapshot(t, st, conversation.ID, func(snapshot store.ConversationSnapshot) bool {
			return len(snapshot.Turns) == 2 && snapshot.Turns[i-1].State == domain.TurnStateCompleted
		})
		if i == 1 {
			if stopped, err := svc.RetireIdleReviewChat(t.Context(), owner.ID); !errors.Is(err, ports.ErrChatRecoveryInconclusive) || stopped {
				t.Fatalf("retired queued follow-up: stopped=%v err=%v", stopped, err)
			}
		}
	}
	if stopped, err := cold.RetireIdleReviewChat(t.Context(), owner.ID); stopped || !errors.Is(err, ports.ErrChatRecoveryInconclusive) || hostStops != 0 {
		t.Fatalf("cold idle retirement assumed provider quiescence: stopped=%v hostStops=%d err=%v", stopped, hostStops, err)
	}
	// Durable completion precedes dispatch-lock release, so an idle sweep may
	// defer retirement until the controller finishes processing that event.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		stopped, err := svc.RetireIdleReviewChat(t.Context(), owner.ID)
		if err != nil && !errors.Is(err, ports.ErrChatRecoveryInconclusive) {
			t.Fatalf("idle retirement: %v", err)
		}
		if stopped {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("idle reviewer did not retire after controller quiescence")
		}
	}
	if svc.HasLiveControllerForOwner(owner) {
		t.Fatal("retired reviewer retained its controller")
	}
	snapshot, err := svc.SnapshotForReview(t.Context(), owner.ID)
	if err != nil || len(snapshot.Turns) != 2 {
		t.Fatalf("retired history unavailable: %+v, %v", snapshot, err)
	}
}

// Exercise the launcher boundary with real owner-scoped controllers and SQLite.
type reviewerCancelBridge struct {
	reviewcore.ReviewerChatController
	svc *chatsvc.Service
}

func (b reviewerCancelBridge) InterruptReviewChat(ctx context.Context, id string) error {
	return b.svc.InterruptForOwner(ctx, domain.ReviewConversationOwner(id))
}

func (b reviewerCancelBridge) StopReviewChat(ctx context.Context, id string) error {
	return b.svc.StopForOwner(ctx, domain.ReviewConversationOwner(id))
}

func (b reviewerCancelBridge) RetireIdleReviewChat(ctx context.Context, id string) (bool, error) {
	return b.svc.RetireIdleReviewChat(ctx, id)
}

type interruptingReviewConversation struct{ *fakeConversation }

func (c interruptingReviewConversation) Interrupt(_ context.Context, turn string) error {
	c.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: turn, TurnState: domain.TurnStateInterrupted})
	return nil
}

func TestSidebarReviewCancelKeepsChatUsableAndWorkerIsolated(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	now := time.Now().UTC()
	if err := st.UpsertReview(ctx, domain.Review{ID: "review-stop", SessionID: testSession, ProjectID: testProject,
		Harness: domain.ReviewerCodex, InterfaceMode: domain.ReviewerInterfaceChat, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	worker, reviewer := newFakeConversation(), newFakeConversation()
	for _, provider := range []*fakeConversation{worker, reviewer} {
		provider.onSend = func(turn string) {
			provider.emit(ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: turn})
		}
	}
	var closed atomic.Bool
	reviewer.onClose = func() { closed.Store(true) }
	var ids atomic.Uint64
	svc := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Reader: fullSnapshotReader(st), Log: slog.New(slog.DiscardHandler),
		NewID: func() string { return fmt.Sprintf("review-stop-%d", ids.Add(1)) },
		Drivers: fakeRegistry{driver: fakeDriver{start: func(cfg ports.ChatStartConfig) (ports.ChatConversation, error) {
			if cfg.SessionID == testSession {
				return worker, nil
			}
			return interruptingReviewConversation{reviewer}, nil
		}}}})
	t.Cleanup(func() { svc.StopAll(context.Background()) })
	owner := domain.ReviewConversationOwner("review-stop")
	for _, o := range []domain.ConversationOwner{domain.SessionConversationOwner(testSession), owner} {
		if _, err := svc.Start(ctx, chatsvc.StartConfig{Owner: o, SessionID: testSession, ProjectID: testProject,
			Harness: domain.HarnessCodex, WorkspacePath: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.SendForOwner(ctx, o, ports.ChatUserMessage{Text: "running"}); err != nil {
			t.Fatal(err)
		}
	}
	conversation, err := st.ConversationForReview(ctx, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	awaitStoreSnapshot(t, st, conversation.ID, func(s store.ConversationSnapshot) bool {
		return len(s.Turns) == 1 && s.Turns[0].State == domain.TurnStateRunning
	})
	if _, err := svc.SendForOwner(ctx, owner, ports.ChatUserMessage{Text: "queued"}); err != nil {
		t.Fatal(err)
	}
	launcher := reviewcore.NewLauncher(nil, nil, t.TempDir(), reviewcore.WithReviewerChat(reviewerCancelBridge{svc: svc}))
	if err := launcher.Cancel(ctx, "review-chat:review-stop", domain.ReviewerCodex); err != nil {
		t.Fatal(err)
	}
	snapshot := awaitStoreSnapshot(t, st, conversation.ID, func(s store.ConversationSnapshot) bool {
		return len(s.Turns) == 2 && s.Turns[0].State.Terminal() && s.Turns[1].State.Terminal()
	})
	for _, turn := range snapshot.Turns {
		if turn.State != domain.TurnStateInterrupted || turn.ErrorMessage != "" {
			t.Fatalf("cancelled turn = %+v; want interrupted without an error", turn)
		}
	}
	if closed.Load() || !svc.HasLiveControllerForOwner(owner) || len(reviewer.sentTexts()) != 1 {
		t.Fatal("Stop must retain the controller and cancel queued review work")
	}
	workerSnapshot, err := svc.Snapshot(ctx, testSession)
	if err != nil || len(workerSnapshot.Turns) != 1 || workerSnapshot.Turns[0].State != domain.TurnStateRunning {
		t.Fatalf("worker changed during reviewer cancellation: %+v, %v", workerSnapshot, err)
	}
	if _, err := svc.SendForOwner(ctx, owner, ports.ChatUserMessage{Text: "continue"}); err != nil {
		t.Fatalf("Chat unusable after Stop: %v", err)
	}
	if err := launcher.Destroy(ctx, "review-chat:review-stop"); err != nil {
		t.Fatal(err)
	}
	if !closed.Load() || svc.HasLiveControllerForOwner(owner) || !svc.HasLiveChatController(testSession) {
		t.Fatal("Archive teardown must close only the reviewer")
	}
}

func TestFailedReviewerPromptStopsOnlyClaimedGeneration(t *testing.T) {
	ctx := t.Context()
	st := openStore(t)
	now := time.Now().UTC()
	owner := domain.ReviewConversationOwner("failed-prompt")
	if err := st.UpsertReview(ctx, domain.Review{ID: owner.ID, SessionID: testSession, ProjectID: testProject,
		Harness: domain.ReviewerCodex, InterfaceMode: domain.ReviewerInterfaceChat, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	provider := &terminatingConversation{fakeConversation: newFakeConversation()}
	var ids atomic.Uint64
	svc := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Reader: fullSnapshotReader(st), Log: slog.New(slog.DiscardHandler),
		NewID:   func() string { return fmt.Sprintf("failed-prompt-%d", ids.Add(1)) },
		Drivers: fakeRegistry{driver: fakeDriver{conv: provider}}})
	t.Cleanup(func() { svc.StopAll(context.Background()) })
	started, err := svc.StartChat(ctx, chatsvc.StartConfig{Owner: owner, SessionID: testSession, ProjectID: testProject, Harness: domain.HarnessCodex, WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.StopReviewGeneration(ctx, owner.ID, "old-generation"); !errors.Is(err, ports.ErrChatRecoveryInconclusive) || provider.terminated.Load() {
		t.Fatalf("stale cleanup touched replacement: %v", err)
	}
	if err := svc.StopReviewGeneration(ctx, owner.ID, started.ControllerGeneration); err != nil || !provider.terminated.Load() {
		t.Fatalf("stop claimed generation: %v", err)
	}
}
