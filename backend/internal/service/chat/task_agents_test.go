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
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
)

func TestTaskAgentLockDeniesDirectControllerDispatchAndPreservesReadableHistory(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	parent, err := st.CreateSession(ctx, domain.SessionRecord{ProjectID: testProject, Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, CreatedAt: time.Now(), UpdatedAt: time.Now(), Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := st.CreateSession(ctx, domain.SessionRecord{ProjectID: testProject, Kind: domain.KindTaskAgent, TaskParentID: parent.ID, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, CreatedAt: time.Now(), UpdatedAt: time.Now(), Metadata: domain.SessionMetadata{WorkspacePath: parent.Metadata.WorkspacePath}})
	if err != nil {
		t.Fatal(err)
	}
	conv := newFakeConversation()
	var ids atomic.Int32
	svc := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Reader: fullSnapshotReader(st), Drivers: fakeRegistry{driver: fakeDriver{conv: conv}}, Log: slog.New(slog.DiscardHandler), NewID: func() string { return fmt.Sprintf("task-agent-%d", ids.Add(1)) }})
	ctrl, err := svc.Start(ctx, chatsvc.StartConfig{SessionID: child.ID, ProjectID: testProject, Kind: domain.KindTaskAgent, Harness: domain.HarnessCodex, WorkspacePath: parent.Metadata.WorkspacePath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Stop(context.Background(), child.ID) })
	// Queue one undispatched turn, then publish the lock as a detached daemon would.
	if _, err := svc.Send(ctx, child.ID, ports.ChatUserMessage{Text: "first turn", Origin: domain.MessageOriginHuman}); err != nil {
		t.Fatal(err)
	}
	turn, err := ctrl.Send(ctx, ports.ChatUserMessage{Text: "queued before locking", Origin: domain.MessageOriginHuman})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetTaskAgentState(ctx, child.ID, true, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := svc.SwitchProvider(ctx, child.ID, domain.ProviderSwitchRequest{TargetHarness: domain.HarnessDeepSeek, TransferMode: "full", Model: `["local","fixture"]`, IdempotencyKey: "locked-transfer"}); !errors.Is(err, domain.ErrTaskAgentReadOnly) {
		t.Fatalf("full transfer bypassed task-agent lock: %v", err)
	}
	if _, err := svc.Send(ctx, child.ID, ports.ChatUserMessage{Text: "forbidden send"}); !errors.Is(err, domain.ErrTaskAgentReadOnly) {
		t.Fatalf("service send: %v", err)
	}
	if _, err := ctrl.Send(ctx, ports.ChatUserMessage{Text: "direct controller bypass"}); !errors.Is(err, domain.ErrTaskAgentReadOnly) {
		t.Fatalf("controller bypass: %v", err)
	}
	if err := svc.Stop(ctx, child.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.CancelTaskAgentWork(ctx, child.ID); err != nil {
		t.Fatal(err)
	}
	snapshot, err := svc.Snapshot(ctx, child.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, saved := range snapshot.Turns {
		if saved.ID == turn.ID {
			found = true
			if saved.State == domain.TurnStateQueued || saved.State == domain.TurnStateRunning {
				t.Fatalf("locked queue remains executable: %+v", saved)
			}
		}
	}
	if !found {
		t.Fatal("history disappeared on lock")
	}
	if _, err := svc.Start(ctx, chatsvc.StartConfig{SessionID: child.ID, ProjectID: testProject, Kind: domain.KindTaskAgent, Harness: domain.HarnessCodex, WorkspacePath: parent.Metadata.WorkspacePath}); !errors.Is(err, domain.ErrTaskAgentReadOnly) {
		t.Fatalf("direct start bypassed lock: %v", err)
	}
	if err := st.SetTaskAgentState(ctx, child.ID, false, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	conv.mu.Lock()
	calls := conv.sendCalls
	conv.mu.Unlock()
	if calls != 1 {
		t.Fatalf("unlock or lock dispatched %d turns", calls)
	}
}
