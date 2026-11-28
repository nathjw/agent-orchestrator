package sessionmanager

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type staleBinaryFakeStore struct {
	*fakeStore
	marked []string
}

func (s *staleBinaryFakeStore) MarkHarnessSessionsStale(_ context.Context, harness domain.AgentHarness, version string, _ time.Time) (int64, error) {
	s.marked = append(s.marked, string(harness)+"@"+version)
	return 1, nil
}

func (s *staleBinaryFakeStore) CountStaleBinarySessions(context.Context) (map[domain.AgentHarness]int64, error) {
	return nil, nil
}

func TestMarkHarnessUpdatedMarksThroughTheStore(t *testing.T) {
	mgr, store, _ := newChatManager(&recordingLauncher{})
	stale := &staleBinaryFakeStore{fakeStore: store}
	mgr.store = stale
	if err := mgr.MarkHarnessUpdated(context.Background(), domain.HarnessCodex, "2.0.0", time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(stale.marked) != 1 || stale.marked[0] != "codex@2.0.0" {
		t.Fatalf("marked = %v", stale.marked)
	}
}

func TestRetryVersionMovesForgetsSessionsThatAreBack(t *testing.T) {
	mgr, store, _ := newChatManager(&recordingLauncher{})
	seedChatResumeSession(store, domain.ActivityIdle)
	mgr.versionRetries.note("mer-1")
	if err := mgr.RetryVersionMoves(context.Background()); err != nil {
		t.Fatal(err)
	}
	if pending := mgr.versionRetries.pending(); len(pending) != 0 {
		t.Fatalf("pending = %v; a running session needs no retry", pending)
	}
}

func TestRetryVersionMovesWaitsForSharedPermit(t *testing.T) {
	launcher := &recordingLauncher{startErr: fmt.Errorf("fixture startup failed")}
	mgr, store, _ := newChatManager(launcher)
	seedChatResumeSession(store, domain.ActivityExited)
	mgr.versionRetries.note("mer-1")
	var releases []func()
	for range maxConcurrentVersionMoves {
		release, err := mgr.versionMoves.acquire(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
	}
	defer func() {
		for _, release := range releases {
			release()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	if err := mgr.RetryVersionMoves(ctx); err == nil {
		t.Fatal("retry did not report unavailable permit")
	}
	if len(launcher.started) != 0 {
		t.Fatal("retry started a provider while all four refresh permits were held")
	}
}

func TestRetryVersionMoveHoldsPermitThroughStartup(t *testing.T) {
	entered, finish := make(chan struct{}), make(chan struct{})
	launcher := &recordingLauncher{beforeStart: func(ChatStart) { close(entered); <-finish }}
	mgr, store, _ := newChatManager(launcher)
	seedChatResumeSession(store, domain.ActivityExited)
	mgr.versionRetries.note("mer-1")
	done := make(chan error, 1)
	go func() { done <- mgr.RetryVersionMoves(context.Background()) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("retry did not start")
	}
	var releases []func()
	for range maxConcurrentVersionMoves - 1 {
		release, err := mgr.versionMoves.acquire(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	release, err := mgr.versionMoves.acquire(ctx)
	if err == nil {
		release()
		t.Error("slow retry released its permit before provider startup finished")
	}
	for _, release := range releases {
		release()
	}
	close(finish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
