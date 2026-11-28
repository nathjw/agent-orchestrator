package chat_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
)

func TestWaitForWakeReturnsOnceTheHibernatedProviderStarted(t *testing.T) {
	h, old := hibernationHarnessWith(t, domain.TurnStateCompleted, func(opts *chatsvc.Options) {
		opts.HibernationEnabled = func() bool { return true }
		driver := opts.Drivers.(fakeRegistry).driver.(fakeDriver)
		driver.resume = func(ports.ChatResumeConfig) (ports.ChatConversation, error) { return newFakeConversation(), nil }
		opts.Drivers = fakeRegistry{driver: driver}
	})
	ctx := context.Background()
	h.advance(chatsvc.IdleBeforeHibernate)
	started := make(chan struct{})
	proceed := make(chan struct{})
	h.svc.SetWakeCallback(func(ctx context.Context, id domain.SessionID) error {
		close(started)
		<-proceed
		rec, found, err := h.st.GetSession(ctx, id)
		if err != nil || !found || rec.HibernatedAt == nil {
			return fmt.Errorf("read hibernated session: found=%v err=%w", found, err)
		}
		if cleared, err := h.st.SetSessionHibernated(ctx, id, rec.Revision, nil); err != nil || !cleared {
			return fmt.Errorf("clear hibernation: %v %w", cleared, err)
		}
		_, err = h.svc.Start(ctx, chatsvc.StartConfig{
			SessionID: id, ProjectID: testProject, Harness: domain.HarnessCodex,
			WorkspacePath: t.TempDir(), ProviderConversationID: old.ProviderConversationID(),
		})
		return err
	})

	if stopped, err := h.svc.HibernateChat(ctx, testSession); err != nil || !stopped {
		t.Fatalf("hibernate = %v, %v", stopped, err)
	}
	go func() { _ = h.svc.SetChatView(ctx, testSession, "wake-test", true) }()
	<-started
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := h.svc.WaitForWake(short, testSession); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("wait while the provider is starting = %v, want deadline exceeded", err)
	}
	close(proceed)
	waitCtx, cancelWait := context.WithTimeout(ctx, 5*time.Second)
	defer cancelWait()
	if err := h.svc.WaitForWake(waitCtx, testSession); err != nil {
		t.Fatalf("wait after the provider started = %v", err)
	}
	if !h.svc.HasLiveChatController(testSession) {
		t.Fatal("no live controller after the wait")
	}
}
