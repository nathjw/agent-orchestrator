package acp

import (
	"context"
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestStartupIntegrationIdleRequiresNoPreparedOrActiveTurn(t *testing.T) {
	driver := New(Config{Launch: func(context.Context, LaunchConfig) (Launch, error) { return Launch{Command: "fake"}, nil }}, nil)
	driver.useTestProcess(fakeSpawn(&fakeAgent{}))
	opened, err := driver.Start(t.Context(), ports.ChatStartConfig{WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	c := opened.(*conversation)
	if err := c.CheckStartupIntegrationIdle(t.Context()); err != nil {
		t.Fatal(err)
	}
	ref, err := c.SendTurn(t.Context(), ports.ChatUserMessage{Text: "not sent"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.CheckStartupIntegrationIdle(t.Context()); !errors.Is(err, ports.ErrChatHistoryUnsettled) {
		t.Fatalf("prepared turn treated as idle: %v", err)
	}
	c.DiscardDeferredTurn(ref.ProviderTurnID)
	c.mu.Lock()
	c.activeTurn = "active"
	c.mu.Unlock()
	if err := c.CheckStartupIntegrationIdle(t.Context()); !errors.Is(err, ports.ErrChatHistoryUnsettled) {
		t.Fatalf("active turn treated as idle: %v", err)
	}
	c.mu.Lock()
	c.activeTurn = ""
	c.mu.Unlock()
	if err := c.CheckStartupIntegrationIdle(t.Context()); err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	if err := c.CheckStartupIntegrationIdle(t.Context()); err == nil {
		t.Fatal("closed transport treated as idle")
	}
}
