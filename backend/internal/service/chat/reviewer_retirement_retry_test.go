package chat_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

type lostRetirementTransport struct {
	*hibernationConversation
	err error
}

func (c *lostRetirementTransport) ProviderHostIdentity() string { return "retirement-host" }
func (c *lostRetirementTransport) Hibernate() error {
	c.calls.Add(1)
	_ = c.fakeConversation.Close()
	return c.err
}

type retirementRetryHarness struct {
	t             *testing.T
	store         *store.Store
	worker        domain.SessionRecord
	owner         domain.ConversationOwner
	svc           *chatsvc.Service
	engine        *reviewcore.Engine
	provider      ports.ChatConversation
	failure       error
	generation    string
	clock         atomic.Int64
	ids           atomic.Uint64
	starts        atomic.Int32
	stops         atomic.Int32
	explicitStops atomic.Int32
	hostError     error
	onLaunch      func()
	onStop        func()
}

func newRetirementRetryHarness(t *testing.T) *retirementRetryHarness {
	t.Helper()
	h := &retirementRetryHarness{t: t, store: openStore(t), owner: domain.ReviewConversationOwner("retry-retirement"),
		failure: errors.New("authenticated host shutdown failed")}
	h.clock.Store(time.Now().UTC().UnixNano())
	var err error
	h.worker, _, err = h.store.GetSession(t.Context(), testSession)
	if err != nil {
		t.Fatal(err)
	}
	h.worker.Kind, h.worker.ReviewerHarness = domain.KindWorker, domain.ReviewerCodex
	h.worker.Metadata.WorkspacePath = t.TempDir()
	if err := h.store.UpdateSession(t.Context(), h.worker); err != nil {
		t.Fatal(err)
	}
	if err := h.store.UpsertReview(t.Context(), domain.Review{ID: h.owner.ID, SessionID: h.worker.ID,
		ProjectID: h.worker.ProjectID, Harness: domain.ReviewerCodex, InterfaceMode: domain.ReviewerInterfaceChat,
		ReviewerHandleID: "review-chat:" + h.owner.ID, ReviewerActivityState: domain.ActivityIdle,
		AgentSessionID: "retry-native-thread",
		CreatedAt:      h.now(), UpdatedAt: h.now()}); err != nil {
		t.Fatal(err)
	}
	if err := h.store.InsertReviewRun(t.Context(), domain.ReviewRun{ID: "retry-pass", ReviewID: h.owner.ID,
		SessionID: h.worker.ID, Harness: domain.ReviewerCodex, BatchID: "retry-batch", PRURL: "https://github.com/o/r/pull/1",
		TargetSHA: "sha1", Status: domain.ReviewRunComplete, Body: "retained approval", CreatedAt: h.now()}); err != nil {
		t.Fatal(err)
	}
	provider := &lostRetirementTransport{hibernationConversation: &hibernationConversation{fakeConversation: newFakeConversation()}, err: h.failure}
	provider.providerConversationID = "retry-native-thread"
	h.provider = provider
	h.newService()
	ctrl, err := h.svc.Start(t.Context(), chatsvc.StartConfig{Owner: h.owner, SessionID: h.worker.ID, ProjectID: h.worker.ProjectID,
		Harness: domain.HarnessCodex, WorkspacePath: h.worker.Metadata.WorkspacePath})
	if err != nil {
		t.Fatal(err)
	}
	h.generation = ctrl.Generation()
	t.Cleanup(func() { _ = h.svc.StopForOwner(context.Background(), h.owner) })
	return h
}

func (h *retirementRetryHarness) now() time.Time { return time.Unix(0, h.clock.Load()).UTC() }

