package chat_test

import (
	"context"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
)

const refreshIdle = chatsvc.IdleBeforeHibernate + 10*time.Minute

// versionRefreshHarness is a settled, idle Codex chat with idle hibernation
// off. A resume starts resumed, standing in for the
// newly installed release.
func versionRefreshHarness(t *testing.T) (*harness, *hibernationConversation, *fakeConversation) {
	t.Helper()
	resumed := newFakeConversation()
	resumed.turnSeq = 1
	h, conv := hibernationHarnessWith(t, domain.TurnStateCompleted, func(opts *chatsvc.Options) {
		opts.HibernationEnabled = func() bool { return false }
		driver := opts.Drivers.(fakeRegistry).driver.(fakeDriver)
		driver.resume = func(ports.ChatResumeConfig) (ports.ChatConversation, error) { return resumed, nil }
		opts.Drivers = fakeRegistry{driver: driver}
	})
	return h, conv, resumed
}

func markStale(t *testing.T, h *harness) {
	t.Helper()
	if _, err := h.st.MarkHarnessSessionsStale(context.Background(), domain.HarnessCodex, "2.0.0", h.now()); err != nil {
		t.Fatal(err)
	}
	rec, _, _ := h.st.GetSession(context.Background(), testSession)
	if rec.StaleBinary == nil {
		t.Fatal("session was not marked stale")
	}
}

func TestVersionRefreshRunsWithHibernationOffAndWaitsForQuiet(t *testing.T) {
	h, conv, _ := versionRefreshHarness(t)
	ctx := context.Background()
	markStale(t, h)
	if stopped, err := h.svc.HibernateChat(ctx, testSession); err != nil || stopped {
		t.Fatalf("idle hibernation with the setting off = %v, %v", stopped, err)
	}
	if stopped, err := h.svc.HibernateChatForVersionRefresh(ctx, testSession, refreshIdle); err != nil || stopped {
		t.Fatalf("refresh before the session was quiet = %v, %v", stopped, err)
	}
	h.advance(refreshIdle)
	if stopped, err := h.svc.HibernateChatForVersionRefresh(ctx, testSession, refreshIdle); err != nil || !stopped || conv.calls.Load() != 1 {
		t.Fatalf("refresh of a quiet stale session = %v, %v, stops=%d", stopped, err, conv.calls.Load())
	}
}

func makeOrchestrator(t *testing.T, h *harness) {
	t.Helper()
	ctx := context.Background()
	rec, found, err := h.st.GetSession(ctx, testSession)
	if err != nil || !found {
		t.Fatalf("get session = %v, %v", found, err)
	}
	rec.Kind = domain.KindOrchestrator
	if err := h.st.UpdateSession(ctx, rec); err != nil {
		t.Fatal(err)
	}
}

// Idle hibernation keeps orchestrators awake, but a move to a new release
// starts them again right away, so a quiet stale orchestrator moves too.
func TestVersionRefreshMovesQuietStaleOrchestrator(t *testing.T) {
	h, conv, _ := versionRefreshHarness(t)
	ctx := context.Background()
	makeOrchestrator(t, h)
	markStale(t, h)
	h.advance(refreshIdle)
	if stopped, err := h.svc.HibernateChat(ctx, testSession); err != nil || stopped {
		t.Fatalf("idle hibernation of an orchestrator = %v, %v", stopped, err)
	}
	if stopped, err := h.svc.HibernateChatForVersionRefresh(ctx, testSession, refreshIdle); err != nil || !stopped || conv.calls.Load() != 1 {
		t.Fatalf("refresh of a quiet stale orchestrator = %v, %v, stops=%d", stopped, err, conv.calls.Load())
	}
}

func TestVersionRefreshLeavesCurrentAndViewedSessionsAlone(t *testing.T) {
	h, conv, _ := versionRefreshHarness(t)
	ctx := context.Background()
	h.advance(refreshIdle)
	if stopped, err := h.svc.HibernateChatForVersionRefresh(ctx, testSession, refreshIdle); err != nil || stopped {
		t.Fatalf("refresh of a current session = %v, %v", stopped, err)
	}
	markStale(t, h)
	if err := h.svc.SetChatView(ctx, testSession, "view-1", true); err != nil {
		t.Fatal(err)
	}
	if stopped, err := h.svc.HibernateChatForVersionRefresh(ctx, testSession, refreshIdle); err != nil || stopped || conv.calls.Load() != 0 {
		t.Fatalf("refresh of a viewed session = %v, %v, stops=%d", stopped, err, conv.calls.Load())
	}
}

func TestVersionRefreshNeverStopsBusySession(t *testing.T) {
	h, conv, _ := versionRefreshHarness(t)
	ctx := context.Background()
	markStale(t, h)
	h.advance(refreshIdle)
	conv.backgroundRunning = true
	if stopped, err := h.svc.HibernateChatForVersionRefresh(ctx, testSession, refreshIdle); err != nil || stopped || conv.calls.Load() != 0 {
		t.Fatalf("refresh with background work = %v, %v, stops=%d", stopped, err, conv.calls.Load())
	}
}
