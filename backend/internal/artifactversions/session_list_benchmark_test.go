package artifactversions

import (
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

// Exercise the desktop's session list against a migrated store. Empty artifact
// directories should not require individual version lookups.
func BenchmarkSessionListWithoutArtifacts(b *testing.B) {
	dir := b.TempDir()
	store := sqlitetest.MustOpen(b)
	now := time.Now().UTC()
	if err := store.UpsertProject(b.Context(), domain.ProjectRecord{ID: "ao", Path: dir, RegisteredAt: now}); err != nil {
		b.Fatal(err)
	}
	for range 500 {
		_, err := store.CreateSession(b.Context(), domain.SessionRecord{
			ProjectID: "ao", Kind: domain.KindWorker, Harness: domain.HarnessClaudeCode,
			Activity:  domain.Activity{State: domain.ActivityIdle, LastActivityAt: now},
			CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			b.Fatal(err)
		}
	}
	svc := sessionsvc.NewWithDeps(sessionsvc.Deps{Store: store, DataDir: dir, ArtifactTracker: New(store, dir, nil)})
	b.ReportAllocs()
	for b.Loop() {
		sessions, err := svc.List(b.Context(), sessionsvc.ListFilter{})
		if err != nil || len(sessions) != 500 {
			b.Fatalf("sessions=%d err=%v", len(sessions), err)
		}
	}
}