func (h *retirementRetryHarness) newService() {
	h.svc = chatsvc.New(chatsvc.Options{Store: h.store, Sessions: h.store, Reader: fullSnapshotReader(h.store), Now: h.now,
		NewID: func() string { return fmt.Sprintf("retry-%d", h.ids.Add(1)) },
		Drivers: fakeRegistry{driver: fakeDriver{
			start: func(ports.ChatStartConfig) (ports.ChatConversation, error) {
				h.starts.Add(1)
				if h.onLaunch != nil {
					h.onLaunch()
				}
				return h.provider, nil
			},
			resume: func(ports.ChatResumeConfig) (ports.ChatConversation, error) {
				h.starts.Add(1)
				if h.onLaunch != nil {
					h.onLaunch()
				}
				return h.provider, nil
			},
		}},
		StopProviderHost: func(_ context.Context, id domain.SessionID) error {
			if id != "review-"+domain.SessionID(h.owner.ID) {
				h.t.Errorf("stopped unrelated host: %s", id)
			}
			h.explicitStops.Add(1)
			return nil
		},
		StopOwnedProviderHost: func(_ context.Context, id domain.SessionID, identity string) error {
			if id != "review-"+domain.SessionID(h.owner.ID) || identity != "retirement-host" {
				h.t.Errorf("stopped different owner/host: %s %s", id, identity)
			}
			h.stops.Add(1)
			if h.onStop != nil {
				h.onStop()
			}
			return h.hostError
		}})
	h.engine = reviewcore.New(reviewcore.Deps{Store: h.store, Sessions: h.store, Clock: h.now, Launcher: resumeChatLauncher{svc: h.svc}})
}

