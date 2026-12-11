package settings

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type guidanceStore struct {
	hibernationSettingsStore
	guidance domain.PromptGuidance
}

func (s *guidanceStore) GetAppSettings(context.Context) (Snapshot, error) {
	return Snapshot{PromptGuidance: s.guidance}, s.err
}
func (s *guidanceStore) SetPromptGuidance(_ context.Context, g domain.PromptGuidance, _ time.Time) error {
	if s.err != nil {
		return s.err
	}
	s.guidance = g
	return nil
}
func TestPromptGuidanceServiceRestartAndFailure(t *testing.T) {
	store := &guidanceStore{}
	svc := New(store, nil, Offering{}, nil)
	wanted := domain.PromptGuidance{Review: "review advice"}
	if _, err := svc.SetPromptGuidance(t.Context(), wanted); err != nil {
		t.Fatal(err)
	}
	got, err := New(store, nil, Offering{}, nil).PromptGuidance(t.Context())
	if err != nil || got != wanted {
		t.Fatalf("restart: %+v %v", got, err)
	}
	if _, err := svc.SetPromptGuidance(t.Context(), domain.PromptGuidance{Review: "\x00"}); err == nil {
		t.Fatal("invalid advice accepted")
	}
	store.err = errors.New("storage failure")
	if _, err := svc.SetPromptGuidance(t.Context(), domain.PromptGuidance{}); !errors.Is(err, store.err) {
		t.Fatalf("write failure: %v", err)
	}
	if store.guidance != wanted {
		t.Fatal("failed write lost guidance")
	}
}
