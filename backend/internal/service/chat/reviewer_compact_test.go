package chat_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

func TestCompactReviewerIsolatesOwnerAndPreservesBusyGuard(t *testing.T) {
	st := openStore(t)
	owner := domain.ReviewConversationOwner("compact-review")
	now := time.Now().UTC()
	if err := st.UpsertReview(t.Context(), domain.Review{ID: owner.ID, SessionID: testSession, ProjectID: testProject,
		Harness: domain.ReviewerCodex, InterfaceMode: domain.ReviewerInterfaceChat, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	worker, reviewer := newCompactingConversation(), newCompactingConversation()
	reviewer.onSend = func(turn string) {
		reviewer.emit(ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: turn})
	}
	var ids atomic.Uint64
	svc := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Reader: fullSnapshotReader(st),
		NewID: func() string { return fmt.Sprintf("compact-%d", ids.Add(1)) },
		Drivers: fakeRegistry{driver: fakeDriver{start: func(cfg ports.ChatStartConfig) (ports.ChatConversation, error) {
			if cfg.SessionID == testSession {
				return worker, nil
			}
			return reviewer, nil
		}}}})
	t.Cleanup(func() { svc.StopAll(context.Background()) })
	for _, o := range []domain.ConversationOwner{domain.SessionConversationOwner(testSession), owner} {
		if _, err := svc.Start(t.Context(), chatsvc.StartConfig{Owner: o, SessionID: testSession, ProjectID: testProject,
			Harness: domain.HarnessCodex, WorkspacePath: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
	}
	conversation, err := st.ConversationForReview(t.Context(), owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	turn, err := svc.SendForOwner(t.Context(), owner, ports.ChatUserMessage{Text: "review"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CompactForOwner(t.Context(), owner); !errors.Is(err, chatsvc.ErrCompactionWhileBusy) {
		t.Fatalf("busy compact: %v", err)
	}
	if reviewer.compactCalls() != 0 {
		t.Fatal("busy reviewer reached compactor")
	}
	reviewer.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: turn.ProviderTurnID, TurnState: domain.TurnStateCompleted})
	awaitStoreSnapshot(t, st, conversation.ID, func(snapshot store.ConversationSnapshot) bool {
		return len(snapshot.Turns) == 1 && snapshot.Turns[0].State == domain.TurnStateCompleted
	})
	result, err := svc.CompactForOwner(t.Context(), owner)
	if err != nil || result.TokensBefore != 15650 {
		t.Fatalf("compact: %+v, %v", result, err)
	}
	if reviewer.compactCalls() != 1 || worker.compactCalls() != 0 {
		t.Fatalf("compact calls: reviewer=%d worker=%d", reviewer.compactCalls(), worker.compactCalls())
	}
	if _, err := svc.CompactForOwner(t.Context(), owner); !errors.Is(err, chatsvc.ErrCompactionWhileBusy) {
		t.Fatalf("duplicate compaction: %v", err)
	}
	reviewer.emit(ports.ChatEvent{Kind: ports.ChatEventCompacted, ProviderTurnID: "compact-turn", ProviderItemID: "compact-item"})
	awaitStoreSnapshot(t, st, conversation.ID, func(snapshot store.ConversationSnapshot) bool {
		return snapshot.Conversation.CompactedAt != nil
	})
	main, err := svc.Snapshot(t.Context(), testSession)
	if err != nil || main.Conversation.CompactedAt != nil {
		t.Fatalf("worker was affected: %+v, %v", main.Conversation.CompactedAt, err)
	}
	if _, err := svc.CompactForOwner(t.Context(), domain.ReviewConversationOwner("missing")); !errors.Is(err, chatsvc.ErrNoController) {
		t.Fatalf("missing reviewer: %v", err)
	}
	caps := productionCaps()
	reviewer.setCapabilities(caps)
	if _, err := svc.CompactForOwner(t.Context(), owner); !errors.Is(err, chatsvc.ErrCompactionUnsupported) {
		t.Fatalf("unsupported compaction: %v", err)
	}
}
