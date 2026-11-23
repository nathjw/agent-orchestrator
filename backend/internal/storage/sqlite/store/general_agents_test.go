package store_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestGeneralAgentsPersistAndPreserveOtherDefaults(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	before, err := s.GetAppSettings(ctx)
	if err != nil || len(before.GeneralAgents) != 0 {
		t.Fatalf("initial: %+v %v", before, err)
	}
	agents := []domain.AgentPreset{{Name: "Claude", Harness: domain.HarnessClaudeCode, AgentConfig: domain.AgentConfig{Model: "sonnet", Effort: "high", Permissions: domain.PermissionModeBypassPermissions}}}
	if err := s.SetGeneralAgents(ctx, agents, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetAppSettings(ctx)
	if err != nil || !reflect.DeepEqual(got.GeneralAgents, agents) {
		t.Fatalf("read: %+v %v", got, err)
	}
	if got.DefaultSessionMode != before.DefaultSessionMode || got.VersionRefresh != before.VersionRefresh || !reflect.DeepEqual(got.HarnessDefaults, before.HarnessDefaults) {
		t.Fatal("changed unrelated settings")
	}
	bad := []domain.AgentPreset{agents[0], agents[0]}
	if err := s.SetGeneralAgents(ctx, bad, time.Now()); err == nil {
		t.Fatal("invalid update accepted")
	}
	got, _ = s.GetAppSettings(ctx)
	if !reflect.DeepEqual(got.GeneralAgents, agents) {
		t.Fatal("invalid update lost saved presets")
	}
	if err := s.SetGeneralAgents(ctx, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetAppSettings(ctx)
	if err != nil || got.GeneralAgents == nil || len(got.GeneralAgents) != 0 {
		t.Fatalf("clear: %+v %v", got, err)
	}
}