func (h *retirementRetryHarness) loseTransport() {
	h.t.Helper()
	if err := h.engine.ReconcileReviewPanels(h.t.Context()); !errors.Is(err, h.failure) {
		h.t.Fatalf("initial shutdown failure was lost: %v", err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := h.svc.ControllerForOwner(h.owner); errors.Is(err, chatsvc.ErrNoController) {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatal("closed provider transport remained in the controller registry")
		}
	}
}

func TestReviewerRetirementRetriesAfterLosingTransport(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(map[bool]string{false: "later sweep", true: "daemon restart"}[restart], func(t *testing.T) {
			h := newRetirementRetryHarness(t)
			h.loseTransport()
			failed, _, err := h.store.GetReviewByID(t.Context(), h.owner.ID)
			if err != nil || failed.ControllerGeneration != h.generation {
				t.Errorf("unconfirmed shutdown released ownership: %+v, %v", failed, err)
			}
			h.clock.Add(int64(time.Minute))
			if restart {
				h.newService()
				if err := h.engine.RecoverChatReviewers(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if err := h.engine.ReconcileReviewPanels(t.Context()); err != nil {
				t.Fatal(err)
			}
			saved, _, err := h.store.GetReviewByID(t.Context(), h.owner.ID)
			if err != nil || h.stops.Load() != 1 || h.starts.Load() != 1 || saved.ControllerGeneration != "" ||
				saved.ReviewerHandleID != "" || saved.IsArchived || saved.ProviderConversationID != "retry-native-thread" {
				t.Fatalf("later sweep did not confirm and settle only the retired owner: %+v stops=%d starts=%d err=%v", saved, h.stops.Load(), h.starts.Load(), err)
			}
			run, _, err := h.store.GetReviewRun(t.Context(), "retry-pass")
			if err != nil || run.Body != "retained approval" || run.Status != domain.ReviewRunComplete {
				t.Fatalf("retirement lost the completed report: %+v, %v", run, err)
			}
		})
	}
}

func TestReviewerRetirementBacksOffAndRequiresManualCleanupAfterExhaustion(t *testing.T) {
	h := newRetirementRetryHarness(t)
	h.hostError = errors.New("owned host is still unreachable")
	h.loseTransport()
	if err := h.engine.ReconcileReviewPanels(t.Context()); err != nil || h.stops.Load() != 0 {
		t.Fatalf("retry ignored its backoff: %d %v", h.stops.Load(), err)
	}
	for attempt := 2; attempt <= 5; attempt++ {
		h.clock.Add(int64(time.Hour))
		var err error
		if attempt == 5 {
			err = h.engine.RecoverChatReviewers(t.Context())
		} else {
			err = h.engine.ReconcileReviewPanels(t.Context())
		}
		if !errors.Is(err, h.hostError) {
			t.Fatalf("shutdown attempt %d: %v", attempt, err)
		}
		if err := h.engine.ReconcileReviewPanels(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	op, found, err := h.store.GetReviewChatRetirement(t.Context(), h.owner.ID)
	if err != nil || !found || op.State != "failed" || op.Attempts != 5 || h.stops.Load() != 4 {
		t.Fatalf("unbounded or lost retry state: %+v found=%v stops=%d err=%v", op, found, h.stops.Load(), err)
	}
	for range 3 {
		h.clock.Add(int64(time.Hour))
		if err := h.engine.ReconcileReviewPanels(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	saved, _, err := h.store.GetReviewByID(t.Context(), h.owner.ID)
	if err != nil || saved.ControllerGeneration != h.generation || !strings.Contains(saved.ControllerError, "Resume or archive") || h.stops.Load() != 4 || h.starts.Load() != 1 {
		t.Fatalf("exhaustion hid ownership or created diagnostic work: %+v stops=%d starts=%d err=%v", saved, h.stops.Load(), h.starts.Load(), err)
	}
	if err := h.engine.ArchiveReviewer(t.Context(), h.worker.ID); !errors.Is(err, h.hostError) {
		t.Fatalf("manual archive hid an unconfirmed shutdown: %v", err)
	}
	if saved, _, err := h.store.GetReviewByID(t.Context(), h.owner.ID); err != nil || saved.IsArchived || saved.ControllerGeneration != h.generation {
		t.Fatalf("failed archive discarded ownership: %+v %v", saved, err)
	}
	h.hostError = nil
	if err := h.engine.ArchiveReviewer(t.Context(), h.worker.ID); err != nil || h.stops.Load() != 6 || h.explicitStops.Load() != 0 {
		t.Fatalf("manual archive could not confirm owned cleanup: %d %v", h.stops.Load(), err)
	}
	if _, found, err := h.store.GetReviewChatRetirement(t.Context(), h.owner.ID); err != nil || found {
		t.Fatalf("archive retained cleanup intent: %v %v", found, err)
	}
}

func TestReviewerResumeInvalidatesRetirementBeforeNativeLaunch(t *testing.T) {
	h := newRetirementRetryHarness(t)
	h.loseTransport()
	oldService := h.svc
	h.newService()
	replacement := &hibernationConversation{fakeConversation: newFakeConversation()}
	replacement.providerConversationID = "retry-native-thread"
	h.provider = replacement
	var checked bool
	h.onLaunch = func() {
		checked = true
		h.clock.Add(int64(time.Hour))
		if retired, err := oldService.RetireIdleReviewChat(t.Context(), h.owner.ID); retired || !errors.Is(err, ports.ErrChatRecoveryInconclusive) || h.stops.Load() != 0 {
			t.Fatalf("old cleanup raced Resume before its generation claim: %v %v stops=%d", retired, err, h.stops.Load())
		}
	}
	if _, err := h.engine.ResumeReviewer(t.Context(), h.worker.ID); err != nil || !checked {
		t.Fatalf("explicit Resume did not launch: checked=%v err=%v", checked, err)
	}
	if err := h.engine.ReconcileReviewPanels(t.Context()); err != nil || h.stops.Load() != 0 || !h.svc.HasLiveControllerForOwner(h.owner) {
		t.Fatalf("stale retirement stopped a resumed reviewer: %v", err)
	}
	saved, _, err := h.store.GetReviewByID(t.Context(), h.owner.ID)
	if err != nil || saved.ControllerGeneration == "" || saved.ControllerGeneration == h.generation || saved.ProviderConversationID != "retry-native-thread" {
		t.Fatalf("Resume lost new ownership/native history: %+v %v", saved, err)
	}
}

func TestReviewerRetirementResultCannotSettleReplacement(t *testing.T) {
	h := newRetirementRetryHarness(t)
	h.loseTransport()
	h.clock.Add(int64(time.Minute))
	h.onStop = func() {
		if claimed, err := h.store.ClaimReviewChatController(t.Context(), h.owner.ID, "replacement-native", "replacement-generation", h.now()); err != nil || !claimed {
			t.Fatalf("replace ownership during shutdown: %v %v", claimed, err)
		}
	}
	if err := h.engine.ReconcileReviewPanels(t.Context()); err != nil || h.stops.Load() != 1 {
		t.Fatalf("replacement during retry: stops=%d err=%v", h.stops.Load(), err)
	}
	saved, _, err := h.store.GetReviewByID(t.Context(), h.owner.ID)
	if err != nil || saved.ControllerGeneration != "replacement-generation" || saved.ProviderConversationID != "replacement-native" {
		t.Fatalf("old shutdown result settled replacement: %+v %v", saved, err)
	}
	if _, found, err := h.store.GetReviewChatRetirement(t.Context(), h.owner.ID); err != nil || found {
		t.Fatalf("old shutdown result restored its intent: %v %v", found, err)
	}
}

func TestReviewerRetirementDoesNotStopNewGenerationOrNewWork(t *testing.T) {
	for _, action := range []string{"new generation", "new work"} {
		t.Run(action, func(t *testing.T) {
			h := newRetirementRetryHarness(t)
			h.loseTransport()
			generation := "claimed-replacement"
			if action == "new generation" {
				if claimed, err := h.store.ClaimReviewChatController(t.Context(), h.owner.ID, "new-native", generation, h.now()); err != nil || !claimed {
					t.Fatalf("claim replacement: %v %v", claimed, err)
				}
			} else {
				replacement := &hibernationConversation{fakeConversation: newFakeConversation()}
				replacement.providerConversationID = "retry-native-thread"
				replacement.onSend = func(turn string) {
					replacement.emit(ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: turn})
				}
				h.provider = replacement
				ctrl, err := h.svc.Start(t.Context(), chatsvc.StartConfig{Owner: h.owner, SessionID: h.worker.ID,
					ProjectID: h.worker.ProjectID, Harness: domain.HarnessCodex, WorkspacePath: h.worker.Metadata.WorkspacePath,
					ProviderConversationID: "retry-native-thread"})
				if err != nil {
					t.Fatal(err)
				}
				generation = ctrl.Generation()
				if _, err := h.svc.SendForOwner(t.Context(), h.owner, ports.ChatUserMessage{Text: "new work"}); err != nil {
					t.Fatal(err)
				}
			}
			h.clock.Add(int64(time.Hour))
			if err := h.engine.ReconcileReviewPanels(t.Context()); err != nil || h.stops.Load() != 0 {
				t.Fatalf("stale cleanup stopped new ownership/work: %d %v", h.stops.Load(), err)
			}
			saved, _, err := h.store.GetReviewByID(t.Context(), h.owner.ID)
			if err != nil || saved.ControllerGeneration != generation {
				t.Fatalf("stale cleanup cleared new ownership: %+v %v", saved, err)
			}
			if _, found, err := h.store.GetReviewChatRetirement(t.Context(), h.owner.ID); err != nil || found {
				t.Fatalf("new lifecycle retained old cleanup intent: %v %v", found, err)
			}
		})
	}
}

func TestReviewerUnknownHostWithoutRetirementIntentRequiresExplicitArchive(t *testing.T) {
	h := newRetirementRetryHarness(t)
	h.svc.StopAll(t.Context()) // Attachment loss is not retirement admission.
	h.newService()
	h.clock.Add(int64(time.Hour))
	if err := h.engine.RecoverChatReviewers(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := h.engine.ReconcileReviewPanels(t.Context()); err != nil {
		t.Fatal(err)
	}
	saved, _, err := h.store.GetReviewByID(t.Context(), h.owner.ID)
	if err != nil || h.stops.Load() != 0 || h.starts.Load() != 1 || saved.ControllerGeneration != h.generation {
		t.Fatalf("unknown host gained retirement authority: %+v stops=%d starts=%d err=%v", saved, h.stops.Load(), h.starts.Load(), err)
	}
	if err := h.engine.ArchiveReviewer(t.Context(), h.worker.ID); err != nil || h.explicitStops.Load() != 1 {
		t.Fatalf("explicit archive failed: %d %v", h.explicitStops.Load(), err)
	}
}
