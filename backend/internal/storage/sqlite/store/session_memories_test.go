package store_test

import (
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestMemorySettingsAndSessionChoicePersist(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	now := time.Now()
	before, err := s.GetAppSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if before.MemoryDirectory != "" {
		t.Fatal("unexpected default memory folder")
	}
	dir := t.TempDir()
	if err := s.SetMemoryDirectory(ctx, dir, now); err != nil {
		t.Fatal(err)
	}
	after, err := s.GetAppSettings(ctx)
	if err != nil || after.MemoryDirectory != dir || after.DefaultSessionMode != before.DefaultSessionMode {
		t.Fatalf("settings: %+v %v", after, err)
	}
	rec, err := s.CreateSession(ctx, domain.SessionRecord{Kind: domain.KindWorker, Harness: domain.HarnessCodex, UseMemories: true, Mode: domain.SessionModeTUI, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetSession(ctx, rec.ID)
	if err != nil || !ok || !got.UseMemories {
		t.Fatalf("session: %+v %v", got, err)
	}
	// A generic lifecycle write cannot change the creation-only opt-in.
	got.UseMemories = false
	if err := s.UpdateSession(ctx, got); err != nil {
		t.Fatal(err)
	}
	got, _, err = s.GetSession(ctx, rec.ID)
	if err != nil || !got.UseMemories {
		t.Fatal("lifecycle write lost memory opt-in")
	}
	if err := s.SetMemoryDirectory(ctx, "", now); err != nil {
		t.Fatal(err)
	}
	after, err = s.GetAppSettings(ctx)
	if err != nil || after.MemoryDirectory != "" {
		t.Fatal("clear did not persist")
	}
}
