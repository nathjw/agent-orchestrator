package store_test

import (
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestPromptGuidancePersistenceAndReset(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	if err := s.SetSessionRetentionDays(ctx, 17, time.Now()); err != nil {
		t.Fatal(err)
	}
	guidance := domain.PromptGuidance{Review: "Check cancellation\nand error handling.", Planning: "Include rollout."}
	if err := s.SetPromptGuidance(ctx, guidance, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetAppSettings(ctx)
	if err != nil || got.PromptGuidance != guidance || got.SessionRetentionDays != 17 {
		t.Fatalf("read: %+v %v", got, err)
	}
	if err := s.SetPromptGuidance(ctx, domain.PromptGuidance{Review: strings.Repeat("x", domain.MaxPromptGuidanceBytes+1)}, time.Now()); err == nil {
		t.Fatal("invalid write accepted")
	}
	got, err = s.GetAppSettings(ctx)
	if err != nil || got.PromptGuidance != guidance {
		t.Fatal("invalid write lost saved advice")
	}
	if err := s.SetPromptGuidance(ctx, domain.PromptGuidance{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetAppSettings(ctx)
	if err != nil || got.PromptGuidance != (domain.PromptGuidance{}) || got.SessionRetentionDays != 17 {
		t.Fatalf("reset: %+v %v", got, err)
	}
}
