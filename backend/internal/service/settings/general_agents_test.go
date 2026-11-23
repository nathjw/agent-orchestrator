package settings

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type generalAgentsStore struct {
	hibernationSettingsStore
	agents []domain.AgentPreset
}

func (s *generalAgentsStore) GetAppSettings(context.Context) (Snapshot, error) {
	return Snapshot{GeneralAgents: s.agents}, s.err
}
func (s *generalAgentsStore) SetGeneralAgents(_ context.Context, agents []domain.AgentPreset, _ time.Time) error {
	if s.err != nil {
		return s.err
	}
	s.agents = agents
	return nil
}

func TestGeneralAgentsServiceRestartValidationAndWriteFailure(t *testing.T) {
	ctx := context.Background()
	store := &generalAgentsStore{}
	agents := []domain.AgentPreset{{Name: "Deepseek", Harness: domain.HarnessDeepSeek, AgentConfig: domain.AgentConfig{Model: "local/deepseek", Permissions: domain.PermissionModeAuto}}}
	svc := New(store, nil, Offering{}, nil)
	if _, err := svc.SetGeneralAgents(ctx, agents); err != nil {
		t.Fatal(err)
	}
	got, err := New(store, nil, Offering{}, nil).Get(ctx)
	if err != nil || !reflect.DeepEqual(got.GeneralAgents, agents) {
		t.Fatalf("restart: %+v %v", got, err)
	}
	if _, err := svc.SetGeneralAgents(ctx, []domain.AgentPreset{agents[0], agents[0]}); err == nil {
		t.Fatal("duplicate accepted")
	}
	store.err = errors.New("write failed")
	if _, err := svc.SetGeneralAgents(ctx, nil); !errors.Is(err, store.err) {
		t.Fatalf("lost write error: %v", err)
	}
	if !reflect.DeepEqual(store.agents, agents) {
		t.Fatal("failed update changed settings")
	}
}
